// Package claude adapts the Claude Code CLI print mode and its stream-json
// input and output to the agent contract.
package claude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/cliproc"
	"baton/server/pkg/protocol"
)

var engine = agent.MustEngine(agent.KindClaude)

// runName prefixes run, draft and argument errors ("Claude run timed out"),
// matching the other Claude messages of this package; probes
// use the engine display name.
const runName = "Claude"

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
func cliModel(model string) string {
	model = strings.TrimSpace(model)
	for _, prefix := range []string{"claude/", "anthropic/"} {
		if rest, ok := strings.CutPrefix(model, prefix); ok {
			return rest
		}
	}
	return model
}

func (a Adapter) Start(ctx context.Context, opts agent.RunOptions) (agent.Session, error) {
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
	servers := cliproc.MergeMCP(opts.WorkspaceMCP, opts.AgentPrivateMCP)
	redactor := agent.NewRedactor(append(secrets, agent.MCPSecrets(servers)...)...)
	prompt := withSkills(opts.Prompt, opts.SkillPaths)
	if len(prompt) > cliproc.MaxPromptBytes {
		return nil, errors.New("Claude prompt exceeds 1 MiB")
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
		args = append(args, "--resume", opts.SessionID)
	}
	var extraMounts []agent.MountSpec
	for _, dir := range skillDirs(opts.WorkDir, opts.SkillPaths) {
		args = append(args, "--add-dir", dir)
		extraMounts = append(extraMounts, agent.MountSpec{HostPath: dir, ContainerPath: dir, ReadOnly: true})
	}
	cleanup := func() {}
	if len(servers) > 0 {
		path, err := writeMCPConfig(servers)
		if err != nil {
			return nil, errors.New(redactor.RedactString(err.Error()))
		}
		cleanup = func() { _ = os.Remove(path) }
		args = append(args, "--mcp-config", path)
		extraMounts = append(extraMounts, agent.MountSpec{HostPath: path, ContainerPath: path, ReadOnly: true})
	}
	args = append(args, opts.CustomArgs...)
	container, _ := opts.Container.ForRun(opts.WorkDir, opts.SessionDir, opts.SkillPaths, extraMounts...)
	spec := cliproc.Spec{
		Name: runName, Binary: a.binary(), Args: args, Env: env, Dir: opts.WorkDir, Stdin: prompt,
		Timeout: opts.Timeout, Redactor: redactor, Cleanup: cleanup, Parser: &parser{}, Container: container,
	}
	if steerable {
		return startSteerable(ctx, spec, prompt)
	}
	return cliproc.Start(ctx, spec)
}

// withSkills points the agent at staged skills instead of copying them into the repository.
func withSkills(prompt string, paths []string) string {
	if len(paths) == 0 {
		return prompt
	}
	var note strings.Builder
	note.WriteString("Baton made these skills available for this run. Each path is a skill directory or SKILL.md file; " +
		"read a skill's SKILL.md before doing work it covers.\n")
	for _, path := range paths {
		note.WriteString("- ")
		note.WriteString(path)
		note.WriteByte('\n')
	}
	note.WriteByte('\n')
	note.WriteString(prompt)
	return note.String()
}

// skillDirs lists the distinct parents of skills outside the working directory.
func skillDirs(workDir string, paths []string) []string {
	var dirs []string
	seen := make(map[string]bool)
	for _, path := range paths {
		if rel, err := filepath.Rel(workDir, path); workDir != "" && err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		dir := filepath.Dir(path)
		if filepath.Base(path) == "SKILL.md" {
			dir = filepath.Dir(dir)
		}
		if !seen[dir] {
			seen[dir] = true
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

// writeMCPConfig stores managed servers in a private file for --mcp-config.
func writeMCPConfig(servers []protocol.MCPServerConfig) (string, error) {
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
		case "http":
			if server.URL == "" {
				continue
			}
			entry["type"] = "http"
			entry["url"] = server.URL
			if len(server.Headers) > 0 {
				entry["headers"] = server.Headers
			}
		default:
			return "", fmt.Errorf("unsupported managed MCP transport for server %q", server.Name)
		}
		entries[server.Name] = entry
	}
	data, err := json.Marshal(map[string]any{"mcpServers": entries})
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
