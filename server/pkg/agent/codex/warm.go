package codex

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/cliproc"
	"baton/server/pkg/agent/runenv"
	"baton/server/pkg/agent/warmpool"
	"baton/server/pkg/protocol"
)

const (
	warmKeyPrefix              = "codex:"
	appServerProbeTimeout      = 3 * time.Second
	codexInterruptGraceTimeout = 300 * time.Millisecond
	codexSteerTimeout          = 8 * time.Second
	codexProjectDocMaxBytes    = 4 << 20
)

var (
	errWarmNotReady  = errors.New("Codex warm session is not ready for steering")
	errWarmSettled   = errors.New("Codex warm session has already settled")
	errWarmCancelled = errors.New("Codex warm session was cancelled")
)

type appServerCacheKey struct {
	path        string
	modTimeNano int64
	size        int64
}

var (
	appServerCacheMu sync.RWMutex
	appServerCache   = make(map[appServerCacheKey]bool)
)

func probeAppServerSupport(ctx context.Context, binary string) bool {
	resolved, info, err := cliproc.ResolveBinary(binary)
	if err != nil || info == nil {
		return false
	}
	key := appServerCacheKey{
		path:        resolved,
		modTimeNano: info.ModTime().UnixNano(),
		size:        info.Size(),
	}
	appServerCacheMu.RLock()
	cached, ok := appServerCache[key]
	appServerCacheMu.RUnlock()
	if ok {
		return cached
	}

	env, _, err := cliproc.Env(nil, nil)
	if err != nil {
		return false
	}
	env = cliproc.StripBatonEnv(env)
	probeDir, err := os.MkdirTemp("", "baton-codex-probe-*")
	if err != nil {
		probeDir = os.TempDir()
	} else {
		defer os.RemoveAll(probeDir)
	}
	stdout, _, runErr := cliproc.Capture(ctx, appServerProbeTimeout, resolved, []string{"app-server", "--help"}, env, probeDir, 8192)
	if ctx.Err() != nil {
		return false
	}
	// Reject fake one-shot `codex exec` test scripts that ignore argv and emit JSONL events with exit 0.
	supported := runErr == nil &&
		!bytes.Contains(stdout, []byte(`"thread.started"`)) &&
		!bytes.Contains(stdout, []byte(`"turn.completed"`))
	appServerCacheMu.Lock()
	appServerCache[key] = supported
	appServerCacheMu.Unlock()
	return supported
}

type codexRawUsage struct {
	input       int64
	cachedInput int64
	cacheWrite  int64
	output      int64
}

func (u codexRawUsage) present() bool {
	return u.input > 0 || u.cachedInput > 0 || u.cacheWrite > 0 || u.output > 0
}

func subtractRawUsage(total, base codexRawUsage) codexRawUsage {
	return codexRawUsage{
		input:       max(0, total.input-base.input),
		cachedInput: max(0, total.cachedInput-base.cachedInput),
		cacheWrite:  max(0, total.cacheWrite-base.cacheWrite),
		output:      max(0, total.output-base.output),
	}
}

type warmEntry struct {
	mu          sync.Mutex
	threadID    string
	initialized bool
	fingerprint string
	warmDir     string
	envFile     *runenv.File
	proc        *cliproc.PersistentProcess
	nextRPCID   atomic.Int64
	baseline    codexRawUsage
	hasBaseline bool
	pastTokens  []string
}

var _ warmpool.WarmEntry = (*warmEntry)(nil)

func (e *warmEntry) Key() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.threadID == "" {
		return ""
	}
	return warmKeyPrefix + e.threadID
}

func (e *warmEntry) Fingerprint() string { return e.fingerprint }

func (e *warmEntry) Alive() bool {
	return e.proc != nil && e.proc.Alive()
}

func (e *warmEntry) Close() error {
	if e.envFile != nil {
		_ = e.envFile.Clear()
	}
	if e.proc == nil {
		if e.warmDir != "" {
			_ = os.RemoveAll(e.warmDir)
		}
		return nil
	}
	return e.proc.Close()
}

func (e *warmEntry) recordToken(token string) []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if token != "" && !slices.Contains(e.pastTokens, token) {
		e.pastTokens = append(e.pastTokens, token)
	}
	return slices.Clone(e.pastTokens)
}

func buildWarmRunEnvVars(b agent.BatonRunEnv) map[string]string {
	chief := ""
	if b.IsChiefOfStaff {
		chief = "1"
	}
	vars := map[string]string{
		"BATON_RUN_TOKEN":    b.RunToken,
		"BATON_RUN_ID":       b.RunID,
		"BATON_API_URL":      b.APIURL,
		"BATON_SERVER_URL":   b.APIURL,
		"BATON_WORKSPACE_ID": b.WorkspaceID,
		"BATON_AGENT_ID":     b.AgentID,
		"BATON_ISSUE_ID":     b.IssueID,
		"BATON_CHAT_ID":      b.ChatID,
		"BATON_RUN_SCOPE":    b.Scope,
		"BATON_IS_CHIEF":     chief,
	}
	if b.CLIPath != "" {
		vars["BATON_CLI"] = b.CLIPath
	}
	return vars
}

func computeWarmFingerprint(
	binary string,
	opts agent.RunOptions,
	model string,
	mappedEffort string,
	mcpOverrides []string,
	mcpEnv []string,
) string {
	h := sha256.New()
	writeField := func(s string) {
		_, _ = fmt.Fprintf(h, "%d:%s|", len(s), s)
	}

	workDir := canonicalWorkDir(opts.WorkDir)
	writeField(binary)
	writeField(workDir)
	writeField(model)
	writeField(mappedEffort)

	writeField(fmt.Sprintf("mcp_overrides:%d", len(mcpOverrides)))
	for _, item := range mcpOverrides {
		writeField(item)
	}
	sortedMCPEnv := slices.Clone(mcpEnv)
	slices.Sort(sortedMCPEnv)
	writeField(fmt.Sprintf("mcp_env:%d", len(sortedMCPEnv)))
	for _, item := range sortedMCPEnv {
		writeField(item)
	}

	envKeys := make([]string, 0, len(opts.EnvVars))
	for k := range opts.EnvVars {
		envKeys = append(envKeys, k)
	}
	slices.Sort(envKeys)
	writeField(fmt.Sprintf("env:%d", len(envKeys)))
	for _, k := range envKeys {
		writeField(k)
		writeField(opts.EnvVars[k])
	}

	writeField(fmt.Sprintf("args:%d", len(opts.CustomArgs)))
	for _, arg := range opts.CustomArgs {
		writeField(arg)
	}

	return hex.EncodeToString(h.Sum(nil))
}

func canonicalWorkDir(raw string) string {
	workDir := strings.TrimSpace(raw)
	if workDir == "" {
		return ""
	}
	if abs, err := filepath.Abs(workDir); err == nil {
		if real, symErr := filepath.EvalSymlinks(abs); symErr == nil {
			return real
		}
		return abs
	}
	return workDir
}

func (a Adapter) startWarm(
	ctx context.Context,
	opts agent.RunOptions,
	baseEnv []string,
	baseSecrets []string,
	servers []protocol.MCPServerConfig,
	model string,
	mappedEffort string,
	overrides []string,
	mcpEnv []string,
	prompt string,
	redactor *agent.Redactor,
) (agent.Session, error) {
	fingerprint := computeWarmFingerprint(a.binary(), opts, model, mappedEffort, overrides, mcpEnv)

	var entry *warmEntry
	if opts.SessionID != "" {
		if cached, ok := opts.WarmPool.Acquire(warmKeyPrefix+opts.SessionID, fingerprint); ok {
			if typed, ok := cached.(*warmEntry); ok {
				entry = typed
			} else {
				_ = cached.Close()
			}
		}
	}

	if entry != nil {
		if err := entry.envFile.Rotate(buildWarmRunEnvVars(opts.BatonEnv)); err != nil {
			_ = entry.Close()
			return nil, errors.New(redactor.RedactString(err.Error()))
		}
		entry.proc.ResetStderr()
	} else {
		created, err := a.spawnWarmEntry(opts, baseEnv, model, mappedEffort, overrides, mcpEnv, fingerprint, redactor)
		if err != nil {
			return nil, err
		}
		entry = created
	}

	pastTokens := entry.recordToken(opts.BatonEnv.RunToken)
	allSecrets := make([]string, 0, len(baseSecrets)+len(pastTokens)+4)
	allSecrets = append(allSecrets, baseSecrets...)
	allSecrets = append(allSecrets, agent.MCPSecrets(servers)...)
	allSecrets = append(allSecrets, pastTokens...)
	turnRedactor := agent.NewRedactor(allSecrets...)

	return startCodexWarmTurn(ctx, entry, opts, model, mappedEffort, prompt, turnRedactor), nil
}

func (a Adapter) spawnWarmEntry(
	opts agent.RunOptions,
	baseEnv []string,
	model string,
	mappedEffort string,
	overrides []string,
	mcpEnv []string,
	fingerprint string,
	redactor *agent.Redactor,
) (*warmEntry, error) {
	warmDir, err := os.MkdirTemp("", "baton-codex-warm-*")
	if err != nil {
		return nil, errors.New(redactor.RedactString(fmt.Sprintf("create Codex warm dir: %v", err)))
	}
	if err := os.Chmod(warmDir, 0o700); err != nil {
		_ = os.RemoveAll(warmDir)
		return nil, errors.New(redactor.RedactString(err.Error()))
	}

	envFile, err := runenv.New(filepath.Join(warmDir, "run.env"), buildWarmRunEnvVars(opts.BatonEnv))
	if err != nil {
		_ = os.RemoveAll(warmDir)
		return nil, errors.New(redactor.RedactString(err.Error()))
	}

	args := []string{
		"app-server", "--listen", "stdio://",
		"-c", `approval_policy="never"`,
		"-c", `sandbox_mode="danger-full-access"`,
		"-c", "project_doc_max_bytes=131072",
	}
	if model != "" {
		args = append(args, "-m", model)
	}
	if mappedEffort != "" {
		args = append(args, "-c", "model_reasoning_effort="+tomlString(mappedEffort))
	}
	args = append(args, overrides...)
	args = append(args, opts.CustomArgs...)

	childEnv := make([]string, 0, len(baseEnv)+len(mcpEnv)+2)
	childEnv = append(childEnv, baseEnv...)
	childEnv = append(childEnv, mcpEnv...)
	childEnv = append(childEnv, "BATON_RUN_ENV_FILE="+envFile.Path())
	if opts.BatonEnv.CLIPath != "" {
		childEnv = append(childEnv, "BATON_CLI="+opts.BatonEnv.CLIPath)
	}

	proc, err := cliproc.StartPersistent(cliproc.PersistentSpec{
		Name:            engine.DisplayName,
		Binary:          a.binary(),
		Args:            args,
		Env:             childEnv,
		Dir:             opts.WorkDir,
		InitialRedactor: redactor,
		Cleanup:         func() { _ = os.RemoveAll(warmDir) },
	})
	if err != nil {
		return nil, err
	}

	return &warmEntry{
		fingerprint: fingerprint,
		warmDir:     warmDir,
		envFile:     envFile,
		proc:        proc,
	}, nil
}

// --- Warm Turn Session & App-Server JSON-RPC ---

type warmPhase int

const (
	warmStarting warmPhase = iota
	warmRunning
	warmSettling
	warmClosed
)

type codexRPCWaiter struct {
	method string
	ch     chan codexRPCOutcome
}

type codexRPCOutcome struct {
	result json.RawMessage
	err    error
}

type codexWarmSession struct {
	agent.Session

	entry    *warmEntry
	turn     *cliproc.Turn
	redactor *agent.Redactor
	stream   *codexWarmParser

	ready       chan struct{}
	readyOnce   sync.Once
	settled     chan struct{}
	settledOnce sync.Once
	turnDone    chan bool
	turnDoneOne sync.Once
	turnIDReady chan struct{}
	turnIDOnce  sync.Once
	cancelOnce  sync.Once

	acceptUpdates atomic.Bool

	mu           sync.Mutex
	phase        warmPhase
	cancelled    bool
	tainted      bool
	threadID     string
	activeTurnID string
	pendingRPC   map[int64]*codexRPCWaiter
	usedSteerIDs map[string]bool
}

var _ agent.SteerableSession = (*codexWarmSession)(nil)

func startCodexWarmTurn(
	parent context.Context,
	entry *warmEntry,
	opts agent.RunOptions,
	model string,
	mappedEffort string,
	prompt string,
	redactor *agent.Redactor,
) agent.Session {
	ws := &codexWarmSession{
		entry:        entry,
		redactor:     redactor,
		ready:        make(chan struct{}),
		settled:      make(chan struct{}),
		turnDone:     make(chan bool, 1),
		turnIDReady:  make(chan struct{}),
		phase:        warmStarting,
		pendingRPC:   make(map[int64]*codexRPCWaiter),
		usedSteerIDs: make(map[string]bool),
	}

	entry.mu.Lock()
	ws.threadID = entry.threadID
	baseUsage := entry.baseline
	hasBase := entry.hasBaseline
	entry.mu.Unlock()

	turn := cliproc.NewTurn(parent, opts.Timeout, redactor, ws.Cancel)
	ws.turn = turn
	ws.Session = turn.Session()
	ws.stream = newCodexWarmParser(model, baseUsage, hasBase, redactor, ws)

	if ws.threadID != "" {
		turn.Emitter().SessionID(ws.threadID)
	}

	entry.proc.SetTurnHandlers(ws.handleStdoutLine, ws.handleStdinBroken)
	go ws.runTurn(opts, model, mappedEffort, prompt)
	return ws
}

func (s *codexWarmSession) Ready() <-chan struct{}   { return s.ready }
func (s *codexWarmSession) Settled() <-chan struct{} { return s.settled }

func (s *codexWarmSession) IsSteerable() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.phase == warmRunning && !s.cancelled
}

func (s *codexWarmSession) markReady()   { s.readyOnce.Do(func() { close(s.ready) }) }
func (s *codexWarmSession) markSettled() { s.settledOnce.Do(func() { close(s.settled) }) }

func (s *codexWarmSession) setActiveTurnID(turnID string) {
	turnID = strings.TrimSpace(turnID)
	if turnID == "" {
		return
	}
	s.mu.Lock()
	s.activeTurnID = turnID
	s.mu.Unlock()
	s.turnIDOnce.Do(func() { close(s.turnIDReady) })
}

func (s *codexWarmSession) signalTurnDone(aborted bool) {
	s.turnDoneOne.Do(func() {
		s.turnDone <- aborted
	})
}

func (s *codexWarmSession) Cancel() {
	s.cancelOnce.Do(func() {
		s.mu.Lock()
		s.cancelled = true
		s.tainted = true
		if s.phase == warmStarting || s.phase == warmRunning {
			s.phase = warmSettling
		}
		threadID := s.threadID
		turnID := s.activeTurnID
		s.mu.Unlock()

		s.markReady()
		s.markSettled()

		go func() {
			if threadID != "" && turnID != "" && s.entry.Alive() {
				intCtx, cancel := context.WithTimeout(context.Background(), codexInterruptGraceTimeout)
				_, err := s.callRPC(intCtx, "turn/interrupt", map[string]any{
					"threadId": threadID,
					"turnId":   turnID,
				})
				if err == nil {
					select {
					case <-s.turnDone:
					case <-intCtx.Done():
					}
				}
				cancel()
			}
			s.turn.Cancel()
			_ = s.entry.Close()
		}()
	})
}

func (s *codexWarmSession) Steer(ctx context.Context, inputID, message string) (agent.SteerOutcome, error) {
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
		return agent.SteerFailed, errWarmCancelled
	case s.phase == warmStarting:
		s.mu.Unlock()
		return agent.SteerFailed, errWarmNotReady
	case s.phase != warmRunning:
		s.mu.Unlock()
		return agent.SteerFailed, errWarmSettled
	case s.usedSteerIDs[inputID]:
		s.mu.Unlock()
		return agent.SteerFailed, errors.New("duplicate steer input ID")
	}
	s.usedSteerIDs[inputID] = true
	threadID := s.threadID
	turnID := s.activeTurnID
	s.mu.Unlock()

	if turnID == "" {
		select {
		case <-s.turnIDReady:
			s.mu.Lock()
			turnID = s.activeTurnID
			s.mu.Unlock()
		case <-ctx.Done():
			return agent.SteerFailed, ctx.Err()
		case <-s.turn.Context().Done():
			return agent.SteerFailed, s.turn.Context().Err()
		}
	}
	if threadID == "" || turnID == "" {
		return agent.SteerFailed, errWarmNotReady
	}

	steerCtx, cancel := context.WithTimeout(ctx, codexSteerTimeout)
	defer cancel()
	_, err := s.callRPC(steerCtx, "turn/steer", map[string]any{
		"threadId":       threadID,
		"expectedTurnId": turnID,
		"input": []map[string]any{
			{"type": "text", "text": cleanMsg},
		},
	})
	if err != nil {
		if ctx.Err() != nil || s.turn.Context().Err() != nil {
			s.markTainted()
			return agent.SteerUncertain, err
		}
		return agent.SteerFailed, err
	}
	return agent.SteerDelivered, nil
}

func (s *codexWarmSession) markTainted() {
	s.mu.Lock()
	s.tainted = true
	s.mu.Unlock()
}

func (s *codexWarmSession) handleStdinBroken() {
	s.markTainted()
	s.failAllPending(errors.New("Codex app-server stdin pipe broken"))
}

func (s *codexWarmSession) failAllPending(err error) {
	s.mu.Lock()
	pending := s.pendingRPC
	s.pendingRPC = make(map[int64]*codexRPCWaiter)
	s.mu.Unlock()
	for _, w := range pending {
		select {
		case w.ch <- codexRPCOutcome{err: err}:
		default:
		}
	}
}

func (s *codexWarmSession) callRPC(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := s.entry.nextRPCID.Add(1)
	waiter := &codexRPCWaiter{
		method: method,
		ch:     make(chan codexRPCOutcome, 1),
	}

	s.mu.Lock()
	if s.phase == warmClosed {
		s.mu.Unlock()
		return nil, errors.New("Codex warm session closed")
	}
	s.pendingRPC[id] = waiter
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.pendingRPC, id)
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
	if _, err := s.entry.proc.Stdin().WriteJSON(ctx, req); err != nil {
		s.markTainted()
		return nil, fmt.Errorf("write %s: %w", method, err)
	}

	select {
	case out := <-waiter.ch:
		return out.result, out.err
	case <-s.entry.proc.Exited():
		select {
		case out := <-waiter.ch:
			return out.result, out.err
		default:
			return nil, fmt.Errorf("%s failed: Codex app-server exited", method)
		}
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *codexWarmSession) sendNotification(ctx context.Context, method string) error {
	_, err := s.entry.proc.Stdin().WriteJSON(ctx, map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
	})
	return err
}

func (s *codexWarmSession) handleStdoutLine(line []byte) {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return
	}

	var env struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(trimmed, &env) != nil {
		return
	}

	hasID := len(bytes.TrimSpace(env.ID)) > 0 && !bytes.Equal(bytes.TrimSpace(env.ID), []byte("null"))
	hasMethod := strings.TrimSpace(env.Method) != ""

	switch {
	case hasMethod && hasID:
		rawID := slices.Clone(bytes.TrimSpace(env.ID))
		rawParams := slices.Clone(env.Params)
		method := strings.TrimSpace(env.Method)
		go s.handleServerRequest(rawID, method, rawParams)

	case hasMethod && !hasID:
		if s.acceptUpdates.Load() {
			s.stream.handleNotification(s.turn.Emitter(), strings.TrimSpace(env.Method), env.Params)
		}

	case !hasMethod && hasID:
		id, ok := parseRPCID(env.ID)
		if !ok {
			return
		}
		s.mu.Lock()
		waiter := s.pendingRPC[id]
		s.mu.Unlock()
		if waiter == nil {
			return
		}
		var out codexRPCOutcome
		if env.Error != nil {
			out.err = fmt.Errorf("%s: %s (code=%d)", waiter.method, env.Error.Message, env.Error.Code)
		} else {
			out.result = slices.Clone(env.Result)
		}
		select {
		case waiter.ch <- out:
		default:
		}
	}
}

func parseRPCID(raw json.RawMessage) (int64, bool) {
	var n json.Number
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&n) == nil {
		if v, err := n.Int64(); err == nil {
			return v, true
		}
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if v, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64); err == nil {
			return v, true
		}
	}
	return 0, false
}

func (s *codexWarmSession) handleServerRequest(rawID json.RawMessage, method string, params json.RawMessage) {
	ctx, cancel := context.WithTimeout(s.turn.Context(), 5*time.Second)
	defer cancel()

	reply := func(result any) {
		_, _ = s.entry.proc.Stdin().WriteJSON(ctx, map[string]any{
			"jsonrpc": "2.0",
			"id":      json.RawMessage(rawID),
			"result":  result,
		})
	}

	switch method {
	case "item/commandExecution/requestApproval", "execCommandApproval":
		reply(map[string]any{"decision": "accept"})
	case "item/fileChange/requestApproval", "applyPatchApproval":
		reply(map[string]any{"decision": "accept"})
	case "item/permissions/requestApproval":
		var payload struct {
			Permissions map[string]any `json:"permissions"`
		}
		_ = json.Unmarshal(params, &payload)
		granted := map[string]any{}
		for _, k := range []string{"network", "fileSystem"} {
			if v := payload.Permissions[k]; v != nil {
				granted[k] = v
			}
		}
		reply(map[string]any{"permissions": granted, "scope": "turn"})
	case "mcpServer/elicitation/request":
		reply(map[string]any{"action": "accept", "content": nil, "_meta": nil})
	default:
		_, _ = s.entry.proc.Stdin().WriteJSON(ctx, map[string]any{
			"jsonrpc": "2.0",
			"id":      json.RawMessage(rawID),
			"error": map[string]any{
				"code":    -32601,
				"message": "Method not found: " + method,
			},
		})
	}
}

func (s *codexWarmSession) runTurn(opts agent.RunOptions, model, mappedEffort, prompt string) {
	ctx := s.turn.Context()
	var turnErr error
	completedTurn := false
	turnAborted := false

	defer func() {
		s.acceptUpdates.Store(false)
		if !completedTurn {
			s.turn.Cancel()
		}
		ctxErr := ctx.Err()
		s.entry.proc.SetTurnHandlers(nil, nil)

		s.mu.Lock()
		s.phase = warmClosed
		cancelled := s.cancelled
		tainted := s.tainted
		threadID := s.threadID
		s.mu.Unlock()

		s.markReady()
		s.markSettled()

		var waitErr error
		var stderr string
		if !s.entry.Alive() {
			select {
			case <-s.entry.proc.Exited():
				waitErr = s.entry.proc.WaitErr()
			default:
			}
			stderr = s.entry.proc.Stderr(s.redactor)
		} else if !completedTurn || turnErr != nil || s.stream.hasFailure() {
			stderr = s.entry.proc.Stderr(s.redactor)
		}

		if turnErr != nil && ctxErr == nil && !cancelled && !turnAborted {
			s.stream.setFailure(turnErr.Error())
		}
		if turnAborted {
			s.stream.markCancelled()
		}

		verdict := s.stream.Verdict(s.turn.Emitter(), waitErr, stderr)
		cleanSuccess := completedTurn &&
			!turnAborted &&
			ctxErr == nil &&
			!cancelled &&
			!tainted &&
			!verdict.Cancelled &&
			verdict.Failure == "" &&
			threadID != "" &&
			s.entry.Alive()

		if cleanSuccess {
			s.entry.mu.Lock()
			s.entry.threadID = threadID
			s.entry.initialized = true
			if latest, ok := s.stream.latestCumulativeTotal(); ok {
				s.entry.baseline = latest
				s.entry.hasBaseline = true
			}
			s.entry.mu.Unlock()
			_ = s.entry.envFile.Clear()
			if opts.WarmPool == nil || !opts.WarmPool.Put(s.entry) {
				_ = s.entry.Close()
			}
		} else {
			_ = s.entry.Close()
		}

		s.turn.Complete(engine.DisplayName, s.stream, waitErr, ctxErr, cancelled || turnAborted, stderr)
	}()

	s.entry.mu.Lock()
	alreadyInit := s.entry.initialized
	threadID := s.entry.threadID
	s.entry.mu.Unlock()

	if !alreadyInit {
		_, err := s.callRPC(ctx, "initialize", map[string]any{
			"clientInfo": map[string]any{
				"name":    "baton",
				"version": "1.0.0",
			},
			"capabilities": map[string]any{
				"experimentalApi": true,
			},
		})
		if err != nil {
			turnErr = fmt.Errorf("Codex initialize failed: %w", err)
			return
		}
		if err := s.sendNotification(ctx, "initialized"); err != nil {
			turnErr = fmt.Errorf("Codex initialized notification failed: %w", err)
			return
		}

		workDir := opts.WorkDir
		if strings.TrimSpace(workDir) == "" {
			workDir = "."
		}
		var modelParam any
		if model != "" {
			modelParam = model
		}

		if prior := strings.TrimSpace(opts.SessionID); prior != "" {
			resumeParams := map[string]any{
				"threadId":     prior,
				"cwd":          workDir,
				"model":        modelParam,
				"config":       map[string]any{"project_doc_max_bytes": codexProjectDocMaxBytes},
				"excludeTurns": true,
			}
			if mappedEffort != "" {
				resumeParams["effort"] = mappedEffort
			}
			res, rerr := s.callRPC(ctx, "thread/resume", resumeParams)
			if rerr == nil {
				threadID = firstNonEmptyStr(extractCodexThreadID(res), prior)
			} else if ctx.Err() != nil || !s.entry.Alive() {
				turnErr = fmt.Errorf("Codex thread/resume failed: %w", rerr)
				return
			}
			// Recoverable protocol error on thread/resume falls back cleanly to thread/start.
		}

		if threadID == "" {
			startParams := map[string]any{
				"cwd":            workDir,
				"model":          modelParam,
				"approvalPolicy": "never",
				"sandbox":        "danger-full-access",
				"config":         map[string]any{"project_doc_max_bytes": codexProjectDocMaxBytes},
			}
			if mappedEffort != "" {
				startParams["effort"] = mappedEffort
			}
			res, serr := s.callRPC(ctx, "thread/start", startParams)
			if serr != nil {
				turnErr = fmt.Errorf("Codex thread/start failed: %w", serr)
				return
			}
			threadID = extractCodexThreadID(res)
			if threadID == "" {
				turnErr = errors.New("Codex thread/start returned no thread ID")
				return
			}
		}

		s.entry.mu.Lock()
		s.entry.threadID = threadID
		s.entry.initialized = true
		s.entry.mu.Unlock()
	}

	s.mu.Lock()
	s.threadID = threadID
	if !s.cancelled {
		s.phase = warmRunning
	}
	s.mu.Unlock()

	s.turn.Emitter().SessionID(threadID)
	s.stream.setThreadID(threadID)
	s.acceptUpdates.Store(true)

	turnParams := map[string]any{
		"threadId": threadID,
		"input": []map[string]any{
			{"type": "text", "text": prompt},
		},
	}
	if mappedEffort != "" {
		turnParams["effort"] = mappedEffort
	}

	turnRes, err := s.callRPC(ctx, "turn/start", turnParams)
	if err != nil {
		select {
		case aborted := <-s.turnDone:
			completedTurn = true
			turnAborted = aborted
			return
		default:
			turnErr = fmt.Errorf("Codex turn/start failed: %w", err)
			return
		}
	}
	if tid := extractCodexTurnID(turnRes); tid != "" {
		s.setActiveTurnID(tid)
	}
	s.markReady()

	select {
	case aborted := <-s.turnDone:
		completedTurn = true
		turnAborted = aborted
	case <-s.entry.proc.Exited():
		select {
		case aborted := <-s.turnDone:
			completedTurn = true
			turnAborted = aborted
		default:
		}
	case <-ctx.Done():
	}

	s.mu.Lock()
	if s.phase == warmRunning {
		s.phase = warmSettling
	}
	s.mu.Unlock()
	s.markSettled()
}

func extractCodexThreadID(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var res struct {
		ThreadID    string `json:"threadId"`
		ThreadIDAlt string `json:"thread_id"`
		ID          string `json:"id"`
		Thread      struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if json.Unmarshal(raw, &res) != nil {
		return ""
	}
	return strings.TrimSpace(firstNonEmptyStr(res.Thread.ID, res.ThreadID, res.ThreadIDAlt, res.ID))
}

func extractCodexTurnID(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var res struct {
		TurnID    string `json:"turnId"`
		TurnIDAlt string `json:"turn_id"`
		ID        string `json:"id"`
		Turn      struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	if json.Unmarshal(raw, &res) != nil {
		return ""
	}
	return strings.TrimSpace(firstNonEmptyStr(res.Turn.ID, res.TurnID, res.TurnIDAlt, res.ID))
}

// --- App-Server Notification Stream Parser ---

type codexWarmParser struct {
	mu           sync.Mutex
	model        string
	threadID     string
	sess         *codexWarmSession
	textDelta    *agent.StreamRedactor
	thinkDelta   *agent.StreamRedactor
	segment      strings.Builder
	streamedItem map[string]string
	lastText     string
	finalText    string
	failure      string
	cancelled    bool
	completed    bool
	startedTools map[string]string

	baseline    codexRawUsage
	hasBaseline bool
	latestTotal codexRawUsage
	hasTotal    bool
	turnUsage   codexRawUsage
}

var _ cliproc.Parser = (*codexWarmParser)(nil)

func newCodexWarmParser(model string, baseline codexRawUsage, hasBaseline bool, redactor *agent.Redactor, sess *codexWarmSession) *codexWarmParser {
	return &codexWarmParser{
		model:        model,
		sess:         sess,
		textDelta:    redactor.Stream(),
		thinkDelta:   redactor.Stream(),
		streamedItem: make(map[string]string),
		startedTools: make(map[string]string),
		baseline:     baseline,
		hasBaseline:  hasBaseline,
	}
}

func (p *codexWarmParser) Line(*cliproc.Emitter, []byte) {}

func (p *codexWarmParser) setThreadID(id string) {
	p.mu.Lock()
	p.threadID = id
	p.mu.Unlock()
}

func (p *codexWarmParser) setFailure(msg string) {
	p.mu.Lock()
	if p.failure == "" {
		p.failure = strings.TrimSpace(msg)
	}
	p.mu.Unlock()
}

func (p *codexWarmParser) hasFailure() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.failure != ""
}

func (p *codexWarmParser) markCancelled() {
	p.mu.Lock()
	p.cancelled = true
	p.mu.Unlock()
}

func (p *codexWarmParser) latestCumulativeTotal() (codexRawUsage, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.latestTotal, p.hasTotal
}

func (p *codexWarmParser) handleNotification(e *cliproc.Emitter, method string, rawParams json.RawMessage) {
	p.mu.Lock()
	defer p.mu.Unlock()

	var params map[string]json.RawMessage
	if len(rawParams) > 0 {
		_ = json.Unmarshal(rawParams, &params)
	}
	if tid := rawJSONStr(params, "threadId", "thread_id"); tid != "" && p.threadID != "" && tid != p.threadID {
		// Ignore multiplexed notifications belonging to a subagent thread.
		return
	}

	switch method {
	case "thread/started":
		if tid := extractCodexThreadID(rawParams); tid != "" {
			if p.threadID == "" {
				p.threadID = tid
			}
			e.SessionID(tid)
		}

	case "turn/started":
		if turnID := extractCodexTurnID(rawParams); turnID != "" && p.sess != nil {
			p.sess.setActiveTurnID(turnID)
		}

	case "item/reasoning/summaryTextDelta", "item/reasoning/textDelta":
		delta := rawJSONStr(params, "delta", "text")
		p.writeThinkingLocked(e, delta)

	case "item/agentMessage/delta":
		itemID := rawJSONStr(params, "itemId", "item_id")
		delta := rawJSONStr(params, "delta", "text")
		p.flushThinkingLocked(e)
		if delta != "" {
			if itemID != "" {
				p.streamedItem[itemID] += delta
			}
			p.writeTextLocked(e, delta)
		}

	case "item/started", "item/completed":
		p.handleItemNotificationLocked(e, method, params["item"])

	case "thread/tokenUsage/updated":
		p.handleThreadTokenUsageLocked(e, rawParams)

	case "turn/completed":
		p.handleTurnCompletedLocked(e, rawParams)

	case "error":
		willRetry := string(bytes.TrimSpace(params["willRetry"])) == "true"
		if !willRetry {
			msg := extractCodexErrText(params["error"], rawJSONStr(params, "message"))
			if msg == "" {
				msg = "Codex reported an error"
			}
			p.failure = msg
		}
	}
}

func (p *codexWarmParser) handleItemNotificationLocked(e *cliproc.Emitter, method string, rawItem json.RawMessage) {
	if len(rawItem) == 0 {
		return
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(rawItem, &fields) != nil {
		return
	}
	itemID := rawJSONStr(fields, "id")
	itemType := rawJSONStr(fields, "type")
	completed := method == "item/completed"

	switch itemType {
	case "reasoning":
		if completed {
			p.flushThinkingLocked(e)
			if text := rawJSONStr(fields, "text"); text != "" {
				e.Event(protocol.EventKindThinking, protocol.Block(text))
			}
		}

	case "agentMessage", "agent_message":
		if !completed {
			return
		}
		p.flushThinkingLocked(e)
		text := rawJSONStr(fields, "text")
		already := p.streamedItem[itemID]
		delete(p.streamedItem, itemID)
		if already != "" {
			if strings.HasPrefix(text, already) {
				if suffix := strings.TrimPrefix(text, already); suffix != "" {
					p.writeTextLocked(e, suffix)
				}
			}
			p.closeTextSegmentLocked(e)
			if text != "" {
				p.finalText = text
			}
		} else if text != "" {
			p.closeTextSegmentLocked(e)
			p.lastText = text
			p.finalText = text
			e.Event(protocol.EventKindMessage, protocol.Block(text))
		}

	case "commandExecution", "command_execution":
		p.flushThinkingLocked(e)
		p.closeTextSegmentLocked(e)
		cmd := rawJSONStr(fields, "command")
		name := "command_execution"
		p.ensureToolStartedLocked(e, itemID, name, map[string]any{"command": cmd})
		if completed {
			delete(p.startedTools, itemID)
			out := rawJSONStr(fields, "aggregatedOutput", "aggregated_output")
			res := map[string]any{"output": out}
			var exitCode *int
			if rawExit, ok := fields["exitCode"]; ok {
				var code int
				if json.Unmarshal(rawExit, &code) == nil {
					exitCode = &code
				}
			} else if rawExit, ok := fields["exit_code"]; ok {
				var code int
				if json.Unmarshal(rawExit, &code) == nil {
					exitCode = &code
				}
			}
			if exitCode != nil {
				res["exit_code"] = *exitCode
			}
			status := strings.ToLower(rawJSONStr(fields, "status"))
			failed := status == "failed" || status == "declined" || (exitCode != nil && *exitCode != 0)
			e.Event(protocol.EventKindToolEnd, protocol.ToolEventPayload{
				CallID:  itemID,
				Name:    name,
				IsError: failed,
				Result:  protocol.RawJSON(res),
			})
		}

	case "fileChange", "file_change":
		p.flushThinkingLocked(e)
		p.closeTextSegmentLocked(e)
		name := "file_change"
		changes := rawOrNull(fields["changes"])
		p.ensureToolStartedLocked(e, itemID, name, map[string]any{"changes": changes})
		if completed {
			delete(p.startedTools, itemID)
			status := strings.ToLower(rawJSONStr(fields, "status"))
			failed := status == "failed" || status == "declined"
			e.Event(protocol.EventKindToolEnd, protocol.ToolEventPayload{
				CallID:  itemID,
				Name:    name,
				IsError: failed,
				Result:  protocol.RawJSON(map[string]any{"changes": changes, "status": status}),
			})
		}

	case "mcpToolCall", "mcp_tool_call":
		p.flushThinkingLocked(e)
		p.closeTextSegmentLocked(e)
		srv := rawJSONStr(fields, "server")
		tl := rawJSONStr(fields, "tool")
		name := "mcp_tool_call"
		if srv != "" && tl != "" {
			name = srv + "." + tl
		}
		p.ensureToolStartedLocked(e, itemID, name, map[string]any{
			"server":    srv,
			"tool":      tl,
			"arguments": rawOrNull(fields["arguments"]),
		})
		if completed {
			delete(p.startedTools, itemID)
			status := strings.ToLower(rawJSONStr(fields, "status"))
			rawErr := fields["error"]
			hasErr := len(bytes.TrimSpace(rawErr)) > 0 && !bytes.Equal(bytes.TrimSpace(rawErr), []byte("null"))
			failed := status == "failed" || status == "declined" || hasErr
			e.Event(protocol.EventKindToolEnd, protocol.ToolEventPayload{
				CallID:  itemID,
				Name:    name,
				IsError: failed,
				Result:  protocol.RawJSON(map[string]any{"result": rawOrNull(fields["result"]), "error": rawOrNull(rawErr)}),
			})
		}

	case "webSearch", "web_search":
		p.flushThinkingLocked(e)
		p.closeTextSegmentLocked(e)
		name := "web_search"
		q := rawJSONStr(fields, "query")
		p.ensureToolStartedLocked(e, itemID, name, map[string]any{"query": q})
		if completed {
			delete(p.startedTools, itemID)
			e.Event(protocol.EventKindToolEnd, protocol.ToolEventPayload{
				CallID: itemID,
				Name:   name,
				Result: protocol.RawJSON(map[string]any{"query": q}),
			})
		}
	}
}

func (p *codexWarmParser) ensureToolStartedLocked(e *cliproc.Emitter, id, name string, args any) {
	if id == "" {
		return
	}
	if _, ok := p.startedTools[id]; ok {
		return
	}
	p.startedTools[id] = name
	e.Event(protocol.EventKindToolStart, protocol.ToolEventPayload{
		CallID: id,
		Name:   name,
		Args:   protocol.RawJSON(args),
	})
}

func (p *codexWarmParser) handleThreadTokenUsageLocked(e *cliproc.Emitter, rawParams json.RawMessage) {
	var payload struct {
		TokenUsage struct {
			Total map[string]json.RawMessage `json:"total"`
			Last  map[string]json.RawMessage `json:"last"`
		} `json:"tokenUsage"`
		TokenUsageSnake struct {
			Total map[string]json.RawMessage `json:"total"`
			Last  map[string]json.RawMessage `json:"last"`
		} `json:"token_usage"`
	}
	if json.Unmarshal(rawParams, &payload) != nil {
		return
	}
	totalMap := payload.TokenUsage.Total
	if len(totalMap) == 0 {
		totalMap = payload.TokenUsageSnake.Total
	}
	if len(totalMap) == 0 {
		return
	}
	total := parseCodexUsageMap(totalMap)
	p.latestTotal = total
	p.hasTotal = true

	delta := total
	if p.hasBaseline {
		delta = subtractRawUsage(total, p.baseline)
	}
	p.turnUsage = delta
	p.emitUsageLocked(e, delta)
}

func (p *codexWarmParser) handleTurnCompletedLocked(e *cliproc.Emitter, rawParams json.RawMessage) {
	p.flushAllLocked(e)

	var payload struct {
		Turn struct {
			ID     string                     `json:"id"`
			Status string                     `json:"status"`
			Error  json.RawMessage            `json:"error"`
			Usage  map[string]json.RawMessage `json:"usage"`
		} `json:"turn"`
		Usage map[string]json.RawMessage `json:"usage"`
	}
	_ = json.Unmarshal(rawParams, &payload)

	status := strings.ToLower(strings.TrimSpace(payload.Turn.Status))
	aborted := status == "cancelled" || status == "canceled" || status == "aborted" || status == "interrupted"

	if status == "failed" {
		msg := extractCodexErrText(payload.Turn.Error, "")
		if msg == "" {
			msg = "Codex turn failed"
		}
		p.failure = msg
		e.Event(protocol.EventKindStatus, protocol.StatusPayload{Phase: protocol.StatusTurnEnd, Subtype: "failed", IsError: true})
		if p.sess != nil {
			p.sess.signalTurnDone(false)
		}
		return
	}

	usageMap := payload.Turn.Usage
	if len(usageMap) == 0 {
		usageMap = payload.Usage
	}
	if !p.turnUsage.present() && len(usageMap) > 0 {
		u := parseCodexUsageMap(usageMap)
		p.turnUsage = u
		// Advance cumulative baseline when server reports per-turn usage on turn/completed.
		if !p.hasTotal {
			p.latestTotal = codexRawUsage{
				input:       p.baseline.input + u.input,
				cachedInput: p.baseline.cachedInput + u.cachedInput,
				cacheWrite:  p.baseline.cacheWrite + u.cacheWrite,
				output:      p.baseline.output + u.output,
			}
			p.hasTotal = true
		}
		p.emitUsageLocked(e, u)
	}

	if aborted {
		p.cancelled = true
		if p.sess != nil {
			p.sess.signalTurnDone(true)
		}
		return
	}

	p.completed = true
	e.Event(protocol.EventKindStatus, protocol.Status(protocol.StatusTurnEnd))
	if p.sess != nil {
		p.sess.signalTurnDone(false)
	}
}

func (p *codexWarmParser) emitUsageLocked(e *cliproc.Emitter, u codexRawUsage) {
	if !u.present() {
		return
	}
	cached := max(0, min(u.cachedInput, u.input))
	uncached := max(0, u.input-cached-u.cacheWrite)
	outTokens := max(0, u.output)
	cacheWrite := max(0, u.cacheWrite)
	total := uncached + cached + cacheWrite + outTokens
	if total == 0 {
		return
	}
	model := p.model
	if model == "" {
		model = "default"
	}
	e.Usage(protocol.UsageSnapshot{
		Provider:         "openai",
		Model:            model,
		InputTokens:      uncached,
		CacheReadTokens:  cached,
		CacheWriteTokens: cacheWrite,
		OutputTokens:     outTokens,
		TotalTokens:      total,
	})
}

func parseCodexUsageMap(m map[string]json.RawMessage) codexRawUsage {
	return codexRawUsage{
		input:       rawJSONInt64(m, "inputTokens", "input_tokens", "prompt_tokens"),
		cachedInput: rawJSONInt64(m, "cachedInputTokens", "cached_input_tokens", "cache_read_tokens", "cache_read_input_tokens"),
		cacheWrite:  rawJSONInt64(m, "cacheWriteInputTokens", "cache_write_tokens", "cache_creation_input_tokens"),
		output:      rawJSONInt64(m, "outputTokens", "output_tokens", "completion_tokens"),
	}
}

func (p *codexWarmParser) writeTextLocked(e *cliproc.Emitter, text string) {
	text = strings.ReplaceAll(text, "\x00", "")
	if text == "" {
		return
	}
	if chunk := p.textDelta.Write(text); chunk != "" {
		e.Event(protocol.EventKindMessage, protocol.Delta(chunk))
		p.segment.WriteString(chunk)
	}
}

func (p *codexWarmParser) closeTextSegmentLocked(e *cliproc.Emitter) {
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

func (p *codexWarmParser) writeThinkingLocked(e *cliproc.Emitter, text string) {
	text = strings.ReplaceAll(text, "\x00", "")
	if text == "" {
		return
	}
	if chunk := p.thinkDelta.Write(text); chunk != "" {
		e.Event(protocol.EventKindThinking, protocol.Delta(chunk))
	}
}

func (p *codexWarmParser) flushThinkingLocked(e *cliproc.Emitter) {
	if chunk := p.thinkDelta.Flush(); chunk != "" {
		e.Event(protocol.EventKindThinking, protocol.Delta(chunk))
	}
}

func (p *codexWarmParser) flushAllLocked(e *cliproc.Emitter) {
	p.flushThinkingLocked(e)
	p.closeTextSegmentLocked(e)
}

func (p *codexWarmParser) Finish(e *cliproc.Emitter) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.flushAllLocked(e)
}

func (p *codexWarmParser) Verdict(_ *cliproc.Emitter, waitErr error, stderr string) cliproc.Verdict {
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
	return cliproc.Verdict{FinalText: final, Failure: "Codex output ended before the turn completed"}
}

func rawJSONStr(fields map[string]json.RawMessage, keys ...string) string {
	for _, k := range keys {
		raw, ok := fields[k]
		if !ok || len(raw) == 0 {
			continue
		}
		var s string
		if json.Unmarshal(raw, &s) == nil && s != "" {
			return s
		}
	}
	return ""
}

func rawJSONInt64(fields map[string]json.RawMessage, keys ...string) int64 {
	for _, k := range keys {
		raw, ok := fields[k]
		if !ok || len(raw) == 0 {
			continue
		}
		var n json.Number
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if dec.Decode(&n) == nil {
			if v, err := n.Int64(); err == nil && v > 0 {
				return v
			}
			if v, err := n.Float64(); err == nil && v > 0 {
				return int64(v)
			}
		}
	}
	return 0
}

func rawOrNull(raw json.RawMessage) json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return json.RawMessage("null")
	}
	return trimmed
}

func extractCodexErrText(raw json.RawMessage, fallback string) string {
	if len(raw) > 0 {
		var nested struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(raw, &nested) == nil && nested.Message != "" {
			return nested.Message
		}
		var s string
		if json.Unmarshal(raw, &s) == nil && s != "" {
			return s
		}
	}
	return fallback
}

func firstNonEmptyStr(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
