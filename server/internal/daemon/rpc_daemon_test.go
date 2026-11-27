package daemon

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"baton/server/pkg/agent/pi"
	"baton/server/pkg/protocol"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

// TestFakeDaemonRPCPiHelper acts as a deterministic fake Pi 1.6.1 `--mode rpc` executable
// for end-to-end daemon tests without invoking any real Pi CLI.
func TestFakeDaemonRPCPiHelper(t *testing.T) {
	scenario := os.Getenv("FAKE_DAEMON_RPC_SCENARIO")
	if scenario == "" {
		return
	}
	var passedArgs []string
	for i, arg := range os.Args {
		if arg == "--" {
			passedArgs = os.Args[i+1:]
			break
		}
	}
	if len(passedArgs) > 0 && passedArgs[0] == "--version" {
		fmt.Println("1.6.1")
		os.Exit(0)
	}
	if err := runFakeDaemonRPCPi(scenario, passedArgs); err != nil {
		fmt.Fprintf(os.Stderr, "fake daemon rpc pi error: %v\n", err)
		os.Exit(2)
	}
	os.Exit(0)
}

func fakeDaemonRPCPi(t *testing.T, scenario string, extraEnv ...string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var script strings.Builder
	script.WriteString("#!/bin/sh\nset -eu\n")
	fmt.Fprintf(&script, "export FAKE_DAEMON_RPC_SCENARIO=%q\n", scenario)
	for _, kv := range extraEnv {
		fmt.Fprintf(&script, "export %s\n", kv)
	}
	fmt.Fprintf(&script, "exec %q -test.run=^TestFakeDaemonRPCPiHelper$ -- \"$@\"\n", exe)
	path := filepath.Join(t.TempDir(), "fake-rpc-pi")
	if err := os.WriteFile(path, []byte(script.String()), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func runFakeDaemonRPCPi(scenario string, passedArgs []string) error {
	recordDir := os.Getenv("FAKE_DAEMON_RPC_RECORD_DIR")
	runID := os.Getenv("BATON_RUN_ID")
	if recordDir != "" {
		_ = os.WriteFile(filepath.Join(recordDir, "argv-"+runID), []byte(strings.Join(passedArgs, "\n")+"\n"), 0600)
		_ = os.WriteFile(filepath.Join(recordDir, "env-"+runID), []byte(strings.Join(os.Environ(), "\n")+"\n"), 0600)
		if cwd, err := os.Getwd(); err == nil {
			_ = os.WriteFile(filepath.Join(recordDir, "cwd-"+runID), []byte(cwd), 0600)
		}
	}

	in := bufio.NewReader(os.Stdin)
	out := os.Stdout
	var received []map[string]any
	saveReceived := func() {
		if recordDir != "" {
			data, _ := json.Marshal(received)
			_ = os.WriteFile(filepath.Join(recordDir, "stdin-"+runID+".json"), data, 0600)
		}
	}
	defer saveReceived()

	readCmd := func() (map[string]any, error) {
		line, err := in.ReadBytes('\n')
		if err != nil && len(line) == 0 {
			return nil, err
		}
		line = bytes.TrimRight(line, "\r\n")
		var cmd map[string]any
		if err := json.Unmarshal(line, &cmd); err != nil {
			return nil, err
		}
		received = append(received, cmd)
		saveReceived()
		return cmd, nil
	}
	writeLine := func(v any) error {
		data, err := json.Marshal(v)
		if err != nil {
			return err
		}
		_, err = out.Write(append(data, '\n'))
		return err
	}

	switch scenario {
	case "steer_and_final_text":
		cmd, err := readCmd()
		if err != nil || cmd["type"] != "get_state" {
			return fmt.Errorf("expected get_state, got %v (%v)", cmd, err)
		}
		_ = writeLine(map[string]any{
			"id": cmd["id"], "type": "response", "command": "get_state", "success": true,
			"data": map[string]any{"sessionId": "rpc-state-sess-1"},
		})
		cmd, err = readCmd()
		if err != nil || cmd["type"] != "prompt" {
			return fmt.Errorf("expected prompt, got %v (%v)", cmd, err)
		}
		_ = writeLine(map[string]any{
			"id": cmd["id"], "type": "response", "command": "prompt", "success": true,
			"data": map[string]any{"disposition": "started"},
		})
		_ = writeLine(map[string]any{"type": "agent_start"})

		// Wait for steer 1 (delivered) and steer 2 (rejected).
		steer1, err := readCmd()
		if err != nil {
			return err
		}
		_ = writeLine(map[string]any{
			"id": steer1["id"], "type": "response", "command": "steer", "success": true,
			"data": map[string]any{"disposition": "queued"},
		})

		steer2, err := readCmd()
		if err != nil {
			return err
		}
		_ = writeLine(map[string]any{
			"id": steer2["id"], "type": "response", "command": "steer", "success": false,
			"error": "rejected steer with " + testRunToken,
		})

		// Emit a >256 KiB UTF-8 final text containing the run token so daemon must redact and cap it.
		bigText := "token=" + testRunToken + " " + strings.Repeat("你", 90000) // ~270 KiB UTF-8
		_ = writeLine(map[string]any{
			"type": "message_end",
			"message": map[string]any{
				"role": "assistant", "provider": "test", "model": "test", "stopReason": "stop",
				"content": []map[string]any{{"type": "text", "text": bigText}},
				"usage":   map[string]any{"input": 4, "output": 6, "totalTokens": 10},
			},
		})
		_ = writeLine(map[string]any{"type": "agent_end", "willRetry": false})
		_ = writeLine(map[string]any{"type": "agent_settled", "aborted": false})
		for {
			if _, err := readCmd(); err != nil {
				return nil
			}
		}

	case "steer_crash_uncertain":
		cmd, err := readCmd()
		if err != nil {
			return err
		}
		_ = writeLine(map[string]any{
			"id": cmd["id"], "type": "response", "command": "get_state", "success": true,
			"data": map[string]any{"sessionId": "rpc-crash-sess"},
		})
		cmd, err = readCmd()
		if err != nil {
			return err
		}
		_ = writeLine(map[string]any{
			"id": cmd["id"], "type": "response", "command": "prompt", "success": true,
			"data": map[string]any{"disposition": "started"},
		})
		_ = writeLine(map[string]any{"type": "agent_start"})
		// Read steer then crash before replying.
		if _, err := readCmd(); err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "unexpected process exit")
		os.Exit(1)

	case "chat_echo":
		cmd, err := readCmd()
		if err != nil {
			return err
		}
		_ = writeLine(map[string]any{
			"id": cmd["id"], "type": "response", "command": "get_state", "success": true,
			"data": map[string]any{"sessionId": "chat-sess-new"},
		})
		cmd, err = readCmd()
		if err != nil {
			return err
		}
		if recordDir != "" {
			_ = os.WriteFile(filepath.Join(recordDir, "prompt-"+runID), []byte(fmt.Sprint(cmd["message"])), 0600)
		}
		_ = writeLine(map[string]any{
			"id": cmd["id"], "type": "response", "command": "prompt", "success": true,
			"data": map[string]any{"disposition": "started"},
		})
		_ = writeLine(map[string]any{
			"type": "message_end",
			"message": map[string]any{
				"role": "assistant", "provider": "test", "model": "test", "stopReason": "stop",
				"content": []map[string]any{{"type": "text", "text": "chat reply ok"}},
			},
		})
		_ = writeLine(map[string]any{"type": "agent_settled", "aborted": false})
		_, _ = io.ReadAll(in)
		return nil

	case "chat_restart_holder":
		if recordDir != "" {
			_ = os.WriteFile(filepath.Join(recordDir, "started-"+runID), []byte("1"), 0600)
		}
		cmd, err := readCmd()
		if err != nil {
			return err
		}
		_ = writeLine(map[string]any{
			"id": cmd["id"], "type": "response", "command": "get_state", "success": true,
			"data": map[string]any{"sessionId": "chat-restart-" + runID},
		})
		cmd, err = readCmd()
		if err != nil {
			return err
		}
		_ = writeLine(map[string]any{
			"id": cmd["id"], "type": "response", "command": "prompt", "success": true,
			"data": map[string]any{"disposition": "started"},
		})
		// If run 1, wait until abort/EOF (cancellation) before exiting.
		// If run 2, complete immediately.
		if os.Getenv("FAKE_HOLD_RUN_ID") == runID {
			for {
				c, err := readCmd()
				if err != nil {
					break
				}
				if c["type"] == "abort" {
					_ = writeLine(map[string]any{"id": c["id"], "type": "response", "command": "abort", "success": true})
					_ = writeLine(map[string]any{"type": "agent_settled", "aborted": true})
				}
			}
			return nil
		}
		_ = writeLine(map[string]any{
			"type": "message_end",
			"message": map[string]any{
				"role": "assistant", "provider": "test", "model": "test", "stopReason": "stop",
				"content": []map[string]any{{"type": "text", "text": "run2 done"}},
			},
		})
		_ = writeLine(map[string]any{"type": "agent_settled", "aborted": false})
		_, _ = io.ReadAll(in)
		return nil
	}
	return fmt.Errorf("unknown fake daemon RPC scenario %q", scenario)
}

func TestDaemonRPCSteerLifecycleWSHeartbeatDedupAndFinalText(t *testing.T) {
	recordDir := t.TempDir()
	runID, runtimeID, agentID, workspaceID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	input1ID, input2ID := uuid.New(), uuid.New()

	work := t.TempDir()
	cfg := Config{
		PAT: testPAT, WorkspaceID: workspaceID.String(), DataDir: t.TempDir(),
		BrowseRoot: work, MachineName: "rpc-test", MaxConcurrency: 1,
		SkillScanDirs: []string{}, LocalUserConfigDir: t.TempDir(),
		PiBinary:             fakeDaemonRPCPi(t, "steer_and_final_text", fmt.Sprintf("FAKE_DAEMON_RPC_RECORD_DIR=%q", recordDir)),
		PollInterval:         time.Hour,
		WSHeartbeatInterval:  80 * time.Millisecond,
		RunHeartbeatInterval: 30 * time.Millisecond,
	}

	var (
		claims            atomic.Int32
		startCalls        []bool
		startMu           sync.Mutex
		steerableReady    = make(chan struct{})
		steerableOnce     sync.Once
		wsSendSteer       = make(chan protocol.SteerRunPayload, 4)
		input1AckCount    atomic.Int32
		input1FirstAckErr = make(chan struct{})
		input1Delivered   = make(chan struct{})
		input2AckCh       = make(chan protocol.AckRunInputRequest, 2)
		sessionPutCh      = make(chan string, 2)
		finishedCh        = make(chan protocol.FinishRunRequest, 1)
		hbPendingReady    atomic.Bool
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/daemon/register":
			respond(t, w, protocol.RegisterResponse{Runtimes: []protocol.RegisteredRuntime{{ID: runtimeID, Generation: 1}}})
		case "/api/daemon/ws":
			conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			defer conn.Close()
			var wsMu sync.Mutex
			writeWS := func(v any) error {
				wsMu.Lock()
				defer wsMu.Unlock()
				return conn.WriteJSON(v)
			}
			done := make(chan struct{})
			go func() {
				defer close(done)
				for {
					var msg protocol.Envelope
					if err := conn.ReadJSON(&msg); err != nil {
						return
					}
					if msg.Type == protocol.TypeHeartbeat {
						_ = writeWS(frame(protocol.TypeHeartbeatAck, "", protocol.HeartbeatAckPayload{Online: true}))
					}
				}
			}()
			for {
				select {
				case <-done:
					return
				case payload := <-wsSendSteer:
					if writeWS(frame(protocol.TypeSteerRun, "", payload)) != nil {
						return
					}
				}
			}
		case "/api/daemon/runs/claim":
			if claims.Add(1) > 1 {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			respond(t, w, protocol.RunExecutionBundle{
				Run:      protocol.RunDescriptor{ID: runID, AgentID: agentID, WorkspaceID: workspaceID, IssueID: uuid.New()},
				RunToken: testRunToken,
				Issue:    protocol.IssueSnapshot{Identifier: "RPC-1", Title: "RPC steer test", StatusKey: "in_progress", Priority: "high", Description: "body"},
			})
		case runRoute(runID, "start"):
			in := readRequest[protocol.StartRunRequest](t, r)
			startMu.Lock()
			startCalls = append(startCalls, in.Steerable)
			startMu.Unlock()
			if in.Steerable {
				steerableOnce.Do(func() { close(steerableReady) })
			}
			respond(t, w, protocol.StartRunResponse{RunID: runID, Status: "running", Steerable: in.Steerable})
		case runRoute(runID, "heartbeat"):
			_ = readRequest[protocol.RunHeartbeatRequest](t, r)
			var pending []protocol.PendingRunInput
			if hbPendingReady.Load() {
				// Return duplicate input1 (must re-ack from cache without rewriting stdin) AND new input2 (heartbeat fallback).
				pending = []protocol.PendingRunInput{
					{ID: input1ID, Text: "steer one via ws"},
					{ID: input2ID, Text: "steer two via heartbeat"},
				}
			}
			respond(t, w, protocol.RunHeartbeatResponse{
				RunID: runID, Status: "running", LeaseUntil: time.Now().Add(runLease), PendingInputs: pending,
			})
		case runRoute(runID, "inputs/"+input1ID.String()+"/ack"):
			in := readRequest[protocol.AckRunInputRequest](t, r)
			if in.Status != "delivered" {
				t.Errorf("input1 ack status = %q, want delivered", in.Status)
			}
			n := input1AckCount.Add(1)
			if n == 1 {
				// Simulate a non-fence permanent HTTP failure on first ack so daemon clears inFlight while keeping cached outcome.
				w.WriteHeader(http.StatusUnprocessableEntity)
				respond(t, w, map[string]any{"error": map[string]string{"code": "transient_test_miss"}})
				close(input1FirstAckErr)
				return
			}
			if n == 2 {
				close(input1Delivered)
			}
			respond(t, w, protocol.AckRunInputResponse{InputID: input1ID, Status: in.Status})
		case runRoute(runID, "inputs/"+input2ID.String()+"/ack"):
			in := readRequest[protocol.AckRunInputRequest](t, r)
			select {
			case input2AckCh <- in:
			default:
			}
			respond(t, w, protocol.AckRunInputResponse{InputID: input2ID, Status: in.Status})
		case runRoute(runID, "events"):
			in := readRequest[protocol.EventsBatchRequest](t, r)
			respond(t, w, protocol.EventsBatchResponse{AckedSeq: in.Events[len(in.Events)-1].Seq})
		case runRoute(runID, "usage"):
			w.WriteHeader(http.StatusNoContent)
		case runRoute(runID, "session"):
			in := readRequest[protocol.SessionUpdateRequest](t, r)
			select {
			case sessionPutCh <- in.SessionID:
			default:
			}
			w.WriteHeader(http.StatusNoContent)
		case runRoute(runID, "finish"):
			in := readRequest[protocol.FinishRunRequest](t, r)
			respond(t, w, protocol.FinishRunResponse{RunID: runID, Status: in.Outcome})
			finishedCh <- in
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	cfg.APIURL = server.URL

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Run(ctx, cfg) }()

	// Wait for StartRun(steerable=true), then dispatch steer 1 over WS.
	receive(t, steerableReady)
	wsSendSteer <- protocol.SteerRunPayload{RunID: runID, InputID: input1ID, Text: "steer one via ws"}

	// Wait for first ack attempt to fail (422), then trigger BOTH duplicate WS steer AND heartbeat PendingInputs!
	receive(t, input1FirstAckErr)
	hbPendingReady.Store(true)
	wsSendSteer <- protocol.SteerRunPayload{RunID: runID, InputID: input1ID, Text: "steer one via ws"}

	receive(t, input1Delivered)
	ack2 := receive(t, input2AckCh)
	if ack2.Status != "failed" || !strings.Contains(ack2.FailureReason, "[REDACTED]") || strings.Contains(ack2.FailureReason, testRunToken) {
		t.Fatalf("input2 ack = %+v, want failed with redacted reason", ack2)
	}

	gotSess := receive(t, sessionPutCh)
	if gotSess != "rpc-state-sess-1" {
		t.Fatalf("PutSession = %q, want rpc-state-sess-1", gotSess)
	}

	fin := receive(t, finishedCh)
	cancel()
	if err := receive(t, done); err != nil {
		t.Fatal(err)
	}

	startMu.Lock()
	gotStarts := slices.Clone(startCalls)
	startMu.Unlock()
	if !slices.Equal(gotStarts, []bool{false, true}) {
		t.Fatalf("StartRun steerable sequence = %v, want [false true]", gotStarts)
	}

	if fin.Outcome != "completed" || fin.SessionID != "rpc-state-sess-1" {
		t.Fatalf("FinishRun = %+v", fin)
	}
	if len(fin.FinalText) == 0 || len(fin.FinalText) > maxFinalTextBytes || !utf8.ValidString(fin.FinalText) {
		t.Fatalf("FinalText invalid length=%d valid=%v", len(fin.FinalText), utf8.ValidString(fin.FinalText))
	}
	if strings.Contains(fin.FinalText, testRunToken) || !strings.Contains(fin.FinalText, "token=[REDACTED]") {
		t.Fatalf("FinalText did not redact run token: %.80q", fin.FinalText)
	}

	// Verify Pi stdin received input1 EXACTLY ONCE (re-ack came from cache, never duplicated stdin!).
	rawCmds, err := os.ReadFile(filepath.Join(recordDir, "stdin-"+runID.String()+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var cmds []map[string]any
	if err := json.Unmarshal(rawCmds, &cmds); err != nil {
		t.Fatal(err)
	}
	var input1Count, input2Count int
	for _, c := range cmds {
		if c["type"] == "steer" {
			switch c["id"] {
			case input1ID.String():
				input1Count++
			case input2ID.String():
				input2Count++
			}
		}
	}
	if input1Count != 1 || input2Count != 1 {
		t.Fatalf("Pi stdin steer counts = (input1:%d, input2:%d), want (1, 1); cmds=%s", input1Count, input2Count, rawCmds)
	}
	if input1AckCount.Load() < 2 {
		t.Fatalf("expected HTTP re-ack for cached input1, got %d acks", input1AckCount.Load())
	}

	argvRaw, err := os.ReadFile(filepath.Join(recordDir, "argv-"+runID.String()))
	if err != nil {
		t.Fatal(err)
	}
	argv := string(argvRaw)
	if !strings.Contains(argv, "--mode\nrpc\n") || strings.Contains(argv, "--print") {
		t.Fatalf("unexpected RPC argv:\n%s", argv)
	}
	envRaw, err := os.ReadFile(filepath.Join(recordDir, "env-"+runID.String()))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(envRaw), "BATON_RUN_SCOPE=issue\n") {
		t.Fatalf("missing BATON_RUN_SCOPE=issue in child env")
	}
}

func TestDaemonRPCSteerUncertainOnCrash(t *testing.T) {
	runID, runtimeID, agentID, workspaceID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	inputID := uuid.New()
	cfg := Config{
		PAT: testPAT, WorkspaceID: workspaceID.String(), DataDir: t.TempDir(),
		BrowseRoot: t.TempDir(), MachineName: "crash-test", MaxConcurrency: 1,
		SkillScanDirs: []string{}, LocalUserConfigDir: t.TempDir(),
		PiBinary:             fakeDaemonRPCPi(t, "steer_crash_uncertain"),
		PollInterval:         time.Hour,
		WSHeartbeatInterval:  80 * time.Millisecond,
		RunHeartbeatInterval: 30 * time.Millisecond,
	}

	var (
		claims         atomic.Int32
		steerableReady = make(chan struct{})
		steerableOnce  sync.Once
		wsSendSteer    = make(chan protocol.SteerRunPayload, 1)
		ackCh          = make(chan protocol.AckRunInputRequest, 1)
		finishedCh     = make(chan protocol.FinishRunRequest, 1)
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/daemon/register":
			respond(t, w, protocol.RegisterResponse{Runtimes: []protocol.RegisteredRuntime{{ID: runtimeID, Generation: 1}}})
		case "/api/daemon/ws":
			conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()
			var wsMu sync.Mutex
			writeWS := func(v any) error {
				wsMu.Lock()
				defer wsMu.Unlock()
				return conn.WriteJSON(v)
			}
			done := make(chan struct{})
			go func() {
				defer close(done)
				for {
					var msg protocol.Envelope
					if err := conn.ReadJSON(&msg); err != nil {
						return
					}
					if msg.Type == protocol.TypeHeartbeat {
						_ = writeWS(frame(protocol.TypeHeartbeatAck, "", protocol.HeartbeatAckPayload{Online: true}))
					}
				}
			}()
			for {
				select {
				case <-done:
					return
				case payload := <-wsSendSteer:
					_ = writeWS(frame(protocol.TypeSteerRun, "", payload))
				}
			}
		case "/api/daemon/runs/claim":
			if claims.Add(1) > 1 {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			respond(t, w, protocol.RunExecutionBundle{
				Run:      protocol.RunDescriptor{ID: runID, AgentID: agentID, WorkspaceID: workspaceID, IssueID: uuid.New()},
				RunToken: testRunToken,
				Issue:    protocol.IssueSnapshot{Identifier: "RPC-2", Title: "Crash steer", StatusKey: "in_progress", Priority: "low"},
			})
		case runRoute(runID, "start"):
			in := readRequest[protocol.StartRunRequest](t, r)
			if in.Steerable {
				steerableOnce.Do(func() { close(steerableReady) })
			}
			respond(t, w, protocol.StartRunResponse{RunID: runID, Status: "running", Steerable: in.Steerable})
		case runRoute(runID, "heartbeat"):
			respond(t, w, protocol.RunHeartbeatResponse{RunID: runID, Status: "running", LeaseUntil: time.Now().Add(runLease)})
		case runRoute(runID, "inputs/"+inputID.String()+"/ack"):
			in := readRequest[protocol.AckRunInputRequest](t, r)
			select {
			case ackCh <- in:
			default:
			}
			respond(t, w, protocol.AckRunInputResponse{InputID: inputID, Status: in.Status})
		case runRoute(runID, "events"):
			in := readRequest[protocol.EventsBatchRequest](t, r)
			respond(t, w, protocol.EventsBatchResponse{AckedSeq: in.Events[len(in.Events)-1].Seq})
		case runRoute(runID, "session"):
			w.WriteHeader(http.StatusNoContent)
		case runRoute(runID, "finish"):
			in := readRequest[protocol.FinishRunRequest](t, r)
			respond(t, w, protocol.FinishRunResponse{RunID: runID, Status: in.Outcome})
			finishedCh <- in
		}
	}))
	defer server.Close()
	cfg.APIURL = server.URL

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Run(ctx, cfg) }()

	receive(t, steerableReady)
	wsSendSteer <- protocol.SteerRunPayload{RunID: runID, InputID: inputID, Text: "crash mid-steer"}

	ack := receive(t, ackCh)
	if ack.Status != "uncertain" || ack.FailureReason == "" {
		t.Fatalf("expected uncertain ack on crash, got %+v", ack)
	}
	fin := receive(t, finishedCh)
	cancel()
	if err := receive(t, done); err != nil {
		t.Fatal(err)
	}
	if fin.Outcome != "failed" {
		t.Fatalf("expected failed finish after crash, got %+v", fin)
	}
}

func TestDaemonRPCChatLocalSessionFallbackAndResumed(t *testing.T) {
	for _, hasFile := range []bool{false, true} {
		name := "missing_local_session_uses_transcript"
		if hasFile {
			name = "existing_local_session_resumes"
		}
		t.Run(name, func(t *testing.T) {
			recordDir := t.TempDir()
			dataDir, err := canonicalPath(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			runID, agentID, chatID := uuid.New(), uuid.New(), uuid.New()
			storedSess := "chat-saved-session-9"
			if hasFile {
				writeTestFile(t, filepath.Join(dataDir, "sessions", agentID.String(), "2026-11-27_"+storedSess+".jsonl"),
					`{"type":"session","id":"`+storedSess+`"}`+"\n")
			}

			finishedCh := make(chan protocol.FinishRunRequest, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, action := filepath.Split(r.URL.Path)
				switch action {
				case "start":
					in := readRequest[protocol.StartRunRequest](t, r)
					respond(t, w, protocol.StartRunResponse{RunID: runID, Status: "running", Steerable: in.Steerable})
				case "heartbeat":
					respond(t, w, protocol.RunHeartbeatResponse{RunID: runID, Status: "running", LeaseUntil: time.Now().Add(runLease)})
				case "events":
					in := readRequest[protocol.EventsBatchRequest](t, r)
					respond(t, w, protocol.EventsBatchResponse{AckedSeq: in.Events[len(in.Events)-1].Seq})
				case "session":
					w.WriteHeader(http.StatusNoContent)
				case "finish":
					in := readRequest[protocol.FinishRunRequest](t, r)
					respond(t, w, protocol.FinishRunResponse{RunID: runID, Status: in.Outcome})
					finishedCh <- in
				}
			}))
			defer server.Close()

			cfg := Config{APIURL: server.URL, PAT: testPAT, WorkspaceID: uuid.NewString(), DataDir: dataDir, Log: io.Discard, RunHeartbeatInterval: 30 * time.Millisecond}
			client, err := newClient(cfg, "")
			if err != nil {
				t.Fatal(err)
			}
			d := &daemon{
				cfg:     cfg,
				client:  client,
				runtime: protocol.RegisteredRuntime{ID: uuid.New(), MachineID: "here", Generation: 1},
				adapter: newRPCAdapterForTest(t, "chat_echo", fmt.Sprintf("FAKE_DAEMON_RPC_RECORD_DIR=%q", recordDir)),
				skills:  SkillManager{DataDir: dataDir},
			}
			bundle := &protocol.RunExecutionBundle{
				Run:      protocol.RunDescriptor{ID: runID, Scope: "chat", ChatID: &chatID, AgentID: agentID, SessionID: storedSess},
				RunToken: testRunToken,
				Chat: &protocol.ChatExecutionSnapshot{
					ID:          chatID,
					Title:       "Private planning",
					TurnSeq:     2,
					TriggerBody: "Summarize step 2",
					History: []protocol.ChatHistoryMessage{
						{TurnSeq: 1, Role: "user", AuthorName: "Ada", Body: "Prior turn context"},
						{TurnSeq: 1, Role: "assistant", AuthorName: "Bot", Body: "Prior answer"},
					},
				},
			}
			d.execute(t.Context(), t.Context(), bundle, time.Now().Add(runLease), func(err error) { t.Error(err) })
			fin := receive(t, finishedCh)
			if fin.Outcome != "completed" || fin.FinalText != "chat reply ok" {
				t.Fatalf("chat run finish = %+v", fin)
			}

			argvBytes, err := os.ReadFile(filepath.Join(recordDir, "argv-"+runID.String()))
			if err != nil {
				t.Fatal(err)
			}
			argv := string(argvBytes)
			promptBytes, err := os.ReadFile(filepath.Join(recordDir, "prompt-"+runID.String()))
			if err != nil {
				t.Fatal(err)
			}
			prompt := string(promptBytes)
			cwdBytes, err := os.ReadFile(filepath.Join(recordDir, "cwd-"+runID.String()))
			if err != nil {
				t.Fatal(err)
			}
			envBytes, err := os.ReadFile(filepath.Join(recordDir, "env-"+runID.String()))
			if err != nil {
				t.Fatal(err)
			}

			wantCwd := filepath.Join(dataDir, "chats", chatID.String())
			gotCwd, err := canonicalPath(string(cwdBytes))
			if err != nil || gotCwd != wantCwd {
				t.Fatalf("chat cwd = %q, want %q", gotCwd, wantCwd)
			}
			if !strings.Contains(string(envBytes), "BATON_RUN_SCOPE=chat\n") {
				t.Fatal("chat run missing BATON_RUN_SCOPE=chat")
			}

			if hasFile {
				if !strings.Contains(argv, "--session-id\n"+storedSess+"\n") {
					t.Fatalf("resumed chat omitted --session-id:\n%s", argv)
				}
				if prompt != "Summarize step 2" {
					t.Fatalf("resumed chat prompt = %q, want only trigger body", prompt)
				}
			} else {
				if strings.Contains(argv, "--session-id") {
					t.Fatalf("missing local session still passed --session-id:\n%s", argv)
				}
				if !strings.Contains(prompt, "Prior turn context") || !strings.Contains(prompt, "Summarize step 2") {
					t.Fatalf("fresh fallback chat prompt missing transcript or trigger:\n%s", prompt)
				}
			}
		})
	}
}

func TestDaemonChatRestartHoldsDirLockThroughFinishRun(t *testing.T) {
	recordDir := t.TempDir()
	dataDir, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	run1ID, run2ID := uuid.New(), uuid.New()
	chatID, agentID := uuid.New(), uuid.New()

	run1Started := make(chan struct{})
	run1FinishEntered := make(chan struct{})
	run1FinishRelease := make(chan struct{})
	run2Finished := make(chan protocol.FinishRunRequest, 1)
	var run1StartOnce sync.Once

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var id uuid.UUID
		switch {
		case strings.Contains(r.URL.Path, run1ID.String()):
			id = run1ID
		case strings.Contains(r.URL.Path, run2ID.String()):
			id = run2ID
		}
		_, action := filepath.Split(r.URL.Path)
		switch action {
		case "start":
			in := readRequest[protocol.StartRunRequest](t, r)
			if id == run1ID && in.Steerable {
				run1StartOnce.Do(func() { close(run1Started) })
			}
			respond(t, w, protocol.StartRunResponse{RunID: id, Status: "running", Steerable: in.Steerable})
		case "heartbeat":
			respond(t, w, protocol.RunHeartbeatResponse{RunID: id, Status: "running", LeaseUntil: time.Now().Add(runLease)})
		case "events":
			in := readRequest[protocol.EventsBatchRequest](t, r)
			respond(t, w, protocol.EventsBatchResponse{AckedSeq: in.Events[len(in.Events)-1].Seq})
		case "session":
			w.WriteHeader(http.StatusNoContent)
		case "finish":
			in := readRequest[protocol.FinishRunRequest](t, r)
			if id == run1ID {
				close(run1FinishEntered)
				<-run1FinishRelease
			}
			respond(t, w, protocol.FinishRunResponse{RunID: id, Status: in.Outcome})
			if id == run2ID {
				run2Finished <- in
			}
		}
	}))
	defer server.Close()

	cfg := Config{APIURL: server.URL, PAT: testPAT, WorkspaceID: uuid.NewString(), DataDir: dataDir, Log: io.Discard, RunHeartbeatInterval: 30 * time.Millisecond}
	client, err := newClient(cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	d := &daemon{
		cfg:     cfg,
		client:  client,
		runtime: protocol.RegisteredRuntime{ID: uuid.New(), MachineID: "here", Generation: 1},
		adapter: newRPCAdapterForTest(t, "chat_restart_holder",
			fmt.Sprintf("FAKE_DAEMON_RPC_RECORD_DIR=%q", recordDir),
			fmt.Sprintf("FAKE_HOLD_RUN_ID=%q", run1ID.String()),
		),
		skills: SkillManager{DataDir: dataDir},
	}

	makeBundle := func(id uuid.UUID) *protocol.RunExecutionBundle {
		return &protocol.RunExecutionBundle{
			Run:      protocol.RunDescriptor{ID: id, Scope: "chat", ChatID: &chatID, AgentID: agentID},
			RunToken: testRunToken,
			Chat:     &protocol.ChatExecutionSnapshot{ID: chatID, TurnSeq: 1, TriggerBody: "hello"},
		}
	}

	run1Ctx, cancelRun1 := context.WithCancel(t.Context())
	defer cancelRun1()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		d.execute(t.Context(), run1Ctx, makeBundle(run1ID), time.Now().Add(runLease), func(err error) { t.Error(err) })
	}()

	// Wait for run 1 to launch Pi, then launch run 2 for the same chatID.
	receive(t, run1Started)
	go func() {
		defer wg.Done()
		d.execute(t.Context(), t.Context(), makeBundle(run2ID), time.Now().Add(runLease), func(err error) { t.Error(err) })
	}()

	// Give run 2 a moment to queue on DirLocks, then cancel run 1 (simulating restart).
	time.Sleep(60 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(recordDir, "started-"+run2ID.String())); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("run 2 started while run 1 still held the chat workdir lock")
	}

	cancelRun1()
	receive(t, run1FinishEntered)

	// Even during run 1's FinishRun, run 2 MUST NOT have started Pi yet!
	time.Sleep(80 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(recordDir, "started-"+run2ID.String())); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("run 2 started before run 1 finished FinishRun and released DirLocks")
	}

	close(run1FinishRelease)
	fin2 := receive(t, run2Finished)
	wg.Wait()
	if fin2.Outcome != "completed" || fin2.FinalText != "run2 done" {
		t.Fatalf("run 2 finish = %+v", fin2)
	}
}

func newRPCAdapterForTest(t *testing.T, scenario string, extraEnv ...string) pi.Adapter {
	t.Helper()
	return pi.Adapter{BinaryPath: fakeDaemonRPCPi(t, scenario, extraEnv...), LocalUserConfigDir: t.TempDir()}
}
