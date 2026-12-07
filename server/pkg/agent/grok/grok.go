// Package grok adapts Grok Build's single-turn streaming JSON mode.
package grok

import (
	"context"
	"errors"
	"os"
	"strings"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/cliproc"
)

var engine = agent.MustEngine(agent.KindGrok)

const provider = "xai"

type Adapter struct {
	BinaryPath string
}

var _ agent.Adapter = Adapter{}

func (a Adapter) Kind() string { return engine.Kind }

func (a Adapter) binary() string {
	if a.BinaryPath != "" {
		return a.BinaryPath
	}
	return engine.DefaultBinary
}

func (a Adapter) Probe(ctx context.Context) (agent.ProbeInfo, error) {
	return cliproc.Probe(ctx, engine.Kind, engine.DisplayName, a.binary())
}

// managedFlags are the flags Baton sets for permissions, framing, the working
// directory, the prompt, and sessions; custom arguments may not override them.
var managedFlags = agent.ManagedFlags{Flags: []string{
	"--output-format", "--input-format", "--permission-mode", "--dangerously-skip-permissions",
	"--mcp-config", "--strict-mcp-config", "--cwd", "-C", "--cd", "--resume", "--session-id",
	"--prompt-file", "-p", "--print", "--single", "--no-memory",
}}

func (a Adapter) Start(ctx context.Context, opts agent.RunOptions) (agent.Session, error) {
	switch opts.Mode {
	case "", "rpc", "json":
	default:
		return nil, errors.New("unsupported Grok run mode")
	}
	return cliproc.StartWithResumeFallback(ctx, opts, func(ctx context.Context, opts agent.RunOptions) (agent.Session, error) {
		return a.start(ctx, opts, false)
	})
}

func (a Adapter) start(ctx context.Context, opts agent.RunOptions, draft bool) (agent.Session, error) {
	var baton *agent.BatonRunEnv
	if !draft {
		baton = &opts.BatonEnv
	}
	if err := managedFlags.Validate(opts.CustomArgs); err != nil {
		return nil, err
	}
	env, secrets, err := cliproc.Env(opts.EnvVars, baton)
	if err != nil {
		return nil, err
	}
	secrets = append(secrets, agent.MCPSecrets(opts.WorkspaceMCP, opts.AgentPrivateMCP)...)
	redactor := agent.NewRedactor(secrets...)
	prompt := opts.Prompt
	if catalog := cliproc.FormatSkillsCatalog(opts.Skills, opts.SkillPaths); catalog != "" {
		prompt = catalog + "\n\n" + prompt
	}
	prompt = redactor.RedactString(prompt)
	if len(prompt) > cliproc.MaxPromptBytes {
		return nil, errors.New("Grok prompt exceeds 1 MiB")
	}

	permissions := "bypassPermissions"
	if draft {
		permissions = "dontAsk"
	}
	allSkillPaths := cliproc.AllSkillPaths(opts.Skills, opts.SkillPaths)
	_, effectiveWorkDir := opts.Container.ForRun(opts.WorkDir, opts.SessionDir, allSkillPaths)
	// --prompt-file selects headless mode and conflicts with --single.
	args := []string{"--output-format", "streaming-json", "--permission-mode", permissions, "--no-memory", "--cwd", effectiveWorkDir}
	if draft {
		args = append(args, "--disable-web-search", "--no-subagents", "--max-turns", "1")
	}
	model := strings.TrimSpace(opts.Model)
	if model != "" {
		args = append(args, "--model", model)
	}
	if effort := reasoningEffort(opts.ThinkingLevel); effort != "" {
		args = append(args, "--reasoning-effort", effort)
	}
	if strings.TrimSpace(opts.SystemPrompt) != "" {
		args = append(args, "--rules", redactor.RedactString(opts.SystemPrompt))
	}
	if opts.SessionID != "" {
		args = append(args, "--resume", opts.SessionID)
	}
	args = append(args, opts.CustomArgs...)

	file, err := os.CreateTemp("", "baton-grok-prompt-*")
	if err != nil {
		return nil, err
	}
	cleanup := func() { _ = os.Remove(file.Name()) }
	_, writeErr := file.WriteString(prompt)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		cleanup()
		return nil, err
	}
	container, _ := opts.Container.ForRun(opts.WorkDir, opts.SessionDir, allSkillPaths, agent.MountSpec{
		HostPath: file.Name(), ContainerPath: file.Name(), ReadOnly: true,
	})
	return cliproc.Start(ctx, cliproc.Spec{
		Name: engine.DisplayName, Binary: a.binary(), Args: append(args, "--prompt-file", file.Name()),
		Env: env, Dir: opts.WorkDir, Timeout: opts.Timeout, Cleanup: cleanup, Redactor: redactor,
		Parser: &parser{model: model, delta: redactor.Stream()}, Container: container,
	})
}

// reasoningEffort maps a Baton thinking level onto --reasoning-effort; "" passes no flag.
func reasoningEffort(level string) string {
	switch level = strings.TrimSpace(level); level {
	case "", "off":
		return ""
	case "minimal":
		return "low"
	case "max":
		return "xhigh"
	default:
		return level
	}
}

var _ agent.ModelChecker = Adapter{}

// ModelCheckForm gives the model and effort the run passes to --model and --reasoning-effort.
// The grok models list names every model the signed-in CLI runs.
func (Adapter) ModelCheckForm(model, level string, _ map[string]string) (string, string, bool) {
	return strings.TrimSpace(model), reasoningEffort(level), true
}
