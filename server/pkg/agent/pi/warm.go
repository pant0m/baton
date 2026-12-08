package pi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/cliproc"
	"baton/server/pkg/agent/runenv"
	"baton/server/pkg/agent/sessionmig"
	"baton/server/pkg/agent/warmpool"
)

// warmEntry implements warmpool.WarmEntry for one persistent Pi/OMP RPC process.
type warmEntry struct {
	mu          sync.Mutex
	runtimeKind string
	displayName string
	sessionID   string
	fingerprint string
	envFile     *runenv.File
	proc        *cliproc.PersistentProcess
	turnSeq     int
	pastTokens  []string
}

var _ warmpool.WarmEntry = (*warmEntry)(nil)

func (e *warmEntry) Key() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return warmpool.SessionKey(e.runtimeKind, e.sessionID)
}

func (e *warmEntry) Fingerprint() string { return e.fingerprint }

func (e *warmEntry) Alive() bool {
	return e.proc != nil && e.proc.Alive()
}

func (e *warmEntry) Close() error {
	if e.proc == nil {
		return nil
	}
	return e.proc.Close()
}

func (e *warmEntry) nextTurnSeq() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.turnSeq++
	return e.turnSeq
}

func (e *warmEntry) recordToken(token string) []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if token != "" && !slices.Contains(e.pastTokens, token) {
		e.pastTokens = append(e.pastTokens, token)
	}
	return slices.Clone(e.pastTokens)
}

func (a Adapter) startWarm(
	ctx context.Context,
	opts agent.RunOptions,
	baseEnv map[string]string,
	baseSecrets []string,
) (agent.Session, error) {
	resolved, err := a.resolveEffectiveMCP(opts)
	initialSecrets := make([]string, 0, len(baseSecrets)+len(resolved.secrets)+1)
	initialSecrets = append(initialSecrets, baseSecrets...)
	initialSecrets = append(initialSecrets, resolved.secrets...)
	initialSecrets = append(initialSecrets, opts.BatonEnv.RunToken)
	redactor := agent.NewRedactor(initialSecrets...)
	if err != nil {
		return nil, errors.New(redactor.RedactString(err.Error()))
	}

	specInfo := a.spec()
	runtimeKind := strings.TrimSpace(opts.RuntimeKind)
	if runtimeKind == "" {
		runtimeKind = specInfo.engine.Kind
	}
	fingerprint := computeWarmFingerprint(runtimeKind, a.binary(), opts, resolved)

	var entry *warmEntry
	if opts.SessionID != "" {
		if cached, ok := opts.WarmPool.Acquire(warmpool.SessionKey(runtimeKind, opts.SessionID), fingerprint); ok {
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
		created, nextOpts, err := a.spawnWarmEntry(ctx, runtimeKind, specInfo, opts, baseEnv, resolved, redactor, fingerprint)
		if err != nil {
			return nil, err
		}
		entry = created
		opts = nextOpts
	}

	pastTokens := entry.recordToken(opts.BatonEnv.RunToken)
	allSecrets := make([]string, 0, len(baseSecrets)+len(resolved.secrets)+len(pastTokens))
	allSecrets = append(allSecrets, baseSecrets...)
	allSecrets = append(allSecrets, resolved.secrets...)
	allSecrets = append(allSecrets, pastTokens...)
	turnRedactor := agent.NewRedactor(allSecrets...)

	return startWarmTurn(ctx, entry, opts, turnRedactor), nil
}

func (a Adapter) spawnWarmEntry(
	ctx context.Context,
	runtimeKind string,
	specInfo familySpec,
	opts agent.RunOptions,
	baseEnv map[string]string,
	resolved resolvedRunEnv,
	redactor *agent.Redactor,
	fingerprint string,
) (*warmEntry, agent.RunOptions, error) {
	dir, cleanup, err := materializeRunEnv(resolved)
	if err != nil {
		return nil, opts, errors.New(redactor.RedactString(err.Error()))
	}

	envFile, err := runenv.New(filepath.Join(dir, "run.env"), buildWarmRunEnvVars(opts.BatonEnv))
	if err != nil {
		cleanup()
		return nil, opts, errors.New(redactor.RedactString(err.Error()))
	}

	if opts.SessionID != "" && opts.WorkDir != "" {
		root := opts.SessionDir
		if root == "" {
			root = dir
		}
		var migErr error
		if specInfo.engine.Kind == agent.KindOMP {
			_, _, migErr = sessionmig.EnsureOMPSession(root, opts.SessionID, opts.WorkDir)
		} else {
			_, _, migErr = sessionmig.EnsurePiSession(root, opts.SessionID, opts.WorkDir)
		}
		if migErr != nil {
			opts.SessionID = ""
			if opts.FreshPrompt != nil {
				opts.Prompt = opts.FreshPrompt()
				opts.FreshPrompt = nil
			}
		}
	}

	args := []string{
		"--mode", "rpc", "--no-approve",
		"--extension", "builtin:mcp", "--extension", filepath.Join(dir, "baton-tools.ts"),
	}
	for _, option := range []struct{ flag, value string }{
		{"--model", opts.Model},
		{"--thinking", opts.ThinkingLevel},
		// Arguments are visible to other local users, so credentials never enter argv.
		{"--append-system-prompt", redactor.RedactString(opts.SystemPrompt)},
		{"--session-dir", opts.SessionDir},
	} {
		if option.value != "" {
			args = append(args, option.flag, option.value)
		}
	}
	if opts.SessionID != "" {
		args = append(args, "--session-id", opts.SessionID)
	}
	allSkillPaths := cliproc.AllSkillPaths(opts.Skills, opts.SkillPaths)
	for _, path := range allSkillPaths {
		args = append(args, "--skill", path)
	}
	args = append(args, opts.CustomArgs...)

	// Keep rotated credentials solely in BATON_RUN_ENV_FILE; BATON_RUN_SCOPE is
	// fixed for the process lifetime because baton-tools.ts checks it at load time.
	child := make(map[string]string, len(baseEnv)+5)
	for k, v := range baseEnv {
		child[k] = v
	}
	a.setAgentDirEnv(child, dir)
	child["BATON_RUN_ENV_FILE"] = envFile.Path()
	if opts.BatonEnv.CLIPath != "" {
		child["BATON_CLI"] = opts.BatonEnv.CLIPath
	}
	if opts.BatonEnv.Scope != "" {
		child["BATON_RUN_SCOPE"] = opts.BatonEnv.Scope
	}

	proc, err := cliproc.StartPersistent(cliproc.PersistentSpec{
		Context:         ctx,
		Name:            specInfo.engine.DisplayName,
		Binary:          a.binary(),
		Args:            args,
		Env:             envList(child),
		Dir:             opts.WorkDir,
		InitialRedactor: redactor,
		Cleanup:         cleanup,
	})
	if err != nil {
		return nil, opts, err
	}

	return &warmEntry{
		runtimeKind: runtimeKind,
		displayName: specInfo.engine.DisplayName,
		fingerprint: fingerprint,
		envFile:     envFile,
		proc:        proc,
	}, opts, nil
}

func buildWarmRunEnvVars(b agent.BatonRunEnv) map[string]string {
	chief := ""
	if b.IsChiefOfStaff {
		chief = "1"
	}
	squadLeader := ""
	if b.IsSquadLeader {
		squadLeader = "1"
	}
	vars := map[string]string{
		"BATON_RUN_TOKEN":       b.RunToken,
		"BATON_ATTACHMENT_DIR":  b.AttachmentDir,
		"BATON_RUN_ID":          b.RunID,
		"BATON_API_URL":         b.APIURL,
		"BATON_SERVER_URL":      b.APIURL,
		"BATON_WORKSPACE_ID":    b.WorkspaceID,
		"BATON_AGENT_ID":        b.AgentID,
		"BATON_ISSUE_ID":        b.IssueID,
		"BATON_CHAT_ID":         b.ChatID,
		"BATON_WAKEUP_ID":       b.WakeupID,
		"BATON_RUN_SCOPE":       b.Scope,
		"BATON_IS_CHIEF":        chief,
		"BATON_IS_SQUAD_LEADER": squadLeader,
	}
	if b.CLIPath != "" {
		vars["BATON_CLI"] = b.CLIPath
	}
	return vars
}

func computeWarmFingerprint(
	runtimeKind string,
	binary string,
	opts agent.RunOptions,
	resolved resolvedRunEnv,
) string {
	h := sha256.New()
	cliproc.WriteWarmConfigFingerprint(h, runtimeKind, binary, opts)
	writeField := func(s string) {
		_, _ = fmt.Fprintf(h, "%d:%s|", len(s), s)
	}
	writeBytes := func(b []byte) {
		_, _ = fmt.Fprintf(h, "%d:", len(b))
		_, _ = h.Write(b)
		_, _ = h.Write([]byte{'|'})
	}
	sessionDir := strings.TrimSpace(opts.SessionDir)
	if sessionDir != "" {
		if abs, err := filepath.Abs(sessionDir); err == nil {
			if real, symErr := filepath.EvalSymlinks(abs); symErr == nil {
				sessionDir = real
			} else {
				sessionDir = abs
			}
		}
	}
	writeField(opts.Model)
	writeField(opts.ThinkingLevel)
	writeField(sessionDir)
	writeField(resolved.local)
	writeBytes(resolved.mcpJSON)
	for _, name := range []string{"auth.json", "models.json", "models-store.json", "mcp-auth.json"} {
		writeField(name)
		if data, err := os.ReadFile(filepath.Join(resolved.local, name)); err == nil {
			sum := sha256.Sum256(data)
			writeBytes(sum[:])
		} else {
			writeField("absent")
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// warmSession executes a single Pi/OMP RPC turn over a persistent warmEntry,
// keeping stdin open after agent_settled so the process can be parked in WarmPool.
type warmSession struct {
	agent.Session

	entry    *warmEntry
	turn     *cliproc.Turn
	redactor *agent.Redactor
	stateID  string
	promptID string

	ready          chan struct{}
	readyOnce      sync.Once
	settled        chan struct{}
	settledOnce    sync.Once
	turnDone       chan struct{}
	turnDoneOnce   sync.Once
	turnAbort      chan struct{}
	turnAbortOnce  sync.Once
	stdoutDone     chan struct{}
	stdoutDoneOnce sync.Once
	initDone       chan struct{}
	cancelOnce     sync.Once

	mu             sync.Mutex
	phase          rpcPhase
	steerable      bool
	userCancelled  bool
	tainted        bool
	settledEarly   bool
	settledPending bool
	inFlightSteers int
	pending        map[string]*pendingRPC

	// Written exclusively by runInit before initDone closes; read after <-initDone.
	state *rpcState
}

var _ agent.SteerableSession = (*warmSession)(nil)

func startWarmTurn(
	parent context.Context,
	entry *warmEntry,
	opts agent.RunOptions,
	redactor *agent.Redactor,
) agent.SteerableSession {
	seq := entry.nextTurnSeq()
	stateID := rpcInitStateID
	promptID := rpcInitPromptID
	if seq > 1 {
		stateID = fmt.Sprintf("%s-%d", rpcInitStateID, seq)
		promptID = fmt.Sprintf("prompt-%d", seq)
	}

	ws := &warmSession{
		entry:      entry,
		redactor:   redactor,
		stateID:    stateID,
		promptID:   promptID,
		ready:      make(chan struct{}),
		settled:    make(chan struct{}),
		turnDone:   make(chan struct{}),
		turnAbort:  make(chan struct{}),
		stdoutDone: make(chan struct{}),
		initDone:   make(chan struct{}),
		phase:      rpcStarting,
		pending:    make(map[string]*pendingRPC),
		state:      &rpcState{},
	}

	turn := cliproc.NewTurn(parent, opts.Timeout, redactor, nil)
	ws.turn = turn
	ws.Session = turn.Session()

	entry.mu.Lock()
	initialSessionID := entry.sessionID
	entry.mu.Unlock()
	if initialSessionID != "" {
		turn.Emitter().SessionID(initialSessionID)
	}

	stdout := &stream{rpc: ws.state}
	stdout.onResponse = func(resp rpcResponse) {
		if (resp.ID == ws.stateID || resp.Command == "get_state") && resp.Success && len(resp.Data) > 0 {
			var state rpcStateData
			if json.Unmarshal(resp.Data, &state) == nil && state.SessionID != "" {
				turn.Emitter().SessionID(state.SessionID)
			}
		}
		if resp.ID == "" {
			return
		}
		ws.mu.Lock()
		defer ws.mu.Unlock()
		if waiter := ws.pending[resp.ID]; waiter != nil {
			result := rpcResult{response: resp}
			if waiter.steer {
				result.outcome, result.err = ws.classifySteerResponse(resp)
			}
			select {
			case waiter.ch <- result:
			default:
			}
		}
	}
	stdout.onExtensionUI = func(req extensionUIRequest) {
		if req.ID != "" && isDialogExtensionUIMethod(req.Method) {
			go ws.sendExtensionUICancel(req.ID)
		}
	}
	stdout.onAgentSettled = func() {
		finish := false
		ws.mu.Lock()
		switch ws.phase {
		case rpcStarting:
			ws.settledEarly = true
		case rpcRunning:
			if ws.inFlightSteers == 0 {
				ws.phase = rpcSettling
				finish = true
			} else {
				ws.settledPending = true
			}
		case rpcSettling:
			if ws.userCancelled && ws.inFlightSteers == 0 {
				finish = true
			}
		}
		ws.settledOnce.Do(func() { close(ws.settled) })
		ws.mu.Unlock()
		if finish {
			ws.finishTurn()
		}
	}

	entry.proc.SetTurnHandlers(
		func(line []byte) { stdout.Line(turn.Emitter(), line) },
		ws.inputBroken,
	)

	go func() {
		defer close(ws.initDone)
		ws.runInit(opts.Prompt)
	}()
	go ws.supervise(opts.WarmPool, opts.WarmHold, stdout, redactor)
	return ws
}

func (s *warmSession) supervise(pool *warmpool.Pool, hold *warmpool.Hold, stdout *stream, redactor *agent.Redactor) {
	completedTurn := false
	select {
	case <-s.turnDone:
		completedTurn = true
	case <-s.turnAbort:
	case <-s.entry.proc.Exited():
	case <-s.turn.Context().Done():
	}

	ctxErr := s.turn.Context().Err()
	cancelled := s.isUserCancelled()

	if !completedTurn {
		// Unblock any Emitter send inside deliverLine and any blocked runInit call.
		s.turn.Cancel()
	}
	// Guarantees deliverLine has finished (including StatusSettled emission) and
	// will never invoke stdout again for this turn.
	s.entry.proc.SetTurnHandlers(nil, nil)
	if cancelled {
		// Unblock runInit if Cancel raced with an in-flight stdin write during startup.
		s.turn.Cancel()
	}
	s.markClosed()
	<-s.initDone

	s.mu.Lock()
	tainted := s.tainted
	s.mu.Unlock()

	var waitErr error
	var stderr string
	if !s.entry.proc.Alive() {
		select {
		case <-s.entry.proc.Exited():
			waitErr = s.entry.proc.WaitErr()
		default:
		}
		stderr = s.entry.proc.Stderr(redactor)
	} else if !completedTurn || stdout.final == nil {
		stderr = s.entry.proc.Stderr(redactor)
	}

	verdict := stdout.Verdict(s.turn.Emitter(), waitErr, stderr)
	capturedSessionID := s.turn.Emitter().CurrentSessionID()
	cleanSuccess := completedTurn &&
		ctxErr == nil &&
		!cancelled &&
		!tainted &&
		!verdict.Cancelled &&
		verdict.Failure == "" &&
		capturedSessionID != "" &&
		s.entry.Alive()

	if cleanSuccess {
		s.entry.mu.Lock()
		s.entry.sessionID = capturedSessionID
		s.entry.mu.Unlock()
		// Scrub active run credentials while parked idle so background tools fail closed.
		_ = s.entry.envFile.Clear()
		if hold != nil {
			hold.Stage(s.entry)
		} else if pool == nil || !pool.Put(s.entry) {
			_ = s.entry.Close()
		}
	} else {
		_ = s.entry.Close()
	}

	s.turn.Complete(s.entry.displayName, stdout, waitErr, ctxErr, cancelled, stderr)
}

func (s *warmSession) Ready() <-chan struct{}   { return s.ready }
func (s *warmSession) Settled() <-chan struct{} { return s.settled }

func (s *warmSession) IsSteerable() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.phase == rpcRunning && s.steerable && !s.settledPending
}

func (s *warmSession) Cancel() {
	s.cancelOnce.Do(func() {
		s.mu.Lock()
		if s.phase != rpcClosed {
			s.userCancelled = true
			s.tainted = true
			if s.phase == rpcStarting || s.phase == rpcRunning {
				s.phase = rpcSettling
			}
		}
		s.mu.Unlock()
		s.markReady()

		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), rpcCancelGracePeriod)
			defer cancel()
			s.writeCancelCommands(ctx)
			select {
			case <-s.turnDone:
			case <-s.entry.proc.Exited():
			case <-ctx.Done():
			}
			s.abortTurn()
		}()
	})
}

func (s *warmSession) Steer(ctx context.Context, inputID, message string) (agent.SteerOutcome, error) {
	if inputID == "" {
		return agent.SteerFailed, errors.New("steer input ID is required")
	}
	if err := ctx.Err(); err != nil {
		return agent.SteerFailed, err
	}
	if err := s.turn.Context().Err(); err != nil {
		return agent.SteerFailed, err
	}

	waiter := &pendingRPC{steer: true, ch: make(chan rpcResult, 1)}
	s.mu.Lock()
	switch {
	case s.userCancelled:
		s.mu.Unlock()
		return agent.SteerFailed, errSessionCancelled
	case s.phase == rpcStarting:
		s.mu.Unlock()
		return agent.SteerFailed, errSessionNotReady
	case s.phase != rpcRunning || s.settledPending:
		s.mu.Unlock()
		return agent.SteerFailed, errSessionSettled
	case s.pending[inputID] != nil:
		s.mu.Unlock()
		return agent.SteerFailed, errors.New("duplicate in-flight steer ID")
	}
	s.pending[inputID] = waiter
	s.inFlightSteers++
	s.mu.Unlock()
	defer s.finishSteer(inputID)

	written, err := s.writeSteerCommand(ctx, inputID, message)
	if err != nil {
		if written == 0 {
			return agent.SteerFailed, err
		}
		s.markTainted()
		return agent.SteerUncertain, err
	}

	var waitErr error
	select {
	case result := <-waiter.ch:
		if result.outcome == agent.SteerUncertain {
			s.markTainted()
		}
		return result.outcome, result.err
	case <-s.stdoutDone:
		waitErr = errProcessExitedBeforeSteerAck
	case <-ctx.Done():
		waitErr = ctx.Err()
	case <-s.turn.Context().Done():
		waitErr = s.turn.Context().Err()
	}
	select {
	case result := <-waiter.ch:
		if result.outcome == agent.SteerUncertain {
			s.markTainted()
		}
		return result.outcome, result.err
	default:
		s.markTainted()
		return agent.SteerUncertain, waitErr
	}
}

func (s *warmSession) writeSteerCommand(ctx context.Context, inputID, message string) (int, error) {
	data, err := json.Marshal(struct {
		ID      string `json:"id"`
		Type    string `json:"type"`
		Message string `json:"message"`
	}{
		ID:      inputID,
		Type:    "steer",
		Message: message,
	})
	if err != nil {
		return 0, err
	}
	data = append(data, '\n')

	if err := s.lockWriter(ctx); err != nil {
		return 0, err
	}
	defer s.unlockWriter()
	s.mu.Lock()
	var stateErr error
	switch {
	case s.userCancelled:
		stateErr = errSessionCancelled
	case s.phase != rpcRunning || s.settledPending:
		stateErr = errSessionSettled
	}
	s.mu.Unlock()
	if stateErr != nil {
		return 0, stateErr
	}
	n, err := s.writeFrame(ctx, data)
	if err != nil {
		return n, fmt.Errorf("write steer command: %w", err)
	}
	return n, nil
}

// Called by the stdout handler with mu held, before the next event can change the phase.
func (s *warmSession) classifySteerResponse(resp rpcResponse) (agent.SteerOutcome, error) {
	if !resp.Success {
		msg := strings.TrimSpace(redactPiText(s.redactor, resp.Error))
		if msg == "" {
			msg = "Pi rejected steer command"
		}
		return agent.SteerFailed, errors.New(msg)
	}
	var data rpcPromptData
	if json.Unmarshal(resp.Data, &data) == nil {
		switch data.Disposition {
		case "handled":
			return agent.SteerDelivered, nil
		case "queued":
			if s.settledPending {
				return agent.SteerUncertain, errSessionSettled
			}
			return agent.SteerDelivered, nil
		}
	}
	return agent.SteerUncertain, fmt.Errorf("Pi steer returned unexpected disposition %q", redactPiText(s.redactor, data.Disposition))
}

func (s *warmSession) finishSteer(inputID string) {
	s.mu.Lock()
	delete(s.pending, inputID)
	s.inFlightSteers--
	finish := false
	if s.settledPending && s.inFlightSteers == 0 && s.phase == rpcRunning {
		s.phase = rpcSettling
		finish = true
	}
	s.mu.Unlock()
	if finish {
		s.finishTurn()
	}
}

func (s *warmSession) runInit(prompt string) {
	defer s.markReady()

	stateResp, gotState, err := s.callInitCommand(s.stateID, struct {
		ID   string `json:"id"`
		Type string `json:"type"`
	}{
		ID:   s.stateID,
		Type: "get_state",
	})
	if err != nil || !gotState {
		s.state.initEOF = true
		s.markTainted()
		s.abortTurn()
		return
	}
	if !stateResp.Success {
		msg := strings.TrimSpace(redactPiText(s.redactor, stateResp.Error))
		if msg == "" {
			msg = "Pi get_state failed"
		} else {
			msg = "Pi get_state failed: " + msg
		}
		s.state.commandErr = msg
		s.markTainted()
		s.abortTurn()
		return
	}

	promptResp, gotPrompt, err := s.callInitCommand(s.promptID, struct {
		ID      string `json:"id"`
		Type    string `json:"type"`
		Message string `json:"message"`
	}{
		ID:      s.promptID,
		Type:    "prompt",
		Message: prompt,
	})
	if err != nil || !gotPrompt {
		s.state.initEOF = true
		s.markTainted()
		s.abortTurn()
		return
	}
	if !promptResp.Success {
		msg := strings.TrimSpace(redactPiText(s.redactor, promptResp.Error))
		if msg == "" {
			msg = "Pi prompt failed"
		} else {
			msg = "Pi prompt failed: " + msg
		}
		s.state.commandErr = msg
		s.markTainted()
		s.abortTurn()
		return
	}

	var data rpcPromptData
	if len(promptResp.Data) > 0 {
		_ = json.Unmarshal(promptResp.Data, &data)
	}
	switch data.Disposition {
	case "handled":
		s.state.handled = true
		s.mu.Lock()
		if s.phase == rpcStarting {
			s.phase = rpcSettling
		}
		s.settledOnce.Do(func() { close(s.settled) })
		s.mu.Unlock()
		s.finishTurn()
	case "started", "queued":
		finish := false
		s.mu.Lock()
		if s.phase == rpcStarting {
			if s.settledEarly {
				s.phase = rpcSettling
				finish = true
			} else {
				s.steerable = true
				s.phase = rpcRunning
			}
		}
		s.mu.Unlock()
		if finish {
			s.finishTurn()
		}
	default:
		s.state.commandErr = fmt.Sprintf("Pi prompt returned unexpected disposition %q", redactPiText(s.redactor, data.Disposition))
		s.markTainted()
		s.abortTurn()
	}
}

func (s *warmSession) callInitCommand(id string, cmd any) (rpcResponse, bool, error) {
	waiter := s.registerPending(id)
	defer s.clearPending(id)
	if err := s.writeCommand(cmd); err != nil {
		return rpcResponse{}, false, err
	}
	select {
	case result := <-waiter.ch:
		return result.response, true, nil
	case <-s.stdoutDone:
		select {
		case result := <-waiter.ch:
			return result.response, true, nil
		default:
			return rpcResponse{}, false, nil
		}
	case <-s.turn.Context().Done():
		return rpcResponse{}, false, s.turn.Context().Err()
	}
}

func (s *warmSession) registerPending(id string) *pendingRPC {
	waiter := &pendingRPC{ch: make(chan rpcResult, 1)}
	s.mu.Lock()
	s.pending[id] = waiter
	s.mu.Unlock()
	return waiter
}

func (s *warmSession) clearPending(id string) {
	s.mu.Lock()
	delete(s.pending, id)
	s.mu.Unlock()
}

func (s *warmSession) lockWriter(ctx context.Context) error {
	err := s.entry.proc.Stdin().Lock(ctx)
	if errors.Is(err, cliproc.ErrStdinDone) {
		if ctxErr := s.turn.Context().Err(); ctxErr != nil {
			return ctxErr
		}
		return errProcessExitedBeforeSteerAck
	}
	return err
}

func (s *warmSession) unlockWriter() { s.entry.proc.Stdin().Unlock() }

func (s *warmSession) writeFrame(ctx context.Context, data []byte) (int, error) {
	n, interrupted, err := s.entry.proc.Stdin().WriteFrame(ctx, data)
	if interrupted && err != nil {
		s.markTainted()
		s.abortTurn()
	}
	return n, err
}

func (s *warmSession) writeCommand(cmd any) error {
	if err := s.turn.Context().Err(); err != nil {
		return err
	}
	data, err := json.Marshal(cmd)
	if err != nil {
		return err
	}
	if err := s.lockWriter(s.turn.Context()); err != nil {
		return err
	}
	defer s.unlockWriter()
	_, err = s.writeFrame(s.turn.Context(), append(data, '\n'))
	return err
}

func (s *warmSession) writeCancelCommands(ctx context.Context) {
	if err := s.lockWriter(ctx); err != nil {
		return
	}
	defer s.unlockWriter()
	if _, err := s.writeFrame(ctx, []byte(`{"id":"`+rpcCancelClearID+`","type":"clear_queue"}`+"\n")); err != nil {
		return
	}
	_, _ = s.writeFrame(ctx, []byte(`{"id":"`+rpcCancelAbortID+`","type":"abort"}`+"\n"))
}

func (s *warmSession) sendExtensionUICancel(id string) {
	_ = s.writeCommand(struct {
		Type      string `json:"type"`
		ID        string `json:"id"`
		Cancelled bool   `json:"cancelled"`
	}{
		Type:      "extension_ui_response",
		ID:        id,
		Cancelled: true,
	})
}

func (s *warmSession) isUserCancelled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.userCancelled
}

func (s *warmSession) markTainted() {
	s.mu.Lock()
	s.tainted = true
	s.mu.Unlock()
}

func (s *warmSession) markReady() {
	s.readyOnce.Do(func() { close(s.ready) })
}

func (s *warmSession) finishTurn() {
	s.settledOnce.Do(func() { close(s.settled) })
	s.turnDoneOnce.Do(func() { close(s.turnDone) })
}

func (s *warmSession) abortTurn() {
	s.turnAbortOnce.Do(func() { close(s.turnAbort) })
}

func (s *warmSession) markClosed() {
	s.mu.Lock()
	s.phase = rpcClosed
	s.mu.Unlock()
	s.stdoutDoneOnce.Do(func() { close(s.stdoutDone) })
	s.markReady()
	s.settledOnce.Do(func() { close(s.settled) })
}

func (s *warmSession) inputBroken() {
	s.mu.Lock()
	s.tainted = true
	if s.phase == rpcStarting || s.phase == rpcRunning {
		s.phase = rpcSettling
	}
	s.mu.Unlock()
	s.markReady()
	s.settledOnce.Do(func() { close(s.settled) })
	s.abortTurn()
}
