package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
)

func TestV110PeerCLIListAskReplyCancelAndExitCodes(t *testing.T) {
	cfgPath := testHome(t)

	const (
		builderAgentID = "11111111-1111-4111-8111-111111111111"
		reviewAgentID  = "22222222-2222-4222-8222-222222222222"
		dupAgentID1    = "33333333-3333-4333-8333-333333333333"
		dupAgentID2    = "44444444-4444-4444-8444-444444444444"
		askUUID        = "55555555-5555-4555-8555-555555555555"
	)

	var (
		mu       sync.Mutex
		requests []recordedAPIRequest
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var bodyMap map[string]any
		if r.Body != nil {
			raw, _ := io.ReadAll(r.Body)
			if len(strings.TrimSpace(string(raw))) > 0 {
				_ = json.Unmarshal(raw, &bodyMap)
			}
		}
		mu.Lock()
		requests = append(requests, recordedAPIRequest{
			Method:      r.Method,
			Path:        r.URL.Path,
			RawQuery:    r.URL.RawQuery,
			WorkspaceID: r.Header.Get("X-Workspace-ID"),
			Body:        bodyMap,
		})
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/agents":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"agents": []map[string]any{
					{"id": builderAgentID, "name": "BuilderBot"},
					{"id": reviewAgentID, "name": "ReviewBot"},
					{"id": dupAgentID1, "name": "DupBot"},
					{"id": dupAgentID2, "name": "dupbot"},
				},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/api/issues/BAT-50/peer-asks":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"peer_asks": []map[string]any{
					{
						"id":                askUUID,
						"status":            "pending",
						"asker_agent_id":    builderAgentID,
						"asker_agent_name":  "BuilderBot",
						"target_agent_id":   reviewAgentID,
						"target_agent_name": "ReviewBot",
						"depth":             1,
						"question_body":     "Should we enforce lock rank 15 here?",
					},
				},
			})

		case r.Method == http.MethodPost && r.URL.Path == "/api/issues/BAT-50/peer-asks":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"peer_ask": map[string]any{
					"id":              askUUID,
					"status":          "pending",
					"asker_agent_id":  builderAgentID,
					"target_agent_id": bodyMap["target_agent_id"],
					"depth":           0,
					"question_body":   bodyMap["body"],
				},
			})

		case r.Method == http.MethodPost && r.URL.Path == "/api/issues/BAT-50/peer-asks/"+askUUID+"/reply":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"peer_ask": map[string]any{
					"id":         askUUID,
					"status":     "answered",
					"resolution": "agent_reply",
				},
			})

		case r.Method == http.MethodPost && r.URL.Path == "/api/issues/BAT-50/peer-asks/"+askUUID+"/cancel":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"peer_ask": map[string]any{
					"id":         askUUID,
					"status":     "cancelled",
					"resolution": "cancelled_by_member",
				},
			})

		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": map[string]any{"code": "not_found", "message": "not found"},
			})
		}
	}))
	t.Cleanup(srv.Close)

	writeTestConfig(t, cfgPath, Config{
		ServerURL:   srv.URL,
		Token:       testToken,
		WorkspaceID: workspaceID,
	})

	// 1. baton peer list (tabular and --json)
	listTable, err := runCLI(t.Context(), Deps{}, "", "peer", "list", "BAT-50")
	if err != nil {
		t.Fatalf("peer list table failed: %v (out=%q)", err, listTable)
	}
	for _, want := range []string{"ID", "STATUS", "ASKER", "TARGET", "DEPTH", "QUESTION", askUUID, "pending", "BuilderBot", "ReviewBot", "Should we enforce lock rank 15 here?"} {
		if !strings.Contains(listTable, want) {
			t.Errorf("peer list table missing %q:\n%s", want, listTable)
		}
	}

	listJSON, err := runCLI(t.Context(), Deps{}, "", "peer", "list", "BAT-50", "--json")
	if err != nil {
		t.Fatalf("peer list --json failed: %v", err)
	}
	var listParsed struct {
		PeerAsks []map[string]any `json:"peer_asks"`
	}
	if err := json.Unmarshal([]byte(listJSON), &listParsed); err != nil || len(listParsed.PeerAsks) != 1 {
		t.Fatalf("unexpected peer list JSON %q: %v", listJSON, err)
	}

	// 2. baton peer ask with case-insensitive agent name resolution + --ttl
	askOut, err := runCLI(t.Context(), Deps{}, "", "peer", "ask", "BAT-50", "--to", "@reviewbot", "--body", "Please verify SQL index.", "--ttl", "600")
	if err != nil {
		t.Fatalf("peer ask by name failed: %v (out=%q)", err, askOut)
	}
	if !strings.Contains(askOut, askUUID) || !strings.Contains(askOut, "auto-resume") {
		t.Fatalf("unexpected peer ask confirmation: %q", askOut)
	}
	mu.Lock()
	last := requests[len(requests)-1]
	mu.Unlock()
	if last.Method != http.MethodPost || last.Path != "/api/issues/BAT-50/peer-asks" {
		t.Fatalf("unexpected peer ask request: %+v", last)
	}
	if last.Body["target_agent_id"] != reviewAgentID || last.Body["body"] != "Please verify SQL index." || int(last.Body["ttl_seconds"].(float64)) != 600 {
		t.Fatalf("unexpected peer ask payload: %+v", last.Body)
	}

	// 3. baton peer ask with direct UUID + --body-file + --json (no /api/agents lookup)
	bodyFile := filepath.Join(t.TempDir(), "q.md")
	if err := os.WriteFile(bodyFile, []byte("Question from file"), 0o600); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	beforeCount := len(requests)
	mu.Unlock()
	askJSONOut, err := runCLI(t.Context(), Deps{}, "", "peer", "ask", "BAT-50", "--to", reviewAgentID, "--body-file", bodyFile, "--json")
	if err != nil {
		t.Fatalf("peer ask by UUID --json failed: %v", err)
	}
	mu.Lock()
	afterCount := len(requests)
	mu.Unlock()
	if afterCount-beforeCount != 1 {
		t.Fatalf("expected direct UUID --to to make exactly 1 API call (no /api/agents lookup), made %d", afterCount-beforeCount)
	}
	var askJSON map[string]any
	if err := json.Unmarshal([]byte(askJSONOut), &askJSON); err != nil || askJSON["peer_ask"] == nil {
		t.Fatalf("unexpected peer ask JSON %q: %v", askJSONOut, err)
	}

	// 4. baton peer reply and baton peer cancel
	replyOut, err := runCLI(t.Context(), Deps{}, "", "peer", "reply", "BAT-50", askUUID, "--body", "Index looks great.")
	if err != nil {
		t.Fatalf("peer reply failed: %v (out=%q)", err, replyOut)
	}
	if !strings.Contains(replyOut, askUUID) || !strings.Contains(replyOut, "answered") {
		t.Fatalf("unexpected peer reply output: %q", replyOut)
	}

	cancelOut, err := runCLI(t.Context(), Deps{}, "", "peer", "cancel", "BAT-50", askUUID)
	if err != nil {
		t.Fatalf("peer cancel failed: %v (out=%q)", err, cancelOut)
	}
	if !strings.Contains(cancelOut, askUUID) || !strings.Contains(cancelOut, "cancelled") {
		t.Fatalf("unexpected peer cancel output: %q", cancelOut)
	}

	// 5. Strict exit code checks (0/2/4)
	for _, tc := range []struct {
		name     string
		args     []string
		wantExit int
		wantText string
	}{
		{
			name:     "unknown agent name returns ExitNotFound (4)",
			args:     []string{"peer", "ask", "BAT-50", "--to", "NonExistentAgent", "--body", "Hi"},
			wantExit: ExitNotFound,
			wantText: "not found",
		},
		{
			name:     "ambiguous agent name returns ExitUsage (2) with matching IDs",
			args:     []string{"peer", "ask", "BAT-50", "--to", "DupBot", "--body", "Hi"},
			wantExit: ExitUsage,
			wantText: dupAgentID1,
		},
		{
			name:     "missing --to flag returns ExitUsage (2)",
			args:     []string{"peer", "ask", "BAT-50", "--body", "Hi"},
			wantExit: ExitUsage,
		},
		{
			name:     "non-positive --ttl returns ExitUsage (2)",
			args:     []string{"peer", "ask", "BAT-50", "--to", reviewAgentID, "--body", "Hi", "--ttl", "0"},
			wantExit: ExitUsage,
			wantText: "--ttl",
		},
		{
			name:     "invalid ask-id on reply returns ExitUsage (2)",
			args:     []string{"peer", "reply", "BAT-50", "not-a-uuid", "--body", "Answer"},
			wantExit: ExitUsage,
			wantText: "UUID",
		},
		{
			name:     "invalid ask-id on cancel returns ExitUsage (2)",
			args:     []string{"peer", "cancel", "BAT-50", "not-a-uuid"},
			wantExit: ExitUsage,
			wantText: "UUID",
		},
		{
			name:     "missing issue on list returns ExitNotFound (4)",
			args:     []string{"peer", "list", "BAT-404"},
			wantExit: ExitNotFound,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, cmdErr := runCLI(t.Context(), Deps{}, "", tc.args...)
			if got := ExitCode(cmdErr); got != tc.wantExit {
				t.Fatalf("ExitCode(%v) = %d, want %d", cmdErr, got, tc.wantExit)
			}
			if tc.wantText != "" && (cmdErr == nil || !strings.Contains(cmdErr.Error(), tc.wantText)) {
				t.Fatalf("error %v missing %q", cmdErr, tc.wantText)
			}
		})
	}
}

func TestV110IssueCheckpointCLIAndMCPPeerCheckpointTools(t *testing.T) {
	cfgPath := testHome(t)

	const (
		builderAgentID = "11111111-1111-4111-8111-111111111111"
		reviewAgentID  = "22222222-2222-4222-8222-222222222222"
		askUUID        = "66666666-6666-4666-8666-666666666666"
		checkpointCID  = "77777777-7777-4777-8777-777777777777"
	)

	var (
		mu       sync.Mutex
		requests []recordedAPIRequest
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var bodyMap map[string]any
		if r.Body != nil {
			raw, _ := io.ReadAll(r.Body)
			if len(strings.TrimSpace(string(raw))) > 0 {
				_ = json.Unmarshal(raw, &bodyMap)
			}
		}
		mu.Lock()
		requests = append(requests, recordedAPIRequest{
			Method:      r.Method,
			Path:        r.URL.Path,
			WorkspaceID: r.Header.Get("X-Workspace-ID"),
			Body:        bodyMap,
		})
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/agents":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"agents": []map[string]any{
					{"id": builderAgentID, "name": "BuilderBot"},
					{"id": reviewAgentID, "name": "SecurityReviewer"},
				},
			})

		case r.Method == http.MethodPost && r.URL.Path == "/api/issues/BAT-88/checkpoints":
			cont, _ := bodyMap["continue"].(bool)
			hop := 0
			if cont {
				hop = 1
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"comment_id":    checkpointCID,
				"continuation":  cont,
				"next_hop":      hop,
				"fresh_session": bodyMap["fresh_session"],
			})

		case r.Method == http.MethodPost && r.URL.Path == "/api/issues/BAT-88/peer-asks":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"peer_ask": map[string]any{
					"id":              askUUID,
					"status":          "pending",
					"target_agent_id": bodyMap["target_agent_id"],
					"question_body":   bodyMap["body"],
				},
			})

		case r.Method == http.MethodPost && r.URL.Path == "/api/issues/BAT-88/peer-asks/"+askUUID+"/reply":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"peer_ask": map[string]any{
					"id":         askUUID,
					"status":     "answered",
					"resolution": "agent_reply",
				},
			})

		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": map[string]any{"code": "not_found", "message": "not found"},
			})
		}
	}))
	t.Cleanup(srv.Close)

	writeTestConfig(t, cfgPath, Config{
		ServerURL:   srv.URL,
		Token:       testToken,
		WorkspaceID: workspaceID,
	})

	// 1. CLI baton issue checkpoint (default flags --continue=true --fresh-session=true)
	cpOut, err := runCLI(t.Context(), Deps{}, "", "issue", "checkpoint", "BAT-88", "--body", "Milestone 1 complete: DB & services green")
	if err != nil {
		t.Fatalf("issue checkpoint failed: %v (out=%q)", err, cpOut)
	}
	wantConfirm := "Checkpoint recorded (comment " + checkpointCID + ", continuation=true, hop=1)"
	if !strings.Contains(cpOut, wantConfirm) {
		t.Fatalf("checkpoint output = %q, want %q", cpOut, wantConfirm)
	}
	mu.Lock()
	cpReq := requests[len(requests)-1]
	mu.Unlock()
	if cpReq.Body["continue"] != true || cpReq.Body["fresh_session"] != true || cpReq.Body["body"] != "Milestone 1 complete: DB & services green" {
		t.Fatalf("unexpected checkpoint request payload: %+v", cpReq.Body)
	}

	// 2. CLI baton issue checkpoint with --continue=false --fresh-session=false --json
	cpJSONOut, err := runCLI(t.Context(), Deps{}, "", "issue", "checkpoint", "BAT-88", "--body", "Final checkpoint", "--continue=false", "--fresh-session=false", "--json")
	if err != nil {
		t.Fatalf("issue checkpoint --json failed: %v", err)
	}
	var cpParsed map[string]any
	if err := json.Unmarshal([]byte(cpJSONOut), &cpParsed); err != nil || cpParsed["continuation"] != false || cpParsed["fresh_session"] != false {
		t.Fatalf("unexpected checkpoint JSON %q: %v", cpJSONOut, err)
	}

	// Missing body -> ExitUsage (2)
	if _, err := runCLI(t.Context(), Deps{}, "", "issue", "checkpoint", "BAT-88"); ExitCode(err) != ExitUsage {
		t.Fatalf("missing body ExitCode(%v) = %d, want %d", err, ExitCode(err), ExitUsage)
	}

	// 3. MCP stdio tools/list & tools/call for baton_peer_ask, baton_peer_reply, baton_issue_checkpoint
	h := startMCPServeHarness(t, Deps{Version: "1.1.0"})
	h.sendLineJSON(t, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	toolsResp := h.readLineJSON(t)
	rawTools := toolsResp["result"].(map[string]any)["tools"].([]any)
	var names []string
	for _, item := range rawTools {
		names = append(names, item.(map[string]any)["name"].(string))
	}
	for _, requiredTool := range []string{"baton_peer_ask", "baton_peer_reply", "baton_issue_checkpoint"} {
		if !slices.Contains(names, requiredTool) {
			t.Fatalf("MCP tools/list missing %q: %v", requiredTool, names)
		}
	}

	// MCP baton_peer_ask resolving agent name case-insensitively
	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "baton_peer_ask",
			"arguments": map[string]any{
				"issue":           "BAT-88",
				"target_agent_id": "securityreviewer",
				"body":            "Can run tokens call /peer-asks?",
				"ttl_seconds":     900,
			},
		},
	})
	_, askPayload := decodeToolTextJSON(t, h.readLineJSON(t), false)
	peerAskObj := askPayload["peer_ask"].(map[string]any)
	if peerAskObj["id"] != askUUID || peerAskObj["target_agent_id"] != reviewAgentID {
		t.Fatalf("unexpected MCP baton_peer_ask result: %v", askPayload)
	}

	// MCP baton_peer_reply
	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "baton_peer_reply",
			"arguments": map[string]any{
				"issue":  "BAT-88",
				"ask_id": askUUID,
				"body":   "Yes, issue-scoped run tokens are authorized.",
			},
		},
	})
	_, replyPayload := decodeToolTextJSON(t, h.readLineJSON(t), false)
	if replyPayload["peer_ask"].(map[string]any)["status"] != "answered" {
		t.Fatalf("unexpected MCP baton_peer_reply result: %v", replyPayload)
	}

	// MCP baton_peer_reply invalid ask_id -> isError=true
	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      4,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "baton_peer_reply",
			"arguments": map[string]any{
				"issue":  "BAT-88",
				"ask_id": uuid.Nil.String(),
				"body":   "Bad ask ID",
			},
		},
	})
	errText, _ := decodeToolTextJSON(t, h.readLineJSON(t), true)
	if !strings.Contains(errText, "UUID") {
		t.Fatalf("expected UUID validation error, got %q", errText)
	}

	// MCP baton_issue_checkpoint (defaults continue=true, fresh_session=true)
	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      5,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "baton_issue_checkpoint",
			"arguments": map[string]any{
				"issue": "BAT-88",
				"body":  "MCP milestone handoff summary",
			},
		},
	})
	_, cpMCPPayload := decodeToolTextJSON(t, h.readLineJSON(t), false)
	if cpMCPPayload["comment_id"] != checkpointCID || cpMCPPayload["continuation"] != true || cpMCPPayload["fresh_session"] != true {
		t.Fatalf("unexpected MCP baton_issue_checkpoint result: %v", cpMCPPayload)
	}

	if err := h.closeAndWait(); err != nil {
		t.Fatalf("mcp serve exited with error: %v", err)
	}

	// 4. Read-only chat scope blocks all 3 new write tools locally.
	t.Setenv("BATON_RUN_SCOPE", "chat")
	t.Setenv("BATON_IS_CHIEF", "")
	ro := startMCPServeHarness(t, Deps{Version: "1.1.0"})
	mu.Lock()
	beforeRO := len(requests)
	mu.Unlock()
	for i, toolName := range []string{"baton_peer_ask", "baton_peer_reply", "baton_issue_checkpoint"} {
		ro.sendLineJSON(t, map[string]any{
			"jsonrpc": "2.0",
			"id":      100 + i,
			"method":  "tools/call",
			"params":  map[string]any{"name": toolName, "arguments": map[string]any{}},
		})
		blockedMsg, _ := decodeToolTextJSON(t, ro.readLineJSON(t), true)
		if !strings.Contains(blockedMsg, "read-only chat scope") {
			t.Fatalf("%s blockedMsg = %q, want read-only chat scope", toolName, blockedMsg)
		}
	}
	mu.Lock()
	afterRO := len(requests)
	mu.Unlock()
	if afterRO != beforeRO {
		t.Fatalf("read-only chat scope made %d unexpected API requests", afterRO-beforeRO)
	}
	if err := ro.closeAndWait(); err != nil {
		t.Fatal(err)
	}
}
