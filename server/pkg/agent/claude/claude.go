// Package claude adapts the Claude Code CLI print mode and its stream-json
// input and output to the agent contract.
package claude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/cliproc"
	"baton/server/pkg/agent/sessionmig"
	"baton/server/pkg/protocol"
)

var engine = agent.MustEngine(agent.KindClaude)

// runName prefixes run, draft and argument errors ("Claude run timed out"),
// matching the other Claude messages of this package; probes
// use the engine display name.
const runName = "Claude"

const defaultToolSearchEnv = "auto:10%"

type Adapter struct {
	BinaryPath string
}

var _ agent.Adapter = Adapter{}

func (a Adapter) Kind() string { return engine.Kind }

func (a Adapter) binary() string {
	if a.BinaryPath == "" {
		return engine.DefaultBinary
	}
	return a.BinaryPath
}

func (a Adapter) Probe(ctx context.Context) (agent.ProbeInfo, error) {
	info, err := cliproc.Probe(ctx, engine.Kind, engine.DisplayName, a.binary())
	info.MidRunInput = info.Available
	return info, err
}

// managedFlags are the flags Baton sets for permissions, framing, MCP, and
// sessions; custom arguments may not override them.
var managedFlags = agent.ManagedFlags{Flags: []string{
	"-p", "--print", "--output-format", "--input-format", "--replay-user-messages",
	"--permission-mode", "--dangerously-skip-permissions", "--allow-dangerously-skip-permissions",
	"--mcp-config", "--strict-mcp-config", "--resume", "-r", "--continue", "-c", "--session-id",
	"--cwd", "-C", "--cd", "--prompt-file",
}}

// effort maps Baton thinking levels onto Claude Code effort levels.
var effort = map[string]string{
	"minimal": "low", "low": "low", "medium": "medium", "high": "high", "xhigh": "xhigh", "max": "max",
}

// cliModel removes a Baton provider prefix so aliases and full IDs pass through unchanged.
// "default" becomes empty: an empty model already leaves the choice to the CLI.
func cliModel(model string) string {
	model = strings.TrimSpace(model)
	for _, prefix := range []string{"claude/", "anthropic/"} {
		if rest, ok := strings.CutPrefix(model, prefix); ok {
			model = rest
			break
		}
	}
	if model == "default" {
		return ""
	}
	return model
}

func ensureDefaultEnv(env []string, key, value string) []string {
	prefix := key + "="
	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			return env
		}
	}
	return append(env, prefix+value)
}

func (a Adapter) Start(ctx context.Context, opts agent.RunOptions) (agent.Session, error) {
	return cliproc.StartWithResumeFallback(ctx, opts, a.startOnce)
}

func (a Adapter) startOnce(ctx context.Context, opts agent.RunOptions) (agent.Session, error) {
	if opts.Mode != "" && opts.Mode != "json" && opts.Mode != "rpc" {
		return nil, errors.New("unsupported Claude run mode")
	}
	if err := managedFlags.Validate(opts.CustomArgs); err != nil {
		return nil, err
	}
	env, secrets, err := cliproc.Env(opts.EnvVars, &opts.BatonEnv)
	if err != nil {
		return nil, err
	}
	env = ensureDefaultEnv(env, "ENABLE_TOOL_SEARCH", defaultToolSearchEnv)
	servers := cliproc.MergeMCPWithBaton(opts.WorkspaceMCP, opts.AgentPrivateMCP, opts.BatonEnv, opts.Container)
	redactor := agent.NewRedactor(append(secrets, agent.MCPSecrets(servers)...)...)
	prompt := opts.Prompt
	if len(prompt) > cliproc.MaxPromptBytes {
		return nil, errors.New("Claude prompt exceeds 1 MiB")
	}

	if opts.WarmPool != nil && opts.Mode == "rpc" && opts.Container == nil && !opts.EphemeralWorkDir {
		return a.startWarm(ctx, opts, env, secrets, servers, redactor)
	}

	// In rpc mode stdin stays open as a message stream, so the CLI can take input during the run.
	steerable := opts.Mode == "rpc"
	args := []string{"-p", "--output-format", "stream-json", "--verbose"}
	if steerable {
		args = append(args, "--input-format", "stream-json", "--replay-user-messages")
	}
	args = append(args, "--permission-mode", "bypassPermissions")
	if level := strings.TrimSpace(opts.ThinkingLevel); level != "" && level != "off" {
		mapped, ok := effort[level]
		if !ok {
			return nil, errors.New("invalid argument: unsupported thinking level")
		}
		args = append(args, "--effort", mapped)
	}
	if model := cliModel(opts.Model); model != "" {
		args = append(args, "--model", model)
	}
	if opts.SystemPrompt != "" {
		// Arguments are visible to other local users, so credentials never enter argv.
		args = append(args, "--append-system-prompt", redactor.RedactString(opts.SystemPrompt))
	}
	if opts.SessionID != "" {
		if opts.WorkDir != "" && opts.Container == nil {
			_, _ = sessionmig.EnsureClaudeSession(opts.EnvVars["CLAUDE_CONFIG_DIR"], opts.SessionID, opts.WorkDir)
		}
		args = append(args, "--resume", opts.SessionID)
	}

	var extraMounts []agent.MountSpec
	var cleanups []func()
	runCleanup := func() {
		for i := len(cleanups) - 1; i >= 0; i-- {
			cleanups[i]()
		}
	}

	effectiveSkills := collectEffectiveSkills(opts.Skills, opts.SkillPaths)
	if len(effectiveSkills) > 0 {
		runPluginDir, pluginCleanup, pluginErr := materializeRunSkillPlugin(effectiveSkills)
		if pluginErr != nil {
			runCleanup()
			return nil, errors.New(redactor.RedactString(pluginErr.Error()))
		}
		cleanups = append(cleanups, pluginCleanup)
		args = append(args, "--plugin-dir", runPluginDir)
		extraMounts = append(extraMounts, agent.MountSpec{
			HostPath:      runPluginDir,
			ContainerPath: runPluginDir,
			ReadOnly:      true,
		})
	}
	for _, plugin := range opts.Plugins {
		dir := strings.TrimSpace(plugin.DirPath)
		if dir == "" {
			continue
		}
		args = append(args, "--plugin-dir", dir)
		extraMounts = append(extraMounts, agent.MountSpec{
			HostPath:      dir,
			ContainerPath: dir,
			ReadOnly:      true,
		})
	}

	if len(servers) > 0 {
		path, mcpErr := writeMCPConfig(servers)
		if mcpErr != nil {
			runCleanup()
			return nil, errors.New(redactor.RedactString(mcpErr.Error()))
		}
		cleanups = append(cleanups, func() { _ = os.Remove(path) })
		args = append(args, "--mcp-config", path)
		extraMounts = append(extraMounts, agent.MountSpec{HostPath: path, ContainerPath: path, ReadOnly: true})
	}
	args = append(args, opts.CustomArgs...)
	allSkillPaths := cliproc.AllSkillPaths(opts.Skills, opts.SkillPaths)
	container, _ := opts.Container.ForRun(opts.WorkDir, opts.SessionDir, allSkillPaths, extraMounts...)
	spec := cliproc.Spec{
		Name: runName, Binary: a.binary(), Args: args, Env: env, Dir: opts.WorkDir, Stdin: prompt,
		Timeout: opts.Timeout, Redactor: redactor, Cleanup: runCleanup, Parser: &parser{}, Container: container,
	}
	if steerable {
		return startSteerable(ctx, spec, prompt)
	}
	return cliproc.Start(ctx, spec)
}

func collectEffectiveSkills(skills []agent.StagedSkill, fallbackPaths []string) []agent.StagedSkill {
	seen := make(map[string]bool, len(skills)+len(fallbackPaths))
	out := make([]agent.StagedSkill, 0, len(skills)+len(fallbackPaths))
	for _, s := range skills {
		p := strings.TrimSpace(s.DirPath)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, s)
	}
	for _, raw := range fallbackPaths {
		p := strings.TrimSpace(raw)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, agent.StagedSkill{
			Name:    inferSkillSlugName(p),
			DirPath: p,
		})
	}
	slices.SortFunc(out, func(a, b agent.StagedSkill) int {
		na := strings.ToLower(strings.TrimSpace(a.Name))
		nb := strings.ToLower(strings.TrimSpace(b.Name))
		if c := strings.Compare(na, nb); c != 0 {
			return c
		}
		return strings.Compare(a.DirPath, b.DirPath)
	})
	return out
}

func inferSkillSlugName(p string) string {
	clean := filepath.Clean(strings.TrimSpace(p))
	base := filepath.Base(clean)
	if strings.EqualFold(base, "SKILL.md") {
		base = filepath.Base(filepath.Dir(clean))
	}
	base = strings.TrimSuffix(base, ".md")
	if base == "" || base == "." || base == string(filepath.Separator) {
		return "skill"
	}
	return base
}

func sanitizeSkillSlug(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if b.Len() > 0 && !strings.HasSuffix(b.String(), "-") {
			b.WriteByte('-')
		}
		if b.Len() >= 48 {
			break
		}
	}
	if v := strings.TrimSuffix(b.String(), "-"); v != "" {
		return v
	}
	return "skill"
}

// materializeRunSkillPlugin synthesizes a clean run-scoped plugin directory
// `<tmp>/baton-run-plugin/` containing `.claude-plugin/plugin.json` and
// `skills/<slug>/` for Claude Code native `--plugin-dir` progressive disclosure.
func materializeRunSkillPlugin(skills []agent.StagedSkill) (string, func(), error) {
	tmpRoot, err := os.MkdirTemp("", "baton-claude-plugin-*")
	if err != nil {
		return "", nil, fmt.Errorf("create Claude plugin dir: %w", err)
	}
	cleanup := func() { _ = os.RemoveAll(tmpRoot) }

	pluginDir := filepath.Join(tmpRoot, "baton-run-plugin")
	if err := populateRunSkillPlugin(pluginDir, skills); err != nil {
		cleanup()
		return "", nil, err
	}
	return pluginDir, cleanup, nil
}

func populateRunSkillPlugin(pluginDir string, skills []agent.StagedSkill) error {
	manifestDir := filepath.Join(pluginDir, ".claude-plugin")
	skillsRoot := filepath.Join(pluginDir, "skills")
	if err := os.MkdirAll(manifestDir, 0700); err != nil {
		return err
	}
	if err := os.MkdirAll(skillsRoot, 0700); err != nil {
		return err
	}
	manifest := `{"name":"baton-run-skills","version":"1.0.0","description":"Baton staged run skills"}`
	if err := os.WriteFile(filepath.Join(manifestDir, "plugin.json"), []byte(manifest+"\n"), 0600); err != nil {
		return err
	}

	usedSlugs := make(map[string]bool, len(skills))
	for _, skill := range skills {
		baseName := strings.TrimSpace(skill.Name)
		if baseName == "" {
			baseName = inferSkillSlugName(skill.DirPath)
		}
		slug := sanitizeSkillSlug(baseName)
		if usedSlugs[slug] {
			for n := 2; ; n++ {
				cand := slug + "-" + strconv.Itoa(n)
				if !usedSlugs[cand] {
					slug = cand
					break
				}
			}
		}
		usedSlugs[slug] = true

		dstDir := filepath.Join(skillsRoot, slug)
		if err := copySkillIntoPluginDir(skill, dstDir); err != nil {
			return fmt.Errorf("stage Claude plugin skill %q: %w", baseName, err)
		}
	}
	return nil
}

func copySkillIntoPluginDir(skill agent.StagedSkill, dstDir string) error {
	src := strings.TrimSpace(skill.DirPath)
	info, err := os.Stat(src)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			if mkErr := os.MkdirAll(dstDir, 0700); mkErr != nil {
				return mkErr
			}
			name := strings.TrimSpace(skill.Name)
			if name == "" {
				name = inferSkillSlugName(src)
			}
			desc := strings.TrimSpace(skill.Description)
			if desc == "" {
				desc = name
			}
			stub := fmt.Sprintf("---\nname: %s\ndescription: %s\n---\n", name, desc)
			return os.WriteFile(filepath.Join(dstDir, "SKILL.md"), []byte(stub), 0600)
		}
		return err
	}
	if info.IsDir() {
		return copyDirNoSymlinks(src, dstDir)
	}
	if strings.EqualFold(filepath.Base(src), "SKILL.md") {
		return copyDirNoSymlinks(filepath.Dir(src), dstDir)
	}
	if err := os.MkdirAll(dstDir, 0700); err != nil {
		return err
	}
	return copyRegularFile(src, filepath.Join(dstDir, "SKILL.md"))
}

func copyDirNoSymlinks(srcDir, dstDir string) error {
	if err := os.MkdirAll(dstDir, 0700); err != nil {
		return err
	}
	return filepath.WalkDir(srcDir, func(current string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcDir, current)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		target := filepath.Join(dstDir, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0700)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		return copyRegularFile(current, target)
	})
}

func copyRegularFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	return errors.Join(copyErr, out.Close())
}

// marshalMCPConfig renders managed servers in the shape --mcp-config expects.
func marshalMCPConfig(servers []protocol.MCPServerConfig) ([]byte, error) {
	entries := make(map[string]map[string]any, len(servers))
	for _, server := range servers {
		if strings.TrimSpace(server.Name) == "" {
			continue
		}
		entry := map[string]any{}
		switch server.Transport {
		case "stdio":
			if server.Command == "" {
				continue
			}
			entry["type"] = "stdio"
			entry["command"] = server.Command
			if len(server.Args) > 0 {
				entry["args"] = server.Args
			}
			if len(server.Env) > 0 {
				entry["env"] = server.Env
			}
			if server.Cwd != "" {
				entry["cwd"] = server.Cwd
			}
		case "http", "sse":
			if server.URL == "" {
				continue
			}
			entry["type"] = server.Transport
			entry["url"] = server.URL
			if len(server.Headers) > 0 {
				entry["headers"] = server.Headers
			}
		default:
			return nil, fmt.Errorf("unsupported managed MCP transport for server %q", server.Name)
		}
		entries[server.Name] = entry
	}
	return json.Marshal(map[string]any{"mcpServers": entries})
}

// writeMCPConfig stores managed servers in a private file for --mcp-config.
func writeMCPConfig(servers []protocol.MCPServerConfig) (string, error) {
	data, err := marshalMCPConfig(servers)
	if err != nil {
		return "", err
	}
	file, err := os.CreateTemp("", "baton-claude-mcp-*.json")
	if err != nil {
		return "", err
	}
	path := file.Name()
	_, err = file.Write(data)
	err = errors.Join(err, file.Chmod(0600), file.Close())
	if err != nil {
		_ = os.Remove(path)
		return "", fmt.Errorf("write Claude MCP config: %w", err)
	}
	return path, nil
}
