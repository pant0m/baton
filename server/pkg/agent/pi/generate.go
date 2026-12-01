package pi

import (
	"context"
	"fmt"
	"os"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/cliproc"
	"baton/server/pkg/protocol"
)

func (a Adapter) GenerateDraft(ctx context.Context, opts agent.GenerateOptions) (protocol.GenerateAgentResponse, error) {
	var draft protocol.GenerateAgentResponse
	prompt, err := cliproc.DraftPrompt(opts)
	if err != nil {
		return draft, err
	}
	local, err := a.configDir(opts.LocalUserConfigDir)
	if err != nil {
		return draft, err
	}
	workDir, err := os.MkdirTemp("", "baton-pi-draft-*")
	if err != nil {
		return draft, err
	}
	defer os.RemoveAll(workDir)
	config, cleanup, err := prepareProviderDir(local)
	if err != nil {
		return draft, err
	}
	env, secrets, err := childEnv(nil)
	if err != nil {
		cleanup()
		return draft, err
	}
	spec := a.spec()
	a.setAgentDirEnv(env, config)
	args := []string{"--mode", "json", "--print", "--no-approve", "--no-session",
		"--no-tools", "--no-mcp", "--no-extensions", "--no-skills", "--no-context-files"}
	if opts.Model != "" {
		args = append(args, "--model", opts.Model)
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	run, err := cliproc.Start(ctx, cliproc.Spec{
		Name: spec.engine.DisplayName, Binary: a.binary(), Args: args, Env: envList(env), Dir: workDir, Stdin: prompt,
		Timeout: timeout, Redactor: agent.NewRedactor(secrets...), Cleanup: cleanup, Parser: &stream{},
	})
	if err != nil {
		return draft, err
	}
	result, err := cliproc.Drain(run)
	if err != nil {
		return draft, err
	}
	if err := ctx.Err(); err != nil {
		return draft, err
	}
	if result.Outcome != "completed" {
		return draft, fmt.Errorf("%s draft generation failed: %s", spec.engine.DisplayName, result.FailureMessage)
	}
	return cliproc.ParseDraft(spec.engine.DisplayName, result.FinalText)
}
