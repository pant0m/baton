package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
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

func (a Adapter) ListModels(ctx context.Context, opts agent.ListModelsOptions) (protocol.ListModelsResponse, error) {
	return a.models(ctx, opts.Timeout)
}

var modelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_./:\[\]-]{0,199}$`)

func (a Adapter) models(ctx context.Context, timeout time.Duration) (protocol.ListModelsResponse, error) {
	catalog := protocol.ListModelsResponse{Models: []protocol.RuntimeModel{}}
	env, secrets, err := cliproc.Env(nil, nil)
	if err != nil {
		return catalog, err
	}
	if timeout <= 0 || timeout > 10*time.Second {
		timeout = 10 * time.Second
	}
	queryCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// debug models is a Codex debug subcommand whose name or output may change.
	// The catalog can include hundreds of KiB of model instructions.
	stdout, _, err := cliproc.Capture(queryCtx, 0, a.binary(), []string{"debug", "models"}, env, "", 4<<20)
	if err := queryCtx.Err(); err != nil {
		return catalog, fmt.Errorf("Codex model discovery: %w", err)
	}
	if err != nil {
		return catalog, errors.New("Codex model discovery failed")
	}
	var output struct {
		Models []struct {
			Slug        string `json:"slug"`
			DisplayName string `json:"display_name"`
			Visibility  string `json:"visibility"`
			Priority    int    `json:"priority"`
		} `json:"models"`
	}
	if err := json.Unmarshal(stdout, &output); err != nil {
		return catalog, errors.New("Codex returned invalid model catalog JSON")
	}
	sort.SliceStable(output.Models, func(i, j int) bool {
		return output.Models[i].Priority < output.Models[j].Priority
	})
	redactor := agent.NewRedactor(secrets...)
	for _, model := range output.Models {
		id := model.Slug
		if model.Visibility != "list" || !modelID.MatchString(id) || redactor.RedactString(id) != id {
			continue
		}
		name := model.DisplayName
		if name == "" {
			name = id
		}
		catalog.Models = append(catalog.Models, protocol.RuntimeModel{
			ID: id, ModelID: id, Name: redactor.RedactString(name), Provider: "openai", Reasoning: true,
		})
	}
	if len(catalog.Models) == 0 {
		return catalog, errors.New("Codex reported no available models")
	}
	return catalog, nil
}

// ProviderStatus derives a closed-set verdict from "codex login status". The
// command output may include a masked key, so none of it is returned.
func (a Adapter) ProviderStatus(ctx context.Context, opts agent.ProviderStatusOptions) (protocol.ProviderStatusResponse, error) {
	status := protocol.RuntimeProviderStatus{Provider: "openai", Status: "not_ready", Reason: "credentials_not_configured"}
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
	catalog, err := a.models(ctx, timeout)
	if err == nil {
		status.ModelCount = len(catalog.Models)
	}
	return protocol.ProviderStatusResponse{CheckedAt: time.Now().UTC(), Providers: []protocol.RuntimeProviderStatus{status}}, nil
}
