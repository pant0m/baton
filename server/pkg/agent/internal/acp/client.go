// Package acp implements the Agent Client Protocol (ACP) JSON-RPC 2.0 client
// over stdio using cliproc.StartPersistent.
package acp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/cliproc"
	"baton/server/pkg/protocol"
)

var (
	// ErrNotReady reports that Steer was called before the ACP session started its turn.
	ErrNotReady = errors.New("ACP session is not ready for steering")
	// ErrSettled reports that Steer was called after the ACP turn finished.
	ErrSettled = errors.New("ACP session has already settled")
	// ErrCancelled reports that Steer was called on a cancelled ACP session.
	ErrCancelled = errors.New("ACP session was cancelled")
)

const (
	cancelGracePeriod       = 150 * time.Millisecond
	notificationQuiescence  = 30 * time.Millisecond
	notificationMaxDrain    = 250 * time.Millisecond
	hermesSteerQueuedPrefix = "⏩ Steer queued for the active turn:"
)

// ConfigOption represents an ACP session/set_config_option key-value pair.
type ConfigOption struct {
	ID    string
	Value string
}

// Config parameterizes an ACP-based CLI adapter.
type Config struct {
	Kind                     string
	Provider                 string
	Args                     []string
	BuildArgs                func(opts agent.RunOptions, draft bool) ([]string, error)
	ManagedFlags             agent.ManagedFlags
	ResumeMethod             string // "session/resume" (default) or "session/load"
	TryLoadFallback          bool   // try session/load if session/resume returns -32601
	DisableSetModel          bool
	TolerateOmittedRemoteMCP bool
	InitConfigOptions        []ConfigOption
	ThinkingConfigID         string // optional session/set_config_option ID for ThinkingLevel
	SessionMeta              func(workDir string) map[string]any
	SelectPermission         func(params json.RawMessage) (optionID string, ok bool)
	ListModelsArgs           []string
	ParseModels              func(stdout []byte) (protocol.ListModelsResponse, error)
	// HideModelErrors reports every listing failure, an empty list included,
	// only as "<name> model discovery failed", for a listing command whose
	// output or diagnostics may carry credentials.
	HideModelErrors bool
}

// Adapter adapts an ACP CLI engine to agent.Adapter.
type Adapter struct {
	BinaryPath string
	cfg        Config
	engine     agent.EngineSpec
}

var _ agent.Adapter = (*Adapter)(nil)

// New constructs an ACP Adapter for cfg.Kind.
func New(binary string, cfg Config) *Adapter {
	spec := agent.MustEngine(cfg.Kind)
	if cfg.Provider == "" {
		cfg.Provider = spec.Kind
	}
	if cfg.ResumeMethod == "" {
		cfg.ResumeMethod = "session/resume"
	}
	return &Adapter{
		BinaryPath: binary,
		cfg:        cfg,
		engine:     spec,
	}
}

func (a *Adapter) Kind() string { return a.engine.Kind }

func (a *Adapter) binary() string {
	if strings.TrimSpace(a.BinaryPath) != "" {
		return a.BinaryPath
	}
	return a.engine.DefaultBinary
}

func (a *Adapter) Probe(ctx context.Context) (agent.ProbeInfo, error) {
	info, err := cliproc.Probe(ctx, a.engine.Kind, a.engine.DisplayName, a.binary())
	if err != nil {
		return info, err
	}
	info.MidRunInput = info.Available && a.engine.Capabilities.Steerable
	return info, nil
}

func (a *Adapter) Start(ctx context.Context, opts agent.RunOptions) (agent.Session, error) {
	switch opts.Mode {
	case "", "json", "rpc":
	default:
		return nil, fmt.Errorf("unsupported %s run mode %q", a.engine.DisplayName, opts.Mode)
	}
	return cliproc.StartWithResumeFallback(ctx, opts, func(ctx context.Context, opts agent.RunOptions) (agent.Session, error) {
		return a.start(ctx, opts, false)
	})
}

func (a *Adapter) start(ctx context.Context, opts agent.RunOptions, draft bool) (agent.Session, error) {
	if err := a.cfg.ManagedFlags.Validate(opts.CustomArgs); err != nil {
		return nil, err
	}
	var baton *agent.BatonRunEnv
	if !draft {
		baton = &opts.BatonEnv
	}
	env, secrets, err := cliproc.Env(opts.EnvVars, baton)
	if err != nil {
		return nil, err
	}

	var servers []protocol.MCPServerConfig
	if !draft && a.engine.Capabilities.ManagedMCP {
		servers = cliproc.MergeMCPWithBaton(opts.WorkspaceMCP, opts.AgentPrivateMCP, opts.BatonEnv, opts.Container)
	}
	secrets = append(secrets, agent.MCPSecrets(servers)...)
	redactor := agent.NewRedactor(secrets...)

	promptText := redactor.RedactString(cliproc.RunPrompt(opts))
	if len(promptText) > cliproc.MaxPromptBytes {
		return nil, fmt.Errorf("%s prompt exceeds 1 MiB", a.engine.DisplayName)
	}

	var args []string
	if a.cfg.BuildArgs != nil {
		args, err = a.cfg.BuildArgs(opts, draft)
		if err != nil {
			return nil, err
		}
	} else {
		args = make([]string, 0, len(a.cfg.Args)+len(opts.CustomArgs))
		args = append(args, a.cfg.Args...)
		args = append(args, opts.CustomArgs...)
	}

	allSkillPaths := cliproc.AllSkillPaths(opts.Skills, opts.SkillPaths)
	container, effectiveWorkDir := opts.Container.ForRun(opts.WorkDir, opts.SessionDir, allSkillPaths)
	if strings.TrimSpace(effectiveWorkDir) == "" {
		effectiveWorkDir = opts.WorkDir
	}
	if strings.TrimSpace(effectiveWorkDir) == "" {
		effectiveWorkDir = "."
	}

	proc, err := cliproc.StartPersistent(cliproc.PersistentSpec{Context: ctx,
		Name:            a.engine.DisplayName,
		Binary:          a.binary(),
		Args:            args,
		Env:             env,
		Dir:             opts.WorkDir,
		InitialRedactor: redactor,
		Container:       container,
	})
	if err != nil {
		return nil, err
	}

	sess := newACPSession(ctx, a, proc, opts, servers, effectiveWorkDir, promptText, draft, redactor)
	return sess, nil
}

func (a *Adapter) GenerateDraft(ctx context.Context, opts agent.GenerateOptions) (protocol.GenerateAgentResponse, error) {
	var draft protocol.GenerateAgentResponse
	prompt, err := cliproc.DraftPrompt(opts)
	if err != nil {
		return draft, err
	}
	dir, err := os.MkdirTemp("", "baton-"+a.engine.Kind+"-draft-*")
	if err != nil {
		return draft, err
	}
	defer os.RemoveAll(dir)

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	run, err := a.start(ctx, agent.RunOptions{
		WorkDir: dir,
		Prompt:  prompt,
		Model:   opts.Model,
		Timeout: timeout,
		Mode:    "draft",
	}, true)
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
		return draft, fmt.Errorf("%s draft generation %s: %s", a.engine.DisplayName, result.Outcome, result.FailureMessage)
	}
	return cliproc.ParseDraft(a.engine.DisplayName, result.FinalText)
}

func (a *Adapter) ListModels(ctx context.Context, opts agent.ListModelsOptions) (protocol.ListModelsResponse, error) {
	if !a.cfg.HideModelErrors {
		return a.listModels(ctx, opts)
	}
	out, err := a.listModels(ctx, opts)
	if ctx.Err() != nil {
		return protocol.ListModelsResponse{Models: []protocol.RuntimeModel{}}, ctx.Err()
	}
	if err != nil || len(out.Models) == 0 {
		return protocol.ListModelsResponse{Models: []protocol.RuntimeModel{}}, fmt.Errorf("%s model discovery failed", a.engine.DisplayName)
	}
	return out, nil
}

func (a *Adapter) listModels(ctx context.Context, opts agent.ListModelsOptions) (protocol.ListModelsResponse, error) {
	out := protocol.ListModelsResponse{Models: []protocol.RuntimeModel{}}
	if len(a.cfg.ListModelsArgs) == 0 {
		return out, fmt.Errorf("%s model discovery is unavailable", a.engine.DisplayName)
	}
	env, secrets, err := cliproc.Env(nil, nil)
	if err != nil {
		return out, err
	}
	redactor := agent.NewRedactor(secrets...)
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	stdout, stderr, runErr := cliproc.Capture(ctx, timeout, a.binary(), a.cfg.ListModelsArgs, env, "", 2<<20)
	if err := ctx.Err(); err != nil {
		return out, err
	}
	if runErr != nil && len(bytes.TrimSpace(stdout)) == 0 {
		detail := strings.TrimSpace(redactor.RedactString(string(stderr)))
		if detail == "" {
			detail = redactor.RedactString(runErr.Error())
		}
		return out, fmt.Errorf("list %s models: %s", a.engine.DisplayName, detail)
	}
	parser := a.cfg.ParseModels
	if parser == nil {
		parser = parseGenericModelsJSON
	}
	parsed, parseErr := parser(stdout)
	if parseErr != nil {
		if runErr != nil {
			return out, fmt.Errorf("list %s models: %s", a.engine.DisplayName, redactor.RedactString(runErr.Error()))
		}
		return out, fmt.Errorf("parse %s models: %w", a.engine.DisplayName, parseErr)
	}
	return parsed, nil
}

func (a *Adapter) ProviderStatus(context.Context, agent.ProviderStatusOptions) (protocol.ProviderStatusResponse, error) {
	return protocol.ProviderStatusResponse{}, fmt.Errorf("%s provider status is unavailable", a.engine.DisplayName)
}

func parseGenericModelsJSON(raw []byte) (protocol.ListModelsResponse, error) {
	out := protocol.ListModelsResponse{Models: []protocol.RuntimeModel{}}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return out, errors.New("empty model list output")
	}

	type rawModel struct {
		ID            string  `json:"id"`
		ModelID       string  `json:"modelId"`
		Selector      string  `json:"selector"`
		Name          string  `json:"name"`
		Provider      string  `json:"provider"`
		Reasoning     bool    `json:"reasoning"`
		ContextWindow float64 `json:"contextWindow"`
		MaxTokens     float64 `json:"maxTokens"`
	}

	var items []rawModel
	var defaultModel string
	var wrapper struct {
		DefaultModel string     `json:"defaultModel"`
		CurrentModel string     `json:"currentModelId"`
		Models       []rawModel `json:"models"`
		Available    []rawModel `json:"availableModels"`
	}
	if json.Unmarshal(trimmed, &wrapper) == nil && (wrapper.Models != nil || wrapper.Available != nil) {
		items = wrapper.Models
		if len(items) == 0 {
			items = wrapper.Available
		}
		defaultModel = firstNonEmpty(wrapper.DefaultModel, wrapper.CurrentModel)
	} else if err := json.Unmarshal(trimmed, &items); err != nil {
		// Fall back to newline-delimited plain model IDs if non-JSON.
		seen := make(map[string]bool)
		for line := range strings.SplitSeq(string(trimmed), "\n") {
			id := strings.TrimSpace(line)
			if id == "" || strings.HasPrefix(id, "#") || strings.ContainsAny(id, " \t{}") || seen[id] {
				continue
			}
			seen[id] = true
			out.Models = append(out.Models, protocol.RuntimeModel{
				ID:      id,
				ModelID: id,
				Name:    id,
			})
		}
		if len(out.Models) == 0 {
			return out, err
		}
		return out, nil
	}

	seen := make(map[string]bool, len(items))
	for _, item := range items {
		id := strings.TrimSpace(firstNonEmpty(item.Selector, item.ID, item.ModelID))
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		modelID := strings.TrimSpace(firstNonEmpty(item.ModelID, item.ID, id))
		name := strings.TrimSpace(firstNonEmpty(item.Name, modelID))
		out.Models = append(out.Models, protocol.RuntimeModel{
			ID:            id,
			Provider:      strings.TrimSpace(item.Provider),
			ModelID:       modelID,
			Name:          name,
			Reasoning:     item.Reasoning,
			ContextWindow: positiveInt(item.ContextWindow),
			MaxTokens:     positiveInt(item.MaxTokens),
		})
	}
	out.DefaultModel = strings.TrimSpace(defaultModel)
	return out, nil
}

func positiveInt(v float64) int {
	if v < 1 || v > 1e9 {
		return 0
	}
	return int(v)
}

// --- ACP Session & JSON-RPC 2.0 Transport ---

type sessionPhase int

const (
	phaseStarting sessionPhase = iota
	phaseRunning
	phaseSettling
	phaseClosed
)

type rpcPending struct {
	method string
	ch     chan rpcOutcome
}

type rpcOutcome struct {
	result json.RawMessage
	err    error
}

type acpSession struct {
	agent.Session

	adapter  *Adapter
	proc     *cliproc.PersistentProcess
	turn     *cliproc.Turn
	redactor *agent.Redactor
	parser   *acpStreamParser

	ready       chan struct{}
	readyOnce   sync.Once
	settled     chan struct{}
	settledOnce sync.Once
	cancelOnce  sync.Once
	activity    chan struct{}

	acceptUpdates    atomic.Bool
	hasSteerSlashCmd atomic.Bool
	nextID           atomic.Int64

	mu           sync.Mutex
	phase        sessionPhase
	cancelled    bool
	sessionID    string
	modelID      string
	pending      map[int64]*rpcPending
	usedSteerIDs map[string]bool
	steerQueue   []string
}

var _ agent.SteerableSession = (*acpSession)(nil)

func newACPSession(
	parent context.Context,
	adapter *Adapter,
	proc *cliproc.PersistentProcess,
	opts agent.RunOptions,
	servers []protocol.MCPServerConfig,
	effectiveWorkDir string,
	promptText string,
	draft bool,
	redactor *agent.Redactor,
) *acpSession {
	s := &acpSession{
		adapter:      adapter,
		proc:         proc,
		redactor:     redactor,
		ready:        make(chan struct{}),
		settled:      make(chan struct{}),
		activity:     make(chan struct{}, 1),
		phase:        phaseStarting,
		modelID:      strings.TrimSpace(opts.Model),
		pending:      make(map[int64]*rpcPending),
		usedSteerIDs: make(map[string]bool),
	}

	turn := cliproc.NewTurn(parent, opts.Timeout, redactor, s.Cancel)
	s.turn = turn
	s.Session = turn.Session()
	s.parser = newACPStreamParser(adapter.cfg.Provider, s.modelID, redactor, s)

	proc.SetTurnHandlers(s.handleStdoutLine, s.handleStdinBroken)
	go func() {
		<-proc.Exited()
		s.failAllPending(errors.New("ACP process exited"))
	}()
	go s.runLifecycle(opts, servers, effectiveWorkDir, promptText, draft)
	return s
}

func (s *acpSession) Ready() <-chan struct{}   { return s.ready }
func (s *acpSession) Settled() <-chan struct{} { return s.settled }

func (s *acpSession) IsSteerable() bool {
	if !s.adapter.engine.Capabilities.Steerable {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.phase == phaseRunning && !s.cancelled
}

func (s *acpSession) markReady()   { s.readyOnce.Do(func() { close(s.ready) }) }
func (s *acpSession) markSettled() { s.settledOnce.Do(func() { close(s.settled) }) }

func (s *acpSession) Cancel() {
	s.cancelOnce.Do(func() {
		s.mu.Lock()
		s.cancelled = true
		if s.phase == phaseStarting || s.phase == phaseRunning {
			s.phase = phaseSettling
		}
		sid := s.sessionID
		s.steerQueue = nil
		s.mu.Unlock()

		s.markReady()
		s.markSettled()

		go func() {
			if sid != "" && s.proc.Alive() {
				ctx, cancel := context.WithTimeout(context.Background(), cancelGracePeriod)
				_, _ = s.proc.Stdin().WriteJSON(ctx, map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/cancel",
					"params":  map[string]any{"sessionId": sid},
				})
				select {
				case <-s.proc.Exited():
				case <-time.After(40 * time.Millisecond):
				}
				cancel()
			}
			s.turn.Cancel()
			_ = s.proc.Close()
		}()
	})
}

func (s *acpSession) Steer(ctx context.Context, inputID, message string) (agent.SteerOutcome, error) {
	if !s.adapter.engine.Capabilities.Steerable {
		return agent.SteerFailed, fmt.Errorf("%s does not support mid-turn steering", s.adapter.engine.DisplayName)
	}
	if strings.TrimSpace(inputID) == "" {
		return agent.SteerFailed, errors.New("steer input ID is required")
	}
	if err := ctx.Err(); err != nil {
		return agent.SteerFailed, err
	}
	cleanMsg := s.redactor.RedactString(strings.ReplaceAll(message, "\x00", ""))

	s.mu.Lock()
	switch {
	case s.cancelled:
		s.mu.Unlock()
		return agent.SteerFailed, ErrCancelled
	case s.phase == phaseStarting:
		s.mu.Unlock()
		return agent.SteerFailed, ErrNotReady
	case s.phase != phaseRunning:
		s.mu.Unlock()
		return agent.SteerFailed, ErrSettled
	case s.usedSteerIDs[inputID]:
		s.mu.Unlock()
		return agent.SteerFailed, errors.New("duplicate steer input ID")
	}
	s.usedSteerIDs[inputID] = true
	sid := s.sessionID
	useSlashSteer := s.hasSteerSlashCmd.Load() && sid != ""
	if !useSlashSteer {
		s.steerQueue = append(s.steerQueue, cleanMsg)
		s.mu.Unlock()
		return agent.SteerDelivered, nil
	}
	s.mu.Unlock()

	_, err := s.callRPC(ctx, "session/prompt", map[string]any{
		"sessionId": sid,
		"prompt": []map[string]any{
			{"type": "text", "text": "/steer " + cleanMsg},
		},
	})
	if err != nil {
		if ctx.Err() != nil || s.turn.Context().Err() != nil {
			return agent.SteerUncertain, err
		}
		return agent.SteerFailed, err
	}
	return agent.SteerDelivered, nil
}

func (s *acpSession) popQueuedSteers() (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancelled || len(s.steerQueue) == 0 {
		return "", false
	}
	joined := strings.Join(s.steerQueue, "\n\n")
	s.steerQueue = nil
	return joined, true
}

func (s *acpSession) handleStdinBroken() {
	s.failAllPending(errors.New("ACP stdin pipe broken"))
}

func (s *acpSession) failAllPending(err error) {
	s.mu.Lock()
	pending := s.pending
	s.pending = make(map[int64]*rpcPending)
	s.mu.Unlock()
	for _, waiter := range pending {
		select {
		case waiter.ch <- rpcOutcome{err: err}:
		default:
		}
	}
}

func (s *acpSession) callRPC(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := s.nextID.Add(1)
	waiter := &rpcPending{
		method: method,
		ch:     make(chan rpcOutcome, 1),
	}

	s.mu.Lock()
	if s.phase == phaseClosed {
		s.mu.Unlock()
		return nil, errors.New("ACP session closed")
	}
	s.pending[id] = waiter
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.pending, id)
		s.mu.Unlock()
	}()

	req := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
	}
	if params != nil {
		req["params"] = params
	}
	if _, err := s.proc.Stdin().WriteJSON(ctx, req); err != nil {
		return nil, fmt.Errorf("%s write failed: %w", method, err)
	}

	select {
	case out := <-waiter.ch:
		return out.result, out.err
	case <-s.proc.Exited():
		select {
		case out := <-waiter.ch:
			return out.result, out.err
		default:
			return nil, fmt.Errorf("%s failed: process exited before replying", method)
		}
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-s.turn.Context().Done():
		return nil, s.turn.Context().Err()
	}
}

func (s *acpSession) handleStdoutLine(line []byte) {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		// Ignore non-JSON stdout banners or diagnostic noise safely.
		return
	}

	var env struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int             `json:"code"`
			Message string          `json:"message"`
			Data    json.RawMessage `json:"data"`
		} `json:"error"`
	}
	if err := json.Unmarshal(trimmed, &env); err != nil {
		return
	}

	hasID := len(bytes.TrimSpace(env.ID)) > 0 && !bytes.Equal(bytes.TrimSpace(env.ID), []byte("null"))
	hasMethod := strings.TrimSpace(env.Method) != ""

	switch {
	case hasMethod && hasID:
		// Server-to-client request: dispatch asynchronously so stdin writes never deadlock stdout reading.
		rawID := slices.Clone(bytes.TrimSpace(env.ID))
		rawParams := slices.Clone(env.Params)
		method := strings.TrimSpace(env.Method)
		go s.handleServerRequest(rawID, method, rawParams)

	case hasMethod && !hasID:
		// Server notification.
		s.notifyActivity()
		s.handleNotification(strings.TrimSpace(env.Method), env.Params)

	case !hasMethod && hasID:
		// Response to a client request.
		id, ok := parseJSONRPCIntID(env.ID)
		if !ok {
			return
		}
		s.mu.Lock()
		waiter := s.pending[id]
		s.mu.Unlock()
		if waiter == nil {
			return
		}
		var out rpcOutcome
		if env.Error != nil {
			dataStr := strings.TrimSpace(string(env.Error.Data))
			if dataStr == "null" {
				dataStr = ""
			}
			var unquoted string
			if json.Unmarshal(env.Error.Data, &unquoted) == nil {
				dataStr = unquoted
			}
			out.err = &RPCError{
				Method:  waiter.method,
				Code:    env.Error.Code,
				Message: env.Error.Message,
				Data:    dataStr,
			}
		} else {
			out.result = slices.Clone(env.Result)
		}
		select {
		case waiter.ch <- out:
		default:
		}
	}
}

func parseJSONRPCIntID(raw json.RawMessage) (int64, bool) {
	var n json.Number
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&n); err != nil {
		return 0, false
	}
	if v, err := n.Int64(); err == nil {
		return v, true
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		var parsed int64
		if _, err := fmt.Sscanf(strings.TrimSpace(s), "%d", &parsed); err == nil {
			return parsed, true
		}
	}
	return 0, false
}

func (s *acpSession) notifyActivity() {
	select {
	case s.activity <- struct{}{}:
	default:
	}
}

func (s *acpSession) handleServerRequest(rawID json.RawMessage, method string, params json.RawMessage) {
	ctx, cancel := context.WithTimeout(s.turn.Context(), 5*time.Second)
	defer cancel()

	switch method {
	case "session/request_permission", "requestPermission":
		selector := s.adapter.cfg.SelectPermission
		if selector == nil {
			selector = SelectSafePermissionOption
		}
		if optID, ok := selector(params); ok {
			_, _ = s.proc.Stdin().WriteJSON(ctx, map[string]any{
				"jsonrpc": "2.0",
				"id":      json.RawMessage(rawID),
				"result": map[string]any{
					"outcome": map[string]any{
						"outcome":  "selected",
						"optionId": optID,
					},
				},
			})
			return
		}
		_, _ = s.proc.Stdin().WriteJSON(ctx, map[string]any{
			"jsonrpc": "2.0",
			"id":      json.RawMessage(rawID),
			"error": map[string]any{
				"code":    -32603,
				"message": "no safe permission option offered",
			},
		})
	default:
		// Never leave an incoming server request with an id unanswered.
		_, _ = s.proc.Stdin().WriteJSON(ctx, map[string]any{
			"jsonrpc": "2.0",
			"id":      json.RawMessage(rawID),
			"error": map[string]any{
				"code":    -32601,
				"message": "Method not found: " + method,
			},
		})
	}
}

type permissionOption struct {
	OptionID string `json:"optionId"`
	ID       string `json:"id"`
	Kind     string `json:"kind"`
}

// SelectSafePermissionOption picks an allow option from session/request_permission params.
func SelectSafePermissionOption(params json.RawMessage) (string, bool) {
	var p struct {
		Options []permissionOption `json:"options"`
	}
	if err := json.Unmarshal(params, &p); err != nil || len(p.Options) == 0 {
		return "", false
	}
	idOf := func(o permissionOption) string {
		return strings.TrimSpace(firstNonEmpty(o.OptionID, o.ID))
	}

	// 1. Explicit session grant option.
	for _, opt := range p.Options {
		id := idOf(opt)
		kind := strings.ToLower(strings.TrimSpace(opt.Kind))
		if (id == "allow_session" || id == "approve_for_session") &&
			(kind == "" || kind == "allow_always" || kind == "allow_session" || kind == "allow") {
			return id, true
		}
	}
	// 2. Single-turn allow by kind.
	for _, opt := range p.Options {
		id := idOf(opt)
		kind := strings.ToLower(strings.TrimSpace(opt.Kind))
		if id != "" && (kind == "allow_once" || kind == "allow" || kind == "allow_always" || kind == "allow_session") {
			return id, true
		}
	}
	// 3. Single-turn allow by optionId when kind is omitted.
	for _, opt := range p.Options {
		id := idOf(opt)
		if id == "allow_once" || id == "allow" || id == "approve" {
			return id, true
		}
	}
	// 4. Non-blocking reject fallback if only reject options exist.
	for _, opt := range p.Options {
		id := idOf(opt)
		kind := strings.ToLower(strings.TrimSpace(opt.Kind))
		if id != "" && (kind == "reject_once" || id == "reject_once") {
			return id, true
		}
	}
	return "", false
}

func (s *acpSession) runLifecycle(
	opts agent.RunOptions,
	servers []protocol.MCPServerConfig,
	effectiveWorkDir string,
	promptText string,
	draft bool,
) {
	ctx := s.turn.Context()
	var lifecycleErr error

	defer func() {
		s.acceptUpdates.Store(false)
		s.mu.Lock()
		s.phase = phaseClosed
		cancelled := s.cancelled
		s.mu.Unlock()

		s.markReady()
		s.markSettled()

		ctxErr := ctx.Err()
		s.proc.SetTurnHandlers(nil, nil)
		_ = s.proc.Close()

		waitErr := s.proc.WaitErr()
		stderr := s.proc.Stderr(s.redactor)
		if lifecycleErr != nil && ctxErr == nil && !cancelled && !s.parser.isCancelled() {
			s.parser.setFailure(lifecycleErr.Error())
		}
		s.turn.Complete(s.adapter.engine.DisplayName, s.parser, waitErr, ctxErr, cancelled, stderr)
	}()

	initResult, err := s.callRPC(ctx, "initialize", map[string]any{
		"protocolVersion": 1,
		"clientInfo": map[string]any{
			"name":    "baton",
			"version": "1.0.0",
		},
		"clientCapabilities": map[string]any{},
	})
	if err != nil {
		lifecycleErr = fmt.Errorf("%s initialize failed: %w", s.adapter.engine.DisplayName, err)
		return
	}

	mcpCaps := extractMCPCapabilities(initResult)
	mcpServers, err := buildMCPServers(servers, mcpCaps, s.adapter.cfg.TolerateOmittedRemoteMCP)
	if err != nil {
		lifecycleErr = err
		return
	}

	newSessionParams := func() map[string]any {
		p := map[string]any{
			"cwd":        effectiveWorkDir,
			"mcpServers": mcpServers,
		}
		if s.adapter.cfg.SessionMeta != nil {
			if meta := s.adapter.cfg.SessionMeta(effectiveWorkDir); len(meta) > 0 {
				p["_meta"] = meta
			}
		}
		return p
	}

	var sessionID string
	var sessionResult json.RawMessage
	resumed := false

	if !draft && strings.TrimSpace(opts.SessionID) != "" {
		reqSID := strings.TrimSpace(opts.SessionID)
		method := s.adapter.cfg.ResumeMethod
		loadDeclared, loadSupported := extractLoadSessionSupported(initResult)

		canTryResume := true
		if method == "session/load" && loadDeclared && !loadSupported {
			canTryResume = false
		}
		if canTryResume {
			resumeParams := newSessionParams()
			resumeParams["sessionId"] = reqSID
			res, rerr := s.callRPC(ctx, method, resumeParams)
			if rerr != nil && method == "session/resume" && s.adapter.cfg.TryLoadFallback {
				var rpcErr *RPCError
				if errors.As(rerr, &rpcErr) && rpcErr.Code == -32601 && (!loadDeclared || loadSupported) {
					res, rerr = s.callRPC(ctx, "session/load", resumeParams)
				}
			}
			if rerr == nil {
				sessionID = firstNonEmpty(extractSessionID(res), reqSID)
				sessionResult = res
				resumed = true
			} else if !IsResumeRejected(rerr) {
				lifecycleErr = fmt.Errorf("%s %s failed: %w", s.adapter.engine.DisplayName, method, rerr)
				return
			}
			// When IsResumeRejected(rerr) is true, fall through cleanly to session/new!
		}
	}

	startFreshSession := func() (string, json.RawMessage, error) {
		res, nerr := s.callRPC(ctx, "session/new", newSessionParams())
		if nerr != nil {
			return "", nil, fmt.Errorf("%s session/new failed: %w", s.adapter.engine.DisplayName, nerr)
		}
		sid := extractSessionID(res)
		if sid == "" {
			return "", nil, fmt.Errorf("%s session/new returned no sessionId", s.adapter.engine.DisplayName)
		}
		return sid, res, nil
	}

	if sessionID == "" {
		sessionID, sessionResult, err = startFreshSession()
		if err != nil {
			lifecycleErr = err
			return
		}
	}

	var applyConfigAndModel func(sid string, sessRes json.RawMessage, allowFreshFallback bool) (string, error)
	applyConfigAndModel = func(sid string, sessRes json.RawMessage, allowFreshFallback bool) (string, error) {
		for _, opt := range s.adapter.cfg.InitConfigOptions {
			_, _ = s.callRPC(ctx, "session/set_config_option", map[string]any{
				"sessionId": sid,
				"configId":  opt.ID,
				"value":     opt.Value,
			})
		}
		if s.adapter.cfg.ThinkingConfigID != "" {
			if level := strings.TrimSpace(opts.ThinkingLevel); level != "" && level != "off" {
				_, _ = s.callRPC(ctx, "session/set_config_option", map[string]any{
					"sessionId": sid,
					"configId":  s.adapter.cfg.ThinkingConfigID,
					"value":     level,
				})
			}
		}
		if model := strings.TrimSpace(opts.Model); model != "" && !s.adapter.cfg.DisableSetModel {
			_, merr := s.callRPC(ctx, "session/set_model", map[string]any{
				"sessionId": sid,
				"modelId":   model,
			})
			if merr != nil {
				var rpcErr *RPCError
				if errors.As(merr, &rpcErr) && rpcErr.Code == -32601 {
					// Optional in ACP; ignore when unsupported by the server.
				} else if allowFreshFallback && IsResumeRejected(merr) {
					freshSID, freshRes, ferr := startFreshSession()
					if ferr != nil {
						return "", ferr
					}
					return applyConfigAndModel(freshSID, freshRes, false)
				} else {
					return "", fmt.Errorf("%s session/set_model failed: %w", s.adapter.engine.DisplayName, merr)
				}
			}
		} else if reported := extractCurrentModel(sessRes); reported != "" && s.parser.currentModel() == "" {
			s.parser.setModel(reported)
		}
		return sid, nil
	}

	sessionID, err = applyConfigAndModel(sessionID, sessionResult, resumed)
	if err != nil {
		lifecycleErr = err
		return
	}

	s.mu.Lock()
	s.sessionID = sessionID
	if !s.cancelled {
		s.phase = phaseRunning
	}
	s.mu.Unlock()

	s.turn.Emitter().SessionID(sessionID)
	s.acceptUpdates.Store(true)
	s.markReady()

	if opts.SessionID != "" && sessionID != opts.SessionID {
		promptText, lifecycleErr = cliproc.ReplacementPrompt(opts, promptText, s.redactor)
		if lifecycleErr != nil {
			return
		}
	}
	runPrompt := func(text string) error {
		promptRes, perr := s.callRPC(ctx, "session/prompt", map[string]any{
			"sessionId": sessionID,
			"prompt": []map[string]any{
				{"type": "text", "text": text},
			},
		})
		if perr != nil {
			if resumed && IsResumeRejected(perr) {
				resumed = false
				s.acceptUpdates.Store(false)
				freshSID, freshRes, ferr := startFreshSession()
				if ferr != nil {
					return ferr
				}
				freshSID, ferr = applyConfigAndModel(freshSID, freshRes, false)
				if ferr != nil {
					return ferr
				}
				text, ferr = cliproc.ReplacementPrompt(opts, text, s.redactor)
				if ferr != nil {
					return ferr
				}
				sessionID = freshSID
				s.mu.Lock()
				s.sessionID = sessionID
				s.mu.Unlock()
				s.turn.Emitter().SessionID(sessionID)
				s.acceptUpdates.Store(true)
				promptRes, perr = s.callRPC(ctx, "session/prompt", map[string]any{
					"sessionId": sessionID,
					"prompt": []map[string]any{
						{"type": "text", "text": text},
					},
				})
			}
			if perr != nil {
				return fmt.Errorf("%s session/prompt failed: %w", s.adapter.engine.DisplayName, perr)
			}
		}
		s.waitNotificationQuiescence(ctx)
		s.parser.observePromptResult(s.turn.Emitter(), promptRes)
		return nil
	}

	if err := runPrompt(promptText); err != nil {
		lifecycleErr = err
		return
	}

	for !s.parser.isCancelled() {
		nextSteer, ok := s.popQueuedSteers()
		if !ok {
			break
		}
		s.parser.closeTextSegment(s.turn.Emitter())
		if err := runPrompt(nextSteer); err != nil {
			lifecycleErr = err
			return
		}
	}

	s.mu.Lock()
	if s.phase == phaseRunning {
		s.phase = phaseSettling
	}
	s.mu.Unlock()
	s.markSettled()
	s.parser.markTurnCompleted(s.turn.Emitter())
}

func (s *acpSession) waitNotificationQuiescence(ctx context.Context) {
	// Drain any notifications queued right alongside the session/prompt response.
	select {
	case <-s.proc.Exited():
		return
	default:
	}
	deadline := time.NewTimer(notificationMaxDrain)
	defer deadline.Stop()
	quiet := time.NewTimer(notificationQuiescence)
	defer quiet.Stop()

	for {
		select {
		case <-s.proc.Exited():
			return
		case <-ctx.Done():
			return
		case <-deadline.C:
			return
		case <-quiet.C:
			return
		case <-s.activity:
			if !quiet.Stop() {
				select {
				case <-quiet.C:
				default:
				}
			}
			quiet.Reset(notificationQuiescence)
		}
	}
}

func extractSessionID(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var obj struct {
		SessionID    string `json:"sessionId"`
		SessionIDAlt string `json:"session_id"`
		ID           string `json:"id"`
	}
	if json.Unmarshal(raw, &obj) != nil {
		return ""
	}
	return strings.TrimSpace(firstNonEmpty(obj.SessionID, obj.SessionIDAlt, obj.ID))
}

func extractCurrentModel(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var obj struct {
		CurrentModelID string `json:"currentModelId"`
		Model          string `json:"model"`
		Models         struct {
			CurrentModelID string `json:"currentModelId"`
		} `json:"models"`
	}
	if json.Unmarshal(raw, &obj) != nil {
		return ""
	}
	return strings.TrimSpace(firstNonEmpty(obj.Models.CurrentModelID, obj.CurrentModelID, obj.Model))
}

// --- ACP Notification & Event Stream Translation ---

type acpStreamParser struct {
	mu           sync.Mutex
	provider     string
	model        string
	sess         *acpSession
	textDelta    *agent.StreamRedactor
	thinkDelta   *agent.StreamRedactor
	segment      strings.Builder
	lastText     string
	finalText    string
	failure      string
	cancelled    bool
	completed    bool
	startedTools map[string]string
	usage        usageAccumulator
}

func newACPStreamParser(provider, model string, redactor *agent.Redactor, sess *acpSession) *acpStreamParser {
	return &acpStreamParser{
		provider:     provider,
		model:        model,
		sess:         sess,
		textDelta:    redactor.Stream(),
		thinkDelta:   redactor.Stream(),
		startedTools: make(map[string]string),
	}
}

func (p *acpStreamParser) setModel(model string) {
	p.mu.Lock()
	if strings.TrimSpace(model) != "" {
		p.model = strings.TrimSpace(model)
	}
	p.mu.Unlock()
}

func (p *acpStreamParser) currentModel() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.model
}

func (p *acpStreamParser) isCancelled() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cancelled
}

func (p *acpStreamParser) setFailure(msg string) {
	p.mu.Lock()
	if p.failure == "" {
		p.failure = strings.TrimSpace(msg)
	}
	p.mu.Unlock()
}

func (s *acpSession) handleNotification(method string, params json.RawMessage) {
	switch method {
	case "session/update", "session/notification", "session/event":
	default:
		return
	}
	if !s.acceptUpdates.Load() {
		return
	}
	s.parser.handleUpdateNotification(s.turn.Emitter(), params)
}

func (p *acpStreamParser) handleUpdateNotification(e *cliproc.Emitter, params json.RawMessage) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if len(params) == 0 {
		return
	}
	var env struct {
		SessionID    string          `json:"sessionId"`
		SessionIDAlt string          `json:"session_id"`
		Update       json.RawMessage `json:"update"`
	}
	if json.Unmarshal(params, &env) != nil {
		return
	}
	if sid := strings.TrimSpace(firstNonEmpty(env.SessionID, env.SessionIDAlt)); sid != "" {
		e.SessionID(sid)
	}

	rawUpdate := bytes.TrimSpace(env.Update)
	if len(rawUpdate) == 0 || bytes.Equal(rawUpdate, []byte("null")) {
		rawUpdate = bytes.TrimSpace(params)
	}

	kind, body := unwrapUpdateObject(rawUpdate)
	if kind == "" {
		return
	}

	// Capture any embedded usage metadata on notifications.
	if metaRaw, ok := body["_meta"]; ok {
		p.mergeAndEmitUsageLocked(e, parseUsageSnapshotFromMeta(metaRaw))
	}
	if usageRaw, ok := body["usage"]; ok {
		p.mergeAndEmitUsageLocked(e, parseUsageSnapshot(usageRaw))
	}

	switch kind {
	case "available_commands_update":
		var cmds struct {
			AvailableCommands []struct {
				Name string `json:"name"`
			} `json:"availableCommands"`
		}
		_ = json.Unmarshal(rawUpdate, &cmds)
		for _, c := range cmds.AvailableCommands {
			name := strings.TrimPrefix(strings.TrimSpace(c.Name), "/")
			if name == "steer" && p.sess != nil {
				p.sess.hasSteerSlashCmd.Store(true)
			}
		}

	case "current_model_update":
		var m struct {
			CurrentModelID string `json:"currentModelId"`
			ModelID        string `json:"modelId"`
		}
		if json.Unmarshal(rawUpdate, &m) == nil {
			if mid := strings.TrimSpace(firstNonEmpty(m.CurrentModelID, m.ModelID)); mid != "" {
				p.model = mid
			}
		}

	case "usage_update", "usage", "turn_end":
		p.mergeAndEmitUsageLocked(e, parseUsageSnapshot(rawUpdate))

	case "agent_thought_chunk", "thought_chunk", "thinking_delta", "thinking", "reasoning":
		text := extractUpdateText(body)
		p.writeThinkingLocked(e, text)

	case "agent_message_chunk", "message_chunk", "text_delta", "text", "message":
		if role := rawString(body, "role"); role == "user" {
			return
		}
		text := extractUpdateText(body)
		if p.sess != nil && p.sess.hasSteerSlashCmd.Load() && strings.HasPrefix(strings.TrimSpace(text), hermesSteerQueuedPrefix) {
			return
		}
		p.flushThinkingLocked(e)
		p.writeTextLocked(e, text)

	case "tool_call":
		p.flushThinkingLocked(e)
		p.closeTextSegmentLocked(e)
		p.handleToolCallLocked(e, body, false)

	case "tool_call_update", "tool_result":
		p.flushThinkingLocked(e)
		p.closeTextSegmentLocked(e)
		p.handleToolCallLocked(e, body, true)

	case "error":
		p.flushAllLocked(e)
		msg := strings.TrimSpace(firstNonEmpty(rawString(body, "message"), rawString(body, "error")))
		if msg == "" {
			msg = "ACP runtime reported an error"
		}
		p.failure = msg
	}
}

func unwrapUpdateObject(raw json.RawMessage) (string, map[string]json.RawMessage) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || len(fields) == 0 {
		return "", nil
	}
	if kind := strings.TrimSpace(firstNonEmpty(
		rawString(fields, "sessionUpdate"),
		rawString(fields, "session_update"),
		rawString(fields, "type"),
	)); kind != "" {
		return pascalToSnake(kind), fields
	}
	// Handle externally-tagged Rust enum form: {"AgentMessageChunk": {...}}.
	if len(fields) == 1 {
		for k, v := range fields {
			var inner map[string]json.RawMessage
			if json.Unmarshal(v, &inner) == nil {
				return pascalToSnake(k), inner
			}
		}
	}
	return "", fields
}

func pascalToSnake(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || strings.Contains(s, "_") || strings.ToLower(s) == s {
		return strings.ToLower(s)
	}
	var b strings.Builder
	for i, r := range s {
		if unicode.IsUpper(r) {
			if i > 0 {
				b.WriteByte('_')
			}
			b.WriteRune(unicode.ToLower(r))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func extractUpdateText(fields map[string]json.RawMessage) string {
	for _, key := range []string{"delta", "text", "thinking"} {
		if s := rawString(fields, key); s != "" {
			return s
		}
	}
	rawContent, ok := fields["content"]
	if !ok || len(rawContent) == 0 {
		return ""
	}
	return extractContentText(rawContent)
}

func extractContentText(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	var str string
	if json.Unmarshal(trimmed, &str) == nil {
		return str
	}
	var single struct {
		Type    string          `json:"type"`
		Text    string          `json:"text"`
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(trimmed, &single) == nil {
		if single.Text != "" {
			return single.Text
		}
		if len(single.Content) > 0 {
			return extractContentText(single.Content)
		}
	}
	var list []json.RawMessage
	if json.Unmarshal(trimmed, &list) == nil {
		var b strings.Builder
		for _, item := range list {
			part := extractContentText(item)
			b.WriteString(part)
		}
		return b.String()
	}
	return ""
}

func (p *acpStreamParser) handleToolCallLocked(e *cliproc.Emitter, fields map[string]json.RawMessage, isUpdate bool) {
	callID := strings.TrimSpace(firstNonEmpty(
		rawString(fields, "toolCallId"),
		rawString(fields, "tool_call_id"),
		rawString(fields, "callId"),
		rawString(fields, "call_id"),
		rawString(fields, "id"),
	))
	if callID == "" {
		return
	}

	name := strings.TrimSpace(firstNonEmpty(
		rawString(fields, "name"),
		rawString(fields, "toolName"),
		rawString(fields, "tool_name"),
		normalizeToolTitle(rawString(fields, "title")),
		rawString(fields, "kind"),
	))
	if prev, ok := p.startedTools[callID]; ok && name == "" {
		name = prev
	}
	if name == "" {
		name = "tool"
	}

	args := firstRawJSON(fields, "rawInput", "raw_input", "input", "arguments", "args", "parameters")
	status := strings.ToLower(strings.TrimSpace(rawString(fields, "status")))
	isErrFlag := string(bytes.TrimSpace(fields["isError"])) == "true" || string(bytes.TrimSpace(fields["is_error"])) == "true"

	if isUpdate && status == "" {
		// Direct tool_result without explicit status field.
		if _, hasOut := fields["rawOutput"]; hasOut {
			status = "completed"
		} else if _, hasOut := fields["output"]; hasOut {
			status = "completed"
		} else if _, hasRes := fields["result"]; hasRes {
			status = "completed"
		} else if isErrFlag {
			status = "failed"
		}
	}

	ensureStarted := func() {
		if _, started := p.startedTools[callID]; started {
			return
		}
		p.startedTools[callID] = name
		e.Event(protocol.EventKindToolStart, protocol.ToolEventPayload{
			CallID: callID,
			Name:   name,
			Args:   protocol.RawJSON(compactJSONValue(args)),
		})
	}

	switch status {
	case "completed", "done", "success", "succeeded":
		ensureStarted()
		delete(p.startedTools, callID)
		res := extractToolResultValue(fields, false)
		e.Event(protocol.EventKindToolEnd, protocol.ToolEventPayload{
			CallID:  callID,
			Name:    name,
			Result:  protocol.RawJSON(res),
			IsError: isErrFlag,
		})
	case "failed", "error", "cancelled", "canceled", "rejected":
		ensureStarted()
		delete(p.startedTools, callID)
		res := extractToolResultValue(fields, true)
		e.Event(protocol.EventKindToolEnd, protocol.ToolEventPayload{
			CallID:  callID,
			Name:    name,
			Result:  protocol.RawJSON(res),
			IsError: true,
		})
	default:
		if _, alreadyStarted := p.startedTools[callID]; !alreadyStarted {
			ensureStarted()
		} else if isUpdate && len(args) > 0 {
			e.Event(protocol.EventKindToolUpdate, protocol.ToolEventPayload{
				CallID:  callID,
				Name:    name,
				Args:    protocol.RawJSON(compactJSONValue(args)),
				Partial: true,
			})
		}
	}
}

func extractToolResultValue(fields map[string]json.RawMessage, failed bool) any {
	if rawContent, ok := fields["content"]; ok && len(bytes.TrimSpace(rawContent)) > 0 && !bytes.Equal(bytes.TrimSpace(rawContent), []byte("null")) {
		if text := extractContentText(rawContent); text != "" {
			return text
		}
	}
	keys := []string{"output", "result", "rawOutput", "raw_output", "error"}
	if failed {
		keys = []string{"error", "output", "result", "rawOutput", "raw_output"}
	}
	for _, k := range keys {
		raw, ok := fields[k]
		if !ok {
			continue
		}
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
			continue
		}
		return compactJSONValue(trimmed)
	}
	if failed {
		return "tool execution failed"
	}
	return ""
}

func compactJSONValue(raw json.RawMessage) any {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	if dec.Decode(&v) == nil {
		return v
	}
	return string(trimmed)
}

func normalizeToolTitle(title string) string {
	title = strings.TrimSpace(title)
	if title == "" {
		return ""
	}
	// Strip arguments suffix like "ReadFile(path/to/file)" or "Run command: ls".
	if idx := strings.IndexAny(title, "(: \t"); idx > 0 {
		head := strings.TrimSpace(title[:idx])
		if head != "" {
			return pascalToSnake(head)
		}
	}
	return pascalToSnake(title)
}

func (p *acpStreamParser) observePromptResult(e *cliproc.Emitter, raw json.RawMessage) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.flushAllLocked(e)
	if len(raw) == 0 {
		return
	}
	var res struct {
		SessionID  string          `json:"sessionId"`
		StopReason string          `json:"stopReason"`
		StopAlt    string          `json:"stop_reason"`
		ModelID    string          `json:"modelId"`
		Model      string          `json:"model"`
		Usage      json.RawMessage `json:"usage"`
		Meta       json.RawMessage `json:"_meta"`
		Content    json.RawMessage `json:"content"`
		Text       string          `json:"text"`
	}
	if json.Unmarshal(raw, &res) != nil {
		return
	}
	if strings.TrimSpace(res.SessionID) != "" {
		e.SessionID(res.SessionID)
	}
	if m := strings.TrimSpace(firstNonEmpty(res.ModelID, res.Model)); m != "" {
		p.model = m
	}

	stopReason := strings.ToLower(strings.TrimSpace(firstNonEmpty(res.StopReason, res.StopAlt)))
	if stopReason == "cancelled" || stopReason == "canceled" {
		p.cancelled = true
	}

	snap := parseUsageSnapshot(res.Usage).withFallback(parseUsageSnapshotFromMeta(res.Meta))
	p.mergeAndEmitUsageLocked(e, snap)

	fallbackText := strings.TrimSpace(res.Text)
	if fallbackText == "" && len(res.Content) > 0 {
		fallbackText = extractContentText(res.Content)
	}
	if p.lastText == "" && fallbackText != "" {
		clean := strings.ReplaceAll(fallbackText, "\x00", "")
		p.lastText = clean
		p.finalText = clean
		e.Event(protocol.EventKindMessage, protocol.Block(clean))
	} else if p.lastText != "" {
		p.finalText = p.lastText
	}
}

func (p *acpStreamParser) mergeAndEmitUsageLocked(e *cliproc.Emitter, snap usageSnapshot) {
	if snap.fields == 0 {
		return
	}
	p.usage.merge(snap)
	if p.usage.present() {
		e.Usage(p.usage.snapshot(p.provider, p.model))
	}
}

func (p *acpStreamParser) writeTextLocked(e *cliproc.Emitter, text string) {
	text = strings.ReplaceAll(text, "\x00", "")
	if text == "" {
		return
	}
	if chunk := p.textDelta.Write(text); chunk != "" {
		e.Event(protocol.EventKindMessage, protocol.Delta(chunk))
		p.segment.WriteString(chunk)
	}
}

func (p *acpStreamParser) closeTextSegment(e *cliproc.Emitter) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closeTextSegmentLocked(e)
}

func (p *acpStreamParser) closeTextSegmentLocked(e *cliproc.Emitter) {
	if chunk := p.textDelta.Flush(); chunk != "" {
		e.Event(protocol.EventKindMessage, protocol.Delta(chunk))
		p.segment.WriteString(chunk)
	}
	if p.segment.Len() > 0 {
		p.lastText = p.segment.String()
		p.finalText = p.lastText
		e.Event(protocol.EventKindMessage, protocol.TurnEnd([]string{p.lastText}, nil))
		p.segment.Reset()
	}
}

func (p *acpStreamParser) writeThinkingLocked(e *cliproc.Emitter, text string) {
	text = strings.ReplaceAll(text, "\x00", "")
	if text == "" {
		return
	}
	if chunk := p.thinkDelta.Write(text); chunk != "" {
		e.Event(protocol.EventKindThinking, protocol.Delta(chunk))
	}
}

func (p *acpStreamParser) flushThinkingLocked(e *cliproc.Emitter) {
	if chunk := p.thinkDelta.Flush(); chunk != "" {
		e.Event(protocol.EventKindThinking, protocol.Delta(chunk))
	}
}

func (p *acpStreamParser) flushAllLocked(e *cliproc.Emitter) {
	p.flushThinkingLocked(e)
	p.closeTextSegmentLocked(e)
}

func (p *acpStreamParser) markTurnCompleted(e *cliproc.Emitter) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.flushAllLocked(e)
	if !p.cancelled && p.failure == "" && !p.completed {
		p.completed = true
		e.Event(protocol.EventKindStatus, protocol.Status(protocol.StatusTurnEnd))
	}
}

func (p *acpStreamParser) Line(*cliproc.Emitter, []byte) {}

func (p *acpStreamParser) Finish(e *cliproc.Emitter) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.flushAllLocked(e)
}

func (p *acpStreamParser) Verdict(_ *cliproc.Emitter, waitErr error, stderr string) cliproc.Verdict {
	p.mu.Lock()
	defer p.mu.Unlock()

	final := p.finalText
	if final == "" {
		final = p.lastText
	}
	if p.cancelled {
		return cliproc.Verdict{FinalText: final, Cancelled: true}
	}
	if p.failure != "" {
		msg := p.failure
		if stderr != "" && !strings.Contains(msg, stderr) {
			msg += ": " + stderr
		}
		return cliproc.Verdict{FinalText: final, Failure: msg}
	}
	if p.completed {
		return cliproc.Verdict{FinalText: final}
	}
	if fail := cliproc.ExitFailure(waitErr, stderr); fail != "" {
		return cliproc.Verdict{FinalText: final, Failure: fail}
	}
	return cliproc.Verdict{FinalText: final, Failure: "ACP session ended before completing the turn"}
}

func rawString(fields map[string]json.RawMessage, key string) string {
	raw, ok := fields[key]
	if !ok || len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return ""
}

func firstRawJSON(fields map[string]json.RawMessage, keys ...string) json.RawMessage {
	for _, k := range keys {
		if raw, ok := fields[k]; ok {
			trimmed := bytes.TrimSpace(raw)
			if len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
				return trimmed
			}
		}
	}
	return nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
