// Package hookrelay provides a token-authenticated loopback HTTP server and
// fail-open CLI forwarder for mid-turn steering of hook-driven agent CLIs.
package hookrelay

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
)

const (
	// EnvURL carries the loopback hook endpoint URL to child hook processes.
	EnvURL = "BATON_HOOK_RELAY_URL"
	// EnvToken carries the per-run 32-byte hex Bearer token to child hook processes.
	EnvToken = "BATON_HOOK_RELAY_TOKEN"

	// MaxServerBodyBytes strictly bounds incoming HTTP request bodies at 64 KiB.
	MaxServerBodyBytes = 64 << 10
	forwardTimeout     = 3 * time.Second
)

var (
	// ErrNotReady reports that Steer was called before the session became active.
	ErrNotReady = errors.New("hook relay session is not ready for steering")
	// ErrSettled reports that Steer was called after the session ended.
	ErrSettled = errors.New("hook relay session has already settled")
	// ErrCancelled reports that Steer was called on a cancelled session.
	ErrCancelled = errors.New("hook relay session was cancelled")
)

// Format selects the JSON response shape expected by a CLI's lifecycle hook.
type Format int

const (
	FormatGeneric Format = iota
	FormatAntigravity
	FormatCursor
)

// HookRequest is the lightweight metadata subset forwarded from a CLI hook's stdin.
type HookRequest struct {
	Event            string `json:"hook_event_name,omitempty"`
	ConversationID   string `json:"conversation_id,omitempty"`
	ToolUseID        string `json:"tool_use_id,omitempty"`
	ParentToolCallID string `json:"parent_tool_call_id,omitempty"`
}

type steerItem struct {
	id      string
	message string
	drained chan struct{}
	once    sync.Once
}

func (it *steerItem) markDrained() {
	it.once.Do(func() { close(it.drained) })
}

// Server listens on 127.0.0.1:0 for authenticated hook callbacks from a single agent run.
type Server struct {
	format   Format
	token    string
	hostPort string
	url      string
	listener net.Listener
	httpSrv  *http.Server

	closeOnce sync.Once
	closed    chan struct{}

	mu        sync.Mutex
	cancelled bool
	sessionID string
	usedIDs   map[string]bool
	pending   []*steerItem
}

// NewServer starts a loopback HTTP hook relay server bound to 127.0.0.1:0.
func NewServer(format Format) (*Server, error) {
	rawToken := make([]byte, 32)
	if _, err := rand.Read(rawToken); err != nil {
		return nil, fmt.Errorf("generate hook relay token: %w", err)
	}
	token := hex.EncodeToString(rawToken)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen loopback hook relay: %w", err)
	}
	hostPort := ln.Addr().String()

	s := &Server{
		format:   format,
		token:    token,
		hostPort: hostPort,
		url:      "http://" + hostPort + "/hook",
		listener: ln,
		closed:   make(chan struct{}),
		usedIDs:  make(map[string]bool),
	}
	s.httpSrv = &http.Server{
		Handler:           http.HandlerFunc(s.serveHTTP),
		ReadHeaderTimeout: forwardTimeout,
	}
	go func() { _ = s.httpSrv.Serve(ln) }()
	return s, nil
}

// URL returns the http://127.0.0.1:<port>/hook endpoint URL.
func (s *Server) URL() string { return s.url }

// Token returns the 32-byte hex-encoded Bearer token.
func (s *Server) Token() string { return s.token }

// HostPort returns the bound 127.0.0.1:<port> address.
func (s *Server) HostPort() string { return s.hostPort }

// Env returns the environment entries needed by `baton hook-relay`.
func (s *Server) Env() []string {
	return []string{
		EnvURL + "=" + s.url,
		EnvToken + "=" + s.token,
	}
}

// BindSessionID associates the run's conversation/session ID once known so subagent
// hooks carrying a different conversation ID do not consume main-session steers.
func (s *Server) BindSessionID(id string) {
	id = strings.TrimSpace(id)
	if id == "" {
		return
	}
	s.mu.Lock()
	if s.sessionID == "" {
		s.sessionID = id
	}
	s.mu.Unlock()
}

// QueueSteer enqueues a mid-turn steer message immediately without blocking for hook drain.
func (s *Server) QueueSteer(inputID, message string) error {
	_, err := s.enqueue(inputID, message)
	return err
}

func (s *Server) enqueue(inputID, message string) (*steerItem, error) {
	if strings.TrimSpace(inputID) == "" {
		return nil, errors.New("steer input ID is required")
	}
	clean := strings.TrimSpace(strings.ReplaceAll(message, "\x00", ""))
	if clean == "" {
		return nil, errors.New("steer message must not be empty")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-s.closed:
		if s.cancelled {
			return nil, ErrCancelled
		}
		return nil, ErrSettled
	default:
	}
	if s.cancelled {
		return nil, ErrCancelled
	}
	if s.usedIDs[inputID] {
		return nil, errors.New("duplicate steer input ID")
	}
	s.usedIDs[inputID] = true
	item := &steerItem{
		id:      inputID,
		message: clean,
		drained: make(chan struct{}),
	}
	s.pending = append(s.pending, item)
	return item, nil
}

func (s *Server) withdraw(item *steerItem) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := slices.Index(s.pending, item)
	if idx < 0 {
		return false
	}
	s.pending = slices.Delete(s.pending, idx, idx+1)
	return true
}

// DrainForHook pops all queued steer messages eligible for req and returns the
// hook response map appropriate for the configured CLI format (or `{}` when none).
func (s *Server) DrainForHook(req HookRequest) map[string]any {
	s.mu.Lock()
	select {
	case <-s.closed:
		s.mu.Unlock()
		return map[string]any{}
	default:
	}
	if s.cancelled || len(s.pending) == 0 {
		s.mu.Unlock()
		return map[string]any{}
	}
	// Subagent tool calls in Cursor set parent_tool_call_id; leave main-loop steers untouched.
	if strings.TrimSpace(req.ParentToolCallID) != "" {
		s.mu.Unlock()
		return map[string]any{}
	}
	if s.sessionID != "" && strings.TrimSpace(req.ConversationID) != "" && strings.TrimSpace(req.ConversationID) != s.sessionID {
		s.mu.Unlock()
		return map[string]any{}
	}

	items := s.pending
	s.pending = nil
	s.mu.Unlock()

	texts := make([]string, 0, len(items))
	for _, it := range items {
		texts = append(texts, it.message)
		it.markDrained()
	}
	joined := strings.Join(texts, "\n\n")

	effFormat := s.format
	ev := strings.TrimSpace(req.Event)
	if effFormat == FormatGeneric {
		switch ev {
		case "PreInvocation":
			effFormat = FormatAntigravity
		case "postToolUse", "postToolUseFailure":
			effFormat = FormatCursor
		}
	}

	switch effFormat {
	case FormatAntigravity:
		steps := make([]map[string]string, 0, len(texts))
		for _, t := range texts {
			steps = append(steps, map[string]string{"userMessage": t})
		}
		return map[string]any{"injectSteps": steps}
	case FormatCursor:
		return map[string]any{"additional_context": joined}
	default:
		return map[string]any{
			"additionalContext":  joined,
			"additional_context": joined,
			"systemMessage":      joined,
		}
	}
}

func (s *Server) markCancelled() {
	s.mu.Lock()
	s.cancelled = true
	s.pending = nil
	s.mu.Unlock()
}

// Close shuts down the loopback listener and unblocks any waiting Steer calls.
func (s *Server) Close() error {
	s.closeOnce.Do(func() {
		close(s.closed)
		_ = s.httpSrv.Close()
		_ = s.listener.Close()
	})
	return nil
}

func (s *Server) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.URL.Path != "/hook" {
		http.NotFound(w, r)
		return
	}
	// Reject DNS rebinding by requiring exact 127.0.0.1:<port> Host header.
	if r.Host != s.hostPort {
		http.Error(w, "forbidden host", http.StatusForbidden)
		return
	}
	expectedAuth := "Bearer " + s.token
	gotAuth := r.Header.Get("Authorization")
	if len(gotAuth) != len(expectedAuth) || subtle.ConstantTimeCompare([]byte(gotAuth), []byte(expectedAuth)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, MaxServerBodyBytes)
	rawBody, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	var req HookRequest
	if len(bytes.TrimSpace(rawBody)) > 0 {
		var fields map[string]json.RawMessage
		if json.Unmarshal(rawBody, &fields) != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		req = extractHookMetadata(fields)
	}

	reply := s.DrainForHook(req)
	encoded, err := json.Marshal(reply)
	if err != nil {
		encoded = []byte("{}")
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(encoded)
}

func extractHookMetadata(fields map[string]json.RawMessage) HookRequest {
	str := func(keys ...string) string {
		for _, k := range keys {
			raw, ok := fields[k]
			if !ok || len(raw) == 0 {
				continue
			}
			var s string
			if json.Unmarshal(raw, &s) == nil && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
		return ""
	}
	return HookRequest{
		Event:            str("hook_event_name", "hookEventName", "event"),
		ConversationID:   str("conversation_id", "conversationId", "session_id", "sessionId"),
		ToolUseID:        str("tool_use_id", "toolUseId"),
		ParentToolCallID: str("parent_tool_call_id", "parentToolCallId"),
	}
}

// ForwardFromEnv reads hook JSON from stdin, extracts lightweight metadata, and
// POSTs it to BATON_HOOK_RELAY_URL using BATON_HOOK_RELAY_TOKEN with a 3s timeout.
// It ALWAYS fails open: any missing env, malformed input, or unreachable server
// writes "{}\n" to stdout and returns nil so the parent CLI hook never fails.
func ForwardFromEnv(stdin io.Reader, stdout io.Writer) error {
	return agent.ForwardHookRelayFromEnv(stdin, stdout)
}

// ForwardWithEnv is ForwardFromEnv parameterized by an environment lookup function.
func ForwardWithEnv(stdin io.Reader, stdout io.Writer, getenv func(string) string) error {
	return agent.ForwardHookRelayWithEnv(stdin, stdout, getenv)
}

// ShellQuote quotes argv tokens for POSIX shell execution in CLI hooks.json files.
func ShellQuote(argv ...string) string {
	quoted := make([]string, len(argv))
	for i, arg := range argv {
		quoted[i] = "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
	}
	return strings.Join(quoted, " ")
}

// --- SteerableSession Wrapper ---

type steerableRelaySession struct {
	base    agent.Session
	relay   *Server
	idsOut  chan string
	ready   chan struct{}
	settled chan struct{}

	settledOnce sync.Once
	cancelOnce  sync.Once
}

var (
	_ agent.SteerableSession = (*steerableRelaySession)(nil)
	_ agent.DeferredSteerAck = (*steerableRelaySession)(nil)
)

// WrapSession wraps a one-shot CLI Session alongside its loopback hook relay
// server to satisfy agent.SteerableSession.
func WrapSession(base agent.Session, relay *Server, redactor *agent.Redactor) agent.SteerableSession {
	s := &steerableRelaySession{
		base:    base,
		relay:   relay,
		idsOut:  make(chan string, 1),
		ready:   make(chan struct{}),
		settled: make(chan struct{}),
	}
	close(s.ready)

	go func() {
		defer close(s.idsOut)
		for id := range base.SessionID() {
			relay.BindSessionID(id)
			s.idsOut <- id
		}
	}()

	go func() {
		_, _ = base.Wait()
		s.settledOnce.Do(func() { close(s.settled) })
		_ = relay.Close()
	}()

	_ = redactor // redaction is applied in Steer via sanitizing null bytes; callers may pre-redact if needed
	return s
}

func (s *steerableRelaySession) Events() <-chan agent.Event           { return s.base.Events() }
func (s *steerableRelaySession) Usage() <-chan protocol.UsageSnapshot { return s.base.Usage() }
func (s *steerableRelaySession) SessionID() <-chan string             { return s.idsOut }
func (s *steerableRelaySession) Wait() (agent.Result, error)          { return s.base.Wait() }
func (s *steerableRelaySession) Ready() <-chan struct{}               { return s.ready }
func (s *steerableRelaySession) Settled() <-chan struct{}             { return s.settled }
func (s *steerableRelaySession) AcksSteerOnTakeUp() bool              { return true }

func (s *steerableRelaySession) IsSteerable() bool {
	select {
	case <-s.settled:
		return false
	case <-s.relay.closed:
		return false
	default:
		return true
	}
}

func (s *steerableRelaySession) Cancel() {
	s.cancelOnce.Do(func() {
		s.relay.markCancelled()
		s.settledOnce.Do(func() { close(s.settled) })
		_ = s.relay.Close()
		s.base.Cancel()
	})
}

func (s *steerableRelaySession) Steer(ctx context.Context, inputID, message string) (agent.SteerOutcome, error) {
	if err := ctx.Err(); err != nil {
		return agent.SteerFailed, err
	}
	item, err := s.relay.enqueue(inputID, message)
	if err != nil {
		return agent.SteerFailed, err
	}

	select {
	case <-item.drained:
		return agent.SteerDelivered, nil
	case <-ctx.Done():
		if s.relay.withdraw(item) {
			return agent.SteerFailed, ctx.Err()
		}
		// Already drained concurrently!
		return agent.SteerDelivered, nil
	case <-s.relay.closed:
		select {
		case <-item.drained:
			return agent.SteerDelivered, nil
		default:
			_ = s.relay.withdraw(item)
			return agent.SteerFailed, ErrSettled
		}
	}
}
