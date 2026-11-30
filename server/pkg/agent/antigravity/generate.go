package antigravity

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
	dir, err := os.MkdirTemp("", "baton-antigravity-draft-*")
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
		return draft, fmt.Errorf("Antigravity draft generation failed: %s", result.FailureMessage)
	}
	return cliproc.ParseDraft(engine.DisplayName, result.FinalText)
}

func (a Adapter) ListModels(ctx context.Context, opts agent.ListModelsOptions) (protocol.ListModelsResponse, error) {
	catalog, _, err := a.models(ctx, opts.Timeout)
	if err != nil {
		if ctx.Err() != nil {
			return catalog, ctx.Err()
		}
		return catalog, errors.New("Antigravity model discovery failed")
	}
	if len(catalog.Models) == 0 {
		return catalog, errors.New("Antigravity reported no available models")
	}
	return catalog, nil
}

func (a Adapter) ProviderStatus(ctx context.Context, opts agent.ProviderStatusOptions) (protocol.ProviderStatusResponse, error) {
	catalog, auth, err := a.models(ctx, opts.Timeout)
	if ctx.Err() != nil {
		return protocol.ProviderStatusResponse{}, ctx.Err()
	}
	status := protocol.RuntimeProviderStatus{
		Provider:   provider,
		Status:     "unknown",
		Reason:     "probe_failed",
		ModelCount: len(catalog.Models),
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		status.Reason = "timeout"
	case auth == "none":
		status.Status, status.Reason = "not_ready", "credentials_not_configured"
	case err == nil && len(catalog.Models) > 0:
		status.Status, status.Reason, status.AuthType = "ready", "", "oauth"
	}
	return protocol.ProviderStatusResponse{
		CheckedAt:    time.Now().UTC(),
		DefaultModel: catalog.DefaultModel,
		Providers:    []protocol.RuntimeProviderStatus{status},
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
	seen := make(map[string]bool)
	for line := range strings.SplitSeq(string(stdout), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		// `agy models` prints tab-separated "<model-id>\t<Display Name>".
		id, display, hasTab := strings.Cut(line, "\t")
		if !hasTab {
			continue
		}
		id = strings.TrimSpace(id)
		display = strings.TrimSpace(display)
		if !modelID.MatchString(id) || redactor.RedactString(id) != id || seen[id] {
			continue
		}
		seen[id] = true
		if display == "" {
			display = id
		}
		display = redactor.RedactString(display)
		catalog.Models = append(catalog.Models, protocol.RuntimeModel{
			ID:        id,
			ModelID:   id,
			Name:      display,
			Provider:  provider,
			Reasoning: true,
		})
	}
	auth := ""
	combined := strings.ToLower(string(stdout) + "\n" + string(stderr))
	if strings.Contains(combined, "not logged in") ||
		strings.Contains(combined, "unauthenticated") ||
		strings.Contains(combined, "not authenticated") ||
		strings.Contains(combined, "authentication required") ||
		strings.Contains(combined, "401") {
		auth = "none"
	} else if err == nil && len(catalog.Models) > 0 {
		auth = "oauth"
	}
	return catalog, auth, err
}
