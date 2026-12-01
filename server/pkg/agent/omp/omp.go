// Package omp adapts Oh-My-Pi (omp), reusing the Pi JSON and RPC stream protocol
// while supporting omp's `~/.omp/agent` configuration and `omp models --json` discovery.
package omp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/cliproc"
	"baton/server/pkg/agent/pi"
	"baton/server/pkg/protocol"
)

const (
	maxModelListBytes = 4 << 20
	maxListedModels   = 1000
)

var engine = agent.MustEngine(agent.KindOMP)

type Adapter struct {
	BinaryPath         string
	LocalUserConfigDir string
}

var _ agent.Adapter = Adapter{}

func (a Adapter) base() pi.Adapter {
	return pi.NewOMPBase(a.BinaryPath, a.LocalUserConfigDir)
}

func (a Adapter) Kind() string { return engine.Kind }

func (a Adapter) binary() string {
	if strings.TrimSpace(a.BinaryPath) != "" {
		return a.BinaryPath
	}
	return engine.DefaultBinary
}

func (a Adapter) Probe(ctx context.Context) (agent.ProbeInfo, error) {
	return a.base().Probe(ctx)
}

func (a Adapter) Start(ctx context.Context, opts agent.RunOptions) (agent.Session, error) {
	return a.base().Start(ctx, opts)
}

func (a Adapter) GenerateDraft(ctx context.Context, opts agent.GenerateOptions) (protocol.GenerateAgentResponse, error) {
	return a.base().GenerateDraft(ctx, opts)
}

func (a Adapter) ListModels(ctx context.Context, opts agent.ListModelsOptions) (protocol.ListModelsResponse, error) {
	out := protocol.ListModelsResponse{Models: []protocol.RuntimeModel{}}
	workDir, environ, secrets, cleanup, err := a.base().PrepareModelsRunEnv(opts.LocalUserConfigDir)
	if err != nil {
		return out, err
	}
	defer cleanup()

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	stdout, stderr, runErr := cliproc.Run(ctx, cliproc.Command{
		Binary:      a.binary(),
		Args:        []string{"models", "--json"},
		Dir:         workDir,
		Env:         environ,
		Timeout:     timeout,
		StdoutLimit: maxModelListBytes,
		StderrLimit: 64 << 10,
	})
	if err := ctx.Err(); err != nil {
		return out, err
	}
	redactor := agent.NewRedactor(secrets...)
	parsed, parseErr := parseOMPModelsJSON(stdout)
	if parseErr == nil {
		return parsed, nil
	}
	if runErr != nil {
		msg := strings.TrimSpace(redactor.RedactString(string(stderr)))
		if msg == "" {
			msg = redactor.RedactString(runErr.Error())
		}
		return out, fmt.Errorf("list %s models: %s", engine.DisplayName, msg)
	}
	return out, fmt.Errorf("parse %s models: %w", engine.DisplayName, parseErr)
}

func (a Adapter) ProviderStatus(ctx context.Context, opts agent.ProviderStatusOptions) (protocol.ProviderStatusResponse, error) {
	return a.base().ProviderStatusWithModels(ctx, opts, a.ListModels)
}

type ompModelItem struct {
	ID            string  `json:"id"`
	Selector      string  `json:"selector"`
	Name          string  `json:"name"`
	Provider      string  `json:"provider"`
	Reasoning     bool    `json:"reasoning"`
	ContextWindow float64 `json:"contextWindow"`
	MaxTokens     float64 `json:"maxTokens"`
}

func parseOMPModelsJSON(raw []byte) (protocol.ListModelsResponse, error) {
	out := protocol.ListModelsResponse{Models: []protocol.RuntimeModel{}}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return out, errors.New("Oh-My-Pi returned empty models output")
	}

	var items []ompModelItem
	var defaultModel string
	var wrapper struct {
		DefaultModel string         `json:"defaultModel"`
		CurrentModel string         `json:"currentModel"`
		Models       []ompModelItem `json:"models"`
	}
	if json.Unmarshal(trimmed, &wrapper) == nil && wrapper.Models != nil {
		items = wrapper.Models
		defaultModel = strings.TrimSpace(wrapper.DefaultModel)
		if defaultModel == "" {
			defaultModel = strings.TrimSpace(wrapper.CurrentModel)
		}
	} else if err := json.Unmarshal(trimmed, &items); err != nil {
		return out, err
	}

	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		provider := strings.TrimSpace(item.Provider)
		modelID := strings.TrimSpace(item.ID)
		id := strings.TrimSpace(item.Selector)
		if id == "" {
			if provider != "" && modelID != "" {
				id = provider + "/" + modelID
			} else {
				id = modelID
			}
		}
		if id == "" {
			continue
		}
		if modelID == "" {
			if _, after, ok := strings.Cut(id, "/"); ok {
				modelID = after
			} else {
				modelID = id
			}
		}
		if provider == "" {
			if before, _, ok := strings.Cut(id, "/"); ok {
				provider = before
			}
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		name := strings.TrimSpace(item.Name)
		if name == "" {
			name = modelID
		}
		out.Models = append(out.Models, protocol.RuntimeModel{
			ID:            id,
			Provider:      provider,
			ModelID:       modelID,
			Name:          name,
			Reasoning:     item.Reasoning,
			ContextWindow: positiveInt(item.ContextWindow),
			MaxTokens:     positiveInt(item.MaxTokens),
		})
		if len(out.Models) >= maxListedModels {
			break
		}
	}
	slices.SortFunc(out.Models, func(a, b protocol.RuntimeModel) int {
		if c := strings.Compare(a.Provider, b.Provider); c != 0 {
			return c
		}
		if c := strings.Compare(a.ModelID, b.ModelID); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	out.DefaultModel = defaultModel
	return out, nil
}

func positiveInt(value float64) int {
	if value < 1 || value > float64(math.MaxInt32) || value != math.Trunc(value) {
		return 0
	}
	return int(value)
}
