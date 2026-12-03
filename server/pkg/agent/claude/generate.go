package claude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	workDir, err := os.MkdirTemp("", "baton-claude-draft-*")
	if err != nil {
		return draft, err
	}
	defer os.RemoveAll(workDir)
	env, secrets, err := cliproc.Env(nil, nil)
	if err != nil {
		return draft, err
	}
	args := []string{"-p", "--output-format", "json", "--no-session-persistence", "--tools", ""}
	if model := cliModel(opts.Model); model != "" {
		args = append(args, "--model", model)
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	run, err := cliproc.Start(ctx, cliproc.Spec{
		Name: runName, Binary: a.binary(), Args: args, Env: env, Dir: workDir, Stdin: prompt,
		Timeout: timeout, Redactor: agent.NewRedactor(secrets...), Parser: &parser{acceptRaw: true},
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
		return draft, fmt.Errorf("Claude draft generation failed: %s", result.FailureMessage)
	}
	return cliproc.ParseDraft(runName, result.FinalText)
}

// Claude CLI has no command to list models, so this catalog is maintained manually.
var curatedModels = []protocol.RuntimeModel{
	{ID: "opus", ModelID: "opus", Name: "Opus (latest)"},
	{ID: "sonnet", ModelID: "sonnet", Name: "Sonnet (latest)"},
	{ID: "haiku", ModelID: "haiku", Name: "Haiku (latest)"},
	{ID: "claude-opus-5-5", ModelID: "claude-opus-5-5", Name: "Claude Opus 5.5"},
	{ID: "claude-sonnet-5-5", ModelID: "claude-sonnet-5-5", Name: "Claude Sonnet 5.5"},
	{ID: "claude-haiku-5-5", ModelID: "claude-haiku-5-5", Name: "Claude Haiku 5.5"},
	{ID: "claude-fable-5-2", ModelID: "claude-fable-5-2", Name: "Claude Fable 5.2"},
}

// ListModels returns a curated catalog; an empty default keeps Claude's own choice.
func (a Adapter) ListModels(context.Context, agent.ListModelsOptions) (protocol.ListModelsResponse, error) {
	models := make([]protocol.RuntimeModel, len(curatedModels))
	for i, model := range curatedModels {
		model.Provider, model.Reasoning = "anthropic", true
		models[i] = model
	}
	return protocol.ListModelsResponse{Models: models}, nil
}

// authStatus holds the only fields read from "claude auth status". Account
// identity fields are deliberately absent so they can never be decoded.
type authStatus struct {
	LoggedIn       *bool  `json:"loggedIn"`
	AuthMethod     string `json:"authMethod"`
	LoginExpiresAt string `json:"loginExpiresAt"`
}

func (a Adapter) ProviderStatus(ctx context.Context, opts agent.ProviderStatusOptions) (protocol.ProviderStatusResponse, error) {
	status := protocol.RuntimeProviderStatus{Provider: "anthropic", Status: "unknown", ModelCount: len(curatedModels)}
	env, _, err := cliproc.Env(nil, nil)
	if err != nil {
		return protocol.ProviderStatusResponse{Providers: []protocol.RuntimeProviderStatus{}}, err
	}
	timeout := 10 * time.Second
	if opts.Timeout > 0 {
		timeout = min(timeout, opts.Timeout)
	}
	stdout, _, runErr := cliproc.Capture(ctx, timeout, a.binary(), []string{"auth", "status"}, env, "", 64<<10)
	if err := ctx.Err(); err != nil {
		return protocol.ProviderStatusResponse{Providers: []protocol.RuntimeProviderStatus{}}, err
	}
	parsed, ok := parseAuthStatus(stdout)
	switch {
	case ok && parsed.LoggedIn != nil && *parsed.LoggedIn:
		status.Status = "ready"
		switch parsed.AuthMethod {
		case "claude.ai", "oauth", "oauth_token":
			status.AuthType = "oauth"
		case "api_key", "apiKey":
			status.AuthType = "api_key"
		}
		if at, err := time.Parse(time.RFC3339, strings.TrimSpace(parsed.LoginExpiresAt)); err == nil {
			at = at.UTC()
			status.ExpiresAt = &at
		}
	case ok && parsed.LoggedIn != nil:
		status.Status, status.Reason = "not_ready", "credentials_not_configured"
	case errors.Is(runErr, context.DeadlineExceeded):
		status.Reason = "timeout"
	case runErr != nil && len(stdout) == 0:
		status.Reason = "check_unavailable"
	default:
		status.Reason = "invalid_output"
	}
	return protocol.ProviderStatusResponse{CheckedAt: time.Now().UTC(), Providers: []protocol.RuntimeProviderStatus{status}}, nil
}

// parseAuthStatus accepts a JSON document or, after log noise, its last JSON line.
func parseAuthStatus(raw []byte) (authStatus, bool) {
	text := strings.TrimSpace(string(raw))
	var out authStatus
	if text == "" {
		return out, false
	}
	decoder := json.NewDecoder(strings.NewReader(text))
	if decoder.Decode(&out) == nil {
		if _, err := decoder.Token(); err == io.EOF {
			return out, true
		}
	}
	lines := strings.Split(text, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			out = authStatus{}
			return out, json.Unmarshal([]byte(line), &out) == nil
		}
	}
	return out, false
}
