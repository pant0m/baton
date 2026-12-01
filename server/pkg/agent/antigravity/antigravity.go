// Package antigravity adapts Google Antigravity CLI's (`agy`) headless stream-json mode.
package antigravity

import (
	"context"
	"errors"
	"slices"
	"strings"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/cliproc"
)

var engine = agent.MustEngine(agent.KindAntigravity)

const provider = "antigravity"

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

// managedFlags are the flags Baton sets for permissions, framing, prompts,
// models, reasoning effort, and session resume; custom arguments may not override them.
var managedFlags = agent.ManagedFlags{Flags: []string{
	"--", "-p", "--print", "--prompt", "-i", "--prompt-interactive",
	"--output-format", "--input-format", "--dangerously-skip-permissions",
	"--mode", "-r", "--resume", "--conversation", "-c", "--continue",
	"--model", "--effort", "--disable-slash-commands",
	"--add-dir", "--sandbox", "--remote-agent", "--remote-control",
	"--settings", "--json-schema", "--log-file",
}}

func (a Adapter) Start(ctx context.Context, opts agent.RunOptions) (agent.Session, error) {
	switch opts.Mode {
	case "", "rpc", "json":
	default:
		return nil, errors.New("unsupported Antigravity run mode")
	}
	return a.start(ctx, opts, false)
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
	secrets = append(secrets, agent.MCPSecrets(opts.WorkspaceMCP)...)
	secrets = append(secrets, agent.MCPSecrets(opts.AgentPrivateMCP)...)
	redactor := agent.NewRedactor(secrets...)

	promptOpts := opts
	rulesCleanup := func() {}
	if !draft && opts.Container == nil && strings.TrimSpace(opts.WorkDir) != "" && strings.TrimSpace(opts.SystemPrompt) != "" {
		redactedRules := redactor.RedactString(opts.SystemPrompt)
		cleanup, extraEnv, stageErr := StageAntigravityRules(opts.WorkDir, redactedRules, envMap(env))
		if stageErr != nil {
			return nil, errors.New(redactor.RedactString(stageErr.Error()))
		}
		rulesCleanup = cleanup
		env = mergeEnv(env, extraEnv)
		promptOpts.SystemPrompt = ""
	}

	prompt := redactor.RedactString(cliproc.RunPrompt(promptOpts))
	if len(prompt) > cliproc.MaxPromptBytes {
		rulesCleanup()
		return nil, errors.New("Antigravity prompt exceeds 1 MiB")
	}

	args := []string{"--output-format", "stream-json"}
	if draft {
		args = append(args, "--disable-slash-commands")
	} else {
		args = append(args, "--dangerously-skip-permissions")
	}
	model := strings.TrimSpace(opts.Model)
	if model != "" {
		args = append(args, "--model", model)
	}
	switch level := strings.TrimSpace(opts.ThinkingLevel); level {
	case "", "off":
	case "minimal":
		args = append(args, "--effort", "low")
	case "low", "medium", "high", "xhigh", "max":
		args = append(args, "--effort", level)
	}
	if opts.SessionID != "" {
		args = append(args, "--resume", opts.SessionID)
	}
	args = append(args, opts.CustomArgs...)
	args = append(args, "--print="+prompt)

	container, _ := opts.Container.ForRun(opts.WorkDir, opts.SessionDir, cliproc.AllSkillPaths(opts.Skills, opts.SkillPaths))
	return cliproc.Start(ctx, cliproc.Spec{
		Name:      engine.DisplayName,
		Binary:    a.binary(),
		Args:      args,
		Env:       env,
		Dir:       opts.WorkDir,
		Timeout:   opts.Timeout,
		Redactor:  redactor,
		Cleanup:   rulesCleanup,
		Parser:    &parser{model: model, textDelta: redactor.Stream(), thinkDelta: redactor.Stream()},
		Container: container,
	})
}

func envMap(entries []string) map[string]string {
	out := make(map[string]string, len(entries))
	for _, entry := range entries {
		if k, v, ok := strings.Cut(entry, "="); ok && k != "" {
			out[k] = v
		}
	}
	return out
}

func mergeEnv(entries []string, extra map[string]string) []string {
	if len(extra) == 0 {
		return entries
	}
	out := make([]string, 0, len(entries)+len(extra))
	for _, entry := range entries {
		k, _, ok := strings.Cut(entry, "=")
		if ok {
			if _, overridden := extra[k]; overridden {
				continue
			}
		}
		out = append(out, entry)
	}
	keys := make([]string, 0, len(extra))
	for k := range extra {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		out = append(out, k+"="+extra[k])
	}
	return out
}
