// Package streamcli runs single-prompt CLIs that emit text or line-delimited JSON.
package streamcli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/cliproc"
	"baton/server/pkg/protocol"
)

type RunPreparation struct {
	ExtraEnv     []string
	ExtraSecrets []string
	Cleanup      func()
	Wrap         func(agent.Session, *agent.Redactor) agent.Session
}

type Command struct {
	Args                                  []string
	PromptFlag, Approve, Resume, Fallback string
	PromptAfterArgs                       bool
	Model                                 bool
	Steerable                             bool
	Aliases                               []string
	Decode                                func(*Output, Record)
	PrepareRun                            func(opts agent.RunOptions, baseEnv []string) (RunPreparation, error)
}

type adapter struct {
	engine  agent.EngineSpec
	command Command
	binary  string
	managed agent.ManagedFlags
}

func New(kind, binary string, c Command) agent.Adapter {
	flags := []string{"--"}
	for _, flag := range c.Args {
		if strings.HasPrefix(flag, "-") {
			flags = append(flags, flag)
		}
	}
	for _, flag := range []string{c.PromptFlag, c.Resume} {
		if flag != "" {
			flags = append(flags, flag)
		}
	}
	if c.Model {
		flags = append(flags, "--model")
	}
	return adapter{engine: agent.MustEngine(kind), binary: binary, command: c, managed: agent.ManagedFlags{Flags: append(flags, c.Aliases...)}}
}

func (a adapter) Kind() string { return a.engine.Kind }

func (a adapter) executable(container bool) string {
	if a.binary != "" {
		return a.binary
	}
	if container || a.command.Fallback == "" {
		return a.engine.DefaultBinary
	}
	return cliproc.ChooseBinary(a.engine.DefaultBinary, a.command.Fallback)
}

func (a adapter) Probe(ctx context.Context) (agent.ProbeInfo, error) {
	info, err := cliproc.Probe(ctx, a.Kind(), a.engine.DisplayName, a.executable(false))
	if a.command.Steerable {
		info.MidRunInput = info.Available
	}
	return info, err
}

func (c Command) args(opts agent.RunOptions, prompt string, draft bool) []string {
	var args []string
	if c.PromptFlag != "" && !c.PromptAfterArgs {
		args = append(args, c.PromptFlag, prompt)
	}
	for _, arg := range c.Args {
		if !draft || arg != c.Approve {
			args = append(args, arg)
		}
	}
	if model := strings.TrimSpace(opts.Model); c.Model && model != "" {
		args = append(args, "--model", model)
	}
	if c.Resume != "" && opts.SessionID != "" {
		args = append(args, c.Resume, opts.SessionID)
	}
	args = append(args, opts.CustomArgs...)
	if c.PromptFlag != "" && c.PromptAfterArgs {
		args = append(args, c.PromptFlag, prompt)
	} else if c.PromptFlag == "" {
		if strings.HasPrefix(prompt, "-") {
			args = append(args, "--")
		}
		args = append(args, prompt)
	}
	return args
}

func (a adapter) Start(ctx context.Context, opts agent.RunOptions) (agent.Session, error) {
	if opts.Mode == "draft" {
		return a.start(ctx, opts, nil)
	}
	if opts.Mode != "" && opts.Mode != "json" && opts.Mode != "rpc" {
		return nil, fmt.Errorf("unsupported %s run mode", a.engine.DisplayName)
	}
	return cliproc.StartWithResumeFallback(ctx, opts, func(ctx context.Context, opts agent.RunOptions) (agent.Session, error) {
		return a.start(ctx, opts, &opts.BatonEnv)
	})
}

func (a adapter) start(ctx context.Context, opts agent.RunOptions, baton *agent.BatonRunEnv) (agent.Session, error) {
	if err := a.managed.Validate(opts.CustomArgs); err != nil {
		return nil, err
	}
	env, secrets, err := cliproc.Env(opts.EnvVars, baton)
	if err != nil {
		return nil, err
	}
	secrets = append(secrets, agent.MCPSecrets(opts.WorkspaceMCP)...)
	secrets = append(secrets, agent.MCPSecrets(opts.AgentPrivateMCP)...)

	var prep RunPreparation
	cleanup := func() {}
	if baton != nil && a.command.PrepareRun != nil {
		prep, err = a.command.PrepareRun(opts, env)
		if err != nil {
			red := agent.NewRedactor(secrets...)
			return nil, errors.New(red.RedactString(err.Error()))
		}
		if prep.Cleanup != nil {
			cleanup = prep.Cleanup
		}
		if len(prep.ExtraEnv) > 0 {
			env = mergeEnvSlice(env, prep.ExtraEnv)
		}
		secrets = append(secrets, prep.ExtraSecrets...)
	}

	redactor := agent.NewRedactor(secrets...)
	prompt := redactor.RedactString(cliproc.RunPrompt(opts))
	if len(prompt) > cliproc.MaxPromptBytes {
		cleanup()
		return nil, errors.New("CLI prompt exceeds 1 MiB")
	}
	container, _ := opts.Container.ForRun(opts.WorkDir, opts.SessionDir, cliproc.AllSkillPaths(opts.Skills, opts.SkillPaths))
	sess, err := cliproc.Start(ctx, cliproc.Spec{
		Name: a.engine.DisplayName, Binary: a.executable(container != nil), Args: a.command.args(opts, prompt, baton == nil),
		Env: env, Dir: opts.WorkDir, Timeout: opts.Timeout, Container: container, Redactor: redactor, PreserveLines: true,
		Cleanup: cleanup,
		Parser:  &parser{decode: a.command.Decode, Output: Output{stream: redactor.Stream()}},
	})
	if err != nil {
		return nil, err
	}
	if prep.Wrap != nil {
		return prep.Wrap(sess, redactor), nil
	}
	return sess, nil
}

func mergeEnvSlice(base, extra []string) []string {
	overrides := make(map[string]string, len(extra))
	for _, entry := range extra {
		if k, v, ok := strings.Cut(entry, "="); ok && k != "" {
			overrides[k] = v
		}
	}
	out := make([]string, 0, len(base)+len(extra))
	for _, entry := range base {
		if k, _, ok := strings.Cut(entry, "="); ok {
			if _, exists := overrides[k]; exists {
				continue
			}
		}
		out = append(out, entry)
	}
	out = append(out, extra...)
	return out
}

func (a adapter) GenerateDraft(ctx context.Context, opts agent.GenerateOptions) (protocol.GenerateAgentResponse, error) {
	var draft protocol.GenerateAgentResponse
	prompt, err := cliproc.DraftPrompt(opts)
	if err != nil {
		return draft, err
	}
	dir, err := os.MkdirTemp("", "baton-"+a.Kind()+"-draft-*")
	if err != nil {
		return draft, err
	}
	defer os.RemoveAll(dir)
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	session, err := a.start(ctx, agent.RunOptions{WorkDir: dir, Prompt: prompt, Model: opts.Model, Timeout: timeout}, nil)
	if err != nil {
		return draft, err
	}
	result, err := cliproc.Drain(session)
	if err != nil {
		return draft, err
	}
	if err := ctx.Err(); err != nil {
		return draft, err
	}
	if result.Outcome != "completed" {
		return draft, fmt.Errorf("%s draft generation %s: %s", a.engine.DisplayName, result.Outcome, result.FailureMessage)
	}
	return cliproc.ParseDraft(a.engine.DisplayName, result.FinalText)
}

func (a adapter) ListModels(context.Context, agent.ListModelsOptions) (protocol.ListModelsResponse, error) {
	return protocol.ListModelsResponse{}, fmt.Errorf("%s model discovery is unavailable", a.engine.DisplayName)
}

func (a adapter) ProviderStatus(context.Context, agent.ProviderStatusOptions) (protocol.ProviderStatusResponse, error) {
	return protocol.ProviderStatusResponse{}, fmt.Errorf("%s provider status is unavailable", a.engine.DisplayName)
}
