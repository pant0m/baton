// Package pi adapts the Pi 1.6.1 JSON and RPC event streams to the agent contract.
package pi

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/cliproc"
	"baton/server/pkg/agent/sessionmig"
)

type familySpec struct {
	engine           agent.EngineSpec
	dotDir           string
	extraAgentDirEnv string
}

var defaultFamily = familySpec{
	engine: agent.MustEngine(agent.KindPi),
	dotDir: ".pi",
}

type Adapter struct {
	BinaryPath         string
	LocalUserConfigDir string
	family             *familySpec
}

// NewOMPBase returns a Pi-family Adapter configured for Oh-My-Pi (omp).
func NewOMPBase(binaryPath, localUserConfigDir string) Adapter {
	spec := familySpec{
		engine:           agent.MustEngine(agent.KindOMP),
		dotDir:           ".omp",
		extraAgentDirEnv: "OMP_CODING_AGENT_DIR",
	}
	return Adapter{
		BinaryPath:         binaryPath,
		LocalUserConfigDir: localUserConfigDir,
		family:             &spec,
	}
}

var _ agent.Adapter = Adapter{}

var engine = defaultFamily.engine

func (a Adapter) spec() familySpec {
	if a.family != nil {
		return *a.family
	}
	return defaultFamily
}

func (a Adapter) Kind() string { return a.spec().engine.Kind }

func (a Adapter) binary() string {
	if a.BinaryPath == "" {
		return a.spec().engine.DefaultBinary
	}
	return a.BinaryPath
}

func (a Adapter) configDir(override string) (string, error) {
	if override != "" {
		return override, nil
	}
	if a.LocalUserConfigDir != "" {
		return a.LocalUserConfigDir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, a.spec().dotDir, "agent"), nil
}

func (a Adapter) setAgentDirEnv(env map[string]string, dir string) {
	env["PI_CODING_AGENT_DIR"] = dir
	if extra := a.spec().extraAgentDirEnv; extra != "" {
		env[extra] = dir
	}
}

func (a Adapter) Probe(ctx context.Context) (agent.ProbeInfo, error) {
	spec := a.spec()
	info := agent.ProbeInfo{CLIKind: spec.engine.Kind}
	env, secrets, err := childEnv(nil)
	if err != nil {
		return info, err
	}
	output, _, err := cliproc.Run(ctx, cliproc.Command{
		Binary: a.binary(), Args: []string{"--version"}, Env: envList(env), Timeout: 5 * time.Second, StdoutLimit: 4096,
	})
	redactor := agent.NewRedactor(secrets...)
	if err != nil {
		return info, fmt.Errorf("probe %s: %s", spec.engine.DisplayName, redactor.RedactString(err.Error()))
	}
	info.Version = strings.TrimSpace(redactor.RedactString(string(output)))
	info.Available = info.Version != ""
	info.MidRunInput = info.Available
	if !info.Available {
		return info, fmt.Errorf("%s reported an empty version", spec.engine.DisplayName)
	}
	return info, nil
}

func ValidateCustomArgs(args []string) error {
	for i, arg := range args {
		switch arg {
		case "--offline", "--verbose", "--no-context-files":
		default:
			return fmt.Errorf("invalid args: custom argument at index %d is not allowed", i)
		}
	}
	return nil
}

func (a Adapter) Start(ctx context.Context, opts agent.RunOptions) (agent.Session, error) {
	return cliproc.StartWithResumeFallback(ctx, opts, a.startOnce)
}

func (a Adapter) startOnce(ctx context.Context, opts agent.RunOptions) (agent.Session, error) {
	mode := opts.Mode
	if mode == "" {
		mode = "json"
	}
	if mode != "json" && mode != "rpc" {
		return nil, errors.New("unsupported Pi run mode; only json and rpc are supported")
	}
	if len(opts.Prompt) > cliproc.MaxPromptBytes {
		return nil, errors.New("Pi prompt exceeds 1 MiB")
	}
	if opts.SessionID != "" && opts.SessionDir == "" {
		return nil, errors.New("Pi session ID requires a private session directory")
	}
	if err := ValidateCustomArgs(opts.CustomArgs); err != nil {
		return nil, err
	}
	env, secrets, err := childEnv(opts.EnvVars)
	if err != nil {
		return nil, err
	}
	if opts.WarmPool != nil && mode == "rpc" && opts.Container == nil && !opts.EphemeralWorkDir && opts.SessionDir != "" {
		return a.startWarm(ctx, opts, env, secrets)
	}
	dir, cleanup, mcpSecrets, err := a.PrepareRunEnv(opts)
	secrets = append(secrets, opts.BatonEnv.RunToken)
	redactor := agent.NewRedactor(append(secrets, mcpSecrets...)...)
	if err != nil {
		return nil, errors.New(redactor.RedactString(err.Error()))
	}
	specInfo := a.spec()
	a.setAgentDirEnv(env, dir)
	if opts.BatonEnv.CLIPath != "" {
		env["BATON_CLI"] = opts.BatonEnv.CLIPath
	}
	env["BATON_API_URL"] = opts.BatonEnv.APIURL
	env["BATON_RUN_TOKEN"] = opts.BatonEnv.RunToken
	env["BATON_ATTACHMENT_DIR"] = opts.BatonEnv.AttachmentDir
	env["BATON_RUN_ID"] = opts.BatonEnv.RunID
	env["BATON_AGENT_ID"] = opts.BatonEnv.AgentID
	env["BATON_WORKSPACE_ID"] = opts.BatonEnv.WorkspaceID
	if opts.BatonEnv.IssueID != "" {
		env["BATON_ISSUE_ID"] = opts.BatonEnv.IssueID
	}
	if opts.BatonEnv.ChatID != "" {
		env["BATON_CHAT_ID"] = opts.BatonEnv.ChatID
	}
	if opts.BatonEnv.WakeupID != "" {
		env["BATON_WAKEUP_ID"] = opts.BatonEnv.WakeupID
	}
	if opts.BatonEnv.Scope != "" {
		env["BATON_RUN_SCOPE"] = opts.BatonEnv.Scope
	}
	if opts.BatonEnv.IsChiefOfStaff {
		env["BATON_IS_CHIEF"] = "1"
	}
	if opts.BatonEnv.IsSquadLeader {
		env["BATON_IS_SQUAD_LEADER"] = "1"
	}

	// A resumed run may execute in a fresh worktree, where Pi/OMP cannot discover
	// the transcript of the previous one unless its directory and header cwd
	// match the current working directory.
	if opts.SessionID != "" && opts.WorkDir != "" {
		root := dir
		if opts.SessionDir != "" {
			root = opts.SessionDir
		}
		var migErr error
		if specInfo.engine.Kind == agent.KindOMP {
			_, _, migErr = sessionmig.EnsureOMPSession(root, opts.SessionID, opts.WorkDir)
		} else {
			_, _, migErr = sessionmig.EnsurePiSession(root, opts.SessionID, opts.WorkDir)
		}
		if migErr != nil {
			opts.SessionID = ""
			if opts.FreshPrompt != nil {
				opts.Prompt = opts.FreshPrompt()
				opts.FreshPrompt = nil
			}
		}
	}

	var args []string
	if mode == "rpc" {
		args = []string{"--mode", "rpc", "--no-approve",
			"--extension", "builtin:mcp", "--extension", filepath.Join(dir, "baton-tools.ts")}
	} else {
		args = []string{"--mode", "json", "--print", "--no-approve",
			"--extension", "builtin:mcp", "--extension", filepath.Join(dir, "baton-tools.ts")}
	}
	for _, option := range []struct{ flag, value string }{
		{"--model", opts.Model},
		{"--thinking", opts.ThinkingLevel},
		// Arguments are visible to other local users, so credentials never enter argv.
		{"--append-system-prompt", redactor.RedactString(opts.SystemPrompt)},
		{"--session-dir", opts.SessionDir},
	} {
		if option.value != "" {
			args = append(args, option.flag, option.value)
		}
	}
	if opts.SessionID != "" {
		args = append(args, "--session-id", opts.SessionID)
	}
	if opts.SessionDir == "" {
		args = append(args, "--no-session")
	}
	allSkillPaths := cliproc.AllSkillPaths(opts.Skills, opts.SkillPaths)
	for _, path := range allSkillPaths {
		args = append(args, "--skill", path)
	}
	args = append(args, opts.CustomArgs...)
	container, _ := opts.Container.ForRun(opts.WorkDir, opts.SessionDir, allSkillPaths, agent.MountSpec{
		HostPath: dir, ContainerPath: dir, ReadOnly: false,
	})
	spec := cliproc.Spec{
		Name: specInfo.engine.DisplayName, Binary: a.binary(), Args: args, Env: envList(env), Dir: opts.WorkDir, Stdin: opts.Prompt,
		Timeout: opts.Timeout, Redactor: redactor, Cleanup: cleanup, Parser: &stream{}, Container: container,
	}
	if mode == "rpc" {
		return startRPC(ctx, spec, opts.Prompt)
	}
	return cliproc.Start(ctx, spec)
}

func childEnv(overrides map[string]string) (map[string]string, []string, error) {
	env := make(map[string]string)
	var secrets []string
	for _, entry := range os.Environ() {
		key, value, _ := strings.Cut(entry, "=")
		switch key {
		case "PATH", "HOME", "USER", "TMPDIR", "LANG", "LC_ALL", "TERM":
			env[key] = value
		default:
			if providerKey(key) {
				env[key] = value
				secrets = append(secrets, value)
			}
		}
	}
	for key, value := range overrides {
		upper := strings.ToUpper(key)
		if key == "" || strings.ContainsAny(key, "=\x00") || strings.ContainsRune(value, 0) ||
			strings.HasPrefix(upper, "BATON_") || strings.HasPrefix(upper, "PI_") || strings.HasPrefix(upper, "OMP_") ||
			strings.HasPrefix(upper, "LD_") || strings.HasPrefix(upper, "DYLD_") {
			return nil, nil, errors.New("agent environment contains an invalid or reserved variable")
		}
		env[key] = value
		secrets = append(secrets, value)
	}
	return env, secrets, nil
}

func providerKey(key string) bool {
	switch key {
	case "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_OAUTH_TOKEN", "COPILOT_GITHUB_TOKEN", "HF_TOKEN",
		"ANT_LING_API_KEY", "OPENAI_API_KEY", "AZURE_OPENAI_API_KEY", "NVIDIA_API_KEY",
		"DEEPSEEK_API_KEY", "ANTHROPIC_API_KEY", "GEMINI_API_KEY", "GOOGLE_CLOUD_API_KEY",
		"GROQ_API_KEY", "CEREBRAS_API_KEY", "XAI_API_KEY", "TYPESAFE_API_KEY", "RADIUS_API_KEY",
		"OPENROUTER_API_KEY", "AI_GATEWAY_API_KEY", "ZAI_API_KEY", "ZAI_CODING_CN_API_KEY",
		"MISTRAL_API_KEY", "MINIMAX_API_KEY", "MINIMAX_CN_API_KEY", "MOONSHOT_API_KEY",
		"FIREWORKS_API_KEY", "TOGETHER_API_KEY", "BASETEN_API_KEY", "OPENCODE_API_KEY",
		"KIMI_API_KEY", "META_API_KEY", "CLOUDFLARE_API_KEY", "XIAOMI_API_KEY",
		"QWEN_TOKEN_PLAN_TEAM_API_KEY", "QWEN_TOKEN_PLAN_API_KEY", "QWEN_TOKEN_PLAN_TEAM_CN_API_KEY",
		"QWEN_TOKEN_PLAN_CN_API_KEY", "QWEN_TOKEN_PLAN_INDIVIDUAL_API_KEY", "QWEN_TOKEN_PLAN_INDIVIDUAL_CN_API_KEY",
		"XIAOMI_TOKEN_PLAN_CN_API_KEY", "XIAOMI_TOKEN_PLAN_AMS_API_KEY", "XIAOMI_TOKEN_PLAN_SGP_API_KEY":
		return true
	default:
		return false
	}
}

func envList(values map[string]string) []string {
	env := make([]string, 0, len(values))
	for key, value := range values {
		env = append(env, key+"="+value)
	}
	return env
}
