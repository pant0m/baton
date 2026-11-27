package pi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	errStdinClosed                 = errors.New("Pi RPC stdin is closed")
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
	ch chan rpcResponse
}

type rpcSession struct {
	*session

	ctx      context.Context
	redactor *agent.Redactor

	ready      chan struct{}
	readyOnce  sync.Once
	exited     chan struct{}
	stdoutDone chan struct{}
	cancelOnce sync.Once

	// Lock order: writeMu BEFORE mu (never acquire writeMu while holding mu).
	writeMu     sync.Mutex
	stdin       io.WriteCloser
	stdinClosed bool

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
			done := make(chan struct{})
			go func() {
				defer close(done)
				s.writeCancelCommandsAndCloseStdin()
			}()
			timer := time.NewTimer(rpcCancelGracePeriod)
			defer timer.Stop()
			select {
			case <-s.exited:
			case <-done:
				select {
				case <-s.exited:
				case <-timer.C:
				}
			case <-timer.C:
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

	waiter := &pendingRPC{ch: make(chan rpcResponse, 1)}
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

	written, err := s.writeSteerCommand(ctx, inputID, message)
	if err != nil {
		s.finishSteerAbort(inputID)
		if written == 0 {
			return agent.SteerFailed, err
		}
		return agent.SteerUncertain, err
	}

	select {
	case resp := <-waiter.ch:
		return s.finishSteerResponse(inputID, resp)
	case <-s.stdoutDone:
		select {
		case resp := <-waiter.ch:
			return s.finishSteerResponse(inputID, resp)
		default:
			s.finishSteerAbort(inputID)
			return agent.SteerUncertain, errProcessExitedBeforeSteerAck
		}
	case <-ctx.Done():
		select {
		case resp := <-waiter.ch:
			return s.finishSteerResponse(inputID, resp)
		default:
			s.finishSteerAbort(inputID)
			return agent.SteerUncertain, ctx.Err()
		}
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

	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	if s.stdinClosed {
		return 0, errSessionSettled
	}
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
	n, err := s.stdin.Write(data)
	if err != nil {
		return n, fmt.Errorf("write steer command: %s", s.redactor.RedactString(err.Error()))
	}
	return n, nil
}

func (s *rpcSession) finishSteerResponse(inputID string, resp rpcResponse) (agent.SteerOutcome, error) {
	var data rpcPromptData
	if len(resp.Data) > 0 {
		_ = json.Unmarshal(resp.Data, &data)
	}
	s.mu.Lock()
	delete(s.pending, inputID)
	s.inFlightSteers--
	settledPending := s.settledPending
	shouldClose := false
	if settledPending && s.inFlightSteers == 0 && s.phase == rpcRunning {
		s.phase = rpcSettling
		shouldClose = true
	}
	s.mu.Unlock()
	if shouldClose {
		s.closeStdin()
	}
	if !resp.Success {
		msg := strings.TrimSpace(s.redactor.RedactString(resp.Error))
		if msg == "" {
			msg = "Pi rejected steer command"
		}
		return agent.SteerFailed, errors.New(msg)
	}
	if settledPending && data.Disposition != "handled" {
		return agent.SteerUncertain, errSessionSettled
	}
	return agent.SteerDelivered, nil
}

func (s *rpcSession) finishSteerAbort(inputID string) {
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

func (s *rpcSession) closeStdin() {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.stdinClosed {
		return
	}
	s.stdinClosed = true
	_ = s.stdin.Close()
}

func (s *rpcSession) writeCancelCommandsAndCloseStdin() {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.stdinClosed {
		return
	}
	_, _ = s.stdin.Write([]byte(`{"id":"` + rpcCancelClearID + `","type":"clear_queue"}` + "\n"))
	_, _ = s.stdin.Write([]byte(`{"id":"` + rpcCancelAbortID + `","type":"abort"}` + "\n"))
	s.stdinClosed = true
	_ = s.stdin.Close()
}

func (s *rpcSession) writeCommand(cmd any) error {
	data, err := json.Marshal(cmd)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.stdinClosed {
		return errStdinClosed
	}
	_, err = s.stdin.Write(data)
	return err
}

func (s *rpcSession) sendExtensionUICancel(id string) {
	data, err := json.Marshal(struct {
		Type      string `json:"type"`
		ID        string `json:"id"`
		Cancelled bool   `json:"cancelled"`
	}{
		Type:      "extension_ui_response",
		ID:        id,
		Cancelled: true,
	})
	if err != nil {
		return
	}
	data = append(data, '\n')
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.stdinClosed {
		return
	}
	_, _ = s.stdin.Write(data)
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
	waiter := &pendingRPC{ch: make(chan rpcResponse, 1)}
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
	if err := s.writeCommand(cmd); err != nil {
		s.clearPending(id)
		return rpcResponse{}, false, err
	}
	select {
	case resp := <-waiter.ch:
		return resp, true, nil
	case <-s.stdoutDone:
		select {
		case resp := <-waiter.ch:
			return resp, true, nil
		default:
			s.clearPending(id)
			return rpcResponse{}, false, nil
		}
	case <-s.ctx.Done():
		s.clearPending(id)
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
		msg := strings.TrimSpace(s.redactor.RedactString(stateResp.Error))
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
		msg := strings.TrimSpace(s.redactor.RedactString(promptResp.Error))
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
		s.rpcCommandErr = fmt.Sprintf("Pi prompt returned unexpected disposition %q", s.redactor.RedactString(data.Disposition))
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
	s.writeMu.Lock()
	s.stdinClosed = true
	s.writeMu.Unlock()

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
		exited:     make(chan struct{}),
		stdoutDone: make(chan struct{}),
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
		waiter := rs.pending[resp.ID]
		delete(rs.pending, resp.ID)
		rs.mu.Unlock()
		if waiter != nil {
			select {
			case waiter.ch <- resp:
			default:
			}
		}
	}
	stdout.onExtensionUI = func(req extensionUIRequest) {
		if req.ID != "" && isDialogExtensionUIMethod(req.Method) {
			go rs.sendExtensionUICancel(req.ID)
		}
	}
	stdout.onAgentStart = func() {
		rs.mu.Lock()
		rs.settledPending = false
		rs.mu.Unlock()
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

	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		cleanup()
		return nil, errors.New(redactor.RedactString(err.Error()))
	}
	rs.stdin = stdin

	err = ctx.Err()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		_ = stdin.Close()
		cancel()
		cleanup()
		return nil, errors.New(redactor.RedactString(err.Error()))
	}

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
