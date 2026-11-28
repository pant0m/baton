package grok

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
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
	dir, err := os.MkdirTemp("", "baton-grok-draft-*")
	if err != nil {
		return draft, err
	}
	defer os.RemoveAll(dir)
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	run, err := a.start(ctx, agent.RunOptions{WorkDir: dir, Prompt: prompt, Model: opts.Model, Timeout: timeout}, true)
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
		return draft, fmt.Errorf("Grok draft generation failed: %s", result.FailureMessage)
	}
	return cliproc.ParseDraft(engine.DisplayName, result.FinalText)
}

func (a Adapter) ListModels(ctx context.Context, opts agent.ListModelsOptions) (protocol.ListModelsResponse, error) {
	catalog, _, err := a.models(ctx, opts.Timeout)
	if err != nil {
		if ctx.Err() != nil {
			return catalog, ctx.Err()
		}
		return catalog, errors.New("Grok model discovery failed")
	}
	if len(catalog.Models) == 0 {
		return catalog, errors.New("Grok reported no available models")
	}
	return catalog, nil
}

func (a Adapter) ProviderStatus(ctx context.Context, opts agent.ProviderStatusOptions) (protocol.ProviderStatusResponse, error) {
	catalog, auth, err := a.models(ctx, opts.Timeout)
	if ctx.Err() != nil {
		return protocol.ProviderStatusResponse{}, ctx.Err()
	}
	status := protocol.RuntimeProviderStatus{Provider: provider, Status: "unknown", Reason: "probe_failed", ModelCount: len(catalog.Models)}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		status.Reason = "timeout"
	case auth == "none":
		status.Status, status.Reason = "not_ready", "credentials_not_configured"
	case err == nil && (auth != "" || len(catalog.Models) > 0):
		status.Status, status.Reason, status.AuthType = "ready", "", auth
	}
	return protocol.ProviderStatusResponse{
		CheckedAt: time.Now().UTC(), DefaultModel: catalog.DefaultModel,
		Providers: []protocol.RuntimeProviderStatus{status},
	}, nil
}

var modelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_./:\[\]-]{0,199}$`)

func (a Adapter) models(ctx context.Context, timeout time.Duration) (protocol.ListModelsResponse, string, error) {
	catalog := protocol.ListModelsResponse{Models: []protocol.RuntimeModel{}}
	env, secrets, err := cliproc.Env(nil, nil)
	if err != nil {
		return catalog, "", err
	}
	if timeout <= 0 || timeout > 10*time.Second {
		timeout = 10 * time.Second
	}
	stdout, stderr, err := cliproc.Capture(ctx, timeout, a.binary(), []string{"models"}, env, "", 64<<10)
	redactor := agent.NewRedactor(secrets...)
	auth := ""
	inCatalog := false
	seen := make(map[string]bool)
	for line := range strings.SplitSeq(string(stdout), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "Available models:":
			inCatalog = true
		case strings.HasPrefix(line, "Default model: "):
			id := strings.TrimPrefix(line, "Default model: ")
			if modelID.MatchString(id) && redactor.RedactString(id) == id {
				catalog.DefaultModel = id
			}
		case inCatalog && (strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* ")):
			id, _, _ := strings.Cut(line[2:], " ")
			if modelID.MatchString(id) && redactor.RedactString(id) == id && !seen[id] {
				seen[id] = true
				catalog.Models = append(catalog.Models, protocol.RuntimeModel{ID: id, ModelID: id, Name: id, Provider: provider, Reasoning: true})
			}
		}
	}
	output := strings.ToLower(string(stdout) + "\n" + string(stderr))
	switch {
	case strings.Contains(output, "not logged in") || strings.Contains(output, "run grok login"):
		auth = "none"
	case strings.Contains(output, "logged in with grok.com"):
		auth = "oauth"
	case strings.Contains(output, "logged in with an api key") || strings.Contains(output, "logged in with api key"):
		auth = "api_key"
	}
	return catalog, auth, err
}
