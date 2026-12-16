// Package antigravity adapts Google Antigravity CLI's (`agy`) headless stream-json mode.
package antigravity

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/cliproc"
	"baton/server/pkg/agent/internal/hookrelay"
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
	info, err := cliproc.Probe(ctx, engine.Kind, engine.DisplayName, a.binary())
	info.MidRunInput = info.Available
	return info, err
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
	case "draft":
		return a.start(ctx, opts, true)
	default:
		return nil, errors.New("unsupported Antigravity run mode")
	}
	var (
		attemptMu     sync.Mutex
		activePending *pendingUsageBaseline
	)
	sess, err := cliproc.StartWithResumeFallback(ctx, opts, func(ctx context.Context, runOpts agent.RunOptions) (agent.Session, error) {
		pending := &pendingUsageBaseline{}
		attemptMu.Lock()
		activePending = pending
		attemptMu.Unlock()
		return a.startWithBaseline(ctx, runOpts, false, pending)
	})
	if err != nil {
		return nil, err
	}
	return wrapUsageBaselineSession(sess, func() {
		attemptMu.Lock()
		pending := activePending
		attemptMu.Unlock()
		pending.commit()
	}), nil
}

func buildAntigravityHooksJSON(cliPath string) ([]byte, error) {
	cmd := hookrelay.ShellQuote(cliPath, "hook-relay")
	payload := map[string]any{
		antigravityHookKey: map[string]any{
			"PreInvocation": []map[string]any{
				{
					"type":    "command",
					"command": cmd,
					"timeout": 10,
				},
			},
		},
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func (a Adapter) start(ctx context.Context, opts agent.RunOptions, draft bool) (agent.Session, error) {
	return a.startWithBaseline(ctx, opts, draft, nil)
}

func (a Adapter) startWithBaseline(ctx context.Context, opts agent.RunOptions, draft bool, pendingBaseline *pendingUsageBaseline) (agent.Session, error) {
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
	workspaceCleanup := func() {}
	var relay *hookrelay.Server

	if !draft && opts.Container == nil && strings.TrimSpace(opts.WorkDir) != "" {
		redactedRules := ""
		if strings.TrimSpace(opts.SystemPrompt) != "" {
			redactedRules = redactor.RedactString(opts.SystemPrompt)
		}
		var hooksJSON []byte
		if cliPath := strings.TrimSpace(opts.BatonEnv.CLIPath); cliPath != "" {
			hooksJSON, err = buildAntigravityHooksJSON(cliPath)
			if err != nil {
				return nil, errors.New(redactor.RedactString(err.Error()))
			}
		}
		if redactedRules != "" || len(hooksJSON) > 0 {
			hooksStaged, cleanup, extraEnv, stageErr := StageAntigravityWorkspace(opts.WorkDir, redactedRules, hooksJSON, envMap(env))
			if stageErr != nil {
				return nil, errors.New(redactor.RedactString(stageErr.Error()))
			}
			workspaceCleanup = cleanup
			env = mergeEnv(env, extraEnv)
			if redactedRules != "" {
				promptOpts.SystemPrompt = ""
			}
			if hooksStaged {
				srv, srvErr := hookrelay.NewServer(hookrelay.FormatAntigravity)
				if srvErr != nil {
					workspaceCleanup()
					return nil, errors.New(redactor.RedactString(srvErr.Error()))
				}
				relay = srv
				secrets = append(secrets, relay.Token())
				redactor = agent.NewRedactor(secrets...)
				env = append(env, relay.Env()...)
			}
		}
	}

	cleanupAll := func() {
		if relay != nil {
			_ = relay.Close()
		}
		workspaceCleanup()
	}

	prompt := redactor.RedactString(cliproc.RunPrompt(promptOpts))
	if len(prompt) > cliproc.MaxPromptBytes {
		cleanupAll()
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
	if level := cliEffort(opts.ThinkingLevel); level != "" {
		args = append(args, "--effort", level)
	}
	if opts.SessionID != "" {
		args = append(args, "--resume", opts.SessionID)
		if relay != nil {
			relay.BindSessionID(opts.SessionID)
		}
	}
	args = append(args, opts.CustomArgs...)
	args = append(args, "--print="+prompt)

	container, _ := opts.Container.ForRun(opts.WorkDir, opts.SessionDir, cliproc.AllSkillPaths(opts.Skills, opts.SkillPaths))
	baseSession, err := cliproc.Start(ctx, cliproc.Spec{
		Name:     engine.DisplayName,
		Binary:   a.binary(),
		Args:     args,
		Env:      env,
		Dir:      opts.WorkDir,
		Timeout:  opts.Timeout,
		Redactor: redactor,
		Cleanup:  cleanupAll,
		Parser: &parser{
			model:            model,
			sessionDir:       opts.SessionDir,
			resumedSessionID: opts.SessionID,
			draft:            draft,
			pendingBaseline:  pendingBaseline,
			textDelta:        redactor.Stream(),
			thinkDelta:       redactor.Stream(),
		},
		Container: container,
	})
	if err != nil {
		return nil, err
	}
	if relay != nil {
		return hookrelay.WrapSession(baseSession, relay, redactor), nil
	}
	return baseSession, nil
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

// cliEffort maps a Baton thinking level onto --effort; "" passes no flag.
func cliEffort(level string) string {
	switch level = strings.TrimSpace(level); level {
	case "minimal":
		return "low"
	case "low", "medium", "high", "xhigh", "max":
		return level
	default:
		return ""
	}
}

var _ agent.ModelChecker = Adapter{}

// ModelCheckForm gives the model and effort the run passes to --model and --effort. The agy
// models list names every model the signed-in CLI runs.
func (Adapter) ModelCheckForm(model, level string, _ map[string]string) (string, string, bool) {
	return strings.TrimSpace(model), cliEffort(level), true
}
