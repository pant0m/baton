// Package pi adapts the Pi 1.6.1 JSON event stream to the agent contract.
package pi

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
)

const maxPromptBytes = 1 << 20

type Adapter struct {
	BinaryPath         string
	LocalUserConfigDir string
}

var _ agent.Adapter = Adapter{}

func (a Adapter) Kind() string { return "pi" }

func (a Adapter) binary() string {
	if a.BinaryPath == "" {
		return "pi"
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
	return filepath.Join(home, ".pi", "agent"), nil
}

func (a Adapter) Probe(ctx context.Context) (agent.ProbeInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	info := agent.ProbeInfo{CLIKind: a.Kind()}
	env, secrets, err := childEnv(nil)
	if err != nil {
		return info, err
	}
	cmd := exec.CommandContext(ctx, a.binary(), "--version")
	cmd.Env = envList(env)
	cmd.WaitDelay = time.Second
	output, err := cmd.Output()
	redactor := agent.NewRedactor(secrets...)
	if err != nil {
		return info, fmt.Errorf("probe Pi: %s", redactor.RedactString(err.Error()))
	}
	info.Version = strings.TrimSpace(redactor.RedactString(string(output)))
	info.Available = info.Version != ""
	if !info.Available {
		return info, errors.New("Pi reported an empty version")
	}
	return info, nil
}

var toolList = regexp.MustCompile(`^[+-]?[a-zA-Z0-9_*?][a-zA-Z0-9_.*?:-]*(,[+-]?[a-zA-Z0-9_*?][a-zA-Z0-9_.*?:-]*)*$`)

func ValidateCustomArgs(args []string) error {
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--offline", "--verbose", "--no-context-files":
		case "--tools", "--exclude-tools":
			if i+1 == len(args) || !toolList.MatchString(args[i+1]) {
				return fmt.Errorf("invalid args: %s requires a comma-separated tool list", args[i])
			}
			i++
		default:
			return fmt.Errorf("invalid args: custom argument at index %d is not allowed", i)
		}
	}
	return nil
}

func (a Adapter) Start(ctx context.Context, opts agent.RunOptions) (agent.Session, error) {
	if opts.Mode != "" && opts.Mode != "json" {
		return nil, errors.New("unsupported Pi run mode; only json is supported")
	}
	if len(opts.Prompt) > maxPromptBytes {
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
	secrets = append(secrets, opts.BatonEnv.RunToken)
	for _, layer := range [][]protocol.MCPServerConfig{opts.WorkspaceMCP, opts.AgentPrivateMCP} {
		for _, server := range layer {
			for _, value := range server.Env {
				secrets = append(secrets, value)
			}
			for _, value := range server.Headers {
				secrets = append(secrets, value)
				if scheme, credential, ok := strings.Cut(value, " "); ok &&
					(strings.EqualFold(scheme, "Bearer") || strings.EqualFold(scheme, "Basic")) {
					secrets = append(secrets, strings.TrimSpace(credential))
				}
			}
		}
	}
	redactor := agent.NewRedactor(secrets...)
	dir, cleanup, err := a.PrepareRunEnv(opts)
	if err != nil {
		return nil, errors.New(redactor.RedactString(err.Error()))
	}
	env["PI_CODING_AGENT_DIR"] = dir
	env["BATON_API_URL"] = opts.BatonEnv.APIURL
	env["BATON_RUN_TOKEN"] = opts.BatonEnv.RunToken
	env["BATON_RUN_ID"] = opts.BatonEnv.RunID
	env["BATON_AGENT_ID"] = opts.BatonEnv.AgentID
	env["BATON_WORKSPACE_ID"] = opts.BatonEnv.WorkspaceID

	args := []string{"--mode", "json", "--print", "--no-approve",
		"--extension", "builtin:mcp", "--extension", filepath.Join(dir, "baton-tools.ts")}
	for _, option := range []struct{ flag, value string }{
		{"--model", opts.Model},
		{"--thinking", opts.ThinkingLevel},
		{"--append-system-prompt", opts.SystemPrompt},
		{"--session-dir", opts.SessionDir},
		{"--session-id", opts.SessionID},
	} {
		if option.value != "" {
			args = append(args, option.flag, option.value)
		}
	}
	if opts.SessionDir == "" {
		args = append(args, "--no-session")
	}
	for _, path := range opts.SkillPaths {
		args = append(args, "--skill", path)
	}
	args = append(args, opts.CustomArgs...)
	return startProcess(ctx, a.binary(), args, envList(env), opts.WorkDir, opts.Prompt, opts.Timeout, redactor, cleanup)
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
			strings.HasPrefix(upper, "BATON_") || strings.HasPrefix(upper, "PI_") ||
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
