package pi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strings"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/cliproc"
	"baton/server/pkg/protocol"
)

const (
	maxModelListBytes = 4 << 20
	maxListedModels   = 1000
)

type rpcModelInfo struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Provider  string `json:"provider"`
	Reasoning bool   `json:"reasoning"`
	// Pi types these as JSON numbers; decoding into int would reject the whole list on one fractional value.
	ContextWindow float64 `json:"contextWindow"`
	MaxTokens     float64 `json:"maxTokens"`
}

func positiveInt(value float64) int {
	if value < 1 || value > float64(math.MaxInt32) || value != math.Trunc(value) {
		return 0
	}
	return int(value)
}

type rpcListResponse struct {
	Type    string          `json:"type"`
	Command string          `json:"command"`
	Success bool            `json:"success"`
	Error   string          `json:"error"`
	Data    json.RawMessage `json:"data"`
}

func canonicalModelID(provider, modelID string) string {
	provider = strings.TrimSpace(provider)
	modelID = strings.TrimSpace(modelID)
	if modelID == "" {
		return ""
	}
	if provider == "" {
		return modelID
	}
	return provider + "/" + modelID
}

// PrepareModelsRunEnv sets up a temporary working directory and sanitized
// provider config copy for running a read-only model listing command.
func (a Adapter) PrepareModelsRunEnv(localOverride string) (string, []string, []string, func(), error) {
	local, err := a.configDir(localOverride)
	if err != nil {
		return "", nil, nil, nil, err
	}
	workDir, err := os.MkdirTemp("", "baton-pi-models-*")
	if err != nil {
		return "", nil, nil, nil, err
	}
	config, cleanupCfg, err := prepareProviderDir(local)
	if err != nil {
		_ = os.RemoveAll(workDir)
		return "", nil, nil, nil, err
	}
	cleanup := func() {
		cleanupCfg()
		_ = os.RemoveAll(workDir)
	}
	env, secrets, err := childEnv(nil)
	if err != nil {
		cleanup()
		return "", nil, nil, nil, err
	}
	a.setAgentDirEnv(env, config)
	return workDir, envList(env), secrets, cleanup, nil
}

func (a Adapter) ListModels(ctx context.Context, opts agent.ListModelsOptions) (protocol.ListModelsResponse, error) {
	out := protocol.ListModelsResponse{Models: []protocol.RuntimeModel{}}
	spec := a.spec()
	workDir, environ, secrets, cleanup, err := a.PrepareModelsRunEnv(opts.LocalUserConfigDir)
	if err != nil {
		return out, err
	}
	defer cleanup()
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	stdout, stderr, err := cliproc.Run(ctx, cliproc.Command{
		Binary: a.binary(), Dir: workDir, Env: environ, Timeout: timeout,
		Args: []string{
			"--mode", "rpc", "--no-approve", "--offline", "--no-session",
			"--no-tools", "--no-mcp", "--no-extensions", "--no-skills", "--no-context-files",
		},
		Stdin:       "{\"type\":\"get_state\",\"id\":\"0\"}\n{\"type\":\"get_available_models\",\"id\":\"1\"}\n",
		StdoutLimit: maxModelListBytes, StderrLimit: 64 << 10,
	})
	redactor := agent.NewRedactor(secrets...)
	if err != nil && len(stdout) == 0 {
		msg := strings.TrimSpace(redactor.RedactString(string(stderr)))
		if msg == "" {
			msg = redactor.RedactString(err.Error())
		}
		return out, fmt.Errorf("list %s models: %s", spec.engine.DisplayName, msg)
	}
	parsed, parseErr := parseModelListRPC(stdout)
	if parseErr != nil {
		if err != nil {
			return out, fmt.Errorf("list %s models: %s", spec.engine.DisplayName, redactor.RedactString(err.Error()))
		}
		return out, parseErr
	}
	return parsed, nil
}

func parseModelListRPC(raw []byte) (protocol.ListModelsResponse, error) {
	out := protocol.ListModelsResponse{Models: []protocol.RuntimeModel{}}
	var sawModels bool
	reader := bufio.NewReader(bytes.NewReader(raw))
	for {
		line, err := reader.ReadBytes('\n')
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
			var resp rpcListResponse
			if json.Unmarshal(trimmed, &resp) == nil && resp.Type == "response" {
				switch resp.Command {
				case "get_state":
					if resp.Success {
						var state struct {
							Model *rpcModelInfo `json:"model"`
						}
						if json.Unmarshal(resp.Data, &state) == nil && state.Model != nil {
							out.DefaultModel = canonicalModelID(state.Model.Provider, state.Model.ID)
						}
					}
				case "get_available_models":
					if !resp.Success {
						return out, errors.New("Pi rejected get_available_models")
					}
					var data struct {
						Models []rpcModelInfo `json:"models"`
					}
					if err := json.Unmarshal(resp.Data, &data); err != nil {
						return out, fmt.Errorf("parse Pi models: %w", err)
					}
					sawModels = true
					seen := make(map[string]struct{}, len(data.Models))
					for _, item := range data.Models {
						id := canonicalModelID(item.Provider, item.ID)
						if id == "" {
							continue
						}
						if _, dup := seen[id]; dup {
							continue
						}
						seen[id] = struct{}{}
						name := strings.TrimSpace(item.Name)
						if name == "" {
							name = strings.TrimSpace(item.ID)
						}
						out.Models = append(out.Models, protocol.RuntimeModel{
							ID:            id,
							Provider:      strings.TrimSpace(item.Provider),
							ModelID:       strings.TrimSpace(item.ID),
							Name:          name,
							Reasoning:     item.Reasoning,
							ContextWindow: positiveInt(item.ContextWindow),
							MaxTokens:     positiveInt(item.MaxTokens),
						})
						if len(out.Models) >= maxListedModels {
							break
						}
					}
				}
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return out, err
		}
	}
	if !sawModels {
		return out, errors.New("Pi did not return available models")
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
	return out, nil
}
