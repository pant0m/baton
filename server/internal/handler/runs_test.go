package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/pkg/protocol"
)

func TestRunRoutesAndDeletedIssueHistory(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	member := func(method, path, input string) (*http.Response, string) {
		t.Helper()
		return workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, method, path, input)
	}
	token := createAccessToken(t, f.server, f.client, f.csrf, tokenPayload)
	daemon := func(path string, input any) (*http.Response, string) {
		t.Helper()
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(t.Context(), "POST", f.server.URL+path, strings.NewReader(string(raw)))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token.Token)
		req.Header.Set("X-Workspace-ID", f.ws.String())
		return performAuthRequest(t, http.DefaultClient, req, "")
	}
	resp, body := daemon("/api/daemon/register", protocol.RegisterRequest{
		MachineID: "machine-01", MachineName: "Test machine", BootID: uuid.New(),
		DaemonSecret: "daemon-secret-value",
		Runtimes:     []protocol.RegisterRuntimeSpec{{CLIKind: "test", MaxConcurrency: 2}},
	})
	var registered protocol.RegisterResponse
	if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &registered) != nil || len(registered.Runtimes) != 1 {
		t.Fatalf("registration status = %d, runtimes = %d", resp.StatusCode, len(registered.Runtimes))
	}
	runtime := registered.Runtimes[0]
	agent := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Runner","runtime_id":%q,"env_vars":{"SECRET":"test-credential-value"}}`, runtime.ID.String()))
	claimPath := "/api/daemon/runs/claim"
	claim := protocol.ClaimRequest{RuntimeID: runtime.ID, Generation: runtime.Generation}
	claimJSON, _ := json.Marshal(claim)
	resp, body = member("POST", claimPath, string(claimJSON))
	assertStatusError(t, resp, body, 403, "forbidden", "")
	resp, body = daemon(claimPath, claim)
	if resp.StatusCode != 204 || body != "" {
		t.Fatalf("empty claim = %d", resp.StatusCode)
	}

	issuePath, issue := f.create(t, fmt.Sprintf(`{"title":"First","priority":"urgent","assignee":{"type":"agent","id":%q}}`, agent))
	historyPath, history := f.create(t, fmt.Sprintf(`{"title":"Keep history","assignee":{"type":"agent","id":%q}}`, agent))
	conn := openRealtime(t, f.projectFixture)
	pagePath := "/api/runs?limit=1&status=queued&agent_id=" + agent
	resp, body = member("GET", pagePath, "")
	page := projectFields(t, resp, body, 200)
	var cursor string
	if err := json.Unmarshal(page["next_cursor"], &cursor); err != nil || cursor == "" {
		t.Fatal("first page omitted the next cursor")
	}
	var rows []map[string]json.RawMessage
	if err := json.Unmarshal(page["runs"], &rows); err != nil || len(rows) != 1 {
		t.Fatal("first page did not return one run")
	}
	firstID := string(rows[0]["id"])
	resp, body = member("GET", pagePath+"&cursor="+url.QueryEscape(cursor), "")
	page = projectFields(t, resp, body, 200)
	if err := json.Unmarshal(page["runs"], &rows); err != nil || len(rows) != 1 || string(rows[0]["id"]) == firstID {
		t.Fatal("second page did not return the remaining run")
	}

	stale := claim
	stale.Generation++
	resp, body = daemon(claimPath, stale)
	assertStatusError(t, resp, body, 409, "stale_generation", "")
	claimBundle := func(wantIssue json.RawMessage, wantMode string) protocol.RunExecutionBundle {
		t.Helper()
		resp, body := daemon(claimPath, claim)
		var bundle protocol.RunExecutionBundle
		if resp.StatusCode != 200 || resp.Header.Get("Cache-Control") != "no-store" ||
			json.Unmarshal([]byte(body), &bundle) != nil || bundle.RunToken == "" ||
			bundle.Agent.EnvVars["SECRET"] != "test-credential-value" || fmt.Sprintf("%q", bundle.Run.IssueID.String()) != string(wantIssue) {
			t.Fatalf("claim bundle invalid, status = %d, cache = %q", resp.StatusCode, resp.Header.Get("Cache-Control"))
		}
		event := expectRealtime(t, conn, f.ws, service.EventRunChanged)[0]
		sameRealtimeJSON(t, event.Payload, []byte(fmt.Sprintf(
			`{"id":%q,"scope":"issue","issue_id":%s,"chat_id":null,"squad_id":null,"agent_id":%q,"runtime_id":%q,"status":"claimed","steerable":false,"run_mode":%q}`,
			bundle.Run.ID.String(), wantIssue, agent, runtime.ID.String(), wantMode)))
		return bundle
	}

	first := claimBundle(issue["id"], "rpc")
	firstPath := "/api/runs/" + first.Run.ID.String()
	daemonPath := "/api/daemon/runs/" + first.Run.ID.String()
	resp, body = daemon(daemonPath+"/start", protocol.StartRunRequest{RuntimeID: claim.RuntimeID, Generation: claim.Generation})
	issueField(t, projectFields(t, resp, body, 200), "status", `"running"`)
	expectRealtime(t, conn, f.ws, service.EventRunChanged, service.EventIssueUpdated, service.EventActivityCreated)
	resp, body = daemon(daemonPath+"/heartbeat", protocol.RunHeartbeatRequest{RuntimeID: claim.RuntimeID, Generation: claim.Generation})
	issueField(t, projectFields(t, resp, body, 200), "cancel_requested", `false`)
	resp, body = daemon(daemonPath+"/finish", protocol.FinishRunRequest{
		RuntimeID: runtime.ID, Generation: runtime.Generation, Outcome: "invalid",
	})
	assertStatusError(t, resp, body, 400, "validation", "outcome")
	secrets := []string{"bat_" + strings.Repeat("a", 40), first.RunToken, "test-credential-value", "Bearer example-mcp-secret"}
	resp, body = daemon(daemonPath+"/finish", protocol.FinishRunRequest{
		RuntimeID: runtime.ID, Generation: runtime.Generation, Outcome: "failed", FailureKind: "permanent",
		FailureMessage: strings.Join(secrets, " "),
	})
	issueField(t, projectFields(t, resp, body, 200), "status", `"failed"`)
	event := expectRealtime(t, conn, f.ws, service.EventRunChanged, service.EventIssueUpdated, service.EventActivityCreated, service.EventInboxChanged)[0]
	assertSafe := func(body string) {
		t.Helper()
		for _, secret := range secrets {
			if strings.Contains(body, secret) {
				t.Fatal("public run response exposed a diagnostic secret")
			}
		}
	}
	assertSafe(string(event.Payload))
	var stored string
	runID := first.Run.ID
	safeMessage := "run failed (permanent error)"
	if err := f.server.Pool.QueryRow(t.Context(), "SELECT failure_message FROM runs WHERE workspace_id = $1 AND id = $2", f.ws, runID).Scan(&stored); err != nil || stored != safeMessage {
		t.Fatalf("stored finish diagnostics were not sanitized: %v", err)
	}
	if _, err := f.server.Pool.Exec(t.Context(), "UPDATE runs SET failure_message = $3 WHERE workspace_id = $1 AND id = $2",
		f.ws, runID, strings.Join(secrets, " ")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{firstPath, "/api/runs?status=failed", "/api/issues" + issuePath + "/runs?status=failed"} {
		resp, body := member("GET", path, "")
		projectFields(t, resp, body, 200)
		assertSafe(body)
		if !strings.Contains(body, `"failure_message":"run failed (permanent error)"`) {
			t.Fatal("public run response omitted the safe failure message")
		}
	}
	resp, body = member("POST", firstPath+"/cancel", "")
	assertStatusError(t, resp, body, 409, "run_already_finished", "")

	var historyID uuid.UUID
	if err := json.Unmarshal(history["id"], &historyID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.server.Pool.Exec(t.Context(), "UPDATE runs SET run_mode = 'json' WHERE workspace_id = $1 AND issue_id = $2",
		f.ws, historyID); err != nil {
		t.Fatal(err)
	}
	second := claimBundle(history["id"], "json")
	runPath := "/api/runs/" + second.Run.ID.String()
	resp, body = f.request(t, "GET", historyPath+"/runs?status=claimed", "")
	page = projectFields(t, resp, body, 200)
	if err := json.Unmarshal(page["runs"], &rows); err != nil || len(rows) != 1 ||
		string(rows[0]["id"]) != fmt.Sprintf("%q", second.Run.ID.String()) {
		t.Fatal("issue run list omitted the claimed run")
	}
	resp, body = f.request(t, "DELETE", historyPath, "")
	if resp.StatusCode != 204 {
		t.Fatalf("delete issue = %d %s", resp.StatusCode, body)
	}
	expectRealtime(t, conn, f.ws, service.EventIssueDeleted, service.EventRunChanged)
	for _, req := range []struct{ method, path string }{{"GET", runPath}, {"POST", runPath + "/cancel"}} {
		resp, body = member(req.method, req.path, "")
		if strings.Contains(body, second.RunToken) || strings.Contains(body, "test-credential-value") ||
			strings.Contains(body, "run_token") || strings.Contains(body, "env_vars") {
			t.Fatal("public run response exposed execution credentials")
		}
		issueField(t, projectFields(t, resp, body, 200), "status", `"cancelled"`)
	}
	resp, body = f.request(t, "GET", issuePath+"/runs?status=failed", "")
	projectFields(t, resp, body, 200)
	other := f.projectFixture.otherWorkspace(t)
	resp, body = workspaceResourceRequest(t, f.client, f.server, other, f.csrf, "GET", runPath, "")
	assertStatusError(t, resp, body, 404, "not_found", "")
	resp, body = member("POST", runPath+"/retry", "")
	assertStatusError(t, resp, body, 404, "not_found", "")
	resp, body = member("POST", firstPath+"/retry", "")
	retried := projectFields(t, resp, body, http.StatusCreated)
	issueField(t, retried, "status", `"queued"`)
	issueField(t, retried, "trigger_kind", `"retry"`)
	issueField(t, retried, "retry_of_run_id", fmt.Sprintf("%q", first.Run.ID.String()))
	resp, body = member("POST", firstPath+"/retry", "")
	assertStatusError(t, resp, body, 409, "run_already_retried", "")

}
