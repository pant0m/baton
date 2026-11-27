package pi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
)

const (
	rpcInitStateID       = "init-state"
	rpcInitPromptID      = "prompt-1"
	rpcCancelClearID     = "cancel-clear-queue"
	rpcCancelAbortID     = "cancel-abort"
	rpcCancelGracePeriod = 300 * time.Millisecond
)

var (
	errSessionNotReady             = errors.New("Pi RPC session is not ready for steering")
	errSessionSettled              = errors.New("Pi RPC session has already settled")
	errSessionCancelled            = errors.New("Pi RPC session was cancelled")
	errProcessExitedBeforeSteerAck = errors.New("Pi RPC process exited before acknowledging steer")
)

type rpcPhase int

const (
	rpcStarting rpcPhase = iota
	rpcRunning
	rpcSettling
	rpcClosed
)

type rpcResponse struct {
	Type    string          `json:"type"`
	ID      string          `json:"id"`
	Command string          `json:"command"`
	Success bool            `json:"success"`
	Data    json.RawMessage `json:"data,omitempty"`
	Error   string          `json:"error,omitempty"`
}

type rpcStateData struct {
	SessionID string `json:"sessionId"`
}

type rpcPromptData struct {
	Disposition string `json:"disposition"`
}

type extensionUIRequest struct {
	Type   string `json:"type"`
	ID     string `json:"id"`
	Method string `json:"method"`
}

type pendingRPC struct {
	steer bool
	ch    chan rpcResult
}

type rpcResult struct {
	response rpcResponse
	outcome  agent.SteerOutcome
	err      error
}

type rpcSession struct {
	*session

	ctx      context.Context
	redactor *agent.Redactor

	ready       chan struct{}
	readyOnce   sync.Once
	settled     chan struct{}
	settledOnce sync.Once
	exited      chan struct{}
	stdoutDone  chan struct{}
	cancelOnce  sync.Once

	// Acquire writeSlot before mu when both are needed.
	writeSlot chan struct{}
	stdin     *os.File
	stdinOnce sync.Once

	mu             sync.Mutex
	phase          rpcPhase
	steerable      bool
	userCancelled  bool
	settledEarly   bool
	settledPending bool
	inFlightSteers int
	pending        map[string]*pendingRPC

	// Written exclusively by runInit before initDone closes; read after <-initDone.
	rpcCommandErr string
	rpcHandled    bool
	rpcInitEOF    bool
}

var _ agent.SteerableSession = (*rpcSession)(nil)

func (s *rpcSession) Ready() <-chan struct{} {
	return s.ready
}

func (s *rpcSession) Settled() <-chan struct{} {
	return s.settled
}

func (s *rpcSession) IsSteerable() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.phase == rpcRunning && s.steerable && !s.settledPending
}

func (s *rpcSession) Cancel() {
	s.cancelOnce.Do(func() {
		s.mu.Lock()
		if s.phase != rpcClosed {
			s.userCancelled = true
			if s.phase == rpcStarting || s.phase == rpcRunning {
				s.phase = rpcSettling
			}
		}
		s.mu.Unlock()
		s.markReady()

		go func() {
			ctx, cancel := context.WithTimeout(s.ctx, rpcCancelGracePeriod)
			defer cancel()
			s.writeCancelCommandsAndCloseStdin(ctx)
			select {
			case <-s.exited:
			case <-ctx.Done():
			}
			s.cancel()
		}()
	})
}

func (s *rpcSession) Steer(ctx context.Context, inputID, message string) (agent.SteerOutcome, error) {
	if inputID == "" {
		return agent.SteerFailed, errors.New("steer input ID is required")
	}
	if err := ctx.Err(); err != nil {
		return agent.SteerFailed, err
	}
	if err := s.ctx.Err(); err != nil {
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
		return agent.SteerUncertain, err
	}

	var waitErr error
	select {
	case result := <-waiter.ch:
		return result.outcome, result.err
	case <-s.stdoutDone:
		waitErr = errProcessExitedBeforeSteerAck
	case <-ctx.Done():
		waitErr = ctx.Err()
	case <-s.ctx.Done():
		waitErr = s.ctx.Err()
	}
	select {
	case result := <-waiter.ch:
		return result.outcome, result.err
	default:
		return agent.SteerUncertain, waitErr
	}
}

func (s *rpcSession) writeSteerCommand(ctx context.Context, inputID, message string) (int, error) {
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
func (s *rpcSession) classifySteerResponse(resp rpcResponse) (agent.SteerOutcome, error) {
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
				// Pi can acknowledge queueing even after the turn is idle.
				return agent.SteerUncertain, errSessionSettled
			}
			return agent.SteerDelivered, nil
		}
	}
	return agent.SteerUncertain, fmt.Errorf("Pi steer returned unexpected disposition %q", redactPiText(s.redactor, data.Disposition))
}

func (s *rpcSession) finishSteer(inputID string) {
	s.mu.Lock()
	delete(s.pending, inputID)
	s.inFlightSteers--
	shouldClose := false
	if s.settledPending && s.inFlightSteers == 0 && s.phase == rpcRunning {
		s.phase = rpcSettling
		shouldClose = true
	}
	s.mu.Unlock()
	if shouldClose {
		s.closeStdin()
	}
}

func (s *rpcSession) markReady() {
	s.readyOnce.Do(func() { close(s.ready) })
}

func (s *rpcSession) isUserCancelled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.userCancelled
}

func (s *rpcSession) lockWriter(ctx context.Context) error {
	select {
	case s.writeSlot <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-s.ctx.Done():
		return s.ctx.Err()
	}
}

func (s *rpcSession) unlockWriter() {
	<-s.writeSlot
}

func (s *rpcSession) closeStdin() {
	s.stdinOnce.Do(func() { _ = s.stdin.Close() })
}

// The writer slot keeps deadline changes and partial-frame cleanup local to this write.
func (s *rpcSession) writeFrame(ctx context.Context, data []byte) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	interrupted := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		if err := s.stdin.SetWriteDeadline(time.Now()); err != nil {
			s.transitionToSettling()
		}
		close(interrupted)
	})
	n, err := s.stdin.Write(data)
	interruptedWrite := !stop()
	if interruptedWrite {
		<-interrupted
		_ = s.stdin.SetWriteDeadline(time.Time{})
	}
	if interruptedWrite && err != nil {
		s.transitionToSettling()
		s.Cancel()
	} else if n > 0 && n < len(data) {
		s.transitionToSettling()
	}
	if err != nil && ctx.Err() != nil {
		return n, ctx.Err()
	}
	return n, err
}

func (s *rpcSession) writeCancelCommandsAndCloseStdin(ctx context.Context) {
	defer s.closeStdin()
	if err := s.lockWriter(ctx); err != nil {
		return
	}
	defer s.unlockWriter()
	if _, err := s.writeFrame(ctx, []byte(`{"id":"`+rpcCancelClearID+`","type":"clear_queue"}`+"\n")); err != nil {
		return
	}
	_, _ = s.writeFrame(ctx, []byte(`{"id":"`+rpcCancelAbortID+`","type":"abort"}`+"\n"))
}

func (s *rpcSession) writeCommand(cmd any) error {
	data, err := json.Marshal(cmd)
	if err != nil {
		return err
	}
	if err := s.lockWriter(s.ctx); err != nil {
		return err
	}
	defer s.unlockWriter()
	_, err = s.writeFrame(s.ctx, append(data, '\n'))
	return err
}

func (s *rpcSession) sendExtensionUICancel(id string) {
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

func isDialogExtensionUIMethod(method string) bool {
	switch method {
	case "select", "confirm", "input", "editor":
		return true
	default:
		return false
	}
}

func (s *rpcSession) registerPending(id string) *pendingRPC {
	waiter := &pendingRPC{ch: make(chan rpcResult, 1)}
	s.mu.Lock()
	s.pending[id] = waiter
	s.mu.Unlock()
	return waiter
}

func (s *rpcSession) clearPending(id string) {
	s.mu.Lock()
	delete(s.pending, id)
	s.mu.Unlock()
}

func (s *rpcSession) callInitCommand(id string, cmd any) (rpcResponse, bool, error) {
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
	case <-s.ctx.Done():
		return rpcResponse{}, false, s.ctx.Err()
	}
}

func (s *rpcSession) runInit(prompt string) {
	defer s.markReady()

	stateResp, gotState, err := s.callInitCommand(rpcInitStateID, struct {
		ID   string `json:"id"`
		Type string `json:"type"`
	}{
		ID:   rpcInitStateID,
		Type: "get_state",
	})
	if err != nil {
		s.rpcInitEOF = true
		s.transitionToSettling()
		return
	}
	if !gotState {
		s.rpcInitEOF = true
		s.transitionToSettling()
		return
	}
	if !stateResp.Success {
		msg := strings.TrimSpace(redactPiText(s.redactor, stateResp.Error))
		if msg == "" {
			msg = "Pi get_state failed"
		} else {
			msg = "Pi get_state failed: " + msg
		}
		s.rpcCommandErr = msg
		s.transitionToSettling()
		return
	}

	promptResp, gotPrompt, err := s.callInitCommand(rpcInitPromptID, struct {
		ID      string `json:"id"`
		Type    string `json:"type"`
		Message string `json:"message"`
	}{
		ID:      rpcInitPromptID,
		Type:    "prompt",
		Message: prompt,
	})
	if err != nil {
		s.rpcInitEOF = true
		s.transitionToSettling()
		return
	}
	if !gotPrompt {
		s.rpcInitEOF = true
		s.transitionToSettling()
		return
	}
	if !promptResp.Success {
		msg := strings.TrimSpace(redactPiText(s.redactor, promptResp.Error))
		if msg == "" {
			msg = "Pi prompt failed"
		} else {
			msg = "Pi prompt failed: " + msg
		}
		s.rpcCommandErr = msg
		s.transitionToSettling()
		return
	}

	var data rpcPromptData
	if len(promptResp.Data) > 0 {
		_ = json.Unmarshal(promptResp.Data, &data)
	}
	switch data.Disposition {
	case "handled":
		s.rpcHandled = true
		s.transitionToSettling()
	case "started", "queued":
		shouldClose := false
		s.mu.Lock()
		if s.phase == rpcStarting {
			if s.settledEarly {
				s.phase = rpcSettling
				shouldClose = true
			} else {
				s.steerable = true
				s.phase = rpcRunning
			}
		}
		s.mu.Unlock()
		if shouldClose {
			s.closeStdin()
		}
	default:
		s.rpcCommandErr = fmt.Sprintf("Pi prompt returned unexpected disposition %q", redactPiText(s.redactor, data.Disposition))
		s.transitionToSettling()
	}
}

func (s *rpcSession) transitionToSettling() {
	s.mu.Lock()
	if s.phase == rpcStarting || s.phase == rpcRunning {
		s.phase = rpcSettling
	}
	s.mu.Unlock()
	s.closeStdin()
}

func (s *rpcSession) markClosed() {
	s.closeStdin()

	s.mu.Lock()
	s.phase = rpcClosed
	s.mu.Unlock()

	close(s.stdoutDone)
	s.markReady()
}

func startRPCProcess(ctx context.Context, binary string, args, env []string, workDir, prompt string,
	timeout time.Duration, redactor *agent.Redactor, cleanup func(),
) (agent.SteerableSession, error) {
	var cancel context.CancelFunc
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, timeout)
	} else {
		ctx, cancel = context.WithCancel(ctx)
	}
	base := &session{
		events: make(chan agent.Event, 32),
		usage:  make(chan protocol.UsageSnapshot, 8),
		ids:    make(chan string, 1),
		done:   make(chan struct{}),
		cancel: cancel,
	}
	rs := &rpcSession{
		session:    base,
		ctx:        ctx,
		redactor:   redactor,
		ready:      make(chan struct{}),
		settled:    make(chan struct{}),
		exited:     make(chan struct{}),
		stdoutDone: make(chan struct{}),
		writeSlot:  make(chan struct{}, 1),
		phase:      rpcStarting,
		pending:    make(map[string]*pendingRPC),
	}

	stdout := &stream{ctx: ctx, session: base, redactor: redactor}
	stdout.onResponse = func(resp rpcResponse) {
		if (resp.ID == rpcInitStateID || resp.Command == "get_state") && resp.Success && len(resp.Data) > 0 {
			var state rpcStateData
			if json.Unmarshal(resp.Data, &state) == nil && state.SessionID != "" {
				stdout.recordSessionID(state.SessionID)
			}
		}
		if resp.ID == "" {
			return
		}
		rs.mu.Lock()
		defer rs.mu.Unlock()
		if waiter := rs.pending[resp.ID]; waiter != nil {
			result := rpcResult{response: resp}
			if waiter.steer {
				result.outcome, result.err = rs.classifySteerResponse(resp)
			}
			select {
			case waiter.ch <- result:
			default:
			}
		}
	}
	stdout.onExtensionUI = func(req extensionUIRequest) {
		if req.ID != "" && isDialogExtensionUIMethod(req.Method) {
			go rs.sendExtensionUICancel(req.ID)
		}
	}
	stdout.onAgentSettled = func() {
		shouldClose := false
		rs.mu.Lock()
		switch rs.phase {
		case rpcStarting:
			rs.settledEarly = true
		case rpcRunning:
			if rs.inFlightSteers == 0 {
				rs.phase = rpcSettling
				shouldClose = true
			} else {
				rs.settledPending = true
			}
		}
		rs.settledOnce.Do(func() { close(rs.settled) })
		rs.mu.Unlock()
		if shouldClose {
			go rs.closeStdin()
		}
	}

	stderr := diagnostics{redactor: redactor.Stream()}
	cmd := exec.Command(binary, args...)
	cmd.Env, cmd.Dir = env, workDir
	cmd.Stdout, cmd.Stderr = stdout, &stderr
	cmd.WaitDelay = 4 * time.Second
	configureProcess(cmd)

	childStdin, stdin, err := os.Pipe()
	if err != nil {
		cancel()
		cleanup()
		return nil, errors.New(redactPiText(redactor, err.Error()))
	}
	rs.stdin = stdin
	cmd.Stdin = childStdin

	err = ctx.Err()
	if err == nil {
		err = cmd.Start()
	}
	_ = childStdin.Close()
	if err != nil {
		_ = stdin.Close()
		cancel()
		cleanup()
		return nil, errors.New(redactPiText(redactor, err.Error()))
	}

	stopStdinClose := context.AfterFunc(ctx, rs.closeStdin)
	terminated := make(chan struct{})
	go func() {
		defer close(terminated)
		watchProcess(ctx, cmd, rs.exited)
	}()

	initDone := make(chan struct{})
	go func() {
		defer close(initDone)
		rs.runInit(prompt)
	}()

	go func() {
		defer close(base.done)
		defer close(base.ids)
		defer close(base.usage)
		defer close(base.events)
		defer cleanup()
		defer cancel()
		defer stopStdinClose()

		waitErr := cmd.Wait()
		ctxErr := ctx.Err()
		userCancelled := rs.isUserCancelled()
		close(rs.exited)
		<-terminated
		rs.markClosed()
		<-initDone

		stdout.finish()
		base.result = stdout.resultWithRPC(
			waitErr, ctxErr, userCancelled,
			rs.rpcCommandErr, rs.rpcHandled, rs.rpcInitEOF,
			stderr.finish(),
		)
		if base.result.Outcome == "failed" {
			stdout.emit("error", map[string]string{"message": base.result.FailureMessage})
		}
	}()
	return rs, nil
}
