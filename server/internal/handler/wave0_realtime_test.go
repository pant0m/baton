package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

func TestWave0_INV03_RealtimeHidesPrivateProjectAndRunInput(t *testing.T) {
	f := newRunAuthFixture(t)
	outsider, _ := f.member(t, f.ws, "inv03-outsider@example.test", "member")
	wsConn := openRealtime(t, outsider)

	// Owner creates a private project with sensitive name and description.
	privResp, privBody := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/projects", `{"name":"Project Phoenix","description":"M&A Secret Plan","visibility":"private"}`)
	priv := projectFields(t, privResp, privBody, http.StatusCreated)
	privID := strings.Trim(string(priv["id"]), `"`)

	// Update private project.
	updResp, updBody := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPatch, "/api/projects/"+privID, `{"description":"M&A Updated Secret"}`)
	projectFields(t, updResp, updBody, http.StatusOK)

	// Complete initial fixture run so our agent runtime is free to claim the private issue run.
	f.completeRun(t, f.bundle.Run.ID)
	agentID := f.bundle.Agent.ID.String()

	// Create an issue inside the private project assigned to the workspace agent, claim it, and post a steering comment.
	issuePath, privIssue := f.create(t, fmt.Sprintf(`{"title":"Phoenix Task","project_id":%q,"status_key":"in_progress","assignee":{"type":"agent","id":%q}}`, privID, agentID))
	privIssueID := strings.Trim(string(privIssue["id"]), `"`)

	claimed := f.claim(t)
	startPayload := fmt.Sprintf(`{"runtime_id":%q,"generation":%d}`, claimed.Run.RuntimeID, claimed.Run.Generation)
	startResp, startBody := f.bearer(t, f.pat, http.MethodPost, "/api/daemon/runs/"+claimed.Run.ID.String()+"/start", startPayload, f.ws.String())
	if startResp.StatusCode != http.StatusOK {
		t.Fatalf("start run = %d %s", startResp.StatusCode, startBody)
	}

	// Post a comment while the run is active, generating a run_input:changed event carrying plaintext Body.
	f.createComment(t, issuePath+"/comments", fmt.Sprintf(`{"body":"TOP SECRET STEER PROMPT @[agent:%s]","busy_actions":{%q:{"action":"queue"}}}`, agentID, agentID))

	// Create a deliverable and a wakeup on the private issue.
	f.write(t, http.MethodPost, issuePath+"/deliverables", `{"title":"Secret Deliverable","external_url":"https://example.com/secret"}`, http.StatusCreated)
	f.write(t, http.MethodPost, issuePath+"/wakeups", fmt.Sprintf(`{"agent_id":%q,"delay_minutes":10,"prompt":"Secret wakeup"}`, agentID), http.StatusCreated)

	// Emit a public sentinel issue so we know all prior workspace events have flushed through the hub.
	_, pubIssue := f.create(t, `{"title":"Public Sentinel"}`)
	pubIssueID := strings.Trim(string(pubIssue["id"]), `"`)

	forbiddenNeedles := []string{
		"Project Phoenix",
		"M&A Secret Plan",
		"M&A Updated Secret",
		"TOP SECRET STEER PROMPT",
		"Secret Deliverable",
		"Secret wakeup",
		privID,
		privIssueID,
		claimed.Run.ID.String(),
	}

	deadline := time.Now().Add(4 * time.Second)
	sawSentinel := false
	for time.Now().Before(deadline) {
		if err := wsConn.SetReadDeadline(time.Now().Add(400 * time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		_, raw, err := wsConn.ReadMessage()
		if err != nil {
			if sawSentinel {
				break
			}
			t.Fatalf("read realtime frame before sentinel: %v", err)
		}
		frame := string(raw)
		for _, needle := range forbiddenNeedles {
			if strings.Contains(frame, needle) {
				t.Fatalf("INV-03 realtime leak: outsider received frame containing %q: %s", needle, frame)
			}
		}
		var ev receivedEvent
		if json.Unmarshal(raw, &ev) == nil && ev.Type == "issue:created" && strings.Contains(string(ev.Payload), pubIssueID) {
			sawSentinel = true
		}
	}
	if !sawSentinel {
		t.Fatal("outsider did not receive public sentinel event")
	}
}

func TestWave0_INV16_WorkspaceDeleteRevokesLastWorkspaceMemberAccess(t *testing.T) {
	f := newProjectFixture(t)
	soleMember, _ := f.member(t, f.ws, "inv16-sole@example.test", "member")
	pat := createAccessToken(t, f.server, soleMember.client, soleMember.csrf, `{"name":"Sole PAT"}`)

	getMe := func(client *http.Client, bearer string) (*http.Response, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.server.URL+"/api/me", nil)
		if err != nil {
			t.Fatal(err)
		}
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		return attachmentRequest(t, client, req)
	}

	// Verify session & PAT both work before workspace deletion.
	resp, body := getMe(soleMember.client, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("session /api/me before delete = %d %s", resp.StatusCode, body)
	}
	resp, body = getMe(http.DefaultClient, pat.Token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PAT /api/me before delete = %d %s", resp.StatusCode, body)
	}

	// Owner deletes the workspace.
	var slug string
	if err := f.server.Pool.QueryRow(t.Context(), `SELECT slug FROM workspaces WHERE id = $1`, f.ws).Scan(&slug); err != nil {
		t.Fatal(err)
	}
	delResp, delBody := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodDelete, "/api/workspace", fmt.Sprintf(`{"confirm_slug":%q}`, slug))
	if delResp.StatusCode != http.StatusOK {
		t.Fatalf("delete workspace = %d %s", delResp.StatusCode, delBody)
	}

	// Sole member's session and PAT must now be revoked (401).
	resp, body = getMe(soleMember.client, "")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("INV-16: sole member session survived last-workspace delete: %d %s", resp.StatusCode, body)
	}
	resp, body = getMe(http.DefaultClient, pat.Token)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("INV-16: sole member PAT survived last-workspace delete: %d %s", resp.StatusCode, body)
	}

	// Silence unused import if any.
	_ = uuid.Nil
	_ = websocket.TextMessage
}
