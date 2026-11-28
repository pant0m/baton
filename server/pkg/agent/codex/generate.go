package codex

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

func (a Adapter) GenerateDraft(ctx context.Context, opts agent.GenerateOptions) (protocol.GenerateAgentResponse, error) {
	var draft protocol.GenerateAgentResponse
	prompt, err := cliproc.DraftPrompt(opts)
	if err != nil {
		return draft, err
	}
	workDir, err := os.MkdirTemp("", "baton-codex-draft-*")
	if err != nil {
		return draft, err
	}
	defer os.RemoveAll(workDir)
	env, secrets, err := cliproc.Env(nil, nil)
	if err != nil {
		return draft, err
	}
	args := []string{"exec", "--json", "--ephemeral", "--skip-git-repo-check", "-s", "read-only", "-C", workDir}
	model := cliModel(opts.Model)
	if model != "" {
		args = append(args, "-m", model)
	}
	args = append(args, "-")
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	run, err := cliproc.Start(ctx, cliproc.Spec{
		Name: engine.DisplayName, Binary: a.binary(), Args: args, Env: env, Dir: workDir, Stdin: prompt,
		Timeout: timeout, Redactor: agent.NewRedactor(secrets...), Parser: &parser{model: model},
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
		return draft, fmt.Errorf("Codex draft generation failed: %s", result.FailureMessage)
	}
	return cliproc.ParseDraft(engine.DisplayName, result.FinalText)
}

var curatedModels = []protocol.RuntimeModel{
	{ID: "gpt-5.4", ModelID: "gpt-5.4", Name: "GPT-5.4"},
	{ID: "gpt-5.3-codex", ModelID: "gpt-5.3-codex", Name: "GPT-5.3 Codex"},
	{ID: "gpt-5.2-codex", ModelID: "gpt-5.2-codex", Name: "GPT-5.2 Codex"},
	{ID: "o4-mini", ModelID: "o4-mini", Name: "o4-mini"},
	{ID: "o3", ModelID: "o3", Name: "o3"},
}

// ListModels returns a curated catalog; an empty default keeps Codex's configured model.
func (a Adapter) ListModels(context.Context, agent.ListModelsOptions) (protocol.ListModelsResponse, error) {
	models := make([]protocol.RuntimeModel, len(curatedModels))
	for i, model := range curatedModels {
		model.Provider, model.Reasoning = "openai", true
		models[i] = model
	}
	return protocol.ListModelsResponse{Models: models}, nil
}

// ProviderStatus derives a closed-set verdict from "codex login status". The
// command output may include a masked key, so none of it is returned.
func (a Adapter) ProviderStatus(ctx context.Context, opts agent.ProviderStatusOptions) (protocol.ProviderStatusResponse, error) {
	status := protocol.RuntimeProviderStatus{Provider: "openai", Status: "not_ready", Reason: "credentials_not_configured", ModelCount: len(curatedModels)}
	env, _, err := cliproc.Env(nil, nil)
	if err != nil {
		return protocol.ProviderStatusResponse{Providers: []protocol.RuntimeProviderStatus{}}, err
	}
	timeout := 10 * time.Second
	if opts.Timeout > 0 {
		timeout = min(timeout, opts.Timeout)
	}
	stdout, stderr, runErr := cliproc.Capture(ctx, timeout, a.binary(), []string{"login", "status"}, env, "", 64<<10)
	if err := ctx.Err(); err != nil {
		return protocol.ProviderStatusResponse{Providers: []protocol.RuntimeProviderStatus{}}, err
	}
	output := strings.ToLower(string(stdout) + "\n" + string(stderr))
	switch {
	case errors.Is(runErr, context.DeadlineExceeded):
		status.Status, status.Reason = "unknown", "timeout"
	case runErr == nil && strings.Contains(output, "logged in") && !strings.Contains(output, "not logged in"):
		status.Status, status.Reason = "ready", ""
		switch {
		case strings.Contains(output, "chatgpt"):
			status.AuthType = "oauth"
		case strings.Contains(output, "api key"):
			status.AuthType = "api_key"
		}
	}
	return protocol.ProviderStatusResponse{CheckedAt: time.Now().UTC(), Providers: []protocol.RuntimeProviderStatus{status}}, nil
}
