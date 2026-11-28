package claude

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/cliproc"
)

const (
	// A leading slash would otherwise be read as a CLI command rather than as text for the model.
	inputPreface   = "New input for this run arrived while you were working:\n\n"
	withdrawPrefix = "withdraw-"
)

// withdrawWait bounds how long an input that was not taken up waits for the CLI to confirm its withdrawal.
var withdrawWait = 5 * time.Second

var (
	errNotReady    = errors.New("Claude session is not ready for input")
	errSettled     = errors.New("Claude session has already settled")
	errCancelled   = errors.New("Claude session was cancelled")
	errExited      = errors.New("Claude exited before replaying the input")
	errWithdrawn   = errors.New("Claude did not take the input up in time; it was withdrawn")
	errUnconfirmed = errors.New("Claude neither replayed the input nor confirmed its withdrawal")
)

type inputPhase int

const (
	inputStarting inputPhase = iota
	inputRunning
	inputSettling
	inputClosed
)

type withdrawal int

const (
	withdrawn withdrawal = iota + 1
	alreadyTaken
	refused
)

type pendingInput struct {
	replayed   chan struct{}
	replayOnce sync.Once
	withdrawal chan withdrawal
}

type inputLine struct {
	Type    string       `json:"type"`
	UUID    string       `json:"uuid"`
	Message inputMessage `json:"message"`
}

type inputMessage struct {
	Role    string      `json:"role"`
	Content []inputText `json:"content"`
}

type inputText struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func userLine(id, text string) inputLine {
	return inputLine{Type: "user", UUID: id, Message: inputMessage{Role: "user", Content: []inputText{{Type: "text", Text: text}}}}
}

type withdrawLine struct {
	Type      string          `json:"type"`
	RequestID string          `json:"request_id"`
	Request   withdrawRequest `json:"request"`
}

type withdrawRequest struct {
	Subtype     string `json:"subtype"`
	MessageUUID string `json:"message_uuid"`
}

// steerSession keeps the CLI's stdin open in stream-json input mode. The CLI replays each
// stdin message, under the ID it was written with, at the moment it takes the message into
// a turn: that replay is the only acknowledgement an input counts as delivered on.
type steerSession struct {
	agent.Session

	promptID string
	stdin    *cliproc.StdinPipe

	ready       chan struct{}
	readyOnce   sync.Once
	settled     chan struct{}
	settledOnce sync.Once
	exited      chan struct{}

	mu        sync.Mutex
	phase     inputPhase
	cancelled bool
	// turnOpen is set while the CLI owes a result for input it has taken up.
	turnOpen bool
	pending  map[string]*pendingInput
	used     map[string]bool
}

var (
	_ agent.SteerableSession = (*steerSession)(nil)
	_ agent.DeferredSteerAck = (*steerSession)(nil)
)

func startSteerable(ctx context.Context, spec cliproc.Spec, prompt string) (agent.Session, error) {
	s := &steerSession{
		promptID: uuid.NewString(),
		ready:    make(chan struct{}), settled: make(chan struct{}), exited: make(chan struct{}),
		turnOpen: true, pending: make(map[string]*pendingInput), used: make(map[string]bool),
	}
	stdin, err := cliproc.NewStdinPipe(s.exited, s.inputBroken)
	if err != nil {
		spec.Cleanup()
		return nil, fmt.Errorf("open Claude input pipe: %w", err)
	}
	s.stdin = stdin
	spec.Stdin, spec.StdinFile, spec.Parser = "", stdin.Reader(), &parser{steer: s}
	base, err := cliproc.Start(ctx, spec)
	if err != nil {
		stdin.Close()
		return nil, err
	}
	s.Session = base
	go func() {
		if _, err := s.writeLine(context.Background(), userLine(s.promptID, prompt)); err != nil {
			s.closeStdin()
		}
	}()
	go func() {
		_, _ = base.Wait()
		s.mu.Lock()
		s.phase = inputClosed
		s.mu.Unlock()
		s.closeStdin()
		close(s.exited)
		s.markReady()
		s.markSettled()
	}()
	return s, nil
}

func (s *steerSession) Ready() <-chan struct{}   { return s.ready }
func (s *steerSession) Settled() <-chan struct{} { return s.settled }
func (s *steerSession) AcksSteerOnTakeUp() bool  { return true }

func (s *steerSession) IsSteerable() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.phase == inputRunning
}

func (s *steerSession) Cancel() {
	s.mu.Lock()
	s.cancelled = true
	if s.phase == inputStarting || s.phase == inputRunning {
		s.phase = inputSettling
	}
	s.mu.Unlock()
	s.markReady()
	s.markSettled()
	s.Session.Cancel()
}

func (s *steerSession) Steer(ctx context.Context, inputID, message string) (agent.SteerOutcome, error) {
	if inputID == "" {
		return agent.SteerFailed, errors.New("steer input ID is required")
	}
	if err := ctx.Err(); err != nil {
		return agent.SteerFailed, err
	}
	id := messageID(inputID)
	input := &pendingInput{replayed: make(chan struct{}), withdrawal: make(chan withdrawal, 1)}
	s.mu.Lock()
	var refusal error
	switch {
	case s.cancelled:
		refusal = errCancelled
	case s.phase == inputStarting:
		refusal = errNotReady
	case s.phase != inputRunning:
		refusal = errSettled
	case s.used[id]:
		refusal = errors.New("steer input ID was already used in this session")
	}
	if refusal != nil {
		s.mu.Unlock()
		return agent.SteerFailed, refusal
	}
	s.used[id] = true
	s.pending[id] = input
	s.mu.Unlock()
	defer s.release(id)

	if written, err := s.writeLine(ctx, userLine(id, inputPreface+message)); err != nil {
		if written == 0 {
			return agent.SteerFailed, fmt.Errorf("write input: %w", err)
		}
		return agent.SteerUncertain, fmt.Errorf("write input: %w", err)
	}
	select {
	case <-input.replayed:
		return agent.SteerDelivered, nil
	case <-s.exited:
		return input.unconfirmed(errExited)
	case <-ctx.Done():
		return s.withdraw(id, input)
	}
}

// withdraw takes an input the CLI has not replayed back out of its queue, so that sending the
// same input to a later run cannot have it handled twice.
func (s *steerSession) withdraw(id string, input *pendingInput) (agent.SteerOutcome, error) {
	ctx, cancel := context.WithTimeout(context.Background(), withdrawWait)
	defer cancel()
	request := withdrawLine{Type: "control_request", RequestID: withdrawPrefix + id,
		Request: withdrawRequest{Subtype: "cancel_async_message", MessageUUID: id}}
	if _, err := s.writeLine(ctx, request); err != nil {
		return input.unconfirmed(errUnconfirmed)
	}
	answers := input.withdrawal
	for {
		select {
		case <-input.replayed:
			return agent.SteerDelivered, nil
		case answer := <-answers:
			switch answer {
			case withdrawn:
				return agent.SteerFailed, errWithdrawn
			case alreadyTaken:
				// The CLI took the input up just before the request; its replay follows.
				answers = nil
			default:
				return input.unconfirmed(errUnconfirmed)
			}
		case <-s.exited:
			return input.unconfirmed(errExited)
		case <-ctx.Done():
			return input.unconfirmed(errUnconfirmed)
		}
	}
}

func (p *pendingInput) unconfirmed(cause error) (agent.SteerOutcome, error) {
	select {
	case <-p.replayed:
		return agent.SteerDelivered, nil
	default:
		return agent.SteerUncertain, cause
	}
}

func (s *steerSession) release(id string) {
	s.mu.Lock()
	delete(s.pending, id)
	settle := s.settleLocked()
	s.mu.Unlock()
	if settle {
		s.stopInput()
	}
}

// settleLocked ends the input phase once no result is owed and no input is in flight. An input
// the CLI still holds starts a turn of its own after the current one, so stdin stays open for it.
func (s *steerSession) settleLocked() bool {
	if s.phase != inputRunning || s.turnOpen || len(s.pending) > 0 {
		return false
	}
	s.phase = inputSettling
	return true
}

func (s *steerSession) stopInput() {
	s.markSettled()
	s.closeStdin()
}

// replayed is called for each stdin message the CLI replays.
func (s *steerSession) replayed(id string) {
	s.mu.Lock()
	s.turnOpen = true
	started := id == s.promptID && s.phase == inputStarting
	if started {
		s.phase = inputRunning
	}
	if input := s.pending[id]; input != nil {
		input.replayOnce.Do(func() { close(input.replayed) })
	}
	s.mu.Unlock()
	if started {
		s.markReady()
	}
}

// turnEnded is called for each result the CLI reports.
func (s *steerSession) turnEnded() {
	s.mu.Lock()
	s.turnOpen = false
	settle := s.settleLocked()
	if s.phase == inputStarting {
		// A turn ended without the prompt being replayed, so no input could be acknowledged.
		s.phase = inputSettling
		settle = true
	}
	s.mu.Unlock()
	if settle {
		s.stopInput()
	}
	s.markReady()
}

func (s *steerSession) withdrawalAnswered(requestID string, answer withdrawal) {
	id, ok := strings.CutPrefix(requestID, withdrawPrefix)
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if input := s.pending[id]; input != nil {
		select {
		case input.withdrawal <- answer:
		default:
		}
	}
}

func (s *steerSession) markReady()   { s.readyOnce.Do(func() { close(s.ready) }) }
func (s *steerSession) markSettled() { s.settledOnce.Do(func() { close(s.settled) }) }
func (s *steerSession) closeStdin()  { s.stdin.Close() }

// writeLine writes one frame. A frame cut short by the deadline would corrupt every later one,
// so the input side is closed and the CLI finishes with what it has.
func (s *steerSession) writeLine(ctx context.Context, value any) (int, error) {
	n, err := s.stdin.WriteJSON(ctx, value)
	if errors.Is(err, cliproc.ErrStdinDone) {
		return n, errExited
	}
	return n, err
}

// inputBroken ends the input phase after a partial frame.
func (s *steerSession) inputBroken() {
	s.mu.Lock()
	if s.phase == inputStarting || s.phase == inputRunning {
		s.phase = inputSettling
	}
	s.mu.Unlock()
	s.markReady()
	s.stopInput()
}

// messageID maps a Baton input ID onto the UUID the CLI replays it under.
func messageID(inputID string) string {
	if id, err := uuid.Parse(inputID); err == nil {
		return id.String()
	}
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte(inputID)).String()
}
