package claude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/cliproc"
	"baton/server/pkg/protocol"
)

const listModelsRequestID = "baton-list-models"

// errDiscovery hides why discovery failed: the reason may quote CLI output.
var errDiscovery = errors.New("Claude Code model discovery failed")

// Without --mcp-config, --strict-mcp-config starts no MCP server at all.
var listModelsArgs = []string{
	"--print", "--verbose", "--input-format", "stream-json", "--output-format", "stream-json", "--strict-mcp-config",
}

var cliModelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_./:\[\]-]{0,199}$`)

// listedModel holds the only fields read from a list_models entry.
type listedModel struct {
	Value                    string   `json:"value"`
	DisplayName              string   `json:"displayName"`
	ResolvedModel            string   `json:"resolvedModel"`
	SupportsEffort           bool     `json:"supportsEffort"`
	SupportedEffortLevels    []string `json:"supportedEffortLevels"`
	SupportsAdaptiveThinking bool     `json:"supportsAdaptiveThinking"`
	// Disabled rows are models the CLI names but cannot run, such as ones that need a newer
	// release; Description then carries the CLI's explanation.
	Disabled    bool   `json:"disabled"`
	Description string `json:"description"`
	// Overflow files older or secondary models behind a "More models" fold.
	Overflow bool `json:"overflow"`
}

type listModelsReply struct {
	Type     string `json:"type"`
	Response struct {
		Subtype   string          `json:"subtype"`
		RequestID string          `json:"request_id"`
		Response  json.RawMessage `json:"response"`
	} `json:"response"`
}

// ListModels asks the CLI for the models its signed-in account can use.
// The request is a control message only, so no model is called.
func (a Adapter) ListModels(ctx context.Context, opts agent.ListModelsOptions) (protocol.ListModelsResponse, error) {
	out := protocol.ListModelsResponse{Models: []protocol.RuntimeModel{}}
	listed, err := a.listModels(ctx, opts.Timeout)
	if err != nil {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		return out, errDiscovery
	}
	catalog := modelCatalog(listed)
	if len(catalog.Models) == 0 {
		return out, errDiscovery
	}
	return catalog, nil
}

func (a Adapter) listModels(ctx context.Context, timeout time.Duration) ([]listedModel, error) {
	if timeout <= 0 || timeout > 15*time.Second {
		timeout = 15 * time.Second
	}
	env, secrets, err := cliproc.Env(nil, nil)
	if err != nil {
		return nil, err
	}
	// An empty directory keeps project settings and hooks of the daemon's
	// working directory out of discovery.
	workDir, err := os.MkdirTemp("", "baton-claude-models-*")
	if err != nil {
		return nil, err
	}
	proc, err := cliproc.StartPersistent(cliproc.PersistentSpec{
		Context: ctx, Name: runName, Binary: a.binary(), Args: listModelsArgs, Env: env, Dir: workDir,
		InitialRedactor: agent.NewRedactor(secrets...), Cleanup: func() { _ = os.RemoveAll(workDir) },
	})
	if err != nil {
		return nil, err
	}
	defer proc.Close()

	replies := make(chan json.RawMessage, 1)
	failed := make(chan struct{}, 1)
	proc.SetTurnHandlers(func(line []byte) {
		var reply listModelsReply
		if json.Unmarshal(line, &reply) != nil || reply.Type != "control_response" || reply.Response.RequestID != listModelsRequestID {
			return
		}
		if reply.Response.Subtype != "success" {
			select {
			case failed <- struct{}{}:
			default:
			}
			return
		}
		select {
		case replies <- reply.Response.Response:
		default:
		}
	}, nil)
	defer proc.SetTurnHandlers(nil, nil)

	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	type subtype struct {
		Subtype string `json:"subtype"`
	}
	request := struct {
		Type      string  `json:"type"`
		RequestID string  `json:"request_id"`
		Request   subtype `json:"request"`
	}{"control_request", listModelsRequestID, subtype{"list_models"}}
	if _, err := proc.Stdin().WriteJSON(waitCtx, request); err != nil {
		return nil, err
	}
	var raw json.RawMessage
	select {
	case raw = <-replies:
	case <-failed:
		return nil, errors.New("list_models was rejected")
	case <-proc.Exited():
		// Stdout is flushed before Exited closes, so a reply sent just
		// before the exit is already waiting.
		select {
		case raw = <-replies:
		default:
			return nil, errors.New("exited before answering")
		}
	case <-waitCtx.Done():
		return nil, waitCtx.Err()
	}
	var body struct {
		Models []listedModel `json:"models"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, err
	}
	return body.Models, nil
}

// providerRoutingEnv sends Claude Code to another endpoint or cloud. Its model list stays the
// built-in one there, while the endpoint may serve models that list does not name.
var providerRoutingEnv = []string{"ANTHROPIC_BASE_URL", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY"}

var _ agent.ModelChecker = Adapter{}

// ModelCheckForm gives the model and effort the run passes to --model and --effort. The list
// only decides for the Anthropic API: a routing variable of the agent, of the executor, or of the
// user settings Claude Code reads leaves the model to the CLI.
func (a Adapter) ModelCheckForm(model, level string, envVars map[string]string) (string, string, bool) {
	if routesElsewhere(envVars) {
		return "", "", false
	}
	cliLevel := ""
	if level = strings.TrimSpace(level); level != "" && level != "off" {
		cliLevel = effort[level]
	}
	return contextWindowTag.ReplaceAllString(cliModel(model), ""), cliLevel, true
}

// contextWindowTag is the suffix that selects a larger context window of a model the list names
// without it, such as [1m].
var contextWindowTag = regexp.MustCompile(`(?i)\[[1-9][0-9]*[km]\]$`)

func routesElsewhere(envVars map[string]string) bool {
	lookup := func(key string) string {
		if value, ok := envVars[key]; ok {
			return strings.TrimSpace(value)
		}
		return strings.TrimSpace(os.Getenv(key))
	}
	for _, key := range providerRoutingEnv {
		if lookup(key) != "" {
			return true
		}
	}
	dir := lookup("CLAUDE_CONFIG_DIR")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return false
		}
		dir = filepath.Join(home, ".claude")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		return false
	}
	var settings struct {
		Env map[string]any `json:"env"`
	}
	if json.Unmarshal(raw, &settings) != nil {
		return false
	}
	for _, key := range providerRoutingEnv {
		if value, ok := settings.Env[key]; ok && strings.TrimSpace(fmt.Sprint(value)) != "" {
			return true
		}
	}
	return false
}

// modelCatalog drops the "default" entry, which only names what an empty
// model already means, and lists overflow entries after the others.
func modelCatalog(listed []listedModel) protocol.ListModelsResponse {
	out := protocol.ListModelsResponse{Models: []protocol.RuntimeModel{}}
	var overflow []protocol.RuntimeModel
	seen := map[string]bool{}
	for _, entry := range listed {
		id := strings.TrimSpace(entry.Value)
		resolved := strings.TrimSpace(entry.ResolvedModel)
		if !cliModelID.MatchString(resolved) {
			resolved = ""
		}
		if id == "default" {
			if out.DefaultModel == "" {
				out.DefaultModel = resolved
			}
			continue
		}
		if !cliModelID.MatchString(id) || seen[id] {
			continue
		}
		seen[id] = true
		if entry.Disabled {
			name := strings.TrimSpace(entry.DisplayName)
			if name == "" {
				name = id
			}
			out.Unavailable = append(out.Unavailable, protocol.UnavailableModel{ID: id, Name: name, Reason: strings.TrimSpace(entry.Description)})
			continue
		}
		model := protocol.RuntimeModel{
			ID: id, ModelID: id, Name: strings.TrimSpace(entry.DisplayName), Provider: "anthropic",
			Reasoning: entry.SupportsEffort || entry.SupportsAdaptiveThinking,
		}
		if resolved != "" && resolved != id {
			model.ModelID = resolved
			if name := versionName(resolved); name != "" {
				model.Name = name
			}
		}
		if model.Name == "" {
			model.Name = id
		}
		if entry.SupportsEffort {
			for _, level := range entry.SupportedEffortLevels {
				// Only levels that pass to --effort unchanged.
				if effort[level] == level {
					model.ThinkingLevels = append(model.ThinkingLevels, level)
				}
			}
		}
		if entry.Overflow {
			overflow = append(overflow, model)
		} else {
			out.Models = append(out.Models, model)
		}
	}
	out.Models = append(out.Models, overflow...)
	return out
}

// versionName turns "claude-opus-5-5" or "claude-haiku-4-5-20251001" into
// "Opus 5.5" or "Haiku 4.5" so an alias shows the version it points to.
// It returns "" for IDs of another shape.
func versionName(id string) string {
	rest, ok := strings.CutPrefix(id, "claude-")
	if !ok {
		return ""
	}
	rest, suffix, _ := strings.Cut(rest, "[")
	parts := strings.Split(rest, "-")
	family := parts[0]
	if family == "" || strings.IndexFunc(family, func(r rune) bool { return !unicode.IsLetter(r) }) >= 0 {
		return ""
	}
	var version []string
	for _, part := range parts[1:] {
		if part == "" || len(part) > 3 || strings.IndexFunc(part, func(r rune) bool { return !unicode.IsDigit(r) }) >= 0 {
			break
		}
		version = append(version, part)
	}
	if len(version) == 0 {
		return ""
	}
	name := strings.ToUpper(family[:1]) + family[1:] + " " + strings.Join(version, ".")
	if suffix != "" {
		name += " [" + suffix
	}
	return name
}
