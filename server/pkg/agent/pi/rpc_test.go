//go:build unix

package pi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/cliproc"
	"baton/server/pkg/protocol"
)

// TestFakeRPCPiHelper acts as a deterministic fake Pi 1.6.1 `--mode rpc` binary
// when invoked by RPC unit tests via FAKE_RPC_SCENARIO.
func TestFakeRPCPiHelper(t *testing.T) {
	scenario := os.Getenv("FAKE_RPC_SCENARIO")
	if scenario == "" {
		return
	}
	if err := runFakeRPCPi(scenario); err != nil {
		fmt.Fprintf(os.Stderr, "fake rpc pi error: %v\n", err)
		os.Exit(2)
	}
	os.Exit(0)
}

func fakeRPCPi(t *testing.T, scenario string, extraEnv ...string) Adapter {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var script strings.Builder
	script.WriteString("#!/bin/sh\nset -eu\n")
	fmt.Fprintf(&script, "export FAKE_RPC_SCENARIO=%q\n", scenario)
	for _, kv := range extraEnv {
		fmt.Fprintf(&script, "export %s\n", kv)
	}
	fmt.Fprintf(&script, "exec %q -test.run=^TestFakeRPCPiHelper$ -- \"$@\"\n", exe)
	return Adapter{
		BinaryPath:         writeTestFile(t, t.TempDir(), "pi", script.String(), 0700),
		LocalUserConfigDir: t.TempDir(),
	}
}

func readLFLine(r *bufio.Reader) ([]byte, error) {
	line, err := r.ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return nil, err
	}
	line = bytes.TrimSuffix(line, []byte{'\n'})
	line = bytes.TrimSuffix(line, []byte{'\r'})
	return line, err
}

func writeJSONLine(w io.Writer, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	_, err = w.Write(data)
	return err
}

func runFakeRPCPi(scenario string) error {
	// Capture argv after "--" and environment for tests that inspect them.
	var passedArgs []string
	for i, arg := range os.Args {
		if arg == "--" {
			passedArgs = os.Args[i+1:]
			break
		}
	}
	if recordDir := os.Getenv("FAKE_RPC_RECORD_DIR"); recordDir != "" {
		_ = os.WriteFile(filepath.Join(recordDir, "argv"), []byte(strings.Join(passedArgs, "\n")+"\n"), 0600)
		_ = os.WriteFile(filepath.Join(recordDir, "child-env"), []byte(strings.Join(os.Environ(), "\n")+"\n"), 0600)
		_ = os.WriteFile(filepath.Join(recordDir, "config"), []byte(os.Getenv("PI_CODING_AGENT_DIR")), 0600)
	}

	in := bufio.NewReader(os.Stdin)
	out := os.Stdout
	var received []map[string]any
	saveReceived := func() {
		if recordDir := os.Getenv("FAKE_RPC_RECORD_DIR"); recordDir != "" {
			data, _ := json.Marshal(received)
			_ = os.WriteFile(filepath.Join(recordDir, "stdin-cmds.json"), data, 0600)
		}
	}
	defer saveReceived()

	readCmd := func() (map[string]any, error) {
		line, err := readLFLine(in)
		if err != nil {
			return nil, err
		}
		var cmd map[string]any
		if err := json.Unmarshal(line, &cmd); err != nil {
			return nil, err
		}
		received = append(received, cmd)
		saveReceived()
		return cmd, nil
	}

	switch scenario {
	case "basic_argv_and_state":
		cmd, err := readCmd()
		if err != nil || cmd["type"] != "get_state" {
			return fmt.Errorf("expected get_state, got %v (%v)", cmd, err)
		}
		_ = writeJSONLine(out, map[string]any{
			"id": cmd["id"], "type": "response", "command": "get_state", "success": true,
			"data": map[string]any{"sessionId": "rpc-session-42-secret-val"},
		})
		cmd, err = readCmd()
		if err != nil || cmd["type"] != "prompt" {
			return fmt.Errorf("expected prompt, got %v (%v)", cmd, err)
		}
		_ = writeJSONLine(out, map[string]any{
			"id": cmd["id"], "type": "response", "command": "prompt", "success": true,
			"data": map[string]any{"disposition": "started"},
		})
		_ = writeJSONLine(out, map[string]any{"type": "agent_start"})
		_ = writeJSONLine(out, map[string]any{
			"type": "message_start",
			"message": map[string]any{
				"role": "assistant", "provider": "p1", "model": "m1",
			},
		})
		_ = writeJSONLine(out, map[string]any{
			"type": "message_update",
			"assistantMessageEvent": map[string]any{
				"type": "text_delta", "contentIndex": 0, "delta": "hello secret-val",
			},
		})
		_ = writeJSONLine(out, map[string]any{
			"type": "message_end",
			"message": map[string]any{
				"role": "assistant", "provider": "p1", "model": "m1", "stopReason": "stop",
				"content": []map[string]any{{"type": "text", "text": "hello secret-val"}},
				"usage":   map[string]any{"input": 5, "output": 2, "totalTokens": 7, "cost": map[string]any{"total": 0.01}},
			},
		})
		_ = writeJSONLine(out, map[string]any{"type": "agent_end", "willRetry": false})
		_ = writeJSONLine(out, map[string]any{"type": "agent_settled", "aborted": false})
		// Wait for orderly stdin EOF.
		for {
			if _, err := readCmd(); errors.Is(err, io.EOF) {
				return nil
			} else if err != nil {
				return nil
			}
		}

	case "prompt_queued":
		cmd, err := readCmd()
		if err != nil {
			return err
		}
		_ = writeJSONLine(out, map[string]any{
			"id": cmd["id"], "type": "response", "command": "get_state", "success": true,
			"data": map[string]any{"sessionId": "sess-queued"},
		})
		cmd, err = readCmd()
		if err != nil {
			return err
		}
		_ = writeJSONLine(out, map[string]any{
			"id": cmd["id"], "type": "response", "command": "prompt", "success": true,
			"data": map[string]any{"disposition": "queued"},
		})
		_ = writeJSONLine(out, map[string]any{
			"type": "message_end",
			"message": map[string]any{
				"role": "assistant", "stopReason": "stop",
				"content": []map[string]any{{"type": "text", "text": "queued ok"}},
			},
		})
		_ = writeJSONLine(out, map[string]any{"type": "agent_settled", "aborted": false})
		_, _ = io.ReadAll(in)
		return nil

	case "prompt_handled":
		cmd, err := readCmd()
		if err != nil {
			return err
		}
		_ = writeJSONLine(out, map[string]any{
			"id": cmd["id"], "type": "response", "command": "get_state", "success": true,
			"data": map[string]any{"sessionId": "sess-handled"},
		})
		cmd, err = readCmd()
		if err != nil {
			return err
		}
		_ = writeJSONLine(out, map[string]any{
			"id": cmd["id"], "type": "response", "command": "prompt", "success": true,
			"data": map[string]any{"disposition": "handled"},
		})
		// Expect stdin EOF with no agent_settled and no assistant message.
		_, _ = io.ReadAll(in)
		return nil

	case "prompt_rejected":
		cmd, err := readCmd()
		if err != nil {
			return err
		}
		_ = writeJSONLine(out, map[string]any{
			"id": cmd["id"], "type": "response", "command": "get_state", "success": true,
			"data": map[string]any{"sessionId": "sess-rej"},
		})
		cmd, err = readCmd()
		if err != nil {
			return err
		}
		_ = writeJSONLine(out, map[string]any{
			"id": cmd["id"], "type": "response", "command": "prompt", "success": false,
			"error": "Model not found: secret-model-key",
		})
		_, _ = io.ReadAll(in)
		return nil

	case "get_state_error":
		cmd, err := readCmd()
		if err != nil {
			return err
		}
		_ = writeJSONLine(out, map[string]any{
			"id": cmd["id"], "type": "response", "command": "get_state", "success": false,
			"error": "unauthorized secret-state-token",
		})
		_, _ = io.ReadAll(in)
		return nil

	case "steer_delivered_and_rejected":
		cmd, err := readCmd()
		if err != nil {
			return err
		}
		_ = writeJSONLine(out, map[string]any{
			"id": cmd["id"], "type": "response", "command": "get_state", "success": true,
			"data": map[string]any{"sessionId": "sess-steer"},
		})
		cmd, err = readCmd()
		if err != nil {
			return err
		}
		_ = writeJSONLine(out, map[string]any{
			"id": cmd["id"], "type": "response", "command": "prompt", "success": true,
			"data": map[string]any{"disposition": "started"},
		})
		_ = writeJSONLine(out, map[string]any{"type": "agent_start"})
		_ = writeJSONLine(out, map[string]any{"type": "turn_start"})
		// Wait for first steer (accepted) and second steer (rejected).
		steer1, err := readCmd()
		if err != nil {
			return err
		}
		_ = writeJSONLine(out, map[string]any{
			"id": steer1["id"], "type": "response", "command": "steer", "success": true,
			"data": map[string]any{"disposition": "queued"},
		})
		steer2, err := readCmd()
		if err != nil {
			return err
		}
		_ = writeJSONLine(out, map[string]any{
			"id": steer2["id"], "type": "response", "command": "steer", "success": false,
			"error": "extension rejected secret-steer-\x00token",
		})
		_ = writeJSONLine(out, map[string]any{
			"type": "message_end",
			"message": map[string]any{
				"role": "assistant", "stopReason": "stop",
				"content": []map[string]any{{"type": "text", "text": "steered: " + fmt.Sprint(steer1["message"])}},
			},
		})
		_ = writeJSONLine(out, map[string]any{"type": "agent_end", "willRetry": false})
		_ = writeJSONLine(out, map[string]any{"type": "agent_settled", "aborted": false})
		// Drain until EOF so we capture any unexpected steer after settled.
		for {
			if _, err := readCmd(); err != nil {
				return nil
			}
		}

	case "steer_after_settled", "steer_after_settled_full_events":
		cmd, err := readCmd()
		if err != nil {
			return err
		}
		_ = writeJSONLine(out, map[string]any{
			"id": cmd["id"], "type": "response", "command": "get_state", "success": true,
			"data": map[string]any{"sessionId": "sess-settled"},
		})
		cmd, err = readCmd()
		if err != nil {
			return err
		}
		_ = writeJSONLine(out, map[string]any{
			"id": cmd["id"], "type": "response", "command": "prompt", "success": true,
			"data": map[string]any{"disposition": "started"},
		})
		_ = writeJSONLine(out, map[string]any{"type": "agent_start"})
		_ = writeJSONLine(out, map[string]any{
			"type": "message_end",
			"message": map[string]any{
				"role": "assistant", "stopReason": "stop",
				"content": []map[string]any{{"type": "text", "text": "done quickly"}},
			},
		})
		if scenario == "steer_after_settled_full_events" {
			// Together with message_end, these fill the 32-slot event channel.
			for range 31 {
				_ = writeJSONLine(out, map[string]any{"type": "tool_execution_end"})
			}
			_ = writeJSONLine(out, map[string]any{"type": "agent_settled"})
			data, err := io.ReadAll(in)
			if err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(os.Getenv("FAKE_RPC_RECORD_DIR"), "stdin-after-settled"), data, 0600)
		}
		_ = writeJSONLine(out, map[string]any{"type": "agent_settled", "aborted": false})
		for {
			if _, err := readCmd(); err != nil {
				return nil
			}
		}

	case "steer_ack_then_settle", "steer_missing_disposition", "steer_unknown_disposition", "steer_handled", "steer_blocked_stdin":
		cmd, err := readCmd()
		if err != nil || cmd["type"] != "get_state" {
			return fmt.Errorf("expected get_state, got %v (%v)", cmd, err)
		}
		_ = writeJSONLine(out, map[string]any{
			"id": cmd["id"], "type": "response", "command": "get_state", "success": true,
		})
		cmd, err = readCmd()
		if err != nil || cmd["type"] != "prompt" {
			return fmt.Errorf("expected prompt, got %v (%v)", cmd, err)
		}
		_ = writeJSONLine(out, map[string]any{
			"id": cmd["id"], "type": "response", "command": "prompt", "success": true,
			"data": map[string]any{"disposition": "started"},
		})
		if scenario == "steer_blocked_stdin" {
			time.Sleep(30 * time.Second)
			return nil
		}
		cmd, err = readCmd()
		if err != nil || cmd["type"] != "steer" {
			return fmt.Errorf("expected steer, got %v (%v)", cmd, err)
		}
		ack := map[string]any{"id": cmd["id"], "type": "response", "command": "steer", "success": true}
		switch scenario {
		case "steer_ack_then_settle":
			ack["data"] = map[string]any{"disposition": "queued"}
		case "steer_unknown_disposition":
			ack["data"] = map[string]any{"disposition": "future-value"}
		case "steer_handled":
			ack["data"] = map[string]any{"disposition": "handled"}
		}
		if scenario == "steer_missing_disposition" || scenario == "steer_unknown_disposition" {
			_ = writeJSONLine(out, ack)
			_, _ = io.ReadAll(in)
			return nil
		}
		_ = writeJSONLine(out, map[string]any{
			"type":    "message_end",
			"message": map[string]any{"role": "assistant", "stopReason": "stop"},
		})
		var frames bytes.Buffer
		_ = writeJSONLine(&frames, ack)
		_ = writeJSONLine(&frames, map[string]any{"type": "agent_settled"})
		_, _ = out.Write(frames.Bytes())
		_, _ = io.ReadAll(in)
		return nil

	case "steer_crash_mid_steer":
		cmd, err := readCmd()
		if err != nil {
			return err
		}
		_ = writeJSONLine(out, map[string]any{
			"id": cmd["id"], "type": "response", "command": "get_state", "success": true,
			"data": map[string]any{"sessionId": "sess-crash"},
		})
		cmd, err = readCmd()
		if err != nil {
			return err
		}
		_ = writeJSONLine(out, map[string]any{
			"id": cmd["id"], "type": "response", "command": "prompt", "success": true,
			"data": map[string]any{"disposition": "started"},
		})
		// Read steer then crash immediately without replying.
		if _, err := readCmd(); err != nil {
			return err
		}
		fmt.Fprint(os.Stderr, "fatal crash secret-crash-val\n")
		os.Exit(1)

	case "steer_timeout_mid_steer":
		cmd, err := readCmd()
		if err != nil {
			return err
		}
		_ = writeJSONLine(out, map[string]any{
			"id": cmd["id"], "type": "response", "command": "get_state", "success": true,
			"data": map[string]any{"sessionId": "sess-timeout"},
		})
		cmd, err = readCmd()
		if err != nil {
			return err
		}
		_ = writeJSONLine(out, map[string]any{
			"id": cmd["id"], "type": "response", "command": "prompt", "success": true,
			"data": map[string]any{"disposition": "started"},
		})
		// Read steer, do not respond immediately; wait for EOF or settle later.
		if _, err := readCmd(); err != nil {
			return err
		}
		time.Sleep(150 * time.Millisecond)
		_ = writeJSONLine(out, map[string]any{
			"type": "message_end",
			"message": map[string]any{
				"role": "assistant", "stopReason": "stop",
				"content": []map[string]any{{"type": "text", "text": "completed after timeout"}},
			},
		})
		_ = writeJSONLine(out, map[string]any{"type": "agent_settled", "aborted": false})
		_, _ = io.ReadAll(in)
		return nil

	case "steer_race_with_settled":
		cmd, err := readCmd()
		if err != nil {
			return err
		}
		_ = writeJSONLine(out, map[string]any{
			"id": cmd["id"], "type": "response", "command": "get_state", "success": true,
			"data": map[string]any{"sessionId": "sess-race"},
		})
		cmd, err = readCmd()
		if err != nil {
			return err
		}
		_ = writeJSONLine(out, map[string]any{
			"id": cmd["id"], "type": "response", "command": "prompt", "success": true,
			"data": map[string]any{"disposition": "started"},
		})
		steerCmd, err := readCmd()
		if err != nil {
			return err
		}
		// Simulate agent_settled arriving BEFORE steer response (idle Pi queue).
		_ = writeJSONLine(out, map[string]any{
			"type": "message_end",
			"message": map[string]any{
				"role": "assistant", "stopReason": "stop",
				"content": []map[string]any{{"type": "text", "text": "finished turn 1"}},
			},
		})
		_ = writeJSONLine(out, map[string]any{"type": "agent_settled", "aborted": false})
		time.Sleep(25 * time.Millisecond)
		_ = writeJSONLine(out, map[string]any{
			"id": steerCmd["id"], "type": "response", "command": "steer", "success": true,
			"data": map[string]any{"disposition": "queued"},
		})
		// Must receive stdin EOF so Pi shuts down without hanging!
		_, _ = io.ReadAll(in)
		return nil

	case "extension_ui":
		cmd, err := readCmd()
		if err != nil {
			return err
		}
		_ = writeJSONLine(out, map[string]any{
			"id": cmd["id"], "type": "response", "command": "get_state", "success": true,
			"data": map[string]any{"sessionId": "sess-ui"},
		})
		cmd, err = readCmd()
		if err != nil {
			return err
		}
		_ = writeJSONLine(out, map[string]any{
			"id": cmd["id"], "type": "response", "command": "prompt", "success": true,
			"data": map[string]any{"disposition": "started"},
		})
		// Emit fire-and-forget requests (no responses expected).
		for i, method := range []string{"notify", "setStatus", "setWidget", "setTitle", "set_editor_text"} {
			_ = writeJSONLine(out, map[string]any{
				"type": "extension_ui_request", "id": fmt.Sprintf("ff-%d", i), "method": method, "message": "Notification",
			})
		}
		// Emit all 4 dialog methods and wait for each cancellation response.
		for i, method := range []string{"select", "confirm", "input", "editor"} {
			id := fmt.Sprintf("dlg-%d", i)
			request := map[string]any{
				"type": "extension_ui_request", "id": id, "method": method, "title": "Need input",
			}
			if method == "confirm" {
				request["message"] = "All messages will be lost."
			}
			_ = writeJSONLine(out, request)
			reply, err := readCmd()
			if err != nil {
				return err
			}
			if reply["type"] != "extension_ui_response" || reply["id"] != id || reply["cancelled"] != true {
				return fmt.Errorf("unexpected ui reply for %s: %v", method, reply)
			}
		}
		_ = writeJSONLine(out, map[string]any{
			"type": "message_end",
			"message": map[string]any{
				"role": "assistant", "stopReason": "stop",
				"content": []map[string]any{{"type": "text", "text": "ui handled"}},
			},
		})
		_ = writeJSONLine(out, map[string]any{"type": "agent_settled", "aborted": false})
		_, _ = io.ReadAll(in)
		return nil

	case "framing_and_interleaving":
		cmd, err := readCmd()
		if err != nil {
			return err
		}
		// Emit an unrelated event BEFORE get_state response to test correlation/interleaving.
		_ = writeJSONLine(out, map[string]any{"type": "extension_ui_request", "id": "ff-pre", "method": "notify"})
		// Raw CRLF response line.
		_, _ = out.Write([]byte(`{"id":"` + fmt.Sprint(cmd["id"]) + `","type":"response","command":"get_state","success":true,"data":{"sessionId":"sess-frame"}}` + "\r\n"))

		cmd, err = readCmd()
		if err != nil {
			return err
		}
		// Emit agent_start interleaved with prompt response.
		_ = writeJSONLine(out, map[string]any{"type": "agent_start"})
		_ = writeJSONLine(out, map[string]any{
			"id": cmd["id"], "type": "response", "command": "prompt", "success": true,
			"data": map[string]any{"disposition": "started"},
		})

		// Raw UTF-8 U+2028 and U+2029 inside JSON strings (must NOT split record!).
		rawSep := "line1\u2028line2\u2029line3"
		_, _ = out.Write([]byte(`{"type":"message_start","message":{"role":"assistant","provider":"p1","model":"m1"}}` + "\n"))
		_, _ = out.Write([]byte(`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"` + rawSep + ` sec"}}` + "\n"))
		// Wait for steer while interleaved events arrive!
		steerCmd, err := readCmd()
		if err != nil {
			return err
		}
		_, _ = out.Write([]byte(`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"ret-val"}}` + "\n"))
		_ = writeJSONLine(out, map[string]any{
			"id": steerCmd["id"], "type": "response", "command": "steer", "success": true,
			"data": map[string]any{"disposition": "queued"},
		})
		// Oversized record (> 4 MiB) must be discarded cleanly without breaking subsequent records.
		_, _ = out.Write([]byte(`{"type":"tool_execution_update","partialResult":"` + strings.Repeat("x", cliproc.MaxLineBytes) + `"}` + "\n"))
		// Large 100 KiB FinalText with escaped control chars and raw U+2028/U+2029.
		bigText := rawSep + "\t\n" + strings.Repeat("A", 100*1024) + " secret-val"
		payload, _ := json.Marshal(bigText)
		// Replace escaped \u2028/\u2029 with raw UTF-8 bytes so we test raw wire U+2028/U+2029!
		payload = bytes.ReplaceAll(payload, []byte(`\u2028`), []byte("\u2028"))
		payload = bytes.ReplaceAll(payload, []byte(`\u2029`), []byte("\u2029"))
		_, _ = out.Write([]byte(`{"type":"message_end","message":{"role":"assistant","provider":"p1","model":"m1","stopReason":"stop","content":[{"type":"text","text":` + string(payload) + `}]}}` + "\n"))
		_ = writeJSONLine(out, map[string]any{"type": "agent_settled", "aborted": false})
		_, _ = io.ReadAll(in)
		return nil

	case "cancel_clean_abort":
		cmd, err := readCmd()
		if err != nil {
			return err
		}
		_ = writeJSONLine(out, map[string]any{
			"id": cmd["id"], "type": "response", "command": "get_state", "success": true,
			"data": map[string]any{"sessionId": "sess-cancel"},
		})
		cmd, err = readCmd()
		if err != nil {
			return err
		}
		_ = writeJSONLine(out, map[string]any{
			"id": cmd["id"], "type": "response", "command": "prompt", "success": true,
			"data": map[string]any{"disposition": "started"},
		})
		// Read clear_queue, abort, then EOF.
		for {
			c, err := readCmd()
			if err != nil {
				break
			}
			if c["type"] == "clear_queue" {
				_ = writeJSONLine(out, map[string]any{
					"id": c["id"], "type": "response", "command": "clear_queue", "success": true,
					"data": map[string]any{"steering": []string{}, "followUp": []string{}},
				})
			} else if c["type"] == "abort" {
				_ = writeJSONLine(out, map[string]any{
					"id": c["id"], "type": "response", "command": "abort", "success": true,
				})
				_ = writeJSONLine(out, map[string]any{"type": "agent_settled", "aborted": true})
			}
		}
		return nil
	}
	return fmt.Errorf("unknown scenario %q", scenario)
}

func TestRPCStartArgvAndGetStateSessionID(t *testing.T) {
	dir := t.TempDir()
	a := fakeRPCPi(t, "basic_argv_and_state", fmt.Sprintf("FAKE_RPC_RECORD_DIR=%q", dir))
	t.Setenv("BATON_TOKEN", "host-pat-secret")
	t.Setenv("OPENAI_API_KEY", "host-openai-secret")

	opts := agent.RunOptions{
		WorkDir:       dir,
		Mode:          "rpc",
		Prompt:        "Review this PR",
		SystemPrompt:  "be concise",
		Model:         "p1/m1",
		ThinkingLevel: "high",
		SessionDir:    filepath.Join(dir, "sessions"),
		SessionID:     "prior-sess",
		SkillPaths:    []string{"/skills/one"},
		CustomArgs:    []string{"--offline"},
		BatonEnv: agent.BatonRunEnv{
			APIURL:      "http://baton.invalid",
			RunToken:    "run-tok-val",
			RunID:       "run-1",
			AgentID:     "agent-1",
			WorkspaceID: "ws-1",
			Scope:       "chat",
		},
		EnvVars: map[string]string{"CUSTOM_SECRET": "secret-val"},
		Timeout: 10 * time.Second,
	}

	s, err := a.Start(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	ss, ok := s.(agent.SteerableSession)
	if !ok {
		t.Fatalf("RPC session does not implement SteerableSession: %T", s)
	}
	events, usage, ids, result, err := collect(s)
	if err != nil {
		t.Fatal(err)
	}
	<-ss.Ready()
	if result.Outcome != "completed" {
		t.Fatalf("outcome = %+v", result)
	}
	// Session ID discovered from get_state (no session header!) and redacted.
	if result.SessionID != "rpc-session-42-[REDACTED]" || !slices.Equal(ids, []string{"rpc-session-42-[REDACTED]"}) {
		t.Fatalf("session IDs = %v, result.SessionID = %q", ids, result.SessionID)
	}
	if result.FinalText != "hello [REDACTED]" {
		t.Fatalf("FinalText = %q", result.FinalText)
	}
	if len(usage) != 1 || usage[0].TotalTokens != 7 {
		t.Fatalf("unexpected usage: %+v", usage)
	}
	for _, ev := range events {
		if strings.Contains(string(ev.Payload), "secret-val") {
			t.Fatalf("unredacted secret in event %s: %s", ev.Kind, ev.Payload)
		}
	}

	configDir := string(readTestFile(t, dir, "config"))
	wantArgs := []string{
		"--mode", "rpc", "--no-approve",
		"--extension", "builtin:mcp",
		"--extension", filepath.Join(configDir, "baton-tools.ts"),
		"--model", opts.Model,
		"--thinking", opts.ThinkingLevel,
		"--append-system-prompt", opts.SystemPrompt,
		"--session-dir", opts.SessionDir,
		"--session-id", opts.SessionID,
		"--skill", opts.SkillPaths[0],
		"--offline",
	}
	gotArgs := strings.Split(strings.TrimSuffix(string(readTestFile(t, dir, "argv")), "\n"), "\n")
	if !slices.Equal(gotArgs, wantArgs) {
		t.Fatalf("argv =\n  %q\nwant:\n  %q", gotArgs, wantArgs)
	}
	if slices.Contains(gotArgs, "--print") {
		t.Fatal("RPC argv must not contain --print")
	}

	childEnv := string(readTestFile(t, dir, "child-env"))
	if !strings.Contains(childEnv, "BATON_RUN_SCOPE=chat\n") {
		t.Errorf("missing BATON_RUN_SCOPE=chat in child env")
	}
	if strings.Contains(childEnv, "BATON_TOKEN=") {
		t.Errorf("leaked BATON_TOKEN to child env")
	}
	if _, err := os.Stat(configDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("config dir not cleaned up: %v", err)
	}
}

func TestRPCPromptDispositionsAndErrors(t *testing.T) {
	t.Parallel()
	t.Run("queued disposition", func(t *testing.T) {
		a := fakeRPCPi(t, "prompt_queued")
		s, err := a.Start(t.Context(), agent.RunOptions{WorkDir: t.TempDir(), Mode: "rpc", Prompt: "hi", Timeout: 5 * time.Second})
		if err != nil {
			t.Fatal(err)
		}
		_, _, ids, res, err := collect(s)
		if err != nil || res.Outcome != "completed" || res.FinalText != "queued ok" || !slices.Equal(ids, []string{"sess-queued"}) {
			t.Fatalf("got res=%+v ids=%v err=%v", res, ids, err)
		}
	})

	t.Run("handled disposition completes without assistant message", func(t *testing.T) {
		a := fakeRPCPi(t, "prompt_handled")
		s, err := a.Start(t.Context(), agent.RunOptions{WorkDir: t.TempDir(), Mode: "rpc", Prompt: "/custom", Timeout: 5 * time.Second})
		if err != nil {
			t.Fatal(err)
		}
		ss := s.(agent.SteerableSession)
		<-ss.Ready()
		if ss.IsSteerable() {
			t.Fatal("handled prompt must not be steerable")
		}
		_, _, ids, res, err := collect(s)
		if err != nil || res.Outcome != "completed" || res.FinalText != "" || !slices.Equal(ids, []string{"sess-handled"}) {
			t.Fatalf("got res=%+v ids=%v err=%v", res, ids, err)
		}
	})

	t.Run("prompt rejected fails and redacts secret", func(t *testing.T) {
		a := fakeRPCPi(t, "prompt_rejected")
		s, err := a.Start(t.Context(), agent.RunOptions{
			WorkDir: t.TempDir(), Mode: "rpc", Prompt: "hi", Timeout: 5 * time.Second,
			EnvVars: map[string]string{"SECRET": "secret-model-key"},
		})
		if err != nil {
			t.Fatal(err)
		}
		ss := s.(agent.SteerableSession)
		<-ss.Ready()
		if ss.IsSteerable() {
			t.Fatal("rejected prompt must not be steerable")
		}
		_, _, _, res, err := collect(s)
		if err != nil || res.Outcome != "failed" || res.FailureKind != agent.FailurePermanent ||
			!strings.Contains(res.FailureMessage, "Model not found: [REDACTED]") ||
			strings.Contains(res.FailureMessage, "secret-model-key") {
			t.Fatalf("unexpected rejected result: %+v, err=%v", res, err)
		}
	})

	t.Run("get_state error fails and redacts secret", func(t *testing.T) {
		a := fakeRPCPi(t, "get_state_error")
		s, err := a.Start(t.Context(), agent.RunOptions{
			WorkDir: t.TempDir(), Mode: "rpc", Prompt: "hi", Timeout: 5 * time.Second,
			EnvVars: map[string]string{"SECRET": "secret-state-token"},
		})
		if err != nil {
			t.Fatal(err)
		}
		ss := s.(agent.SteerableSession)
		<-ss.Ready()
		if ss.IsSteerable() {
			t.Fatal("failed get_state must not be steerable")
		}
		_, _, _, res, err := collect(s)
		if err != nil || res.Outcome != "failed" || res.FailureKind != agent.FailurePermanent ||
			!strings.Contains(res.FailureMessage, "unauthorized [REDACTED]") ||
			strings.Contains(res.FailureMessage, "secret-state-token") {
			t.Fatalf("unexpected get_state error result: %+v, err=%v", res, err)
		}
	})
}

func TestRPCSteerLifecycle(t *testing.T) {
	t.Run("delivered and rejected steer", func(t *testing.T) {
		t.Setenv("OPENAI_API_KEY", "secret-steer-token")
		a := fakeRPCPi(t, "steer_delivered_and_rejected")
		s, err := a.Start(t.Context(), agent.RunOptions{
			WorkDir: t.TempDir(), Mode: "rpc", Prompt: "start", Timeout: 10 * time.Second,
		})
		if err != nil {
			t.Fatal(err)
		}
		ss := s.(agent.SteerableSession)
		<-ss.Ready()
		if !ss.IsSteerable() {
			t.Fatal("expected session to be steerable after prompt accepted")
		}

		outcome, err := ss.Steer(t.Context(), "inp-1", "focus on secret-steer-\x00token")
		if err != nil || outcome != agent.SteerDelivered {
			t.Fatalf("steer 1 = (%q, %v), want delivered", outcome, err)
		}

		outcome, err = ss.Steer(t.Context(), "inp-2", "bad steer")
		if outcome != agent.SteerFailed || err == nil ||
			!strings.Contains(err.Error(), "extension rejected [REDACTED]") ||
			strings.Contains(err.Error(), "secret-steer-token") {
			t.Fatalf("steer 2 = (%q, %v), want redacted SteerFailed", outcome, err)
		}

		_, _, _, res, err := collect(s)
		if err != nil || res.Outcome != "completed" || res.FinalText != "steered: focus on [REDACTED]" {
			t.Fatalf("got res=%+v err=%v", res, err)
		}
	})

	t.Run("steer rejected after agent_settled without writing to stdin", func(t *testing.T) {
		dir := t.TempDir()
		a := fakeRPCPi(t, "steer_after_settled", fmt.Sprintf("FAKE_RPC_RECORD_DIR=%q", dir))
		s, err := a.Start(t.Context(), agent.RunOptions{WorkDir: dir, Mode: "rpc", Prompt: "fast", Timeout: 10 * time.Second})
		if err != nil {
			t.Fatal(err)
		}
		ss := s.(agent.SteerableSession)
		_, _, _, res, err := collect(s)
		if err != nil || res.Outcome != "completed" {
			t.Fatalf("got res=%+v err=%v", res, err)
		}
		if ss.IsSteerable() {
			t.Fatal("settled session must not report steerable")
		}
		outcome, err := ss.Steer(t.Context(), "inp-late", "too late")
		if outcome != agent.SteerFailed || err == nil {
			t.Fatalf("late steer = (%q, %v), want SteerFailed", outcome, err)
		}
		cmdsRaw := string(readTestFile(t, dir, "stdin-cmds.json"))
		if strings.Contains(cmdsRaw, "inp-late") {
			t.Fatalf("late steer was written to stdin after agent_settled: %s", cmdsRaw)
		}
	})

	t.Run("crash mid-steer returns SteerUncertain", func(t *testing.T) {
		a := fakeRPCPi(t, "steer_crash_mid_steer")
		s, err := a.Start(t.Context(), agent.RunOptions{
			WorkDir: t.TempDir(), Mode: "rpc", Prompt: "start", Timeout: 10 * time.Second,
			EnvVars: map[string]string{"SECRET": "secret-crash-val"},
		})
		if err != nil {
			t.Fatal(err)
		}
		ss := s.(agent.SteerableSession)
		<-ss.Ready()

		outcome, err := ss.Steer(t.Context(), "inp-crash", "trigger crash")
		if outcome != agent.SteerUncertain || err == nil {
			t.Fatalf("crash mid-steer = (%q, %v), want SteerUncertain", outcome, err)
		}
		_, _, _, res, err := collect(s)
		if err != nil || res.Outcome != "failed" ||
			!strings.Contains(res.FailureMessage, "fatal crash [REDACTED]") ||
			strings.Contains(res.FailureMessage, "secret-crash-val") {
			t.Fatalf("unexpected crash result: %+v, err=%v", res, err)
		}
	})

	t.Run("ctx cancelled mid-steer returns SteerUncertain", func(t *testing.T) {
		a := fakeRPCPi(t, "steer_timeout_mid_steer")
		s, err := a.Start(t.Context(), agent.RunOptions{WorkDir: t.TempDir(), Mode: "rpc", Prompt: "start", Timeout: 10 * time.Second})
		if err != nil {
			t.Fatal(err)
		}
		ss := s.(agent.SteerableSession)
		<-ss.Ready()

		steerCtx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
		defer cancel()
		outcome, err := ss.Steer(steerCtx, "inp-timeout", "slow steer")
		if outcome != agent.SteerUncertain || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("timeout mid-steer = (%q, %v), want SteerUncertain + DeadlineExceeded", outcome, err)
		}
		_, _, _, res, err := collect(s)
		if err != nil || res.Outcome != "completed" {
			t.Fatalf("unexpected result after timed-out steer: %+v, err=%v", res, err)
		}
	})

	t.Run("agent_settled racing in-flight steer closes stdin cleanly and returns SteerUncertain", func(t *testing.T) {
		a := fakeRPCPi(t, "steer_race_with_settled")
		s, err := a.Start(t.Context(), agent.RunOptions{WorkDir: t.TempDir(), Mode: "rpc", Prompt: "start", Timeout: 5 * time.Second})
		if err != nil {
			t.Fatal(err)
		}
		ss := s.(agent.SteerableSession)
		<-ss.Ready()

		outcome, err := ss.Steer(t.Context(), "inp-race", "racing steer")
		if outcome != agent.SteerUncertain || !errors.Is(err, errSessionSettled) {
			t.Fatalf("raced steer = (%q, %v), want SteerUncertain + errSessionSettled", outcome, err)
		}
		_, _, _, res, err := collect(s)
		if err != nil || res.Outcome != "completed" || res.FinalText != "finished turn 1" {
			t.Fatalf("unexpected result after raced steer: %+v, err=%v", res, err)
		}
	})
}

func TestRPCSettledWithFullEventChannel(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	a := fakeRPCPi(t, "steer_after_settled_full_events", fmt.Sprintf("FAKE_RPC_RECORD_DIR=%q", dir))
	s, err := a.Start(t.Context(), agent.RunOptions{WorkDir: dir, Mode: "rpc", Prompt: "fast", Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Cancel()
	rs := s.(*rpcSession)
	<-rs.Ready()
	select {
	case <-rs.Settled():
	case <-time.After(time.Second):
		t.Fatal("settle signal waited for the full event channel")
	}
	if len(rs.Events()) != cap(rs.Events()) {
		t.Fatal("fake Pi did not fill the event channel")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	outcome, steerErr := rs.Steer(ctx, "inp-late", "too late")
	_, _, _, result, err := collect(s)
	if err != nil || result.Outcome != "completed" {
		t.Fatalf("settled run = %+v, err = %v", result, err)
	}
	if data := readTestFile(t, dir, "stdin-after-settled"); len(data) != 0 {
		t.Errorf("steer wrote bytes with the settled event blocked: %q", data)
	}
	if outcome != agent.SteerFailed || !errors.Is(steerErr, errSessionSettled) {
		t.Errorf("steer = (%q, %v), want SteerFailed + errSessionSettled", outcome, steerErr)
	}
}

func TestRPCSteerResponseDispositions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		scenario string
		want     agent.SteerOutcome
	}{
		{"steer_ack_then_settle", agent.SteerDelivered},
		{"steer_missing_disposition", agent.SteerUncertain},
		{"steer_unknown_disposition", agent.SteerUncertain},
		{"steer_handled", agent.SteerDelivered},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			a := fakeRPCPi(t, tc.scenario)
			s, err := a.Start(t.Context(), agent.RunOptions{
				WorkDir: t.TempDir(), Mode: "rpc", Prompt: "start", Timeout: 5 * time.Second,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Cancel()
			ss := s.(agent.SteerableSession)
			<-ss.Ready()
			outcome, steerErr := ss.Steer(t.Context(), "inp-ack", "keep going")
			if outcome != tc.want || (steerErr == nil) != (tc.want == agent.SteerDelivered) {
				t.Errorf("steer = (%q, %v), want %q", outcome, steerErr, tc.want)
			}
			wantRun := "completed"
			if tc.want == agent.SteerUncertain {
				s.Cancel()
				wantRun = "cancelled"
			}
			_, _, _, result, err := collect(s)
			if err != nil || result.Outcome != wantRun {
				t.Fatalf("run = %+v, err = %v, want %s", result, err, wantRun)
			}
		})
	}
}

func TestRPCSteerWriteDeadline(t *testing.T) {
	t.Parallel()
	a := fakeRPCPi(t, "steer_blocked_stdin")
	sessionCtx, stop := context.WithCancel(t.Context())
	defer stop()
	s, err := a.Start(sessionCtx, agent.RunOptions{WorkDir: t.TempDir(), Mode: "rpc", Prompt: "start"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Cancel()
	rs := s.(*rpcSession)
	select {
	case <-rs.Ready():
	case <-time.After(3 * time.Second):
		t.Fatal("fake Pi did not acknowledge startup")
	}

	type result struct {
		outcome agent.SteerOutcome
		err     error
	}
	steered := make(chan result, 1)
	message := strings.Repeat("x", 4<<20)
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	go func() {
		outcome, err := rs.Steer(ctx, "inp-blocked", message)
		steered <- result{outcome, err}
	}()
	for !rs.stdin.Busy() && ctx.Err() == nil {
		time.Sleep(time.Millisecond)
	}
	if ctx.Err() != nil {
		t.Fatal("large steer did not acquire the writer")
	}
	nextCtx, cancelNext := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancelNext()
	outcome, err := rs.Steer(nextCtx, "inp-waiting", "must not reach stdin")
	if outcome != agent.SteerFailed || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("waiting steer = (%q, %v), want SteerFailed + DeadlineExceeded", outcome, err)
	}
	select {
	case got := <-steered:
		if got.outcome != agent.SteerUncertain || !errors.Is(got.err, context.DeadlineExceeded) {
			t.Errorf("blocked steer = (%q, %v), want SteerUncertain + DeadlineExceeded", got.outcome, got.err)
		}
		if !rs.stdin.Closed() {
			t.Error("stdin remained open after a partial frame")
		}
	case <-time.After(2 * time.Second):
		t.Error("steer did not return after its deadline")
	}
	type waited struct {
		result agent.Result
		err    error
	}
	done := make(chan waited, 1)
	go func() {
		got, err := s.Wait()
		done <- waited{got, err}
	}()
	select {
	case w := <-done:
		got, err := w.result, w.err
		if err != nil || got.Outcome != "cancelled" {
			t.Fatalf("cancelled run = %+v, err = %v", got, err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("steer write deadline did not clean up the blocked Pi process")
	}
}

func TestRPCExtensionUIRequests(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	a := fakeRPCPi(t, "extension_ui", fmt.Sprintf("FAKE_RPC_RECORD_DIR=%q", dir))
	s, err := a.Start(t.Context(), agent.RunOptions{WorkDir: dir, Mode: "rpc", Prompt: "ui test", Timeout: 4 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, res, err := collect(s)
	if err != nil || res.Outcome != "completed" || res.FinalText != "ui handled" {
		t.Fatalf("unexpected result: %+v, err=%v", res, err)
	}

	var cmds []map[string]any
	if err := json.Unmarshal(readTestFile(t, dir, "stdin-cmds.json"), &cmds); err != nil {
		t.Fatal(err)
	}
	var uiReplies []string
	for _, c := range cmds {
		if c["type"] == "extension_ui_response" {
			if c["cancelled"] != true {
				t.Fatalf("expected cancelled=true in ui response: %v", c)
			}
			uiReplies = append(uiReplies, fmt.Sprint(c["id"]))
		}
	}
	wantReplies := []string{"dlg-0", "dlg-1", "dlg-2", "dlg-3"}
	if !slices.Equal(uiReplies, wantReplies) {
		t.Fatalf("extension_ui_response IDs = %v, want %v (must ignore fire-and-forget methods)", uiReplies, wantReplies)
	}
}

func TestRPCFramingUnicodeSeparatorsAndInterleaving(t *testing.T) {
	t.Parallel()
	a := fakeRPCPi(t, "framing_and_interleaving")
	s, err := a.Start(t.Context(), agent.RunOptions{
		WorkDir: t.TempDir(), Mode: "rpc", Prompt: "frame test", Timeout: 10 * time.Second,
		EnvVars: map[string]string{"SECRET": "secret-val"},
	})
	if err != nil {
		t.Fatal(err)
	}
	ss := s.(agent.SteerableSession)
	<-ss.Ready()

	outcome, err := ss.Steer(t.Context(), "inp-interleave", "keep going")
	if err != nil || outcome != agent.SteerDelivered {
		t.Fatalf("interleaved steer = (%q, %v)", outcome, err)
	}

	events, _, ids, res, err := collect(s)
	if err != nil || res.Outcome != "completed" || !slices.Equal(ids, []string{"sess-frame"}) {
		t.Fatalf("got res=%+v ids=%v err=%v", res, ids, err)
	}
	rawSep := "line1\u2028line2\u2029line3"
	wantFinal := rawSep + "\t\n" + strings.Repeat("A", 100*1024) + " [REDACTED]"
	if res.FinalText != wantFinal {
		t.Fatalf("FinalText len=%d prefix=%q suffix=%q, want len=%d",
			len(res.FinalText), res.FinalText[:min(40, len(res.FinalText))], res.FinalText[max(0, len(res.FinalText)-30):], len(wantFinal))
	}
	var deltaText strings.Builder
	for _, ev := range events {
		if strings.Contains(string(ev.Payload), "secret-val") {
			t.Fatalf("unredacted secret in event: %s", ev.Payload)
		}
		if text := protocol.NormalizeRunEvent(ev.Kind, ev.Payload).Text; ev.Kind == protocol.EventKindMessage && text != nil && text.Type == protocol.TextDelta {
			deltaText.WriteString(text.Delta)
		}
	}
	if deltaText.String() != rawSep+" [REDACTED]" {
		t.Fatalf("deltaText = %q, want %q", deltaText.String(), rawSep+" [REDACTED]")
	}
}

func TestRPCCancelCleanAbortAndSIGKILLFallback(t *testing.T) {
	t.Parallel()
	t.Run("clean abort writes clear_queue and abort", func(t *testing.T) {
		dir := t.TempDir()
		a := fakeRPCPi(t, "cancel_clean_abort", fmt.Sprintf("FAKE_RPC_RECORD_DIR=%q", dir))
		s, err := a.Start(t.Context(), agent.RunOptions{WorkDir: dir, Mode: "rpc", Prompt: "run", Timeout: 10 * time.Second})
		if err != nil {
			t.Fatal(err)
		}
		ss := s.(agent.SteerableSession)
		<-ss.Ready()
		s.Cancel()
		_, _, _, res, err := collect(s)
		if err != nil || res.Outcome != "cancelled" {
			t.Fatalf("cancel result = %+v, err=%v", res, err)
		}

		var cmds []map[string]any
		if err := json.Unmarshal(readTestFile(t, dir, "stdin-cmds.json"), &cmds); err != nil {
			t.Fatal(err)
		}
		var types []string
		for _, c := range cmds {
			types = append(types, fmt.Sprint(c["type"]))
		}
		if !slices.Contains(types, "clear_queue") || !slices.Contains(types, "abort") {
			t.Fatalf("expected clear_queue and abort in stdin commands, got %v", types)
		}
	})

	t.Run("hung process ignoring SIGTERM is terminated via SIGKILL", func(t *testing.T) {
		a := fakePi(t, `
trap '' TERM
(
  trap '' TERM
  printf ready > child-ready
  while :; do
    printf '.' >> child-heartbeat
    /bin/sleep 0.03
  done
) </dev/null >/dev/null 2>&1 &
while [ ! -f child-ready ]; do /bin/sleep 0.01; done
IFS= read -r _line1
printf '%s\n' '{"id":"init-state","type":"response","command":"get_state","success":true,"data":{"sessionId":"hung-rpc"}}'
IFS= read -r _line2
printf '%s\n' '{"id":"prompt-1","type":"response","command":"prompt","success":true,"data":{"disposition":"started"}}'
while :; do /bin/sleep 1; done
`)
		dir := t.TempDir()
		s, err := a.Start(t.Context(), agent.RunOptions{WorkDir: dir, Mode: "rpc", Prompt: "hang", Timeout: 15 * time.Second})
		if err != nil {
			t.Fatal(err)
		}
		ss := s.(agent.SteerableSession)
		select {
		case <-ss.Ready():
		case <-time.After(3 * time.Second):
			t.Fatal("hung fake RPC Pi did not become ready")
		}
		s.Cancel()
		_, _, _, res, err := collect(s)
		if err != nil || res.Outcome != "cancelled" {
			t.Fatalf("cancel hung result = %+v, err=%v", res, err)
		}
		time.Sleep(50 * time.Millisecond)
		before := len(readTestFile(t, dir, "child-heartbeat"))
		time.Sleep(100 * time.Millisecond)
		if after := len(readTestFile(t, dir, "child-heartbeat")); after != before {
			t.Fatalf("descendant still running after SIGKILL fallback: %d -> %d", before, after)
		}
	})
}

func TestBatonToolsRunScope(t *testing.T) {
	t.Parallel()
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	dir := t.TempDir()
	if err := writeExtension(dir); err != nil {
		t.Fatal(err)
	}
	// Provide a minimal local stub for the "typebox" import so node can execute baton-tools.ts directly.
	stubDir := filepath.Join(dir, "node_modules", "typebox")
	if err := os.MkdirAll(stubDir, 0700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, stubDir, "package.json", `{"name":"typebox","type":"module","main":"index.mjs"}`, 0600)
	writeTestFile(t, stubDir, "index.mjs", `export const Type = {
  String: (o) => ({ type: "string", ...o }),
  Integer: (o) => ({ type: "integer", ...o }),
  Optional: (x) => ({ optional: true, ...x }),
  Object: (p) => ({ type: "object", properties: p }),
};
`, 0600)
	runner := writeTestFile(t, dir, "check.mjs", `
import init from "./baton-tools.ts";
const tools = [];
init({ registerTool: (t) => tools.push(t.name) });
process.stdout.write(JSON.stringify(tools));
`, 0600)

	runScope := func(scope string, set bool) []string {
		t.Helper()
		cmd := exec.Command(nodeBin, "--experimental-strip-types", "--no-warnings", runner)
		cmd.Dir = dir
		env := make([]string, 0, len(os.Environ())+1)
		for _, kv := range os.Environ() {
			if !strings.HasPrefix(kv, "BATON_RUN_SCOPE=") {
				env = append(env, kv)
			}
		}
		if set {
			env = append(env, "BATON_RUN_SCOPE="+scope)
		}
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("node failed for scope=%q (set=%v): %v\n%s", scope, set, err, out)
		}
		var names []string
		if err := json.Unmarshal(out, &names); err != nil {
			t.Fatalf("parse tool list %q: %v", out, err)
		}
		return names
	}

	readOnly := []string{"baton_issue_get", "baton_issue_list"}
	allFive := []string{"baton_issue_get", "baton_issue_list", "baton_issue_create", "baton_issue_status", "baton_issue_comment"}

	if got := runScope("chat", true); !slices.Equal(got, readOnly) {
		t.Fatalf("BATON_RUN_SCOPE=chat registered %v, want %v", got, readOnly)
	}
	if got := runScope("issue", true); !slices.Equal(got, allFive) {
		t.Fatalf("BATON_RUN_SCOPE=issue registered %v, want %v", got, allFive)
	}
	if got := runScope("", false); !slices.Equal(got, allFive) {
		t.Fatalf("BATON_RUN_SCOPE unset registered %v, want %v", got, allFive)
	}
}
