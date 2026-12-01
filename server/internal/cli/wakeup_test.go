package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestWakeupCLIScheduleListCancelAndRunEnvDefaults(t *testing.T) {
	wsID := uuid.NewString()
	issueID := uuid.NewString()
	chatID := uuid.NewString()
	agentID := uuid.NewString()
	wakeupID := uuid.NewString()
	fireAt := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

	var (
		mu       sync.Mutex
		requests []string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bodyBytes, _ := io.ReadAll(r.Body)
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.Path+" "+strings.TrimSpace(string(bodyBytes)))
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/wakeups"):
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":           wakeupID,
				"workspace_id": wsID,
				"issue_id":     issueID,
				"agent_id":     agentID,
				"prompt":       "Check build status",
				"fire_at":      fireAt,
				"status":       "pending",
			})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/wakeups"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"wakeups": []map[string]any{{
					"id":           wakeupID,
					"workspace_id": wsID,
					"chat_id":      chatID,
					"agent_id":     agentID,
					"prompt":       "Check chat status",
					"fire_at":      fireAt,
					"status":       "pending",
				}},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/wakeups/"+wakeupID:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":           wakeupID,
				"workspace_id": wsID,
				"issue_id":     issueID,
				"agent_id":     agentID,
				"prompt":       "Check build status",
				"fire_at":      fireAt,
				"status":       "cancelled",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	t.Setenv("BATON_CONFIG", cfgPath)
	t.Setenv("BATON_RUN_ENV_FILE", "")
	runToken := "bat_run_" + strings.Repeat("a", 40)
	t.Setenv("BATON_RUN_TOKEN", runToken)
	t.Setenv("BATON_API_URL", srv.URL)
	t.Setenv("BATON_WORKSPACE_ID", wsID)

	// 1. Default --issue from BATON_ISSUE_ID in run env.
	t.Setenv("BATON_ISSUE_ID", issueID)
	t.Setenv("BATON_CHAT_ID", "")
	var out bytes.Buffer
	cmd := NewRootCmd(Deps{Out: &out, Err: &out})
	cmd.SetArgs([]string{"wakeup", "schedule", "--delay-minutes", "30", "--prompt", "Check build status", "--output", "json"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("wakeup schedule with BATON_ISSUE_ID: %v (out=%s)", err, out.String())
	}

	// 2. Default --chat from BATON_CHAT_ID in run env.
	t.Setenv("BATON_ISSUE_ID", "")
	t.Setenv("BATON_CHAT_ID", chatID)
	out.Reset()
	cmd = NewRootCmd(Deps{Out: &out, Err: &out})
	cmd.SetArgs([]string{"wakeup", "list", "--output", "json"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("wakeup list with BATON_CHAT_ID: %v (out=%s)", err, out.String())
	}

	// 3. Cancel wakeup by ID.
	out.Reset()
	cmd = NewRootCmd(Deps{Out: &out, Err: &out})
	cmd.SetArgs([]string{"wakeup", "cancel", wakeupID, "--output", "json"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("wakeup cancel: %v (out=%s)", err, out.String())
	}

	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 3 {
		t.Fatalf("requests = %v, want 3", requests)
	}
	if !strings.HasPrefix(requests[0], "POST /api/issues/"+issueID+"/wakeups ") {
		t.Fatalf("req[0] = %q", requests[0])
	}
	if !strings.HasPrefix(requests[1], "GET /api/chats/"+chatID+"/wakeups") {
		t.Fatalf("req[1] = %q", requests[1])
	}
	if !strings.HasPrefix(requests[2], "PATCH /api/wakeups/"+wakeupID) {
		t.Fatalf("req[2] = %q", requests[2])
	}
}

func TestWakeupMCPTools(t *testing.T) {
	wsID := uuid.NewString()
	issueID := uuid.NewString()
	wakeupID := uuid.NewString()
	agentID := uuid.NewString()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/issues/"+issueID+"/wakeups":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":       wakeupID,
				"issue_id": issueID,
				"agent_id": agentID,
				"status":   "pending",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/issues/"+issueID+"/wakeups":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"wakeups": []map[string]any{{"id": wakeupID, "status": "pending"}},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/wakeups/"+wakeupID:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":     wakeupID,
				"status": "cancelled",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	t.Setenv("BATON_CONFIG", cfgPath)
	t.Setenv("BATON_RUN_ENV_FILE", "")
	t.Setenv("BATON_RUN_TOKEN", "bat_run_"+strings.Repeat("b", 40))
	t.Setenv("BATON_API_URL", srv.URL)
	t.Setenv("BATON_WORKSPACE_ID", wsID)
	t.Setenv("BATON_ISSUE_ID", issueID)
	t.Setenv("BATON_CHAT_ID", "")

	h := startMCPServeHarness(t, Deps{Version: "1.0.0"})
	defer func() { _ = h.closeAndWait() }()

	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "baton_wakeup_schedule",
			"arguments": map[string]any{"delay_minutes": 15, "prompt": "Re-check PR"},
		},
	})
	_, scheduled := decodeToolTextJSON(t, h.readLineJSON(t), false)
	if scheduled["id"] != wakeupID || scheduled["status"] != "pending" {
		t.Fatalf("baton_wakeup_schedule = %v", scheduled)
	}

	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "baton_wakeup_list",
			"arguments": map[string]any{},
		},
	})
	_, listed := decodeToolTextJSON(t, h.readLineJSON(t), false)
	if len(listed["wakeups"].([]any)) != 1 {
		t.Fatalf("baton_wakeup_list = %v", listed)
	}

	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "baton_wakeup_cancel",
			"arguments": map[string]any{"id": wakeupID},
		},
	})
	_, cancelled := decodeToolTextJSON(t, h.readLineJSON(t), false)
	if cancelled["status"] != "cancelled" {
		t.Fatalf("baton_wakeup_cancel = %v", cancelled)
	}
}
