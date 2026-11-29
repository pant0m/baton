// Package praisonai adapts the PraisonAI Code CLI headless stream-json mode
// and probes local offline model endpoints (Ollama, OpenAI-compatible vLLM /
// LM Studio, and API-key providers) without exposing credentials.
package praisonai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/cliproc"
	"baton/server/pkg/protocol"
)

var engine = agent.MustEngine(agent.KindPraisonAI)

const (
	fallbackBinary     = "praisonai"
	defaultOllamaHost  = "http://127.0.0.1:11434"
	ollamaProbeTimeout = 800 * time.Millisecond
	maxOllamaTagsBytes = 1 << 20
)

var binaryCandidates = []string{engine.DefaultBinary, fallbackBinary}

type Adapter struct {
	BinaryPath string
}

var _ agent.Adapter = Adapter{}

func (a Adapter) Kind() string { return engine.Kind }

func (a Adapter) binary() string {
	if a.BinaryPath != "" {
		return a.BinaryPath
	}
	return resolveDefaultBinary()
}

// resolveDefaultBinary prefers praisonai-code on PATH and falls back to
// praisonai without importing os/exec (owned solely by cliproc).
func resolveDefaultBinary() string {
	dirs := filepath.SplitList(os.Getenv("PATH"))
	exts := pathExtensions()
	for _, candidate := range binaryCandidates {
		for _, dir := range dirs {
			if dir == "" {
				dir = "."
			}
			for _, ext := range exts {
				full := filepath.Join(dir, candidate+ext)
				if isExecutableFile(full) {
					return full
				}
			}
		}
	}
	return engine.DefaultBinary
}

func pathExtensions() []string {
	if runtime.GOOS != "windows" {
		return []string{""}
	}
	raw := os.Getenv("PATHEXT")
	if raw == "" {
		raw = ".COM;.EXE;.BAT;.CMD"
	}
	exts := []string{""}
	for part := range strings.SplitSeq(raw, ";") {
		part = strings.TrimSpace(part)
		if part != "" {
			if !strings.HasPrefix(part, ".") {
				part = "." + part
			}
			exts = append(exts, part)
		}
	}
	return exts
}

func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return info.Mode()&0111 != 0
}

func (a Adapter) Probe(ctx context.Context) (agent.ProbeInfo, error) {
	if a.BinaryPath != "" {
		return cliproc.Probe(ctx, engine.Kind, engine.DisplayName, a.BinaryPath)
	}
	primary, err := cliproc.Probe(ctx, engine.Kind, engine.DisplayName, engine.DefaultBinary)
	if err == nil || ctx.Err() != nil {
		return primary, err
	}
	if fallback, fallbackErr := cliproc.Probe(ctx, engine.Kind, engine.DisplayName, fallbackBinary); fallbackErr == nil {
		return fallback, nil
	}
	return primary, err
}

// managedFlags are the flags Baton sets for framing, sessions, prompt delivery,
// working directory, and managed MCP servers; custom arguments may not override them.
var managedFlags = agent.ManagedFlags{Flags: []string{
	"--output", "-o", "--output-format", "--input-format",
	"--session", "--session-id", "--resume", "-r",
	"--cwd", "-C", "--cd",
	"--prompt", "-p", "--prompt-file",
	"--mcp-config", "--no-tools",
}}

// nonSecretConfigKeys are plain endpoint or model configuration variables that
// may match CLI --model arguments or UsageSnapshot model identifiers. URLs carrying
// userinfo credentials are still treated as secrets.
func isPlainConfigOverride(key, value string) bool {
	switch strings.ToUpper(key) {
	case "PRAISONAI_MODEL":
		return !agent.ContainsBatonToken(value)
	case "OLLAMA_HOST", "OPENAI_BASE_URL", "OPENAI_API_BASE", "VLLM_BASE_URL", "LMSTUDIO_BASE_URL":
		if agent.ContainsBatonToken(value) {
			return false
		}
		candidate := strings.TrimSpace(value)
		if candidate != "" && !strings.Contains(candidate, "://") {
			candidate = "http://" + candidate
		}
		u, err := url.Parse(candidate)
		return err == nil && u.User == nil
	default:
		return false
	}
}

func buildRunEnv(overrides map[string]string, baton *agent.BatonRunEnv, servers []protocol.MCPServerConfig) ([]string, *agent.Redactor, error) {
	env, _, err := cliproc.Env(overrides, baton)
	if err != nil {
		return nil, nil, err
	}
	secretOverrides := make(map[string]string, len(overrides))
	var extraSecrets []string
	for k, v := range overrides {
		if isPlainConfigOverride(k, v) {
			continue
		}
		secretOverrides[k] = v
		if u, parseErr := url.Parse(strings.TrimSpace(v)); parseErr == nil && u.User != nil {
			if pw, ok := u.User.Password(); ok && pw != "" {
				extraSecrets = append(extraSecrets, pw)
			}
			extraSecrets = append(extraSecrets, u.User.String())
		}
	}
	_, secrets, err := cliproc.Env(secretOverrides, baton)
	if err != nil {
		return nil, nil, err
	}
	secrets = append(secrets, extraSecrets...)
	secrets = append(secrets, agent.MCPSecrets(servers)...)
	return env, agent.NewRedactor(secrets...), nil
}

func (a Adapter) Start(ctx context.Context, opts agent.RunOptions) (agent.Session, error) {
	switch opts.Mode {
	case "", "json", "rpc":
	default:
		return nil, errors.New("unsupported PraisonAI run mode")
	}
	return a.start(ctx, opts, false)
}

func (a Adapter) start(ctx context.Context, opts agent.RunOptions, draft bool) (agent.Session, error) {
	if err := managedFlags.Validate(opts.CustomArgs); err != nil {
		return nil, err
	}
	var baton *agent.BatonRunEnv
	if !draft {
		baton = &opts.BatonEnv
	}
	var servers []protocol.MCPServerConfig
	if !draft {
		servers = cliproc.MergeMCP(opts.WorkspaceMCP, opts.AgentPrivateMCP)
	}
	env, redactor, err := buildRunEnv(opts.EnvVars, baton, servers)
	if err != nil {
		return nil, err
	}
	prompt := redactor.RedactString(buildPrompt(opts))
	if len(prompt) > cliproc.MaxPromptBytes {
		return nil, errors.New("PraisonAI prompt exceeds 1 MiB")
	}

	args := []string{"run", "--output", "stream-json"}
	if draft {
		args = append(args, "--no-tools")
	}
	if !draft && opts.SessionID != "" {
		args = append(args, "--session", opts.SessionID)
	}
	model := strings.TrimSpace(opts.Model)
	if model != "" {
		args = append(args, "--model", model)
	}
	fallbackModel := model
	if fallbackModel == "" {
		fallbackModel = configuredModel(opts.EnvVars)
	}

	var extraMounts []agent.MountSpec
	cleanup := func() {}
	if len(servers) > 0 {
		mcpPath, writeErr := writeMCPConfig(servers)
		if writeErr != nil {
			return nil, errors.New(redactor.RedactString(writeErr.Error()))
		}
		cleanup = func() { _ = os.Remove(mcpPath) }
		args = append(args, "--mcp-config", mcpPath)
		extraMounts = append(extraMounts, agent.MountSpec{HostPath: mcpPath, ContainerPath: mcpPath, ReadOnly: true})
	}
	args = append(args, opts.CustomArgs...)
	args = append(args, "-")
	container, _ := opts.Container.ForRun(opts.WorkDir, opts.SessionDir, opts.SkillPaths, extraMounts...)

	defaultProvider := inferProvider(fallbackModel, opts.EnvVars)
	p := &parser{
		provider:       defaultProvider,
		model:          fallbackModel,
		textStream:     redactor.Stream(),
		thinkingStream: redactor.Stream(),
	}
	return cliproc.Start(ctx, cliproc.Spec{
		Name:      engine.DisplayName,
		Binary:    a.binary(),
		Args:      args,
		Env:       env,
		Dir:       opts.WorkDir,
		Stdin:     prompt,
		Timeout:   opts.Timeout,
		Cleanup:   cleanup,
		Redactor:  redactor,
		Parser:    p,
		Container: container,
	})
}

func configuredModel(overrides map[string]string) string {
	if v := strings.TrimSpace(overrides["PRAISONAI_MODEL"]); v != "" {
		return v
	}
	return strings.TrimSpace(os.Getenv("PRAISONAI_MODEL"))
}

func inferProvider(model string, overrides map[string]string) string {
	if prefix, _, ok := strings.Cut(strings.TrimSpace(model), "/"); ok && prefix != "" {
		return strings.ToLower(prefix)
	}
	lookup := func(key string) string {
		if v, ok := overrides[key]; ok {
			return strings.TrimSpace(v)
		}
		return strings.TrimSpace(os.Getenv(key))
	}
	if lookup("OPENAI_BASE_URL") != "" || lookup("OPENAI_API_BASE") != "" || lookup("OPENAI_API_KEY") != "" {
		return "openai"
	}
	if lookup("ANTHROPIC_API_KEY") != "" {
		return "anthropic"
	}
	return "ollama"
}

func buildPrompt(opts agent.RunOptions) string {
	var prompt strings.Builder
	if strings.TrimSpace(opts.SystemPrompt) != "" {
		prompt.WriteString("<agent_instructions>\n")
		prompt.WriteString(opts.SystemPrompt)
		prompt.WriteString("\n</agent_instructions>\n\n")
	}
	if len(opts.SkillPaths) > 0 {
		prompt.WriteString("Baton made these skills available for this run. Each path is a skill directory or SKILL.md file; " +
			"read a skill's SKILL.md before doing work it covers.\n")
		for _, path := range opts.SkillPaths {
			prompt.WriteString("- ")
			prompt.WriteString(path)
			prompt.WriteByte('\n')
		}
		prompt.WriteByte('\n')
	}
	prompt.WriteString(opts.Prompt)
	return prompt.String()
}

func writeMCPConfig(servers []protocol.MCPServerConfig) (string, error) {
	entries := make(map[string]map[string]any, len(servers))
	for _, server := range servers {
		if strings.TrimSpace(server.Name) == "" {
			continue
		}
		entry := map[string]any{}
		switch server.Transport {
		case "stdio":
			if server.Command == "" {
				continue
			}
			entry["type"] = "stdio"
			entry["command"] = server.Command
			if len(server.Args) > 0 {
				entry["args"] = server.Args
			}
			if len(server.Env) > 0 {
				entry["env"] = server.Env
			}
			if server.Cwd != "" {
				entry["cwd"] = server.Cwd
			}
		case "http":
			if server.URL == "" {
				continue
			}
			entry["type"] = "http"
			entry["url"] = server.URL
			if len(server.Headers) > 0 {
				entry["headers"] = server.Headers
			}
		default:
			return "", fmt.Errorf("unsupported managed MCP transport for server %q", server.Name)
		}
		entries[server.Name] = entry
	}
	data, err := json.Marshal(map[string]any{"mcpServers": entries})
	if err != nil {
		return "", err
	}
	file, err := os.CreateTemp("", "baton-praisonai-mcp-*.json")
	if err != nil {
		return "", err
	}
	path := file.Name()
	_, err = file.Write(data)
	err = errors.Join(err, file.Chmod(0600), file.Close())
	if err != nil {
		_ = os.Remove(path)
		return "", fmt.Errorf("write PraisonAI MCP config: %w", err)
	}
	return path, nil
}

// GenerateDraft generates an agent definition in a read-only, tool-less ephemeral directory.
func (a Adapter) GenerateDraft(ctx context.Context, opts agent.GenerateOptions) (protocol.GenerateAgentResponse, error) {
	var draft protocol.GenerateAgentResponse
	prompt, err := cliproc.DraftPrompt(opts)
	if err != nil {
		return draft, err
	}
	dir, err := os.MkdirTemp("", "baton-praisonai-draft-*")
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
		return draft, fmt.Errorf("PraisonAI draft generation failed: %s", result.FailureMessage)
	}
	return cliproc.ParseDraft(engine.DisplayName, result.FinalText)
}

var safeModelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_./:@\[\]-]{0,199}$`)

// ListModels discovers local Ollama models from ${OLLAMA_HOST:-http://127.0.0.1:11434}/api/tags
// and includes any model configured via PRAISONAI_MODEL.
func (a Adapter) ListModels(ctx context.Context, opts agent.ListModelsOptions) (protocol.ListModelsResponse, error) {
	out := protocol.ListModelsResponse{Models: []protocol.RuntimeModel{}}
	_, secrets, err := cliproc.Env(nil, nil)
	if err != nil {
		return out, err
	}
	redactor := agent.NewRedactor(secrets...)
	ollamaModels, _ := probeOllama(ctx, opts.Timeout, redactor)
	if err := ctx.Err(); err != nil {
		return out, err
	}

	seen := make(map[string]bool, len(ollamaModels))
	for _, m := range ollamaModels {
		seen[m.ID] = true
		out.Models = append(out.Models, m)
	}

	if envModel := strings.TrimSpace(os.Getenv("PRAISONAI_MODEL")); envModel != "" &&
		safeModelID.MatchString(envModel) && redactor.RedactString(envModel) == envModel {
		out.DefaultModel = envModel
		if !seen[envModel] {
			prov, modelID := splitProviderModel(envModel, inferProvider(envModel, nil))
			out.Models = append(out.Models, protocol.RuntimeModel{
				ID: envModel, Provider: prov, ModelID: modelID, Name: modelID, Reasoning: true,
			})
		}
	} else if len(out.Models) > 0 {
		out.DefaultModel = out.Models[0].ID
	}
	return out, nil
}

// ProviderStatus probes local Ollama readiness via GET ${OLLAMA_HOST:-http://127.0.0.1:11434}/api/tags
// with a short timeout and checks OPENAI_BASE_URL / OPENAI_API_KEY / ANTHROPIC_API_KEY presence
// without ever decoding or returning secret values.
func (a Adapter) ProviderStatus(ctx context.Context, opts agent.ProviderStatusOptions) (protocol.ProviderStatusResponse, error) {
	out := protocol.ProviderStatusResponse{Providers: []protocol.RuntimeProviderStatus{}}
	_, secrets, err := cliproc.Env(nil, nil)
	if err != nil {
		return out, err
	}
	redactor := agent.NewRedactor(secrets...)

	rawOllamaHost := strings.TrimSpace(os.Getenv("OLLAMA_HOST"))
	ollamaModels, ollamaStatus := probeOllama(ctx, opts.Timeout, redactor)
	if err := ctx.Err(); err != nil {
		return out, err
	}

	hasOpenAI := strings.TrimSpace(os.Getenv("OPENAI_BASE_URL")) != "" ||
		strings.TrimSpace(os.Getenv("OPENAI_API_BASE")) != "" ||
		strings.TrimSpace(os.Getenv("OPENAI_API_KEY")) != ""
	hasAnthropic := strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY")) != ""

	var providers []protocol.RuntimeProviderStatus
	if ollamaStatus.Status == "ready" || ollamaStatus.Status == "invalid" ||
		ollamaStatus.Reason == "no_models_installed" || rawOllamaHost != "" || (!hasOpenAI && !hasAnthropic) {
		if ollamaStatus.Status == "not_ready" && ollamaStatus.Reason == "ollama_unreachable" && rawOllamaHost == "" && !hasOpenAI && !hasAnthropic {
			ollamaStatus.Reason = "credentials_not_configured"
		}
		providers = append(providers, ollamaStatus)
	}
	if hasOpenAI {
		providers = append(providers, protocol.RuntimeProviderStatus{
			Provider: "openai", Status: "ready", AuthType: "env",
		})
	}
	if hasAnthropic {
		providers = append(providers, protocol.RuntimeProviderStatus{
			Provider: "anthropic", Status: "ready", AuthType: "env",
		})
	}

	slices.SortFunc(providers, func(a, b protocol.RuntimeProviderStatus) int {
		return strings.Compare(a.Provider, b.Provider)
	})

	if envModel := strings.TrimSpace(os.Getenv("PRAISONAI_MODEL")); envModel != "" &&
		safeModelID.MatchString(envModel) && redactor.RedactString(envModel) == envModel {
		out.DefaultModel = envModel
	} else if len(ollamaModels) > 0 {
		out.DefaultModel = ollamaModels[0].ID
	}

	out.CheckedAt = time.Now().UTC()
	out.Providers = providers
	return out, nil
}

type ollamaTagsPayload struct {
	Models []struct {
		Name  string `json:"name"`
		Model string `json:"model"`
	} `json:"models"`
}

func ollamaTagsURL(rawHost string) (string, error) {
	host := strings.TrimSpace(rawHost)
	if host == "" {
		host = defaultOllamaHost
	} else if !strings.Contains(host, "://") {
		host = "http://" + host
	}
	u, err := url.Parse(host)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("invalid OLLAMA_HOST")
	}
	if u.Hostname() == "0.0.0.0" {
		if port := u.Port(); port != "" {
			u.Host = net.JoinHostPort("127.0.0.1", port)
		} else {
			u.Host = "127.0.0.1"
		}
	}
	u.User = nil
	u.Path = strings.TrimRight(u.Path, "/") + "/api/tags"
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), nil
}

func probeOllama(ctx context.Context, maxTimeout time.Duration, redactor *agent.Redactor) ([]protocol.RuntimeModel, protocol.RuntimeProviderStatus) {
	rawHost := strings.TrimSpace(os.Getenv("OLLAMA_HOST"))
	status := protocol.RuntimeProviderStatus{Provider: "ollama", Status: "not_ready", Reason: "ollama_unreachable"}
	tagsURL, err := ollamaTagsURL(rawHost)
	if err != nil {
		status.Status, status.Reason = "invalid", "invalid_endpoint"
		return nil, status
	}

	timeout := ollamaProbeTimeout
	if maxTimeout > 0 && maxTimeout < timeout {
		timeout = maxTimeout
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, tagsURL, nil)
	if err != nil {
		status.Status, status.Reason = "invalid", "invalid_endpoint"
		return nil, status
	}
	req.Close = true
	req.Header.Set("Accept", "application/json")

	client := &http.Client{Timeout: timeout}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() == nil && errors.Is(probeCtx.Err(), context.DeadlineExceeded) {
			status.Reason = "timeout"
		}
		return nil, status
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		status.Status, status.Reason = "invalid", "unauthorized"
		return nil, status
	}
	if resp.StatusCode != http.StatusOK {
		status.Reason = "ollama_unreachable"
		return nil, status
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxOllamaTagsBytes+1))
	if err != nil || len(body) > maxOllamaTagsBytes {
		status.Status, status.Reason = "unknown", "invalid_output"
		return nil, status
	}
	var payload ollamaTagsPayload
	if json.Unmarshal(body, &payload) != nil {
		status.Status, status.Reason = "unknown", "invalid_output"
		return nil, status
	}

	seen := make(map[string]bool, len(payload.Models))
	models := make([]protocol.RuntimeModel, 0, len(payload.Models))
	for _, entry := range payload.Models {
		name := strings.TrimSpace(entry.Name)
		if name == "" {
			name = strings.TrimSpace(entry.Model)
		}
		if !validModelToken(name) || redactor.RedactString(name) != name {
			continue
		}
		prov, modelID := splitProviderModel(name, "ollama")
		fullID := prov + "/" + modelID
		if seen[fullID] {
			continue
		}
		seen[fullID] = true
		models = append(models, protocol.RuntimeModel{
			ID: fullID, Provider: prov, ModelID: modelID, Name: modelID, Reasoning: true,
		})
	}

	status.ModelCount = len(models)
	if len(models) == 0 {
		status.Status, status.Reason = "not_ready", "no_models_installed"
		return models, status
	}
	status.Status, status.Reason = "ready", ""
	if rawHost != "" {
		status.AuthType = "env"
	}
	return models, status
}

func validModelToken(s string) bool {
	if s == "" || len(s) > 200 || !utf8.ValidString(s) || strings.HasPrefix(s, "-") {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return false
		}
	}
	return true
}

func splitProviderModel(raw, fallbackProvider string) (string, string) {
	if strings.HasPrefix(raw, "ollama/") {
		return "ollama", strings.TrimPrefix(raw, "ollama/")
	}
	return fallbackProvider, raw
}

// Stream JSONL records and canonical protocol.RunEvent translation.

type streamRecord struct {
	Type         string                `json:"type"`
	Subtype      string                `json:"subtype"`
	ID           string                `json:"id"`
	SessionID    string                `json:"session_id"`
	SessionIDAlt string                `json:"sessionId"`
	Provider     string                `json:"provider"`
	Model        string                `json:"model"`
	Text         *string               `json:"text"`
	Delta        *string               `json:"delta"`
	Data         *string               `json:"data"`
	Thinking     *string               `json:"thinking"`
	Reasoning    *string               `json:"reasoning"`
	Content      json.RawMessage       `json:"content"`
	Message      json.RawMessage       `json:"message"`
	CallID       string                `json:"call_id"`
	CallIDAlt    string                `json:"callId"`
	ToolCallID   string                `json:"tool_call_id"`
	ToolCallAlt  string                `json:"toolCallId"`
	Name         string                `json:"name"`
	ToolName     string                `json:"tool_name"`
	ToolNameAlt  string                `json:"toolName"`
	Tool         string                `json:"tool"`
	Args         json.RawMessage       `json:"args"`
	Arguments    json.RawMessage       `json:"arguments"`
	Input        json.RawMessage       `json:"input"`
	RawInput     json.RawMessage       `json:"rawInput"`
	Result       json.RawMessage       `json:"result"`
	Output       json.RawMessage       `json:"output"`
	Status       string                `json:"status"`
	IsError      *bool                 `json:"is_error"`
	IsErrorAlt   *bool                 `json:"isError"`
	ExitCode     *int                  `json:"exit_code"`
	DurationMs   *int64                `json:"duration_ms"`
	DurationAlt  *int64                `json:"durationMs"`
	Code         string                `json:"code"`
	Error        json.RawMessage       `json:"error"`
	Usage        *usageFields          `json:"usage"`
	ModelUsage   map[string]modelUsage `json:"modelUsage"`
	InputTokens  *int64                `json:"input_tokens"`
	PromptTokens *int64                `json:"prompt_tokens"`
	OutputTokens *int64                `json:"output_tokens"`
	CompTokens   *int64                `json:"completion_tokens"`
	CacheRead    *int64                `json:"cache_read_tokens"`
	CacheReadAlt *int64                `json:"cache_read_input_tokens"`
	CachedTokens *int64                `json:"cached_tokens"`
	CacheWrite   *int64                `json:"cache_write_tokens"`
	CacheWrAlt   *int64                `json:"cache_creation_input_tokens"`
	TotalTokens  *int64                `json:"total_tokens"`
	CostUSD      *float64              `json:"cost_usd"`
	TotalCostUSD *float64              `json:"total_cost_usd"`
	CostAlt      *float64              `json:"costUSD"`
}

type usageFields struct {
	Provider                 string   `json:"provider"`
	Model                    string   `json:"model"`
	InputTokens              *int64   `json:"input_tokens"`
	PromptTokens             *int64   `json:"prompt_tokens"`
	InputAlt                 *int64   `json:"inputTokens"`
	OutputTokens             *int64   `json:"output_tokens"`
	CompletionTokens         *int64   `json:"completion_tokens"`
	OutputAlt                *int64   `json:"outputTokens"`
	CacheReadTokens          *int64   `json:"cache_read_tokens"`
	CacheReadInputTokens     *int64   `json:"cache_read_input_tokens"`
	CachedTokens             *int64   `json:"cached_tokens"`
	CacheReadAlt             *int64   `json:"cacheReadTokens"`
	CacheReadInputAlt        *int64   `json:"cacheReadInputTokens"`
	CacheWriteTokens         *int64   `json:"cache_write_tokens"`
	CacheCreationInputTokens *int64   `json:"cache_creation_input_tokens"`
	CacheWriteAlt            *int64   `json:"cacheWriteTokens"`
	CacheCreationAlt         *int64   `json:"cacheCreationInputTokens"`
	TotalTokens              *int64   `json:"total_tokens"`
	TotalAlt                 *int64   `json:"totalTokens"`
	CostUSD                  *float64 `json:"cost_usd"`
	TotalCostUSD             *float64 `json:"total_cost_usd"`
	CostAlt                  *float64 `json:"costUSD"`
	Cost                     *float64 `json:"cost"`
}

type modelUsage struct {
	Input  int64    `json:"inputTokens"`
	Output int64    `json:"outputTokens"`
	Read   int64    `json:"cacheReadInputTokens"`
	Write  int64    `json:"cacheCreationInputTokens"`
	Cost   *float64 `json:"costUSD"`
}

type parser struct {
	provider        string
	model           string
	textStream      *agent.StreamRedactor
	thinkingStream  *agent.StreamRedactor
	segmentStreamed strings.Builder
	hasStreamedText bool
	lastText        string
	openTools       map[string]bool
	toolSeq         int
	completed       bool
	sawActivity     bool
	failure         string
	errored         string
	emittedUsage    bool
}

func (p *parser) Line(e *cliproc.Emitter, line []byte) {
	var r streamRecord
	if json.Unmarshal(line, &r) != nil {
		return
	}
	if sid := firstNonEmpty(r.SessionID, r.SessionIDAlt); sid != "" {
		e.SessionID(sid)
	}
	if r.Provider != "" {
		p.provider = r.Provider
	}
	if r.Model != "" {
		p.model = r.Model
	}

	switch r.Type {
	case "session", "init", "system":
		if sid := firstNonEmpty(r.SessionID, r.SessionIDAlt, r.ID); sid != "" {
			e.SessionID(sid)
		}
	case "thinking_delta", "reasoning_delta":
		p.sawActivity = true
		p.writeThinkingDelta(e, derefFirst(r.Delta, r.Thinking, r.Reasoning, r.Text, r.Data))
	case "thinking", "reasoning":
		p.sawActivity = true
		if r.Delta != nil {
			p.writeThinkingDelta(e, *r.Delta)
			return
		}
		p.thinkingStream.FlushParts()
		text := derefFirst(r.Thinking, r.Reasoning, r.Text, r.Data)
		if text == "" {
			text = extractPlainContent(r.Content)
		}
		if text != "" {
			e.Event(protocol.EventKindThinking, protocol.Block(text))
		}
	case "text_delta":
		p.sawActivity = true
		p.writeTextDelta(e, derefFirst(r.Delta, r.Text, r.Data))
	case "assistant", "message":
		p.sawActivity = true
		if r.Delta != nil {
			p.writeTextDelta(e, *r.Delta)
			return
		}
		p.flushStreams()
		p.handleAssistantMessage(e, &r)
	case "tool_call", "tool_start":
		p.sawActivity = true
		p.finishSegment()
		p.handleToolStart(e, &r)
	case "tool_update", "tool_call_update":
		p.sawActivity = true
		p.flushStreams()
		p.handleToolUpdate(e, &r)
	case "tool_result", "tool_end":
		p.sawActivity = true
		p.finishSegment()
		p.handleToolEnd(e, &r)
	case "usage":
		p.flushStreams()
		p.emitRecordUsage(e, &r)
	case "end", "result", "done", "turn_end", "turn.completed":
		p.finishSegment()
		p.handleTurnCompletion(e, &r)
	case "error":
		p.flushStreams()
		msg := extractErrorMessage(&r)
		if msg == "" {
			msg = "PraisonAI reported an error"
		}
		p.errored = msg
		e.Event(protocol.EventKindError, protocol.ErrorPayload{Message: msg, Code: extractErrorCode(&r)})
	default:
		if r.Type != "" {
			p.flushStreams()
			e.Event(protocol.EventKindOther, json.RawMessage(line))
		}
	}
}

func (p *parser) writeThinkingDelta(e *cliproc.Emitter, chunk string) {
	clean := strings.ReplaceAll(chunk, "\x00", "")
	p.thinkingStream.WritePart(clean, func(redacted string) {
		e.Event(protocol.EventKindThinking, protocol.Delta(redacted))
	})
}

func (p *parser) writeTextDelta(e *cliproc.Emitter, chunk string) {
	clean := strings.ReplaceAll(chunk, "\x00", "")
	if clean == "" {
		return
	}
	p.hasStreamedText = true
	p.textStream.WritePart(clean, func(redacted string) {
		p.segmentStreamed.WriteString(redacted)
		e.Event(protocol.EventKindMessage, protocol.Delta(redacted))
	})
}

func (p *parser) flushStreams() {
	p.thinkingStream.FlushParts()
	p.textStream.FlushParts()
}

func (p *parser) finishSegment() {
	p.flushStreams()
	if p.hasStreamedText {
		if p.segmentStreamed.Len() > 0 {
			p.lastText = p.segmentStreamed.String()
		}
		p.segmentStreamed.Reset()
		p.hasStreamedText = false
	}
}

func (p *parser) handleAssistantMessage(e *cliproc.Emitter, r *streamRecord) {
	var thinkings, texts []string
	var embeddedTools []embeddedToolCall

	if len(bytes.TrimSpace(r.Message)) > 0 {
		var nested struct {
			Model   string          `json:"model"`
			Content json.RawMessage `json:"content"`
			Text    string          `json:"text"`
			Usage   *usageFields    `json:"usage"`
		}
		var plainMsg string
		if json.Unmarshal(r.Message, &plainMsg) == nil && plainMsg != "" {
			texts = append(texts, plainMsg)
		} else if json.Unmarshal(r.Message, &nested) == nil {
			if nested.Model != "" {
				p.model = nested.Model
			}
			tBlocks, mBlocks, tools := parseContentBlocks(nested.Content)
			thinkings = append(thinkings, tBlocks...)
			texts = append(texts, mBlocks...)
			embeddedTools = append(embeddedTools, tools...)
			if len(texts) == 0 && nested.Text != "" {
				texts = append(texts, nested.Text)
			}
			if nested.Usage != nil && r.Usage == nil {
				r.Usage = nested.Usage
			}
		}
	}

	if len(thinkings) == 0 && len(texts) == 0 && len(embeddedTools) == 0 {
		if r.Thinking != nil && *r.Thinking != "" {
			thinkings = append(thinkings, *r.Thinking)
		}
		if r.Text != nil && *r.Text != "" {
			texts = append(texts, *r.Text)
		} else if len(bytes.TrimSpace(r.Content)) > 0 {
			tBlocks, mBlocks, tools := parseContentBlocks(r.Content)
			thinkings = append(thinkings, tBlocks...)
			texts = append(texts, mBlocks...)
			embeddedTools = append(embeddedTools, tools...)
		} else if r.Data != nil && *r.Data != "" {
			texts = append(texts, *r.Data)
		}
	}

	for _, t := range thinkings {
		if t != "" {
			e.Event(protocol.EventKindThinking, protocol.Block(t))
		}
	}

	joinedText := strings.Join(texts, "")
	if p.hasStreamedText {
		finalSeg := joinedText
		if finalSeg == "" {
			finalSeg = p.segmentStreamed.String()
		}
		var turnTexts []string
		if finalSeg != "" {
			turnTexts = []string{finalSeg}
			p.lastText = finalSeg
		}
		e.Event(protocol.EventKindMessage, protocol.TurnEnd(turnTexts, nil))
		p.segmentStreamed.Reset()
		p.hasStreamedText = false
	} else if joinedText != "" {
		p.lastText = joinedText
		e.Event(protocol.EventKindMessage, protocol.Block(joinedText))
	}

	for _, tc := range embeddedTools {
		callID := p.ensureCallID(tc.ID)
		p.markToolOpen(callID)
		payload := protocol.ToolEventPayload{CallID: callID, Name: tc.Name}
		if len(bytes.TrimSpace(tc.Args)) > 0 {
			payload.Args = normalizeToolArgs(tc.Args)
		}
		e.Event(protocol.EventKindToolStart, payload)
	}

	if r.Usage != nil {
		p.emitUsageFields(e, r.Usage)
	}
}

type embeddedToolCall struct {
	ID   string
	Name string
	Args json.RawMessage
}

func parseContentBlocks(raw json.RawMessage) (thinkings, texts []string, tools []embeddedToolCall) {
	var str string
	if json.Unmarshal(raw, &str) == nil {
		if str != "" {
			return nil, []string{str}, nil
		}
		return nil, nil, nil
	}
	var blocks []struct {
		Type      string          `json:"type"`
		Text      string          `json:"text"`
		Thinking  string          `json:"thinking"`
		Reasoning string          `json:"reasoning"`
		ID        string          `json:"id"`
		CallID    string          `json:"call_id"`
		Name      string          `json:"name"`
		Args      json.RawMessage `json:"args"`
		Arguments json.RawMessage `json:"arguments"`
		Input     json.RawMessage `json:"input"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return nil, nil, nil
	}
	for _, b := range blocks {
		switch b.Type {
		case "thinking", "reasoning":
			val := b.Thinking
			if val == "" {
				val = b.Reasoning
			}
			if val == "" {
				val = b.Text
			}
			if val != "" {
				thinkings = append(thinkings, val)
			}
		case "text":
			if b.Text != "" {
				texts = append(texts, b.Text)
			}
		case "tool_call", "tool_use":
			args := firstRawJSON(b.Args, b.Arguments, b.Input)
			tools = append(tools, embeddedToolCall{ID: firstNonEmpty(b.CallID, b.ID), Name: b.Name, Args: args})
		}
	}
	return thinkings, texts, tools
}

func extractPlainContent(raw json.RawMessage) string {
	_, texts, _ := parseContentBlocks(raw)
	return strings.Join(texts, "")
}

func (p *parser) ensureCallID(candidates ...string) string {
	if id := firstNonEmpty(candidates...); id != "" {
		return id
	}
	p.toolSeq++
	return fmt.Sprintf("call-%d", p.toolSeq)
}

func (p *parser) markToolOpen(id string) {
	if p.openTools == nil {
		p.openTools = make(map[string]bool)
	}
	p.openTools[id] = true
}

func (p *parser) handleToolStart(e *cliproc.Emitter, r *streamRecord) {
	callID := p.ensureCallID(r.CallID, r.CallIDAlt, r.ToolCallID, r.ToolCallAlt, r.ID)
	p.markToolOpen(callID)
	name := firstNonEmpty(r.Name, r.ToolName, r.ToolNameAlt, r.Tool)
	payload := protocol.ToolEventPayload{CallID: callID, Name: name}
	if args := firstRawJSON(r.Args, r.Arguments, r.Input, r.RawInput); len(args) > 0 {
		payload.Args = normalizeToolArgs(args)
	}
	e.Event(protocol.EventKindToolStart, payload)
}

func (p *parser) handleToolUpdate(e *cliproc.Emitter, r *streamRecord) {
	callID := p.ensureCallID(r.CallID, r.CallIDAlt, r.ToolCallID, r.ToolCallAlt, r.ID)
	name := firstNonEmpty(r.Name, r.ToolName, r.ToolNameAlt, r.Tool)
	payload := protocol.ToolEventPayload{CallID: callID, Name: name, Partial: true}
	if out := firstRawJSON(r.Output, r.Result, r.Content); len(out) > 0 {
		payload.Result = protocol.RawJSON(out)
	}
	e.Event(protocol.EventKindToolUpdate, payload)
}

func (p *parser) handleToolEnd(e *cliproc.Emitter, r *streamRecord) {
	callID := p.ensureCallID(r.CallID, r.CallIDAlt, r.ToolCallID, r.ToolCallAlt, r.ID)
	delete(p.openTools, callID)
	name := firstNonEmpty(r.Name, r.ToolName, r.ToolNameAlt, r.Tool)
	isErr := (r.IsError != nil && *r.IsError) || (r.IsErrorAlt != nil && *r.IsErrorAlt) ||
		r.Status == "failed" || r.Status == "error" || (r.ExitCode != nil && *r.ExitCode != 0)
	dur := r.DurationMs
	if dur == nil {
		dur = r.DurationAlt
	}
	payload := protocol.ToolEventPayload{
		CallID:     callID,
		Name:       name,
		IsError:    isErr,
		DurationMs: dur,
	}
	if out := firstRawJSON(r.Result, r.Output, r.Content); len(out) > 0 {
		payload.Result = protocol.RawJSON(out)
		payload.Truncated = protocol.ResultTruncated(out)
	} else {
		payload.Result = protocol.RawJSON("")
	}
	e.Event(protocol.EventKindToolEnd, payload)
}

func normalizeToolArgs(raw json.RawMessage) json.RawMessage {
	var encodedString string
	if json.Unmarshal(raw, &encodedString) == nil {
		trimmed := strings.TrimSpace(encodedString)
		if (strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[")) && json.Valid([]byte(trimmed)) {
			return json.RawMessage(trimmed)
		}
	}
	return protocol.RawJSON(raw)
}

func (p *parser) handleTurnCompletion(e *cliproc.Emitter, r *streamRecord) {
	if len(r.ModelUsage) > 0 || r.Usage != nil || r.InputTokens != nil || r.PromptTokens != nil || r.OutputTokens != nil || r.CompTokens != nil {
		p.emitRecordUsage(e, r)
	}
	if p.lastText == "" {
		var resultText string
		if len(r.Result) > 0 && json.Unmarshal(r.Result, &resultText) == nil && resultText != "" {
			p.lastText = resultText
		} else if r.Text != nil && *r.Text != "" {
			p.lastText = *r.Text
		}
	}
	isErr := (r.IsError != nil && *r.IsError) || (r.IsErrorAlt != nil && *r.IsErrorAlt) ||
		r.Status == "failed" || r.Status == "error" || r.Subtype == "error" ||
		(len(bytes.TrimSpace(r.Error)) > 0 && string(bytes.TrimSpace(r.Error)) != "null")
	if isErr {
		msg := extractErrorMessage(r)
		if msg == "" {
			msg = "PraisonAI turn failed"
		}
		p.failure = msg
		e.Event(protocol.EventKindStatus, protocol.StatusPayload{Phase: protocol.StatusTurnEnd, Subtype: "failed", IsError: true})
		return
	}
	p.completed, p.errored = true, ""
	e.Event(protocol.EventKindStatus, protocol.Status(protocol.StatusTurnEnd))
}

func (p *parser) emitRecordUsage(e *cliproc.Emitter, r *streamRecord) {
	if len(r.ModelUsage) > 0 {
		models := make([]string, 0, len(r.ModelUsage))
		for m := range r.ModelUsage {
			models = append(models, m)
		}
		slices.Sort(models)
		for _, m := range models {
			u := r.ModelUsage[m]
			prov, modelID := p.resolveProviderAndModel("", m)
			e.Usage(buildUsageSnapshot(prov, modelID, u.Input, u.Output, u.Read, u.Write, 0, u.Cost))
		}
		p.emittedUsage = true
		return
	}
	if r.Usage != nil {
		u := *r.Usage
		if u.CostUSD == nil && u.TotalCostUSD == nil && u.CostAlt == nil && u.Cost == nil {
			u.CostUSD = firstFloat(r.CostUSD, r.TotalCostUSD, r.CostAlt)
		}
		p.emitUsageFields(e, &u)
		return
	}
	u := usageFields{
		Provider:        r.Provider,
		Model:           r.Model,
		InputTokens:     firstInt64(r.InputTokens, r.PromptTokens),
		OutputTokens:    firstInt64(r.OutputTokens, r.CompTokens),
		CacheReadTokens:  firstInt64(r.CacheRead, r.CacheReadAlt, r.CachedTokens),
		CacheWriteTokens: firstInt64(r.CacheWrite, r.CacheWrAlt),
		TotalTokens:     r.TotalTokens,
		CostUSD:         firstFloat(r.CostUSD, r.TotalCostUSD, r.CostAlt),
	}
	if u.InputTokens != nil || u.OutputTokens != nil || u.CacheReadTokens != nil || u.CacheWriteTokens != nil || u.TotalTokens != nil || u.CostUSD != nil {
		p.emitUsageFields(e, &u)
	}
}

// CacheRead / CacheWrite field alias helpers on usageFields for top-level records.
func (p *parser) emitUsageFields(e *cliproc.Emitter, u *usageFields) {
	if u == nil {
		return
	}
	input := derefInt64(firstInt64(u.InputTokens, u.PromptTokens, u.InputAlt))
	output := derefInt64(firstInt64(u.OutputTokens, u.CompletionTokens, u.OutputAlt))
	read := derefInt64(firstInt64(u.CacheReadTokens, u.CacheReadInputTokens, u.CachedTokens, u.CacheReadAlt, u.CacheReadInputAlt))
	write := derefInt64(firstInt64(u.CacheWriteTokens, u.CacheCreationInputTokens, u.CacheWriteAlt, u.CacheCreationAlt))
	total := derefInt64(firstInt64(u.TotalTokens, u.TotalAlt))
	cost := firstFloat(u.CostUSD, u.TotalCostUSD, u.CostAlt, u.Cost)
	prov, modelID := p.resolveProviderAndModel(u.Provider, u.Model)
	e.Usage(buildUsageSnapshot(prov, modelID, input, output, read, write, total, cost))
	p.emittedUsage = true
}

func (p *parser) resolveProviderAndModel(rawProv, rawModel string) (string, string) {
	model := strings.TrimSpace(rawModel)
	if model == "" {
		model = p.model
	}
	prov := strings.TrimSpace(rawProv)
	if prefix, rest, ok := strings.Cut(model, "/"); ok && prefix != "" && rest != "" {
		if prov == "" {
			prov = strings.ToLower(prefix)
		}
		model = rest
	}
	if prov == "" {
		prov = p.provider
	}
	if prov == "" {
		prov = "ollama"
	}
	if model == "" {
		model = "default"
	}
	return prov, model
}

func buildUsageSnapshot(provider, model string, input, output, read, write, total int64, cost *float64) protocol.UsageSnapshot {
	input, output, read, write = max(0, input), max(0, output), max(0, read), max(0, write)
	return protocol.UsageSnapshot{
		Provider:         provider,
		Model:            model,
		InputTokens:      input,
		OutputTokens:     output,
		CacheReadTokens:  read,
		CacheWriteTokens: write,
		TotalTokens:      max(total, input+output+read+write),
		CostUSD:          validCost(cost),
	}
}

func validCost(cost *float64) *float64 {
	if cost == nil || *cost < 0 || math.IsNaN(*cost) || math.IsInf(*cost, 0) {
		return nil
	}
	v := *cost
	return &v
}

func extractErrorMessage(r *streamRecord) string {
	if len(bytes.TrimSpace(r.Error)) > 0 {
		var nested struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(r.Error, &nested) == nil && nested.Message != "" {
			return nested.Message
		}
		var str string
		if json.Unmarshal(r.Error, &str) == nil && str != "" {
			return str
		}
	}
	if len(bytes.TrimSpace(r.Message)) > 0 {
		var str string
		if json.Unmarshal(r.Message, &str) == nil && str != "" {
			return str
		}
	}
	if r.Text != nil && *r.Text != "" {
		return *r.Text
	}
	var res string
	if len(r.Result) > 0 && json.Unmarshal(r.Result, &res) == nil && res != "" {
		return res
	}
	return ""
}

func extractErrorCode(r *streamRecord) string {
	if r.Code != "" {
		return r.Code
	}
	if len(bytes.TrimSpace(r.Error)) > 0 {
		var nested struct {
			Code string `json:"code"`
		}
		if json.Unmarshal(r.Error, &nested) == nil {
			return nested.Code
		}
	}
	return ""
}

// Finish flushes any buffered delta text held by the stream redactors.
func (p *parser) Finish(*cliproc.Emitter) {
	p.finishSegment()
}

func (p *parser) Verdict(e *cliproc.Emitter, waitErr error, stderr string) cliproc.Verdict {
	switch {
	case p.failure != "":
		return cliproc.Verdict{Failure: p.failure}
	case p.errored != "":
		return cliproc.Verdict{Failure: p.errored}
	}
	if failure := cliproc.ExitFailure(waitErr, stderr); failure != "" {
		return cliproc.Verdict{Failure: failure}
	}
	if !p.completed {
		if p.sawActivity && len(p.openTools) == 0 {
			if e != nil {
				e.Event(protocol.EventKindStatus, protocol.Status(protocol.StatusTurnEnd))
			}
			return cliproc.Verdict{FinalText: p.lastText}
		}
		return cliproc.Verdict{Failure: "PraisonAI output ended before the turn completed"}
	}
	return cliproc.Verdict{FinalText: p.lastText}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func derefFirst(ptrs ...*string) string {
	for _, p := range ptrs {
		if p != nil && *p != "" {
			return *p
		}
	}
	return ""
}

func firstRawJSON(values ...json.RawMessage) json.RawMessage {
	for _, v := range values {
		trimmed := bytes.TrimSpace(v)
		if len(trimmed) > 0 && string(trimmed) != "null" {
			return trimmed
		}
	}
	return nil
}

func firstInt64(ptrs ...*int64) *int64 {
	for _, p := range ptrs {
		if p != nil {
			return p
		}
	}
	return nil
}

func derefInt64(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

func firstFloat(ptrs ...*float64) *float64 {
	for _, p := range ptrs {
		if p != nil {
			return p
		}
	}
	return nil
}
