package handler_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

type runAuthFixture struct {
	issueFixture
	bundle       protocol.RunExecutionBundle
	pat          string
	issuePath    string
	projectPath  string
	workflowPath string
}

func newRunAuthFixture(t *testing.T) runAuthFixture {
	t.Helper()
	f := runAuthFixture{issueFixture: newIssueFixture(t)}
	f.pat = createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	registration, _ := json.Marshal(protocol.RegisterRequest{
		MachineID: "machine-01", MachineName: "Test machine", BootID: uuid.New(), DaemonSecret: "daemon-secret-value",
		Runtimes: []protocol.RegisterRuntimeSpec{{CLIKind: "test", MaxConcurrency: 2}},
	})
	resp, body := f.bearer(t, f.pat, "POST", "/api/daemon/register", string(registration), f.ws.String())
	var registered protocol.RegisterResponse
	if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &registered) != nil || len(registered.Runtimes) != 1 {
		t.Fatalf("register runtime = %d %s", resp.StatusCode, body)
	}
	rt := registered.Runtimes[0]
	agent := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Runner","description":"Test agent","instructions":"private instructions","model":"private model","runtime_id":%q,"env_vars":{"SECRET":"test-credential-value"}}`, rt.ID))
	project, _ := f.projectFixture.create(t, `{"name":"Release"}`)
	f.projectPath = "/api/projects" + project
	workflow, err := db.New(f.server.Pool).GetDefaultWorkflowID(t.Context(), f.ws)
	if err != nil {
		t.Fatal(err)
	}
	f.workflowPath = "/api/workflows/" + workflow.String()
	issue, _ := f.create(t, fmt.Sprintf(`{"title":"Assigned","project_id":%q,"assignee":{"type":"agent","id":%q}}`, project[1:], agent))
	f.issuePath = "/api/issues" + issue
	claim, _ := json.Marshal(protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation})
	resp, body = f.bearer(t, f.pat, "POST", "/api/daemon/runs/claim", string(claim), f.ws.String())
	if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &f.bundle) != nil || f.bundle.RunToken == "" {
		t.Fatalf("claim run = %d", resp.StatusCode)
	}
	return f
}

func (f runAuthFixture) bearer(t *testing.T, token, method, path, input string, workspace ...string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, f.server.URL+path, strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	for _, id := range workspace {
		req.Header.Add("X-Workspace-ID", id)
	}
	return performAuthRequest(t, f.client, req, "")
}

func (f runAuthFixture) runRequest(t *testing.T, method, path, input string) (*http.Response, string) {
	t.Helper()
	return f.bearer(t, f.bundle.RunToken, method, path, input)
}

func TestRunTokenReadAndWriteAllowlist(t *testing.T) {
	f := newRunAuthFixture(t)
	agentPath := "/api/agents/" + f.bundle.Run.AgentID.String()
	for _, path := range []string{
		"/api/issues", f.issuePath, f.issuePath + "/children", f.issuePath + "/comments",
		f.issuePath + "/activities", f.issuePath + "/attachments", f.issuePath + "/dependencies", "/api/statuses",
		"/api/workflows", f.workflowPath, "/api/projects", f.projectPath, "/api/members", "/api/agents", agentPath,
		"/api/agents/workload", "/api/runs", "/api/runs/" + f.bundle.Run.ID.String(), f.issuePath + "/runs", f.issuePath + "/usage",
	} {
		resp, body := f.runRequest(t, "GET", path, "")
		if resp.StatusCode != 200 {
			t.Errorf("GET %s = %d %s", path, resp.StatusCode, body)
		}
	}

	resp, body := f.runRequest(t, "GET", "/api/members", "")
	var members struct {
		Members []struct{ Email string } `json:"members"`
	}
	if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &members) != nil || len(members.Members) == 0 {
		t.Fatalf("members = %d %s", resp.StatusCode, body)
	}
	for _, member := range members.Members {
		if member.Email != "" {
			t.Fatal("member email returned to run token")
		}
	}

	resp, body = f.runRequest(t, "GET", agentPath, "")
	detail := projectFields(t, resp, body, 200)
	resp, body = f.runRequest(t, "GET", "/api/agents", "")
	agentList := projectFields(t, resp, body, 200)
	var agents []map[string]json.RawMessage
	if json.Unmarshal(agentList["agents"], &agents) != nil || len(agents) != 2 {
		t.Fatalf("agents = %s", body)
	}
	var runnerRow map[string]json.RawMessage
	chiefFound := false
	for _, row := range agents {
		if len(row) != 6 || row["archived_at"] == nil || row["avatar"] == nil {
			t.Errorf("unexpected agent fields: %v", row)
		}
		if string(row["id"]) == jsonString(f.bundle.Run.AgentID.String()) {
			runnerRow = row
		} else if string(row["is_chief_of_staff"]) == "true" {
			chiefFound = true
		}
	}
	if runnerRow == nil || !chiefFound {
		t.Fatalf("expected Runner and chief of staff in agents = %s", body)
	}
	for _, row := range []map[string]json.RawMessage{runnerRow, detail} {
		if len(row) != 6 || row["archived_at"] == nil || row["avatar"] == nil {
			t.Errorf("unexpected agent fields: %v", row)
		}
		issueField(t, row, "id", jsonString(f.bundle.Run.AgentID.String()))
		issueField(t, row, "name", `"Runner"`)
		issueField(t, row, "description", `"Test agent"`)
		issueField(t, row, "avatar", `""`)
		issueField(t, row, "is_chief_of_staff", `false`)
	}

	actor := fmt.Sprintf(`{"type":"agent","id":%q}`, f.bundle.Run.AgentID)
	resp, body = f.runRequest(t, "POST", "/api/issues", `{"title":"Follow-up","description":"Worker note","priority":"high","status_key":"todo"}`)
	issueField(t, projectFields(t, resp, body, 201), "creator", actor)
	resp, body = f.runRequest(t, "POST", "/api/issues", fmt.Sprintf(`{"title":"Child","parent_id":%q}`, f.bundle.Run.IssueID))
	child := projectFields(t, resp, body, 201)
	issueField(t, child, "creator", actor)
	issueField(t, child, "project_id", jsonString(f.projectPath[len("/api/projects/"):]))
	issueField(t, child, "parent_id", jsonString(f.bundle.Run.IssueID.String()))

	// Make the source issue start below another card to distinguish a no-op from a move to column top.
	f.create(t, `{"title":"Other card"}`)
	resp, body = f.runRequest(t, "GET", f.issuePath, "")
	before := projectFields(t, resp, body, 200)
	resp, body = f.runRequest(t, "POST", f.issuePath+"/move", `{"status_key":"todo"}`)
	unchanged := projectFields(t, resp, body, 200)
	issueField(t, unchanged, "position", string(before["position"]))
	issueField(t, unchanged, "revision", string(before["revision"]))
	// Leaving backlog with an agent assignee would otherwise enqueue another run.
	f.write(t, "POST", strings.TrimPrefix(f.issuePath, "/api/issues")+"/move", `{"status_key":"backlog"}`, 200)
	identifier := strings.Trim(string(before["identifier"]), `"`)
	resp, body = f.runRequest(t, "POST", "/api/issues/"+identifier+"/move", `{"status_key":"in_progress"}`)
	issueField(t, projectFields(t, resp, body, 200), "status_key", `"in_progress"`)
	resp, body = f.runRequest(t, "GET", f.issuePath+"/activities", "")
	if resp.StatusCode != 200 || !strings.Contains(body, `"actor":`+actor) || !strings.Contains(body, `"status_changed"`) {
		t.Errorf("agent move activity = %d %s", resp.StatusCode, body)
	}
	resp, body = f.runRequest(t, "POST", f.issuePath+"/comments", `{"body":"Worker update"}`)
	comment := commentFromEnvelope(t, projectFields(t, resp, body, 201))
	issueField(t, comment, "author", actor)
	resp, body = f.runRequest(t, "POST", f.issuePath+"/comments", fmt.Sprintf(`{"body":"Reply","reply_to_id":%s}`, comment["id"]))
	reply := commentFromEnvelope(t, projectFields(t, resp, body, 201))
	issueField(t, reply, "author", actor)
	issueField(t, reply, "reply_to_id", string(comment["id"]))

	var count int
	if err := f.server.Pool.QueryRow(t.Context(), "SELECT count(*) FROM runs WHERE workspace_id = $1", f.ws).Scan(&count); err != nil || count != 1 {
		t.Fatalf("run-token writes enqueued a run: count=%d error=%v", count, err)
	}
}

func TestRunTokenDeniedRoutesAndFields(t *testing.T) {
	f := newRunAuthFixture(t)
	id := uuid.NewString()
	attachment := "/api/attachments/" + id
	agent := "/api/agents/" + f.bundle.Run.AgentID.String()
	run := "/api/runs/" + f.bundle.Run.ID.String()
	daemon := "/api/daemon/runs/" + f.bundle.Run.ID.String()
	comment := "/api/comments/" + id
	skill := "/api/skills/" + id
	mcp := "/api/mcp-servers/" + id
	resources := f.projectPath + "/resources"
	resp, err := http.Get(f.server.URL + "/health")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("anonymous health = %d", resp.StatusCode)
	}
	for method, paths := range map[string][]string{
		"GET": {"/health", attachment, f.projectPath + "/workflow-preview", resources, "/api/pins", "/api/skills", skill,
			"/api/mcp-servers", "/api/runtimes", run + "/events", run + "/usage", run + "/inputs",
			"/api/tokens", "/api/me", "/api/workspace", "/api/workspaces", "/api/realtime",
			agent + "/skills", agent + "/mcp-servers", agent + "/private-mcp-servers"},
		"POST": {f.issuePath + "/dependencies", "/api/attachments", "/api/projects", resources, "/api/pins", "/api/statuses", "/api/workflows",
			"/api/agents", agent + "/archive", agent + "/restore", "/api/skills", "/api/skills/import/upload",
			"/api/skills/import/github", skill + "/refresh", "/api/mcp-servers", agent + "/private-mcp-servers",
			"/api/daemon/register", "/api/daemon/runs/claim", daemon + "/start", daemon + "/heartbeat", daemon + "/finish",
			daemon + "/events", daemon + "/usage", daemon + "/inputs/" + id + "/ack", run + "/cancel", run + "/inputs/" + id + "/fallback", "/api/tokens", "/api/tokens/renew",
			"/api/auth/send-code", "/api/auth/verify-code", "/api/auth/logout", "/api/workspaces"},
		"PATCH": {f.issuePath, f.projectPath, resources + "/" + id, "/api/statuses/todo", agent, skill, mcp,
			agent + "/private-mcp-servers/" + id, "/api/me", comment},
		"PUT": {f.projectPath + "/workflow", "/api/pins/order", "/api/statuses/order", f.workflowPath,
			skill + "/files", agent + "/skills/" + id, agent + "/mcp-servers/" + id, daemon + "/session", daemon + "/directory-wait"},
		"DELETE": {f.issuePath, f.issuePath + "/dependencies/" + id, attachment, f.projectPath, resources + "/" + id, "/api/pins/issue/" + id,
			"/api/statuses/todo", f.workflowPath, skill, skill + "/files", agent + "/skills/" + id, mcp,
			agent + "/mcp-servers/" + id, agent + "/private-mcp-servers/" + id, "/api/tokens/" + id, comment},
	} {
		for _, path := range paths {
			t.Run(method+" "+path, func(t *testing.T) {
				resp, body := f.runRequest(t, method, path, "{}")
				assertStatusError(t, resp, body, 403, "forbidden", "")
			})
		}
	}

	for path, inputs := range map[string][]string{
		"/api/issues": {
			`{"title":"x","assignee":null}`, `{"title":"x","position":null}`, `{"title":"x","description_attachment_ids":[]}`,
			`{"title":"x","project_id":null}`, `{"title":"x","start_date":null}`, `{"title":"x","due_date":null}`,
			`{"title":"x","parent_id":null}`, `{"title":"x","depends_on":["BAT-1"]}`,
		},
		f.issuePath + "/move": {
			`{"status_key":"todo","before_id":null}`, `{"status_key":"todo","after_id":null}`, `{"status_key":"todo","position":null}`,
			`{"status_key":"done"}`,
		},
		f.issuePath + "/comments": {
			`{"body":"x","attachment_ids":[]}`, `{"body":"x","attachment_ids":null}`,
		},
	} {
		for _, input := range inputs {
			resp, body := f.runRequest(t, "POST", path, input)
			assertStatusError(t, resp, body, 403, "forbidden", "")
		}
	}

	// Fields this server does not know (a newer CLI's additions, or identity
	// fields the server never trusts) are dropped, not applied or rejected.
	resp, body := f.runRequest(t, "POST", "/api/issues", `{"title":"x","creator_id":null,"workspace_id":null}`)
	issueField(t, projectFields(t, resp, body, 201), "title", `"x"`)
	resp, body = f.runRequest(t, "POST", f.issuePath+"/comments", `{"body":"x","author":{"type":"member","id":null}}`)
	commentFromEnvelope(t, projectFields(t, resp, body, 201))

	other, otherIssue := f.create(t, `{"title":"Other task"}`)
	resp, body = f.runRequest(t, "POST", "/api/issues", fmt.Sprintf(`{"title":"x","parent_id":%s}`, otherIssue["id"]))
	assertStatusError(t, resp, body, 403, "forbidden", "")
	resp, body = f.runRequest(t, "POST", "/api/issues"+other+"/move", `{"status_key":"in_progress"}`)
	assertStatusError(t, resp, body, 403, "forbidden", "")
	resp, body = f.runRequest(t, "POST", "/api/issues"+other+"/comments", `{"body":"x"}`)
	assertStatusError(t, resp, body, 403, "forbidden", "")
	memberComment := f.createComment(t, other+"/comments", `{"body":"Different issue"}`)
	resp, body = f.runRequest(t, "POST", f.issuePath+"/comments", fmt.Sprintf(`{"body":"x","reply_to_id":%s}`, memberComment["id"]))
	assertStatusError(t, resp, body, 404, "not_found", "")

	ws := f.ws.String()
	resp, body = f.bearer(t, f.bundle.RunToken, "GET", "/api/issues", "", ws)
	projectFields(t, resp, body, 200)
	resp, body = f.bearer(t, f.bundle.RunToken, "GET", "/api/issues", "", f.otherWorkspace(t).String())
	assertStatusError(t, resp, body, 403, "forbidden", "")
	resp, body = f.bearer(t, f.bundle.RunToken, "GET", "/api/issues", "", ws, ws)
	assertStatusError(t, resp, body, 400, "validation", "")
	resp, body = f.bearer(t, f.bundle.RunToken, "GET", "/api/issues", "", ws+", "+ws)
	assertStatusError(t, resp, body, 400, "validation", "")
}

func TestRunTokenInvalidNeverFallsBackToCookie(t *testing.T) {
	f := newRunAuthFixture(t)
	resp, body := f.bearer(t, "bat_run_invalid", "GET", "/api/issues", "", f.ws.String())
	assertStatusError(t, resp, body, 401, "unauthorized", "")
	run := f.bundle.Run.ID
	for _, tc := range []struct {
		name, invalidate, restore string
	}{
		{"expired", "UPDATE run_tokens SET expires_at = created_at WHERE workspace_id = $1 AND run_id = $2",
			"UPDATE run_tokens SET expires_at = created_at + interval '4 hours' WHERE workspace_id = $1 AND run_id = $2"},
		{"revoked", "UPDATE run_tokens SET revoked_at = created_at WHERE workspace_id = $1 AND run_id = $2",
			"UPDATE run_tokens SET revoked_at = NULL WHERE workspace_id = $1 AND run_id = $2"},
		{"terminal", "UPDATE runs SET status = 'completed' WHERE workspace_id = $1 AND id = $2",
			"UPDATE runs SET status = 'claimed' WHERE workspace_id = $1 AND id = $2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := f.server.Pool.Exec(t.Context(), tc.invalidate, f.ws, run); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if _, err := f.server.Pool.Exec(t.Context(), tc.restore, f.ws, run); err != nil {
					t.Fatal(err)
				}
			}()
			for _, path := range []string{"/api/issues", "/api/me"} {
				resp, body := f.bearer(t, f.bundle.RunToken, "GET", path, "", f.ws.String())
				assertStatusError(t, resp, body, 401, "unauthorized", "")
			}
		})
	}
}

func TestCancelRunFencesCommentAfterHTTPAuthentication(t *testing.T) {
	f := newRunAuthFixture(t)
	assertFencedComment(t, f, func() {
		resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "POST", "/api/runs/"+f.bundle.Run.ID.String()+"/cancel", "")
		issueField(t, projectFields(t, resp, body, 200), "status", `"cancelled"`)
	})
}

func TestRevokedPresentedRunTokenFencesCommentAfterHTTPAuthentication(t *testing.T) {
	f := newRunAuthFixture(t)
	run := f.bundle.Run.ID
	presented := fmt.Sprintf("%x", sha256.Sum256([]byte(f.bundle.RunToken)))
	other := "bat_run_" + strings.Repeat("a", 40)
	otherHash := fmt.Sprintf("%x", sha256.Sum256([]byte(other)))
	if _, err := f.server.Pool.Exec(t.Context(), `
		INSERT INTO run_tokens (workspace_id, run_id, agent_id, issue_id, expires_at, created_at, token_hash)
		SELECT workspace_id, run_id, agent_id, issue_id, expires_at, created_at, $3
		FROM run_tokens WHERE workspace_id = $1 AND run_id = $2 AND token_hash = $4`, f.ws, run, otherHash, presented); err != nil {
		t.Fatal(err)
	}
	if _, err := f.server.Pool.Exec(t.Context(), "UPDATE runs SET status = 'running' WHERE workspace_id = $1 AND id = $2", f.ws, run); err != nil {
		t.Fatal(err)
	}
	assertFencedComment(t, f, func() {
		tag, err := f.server.Pool.Exec(t.Context(), "UPDATE run_tokens SET revoked_at = now() WHERE workspace_id = $1 AND run_id = $2 AND token_hash = $3", f.ws, run, presented)
		if err != nil || tag.RowsAffected() != 1 {
			t.Fatalf("revoke presented token = %v, %v", tag, err)
		}
		resp, body := f.bearer(t, other, "GET", f.issuePath, "")
		projectFields(t, resp, body, 200)
	})
}

func assertFencedComment(t *testing.T, f runAuthFixture, revoke func()) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	blocker, err := f.server.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Rollback(context.Background())
	var blockerPID int32
	if err := blocker.QueryRow(ctx, "SELECT pg_backend_pid() FROM issues WHERE workspace_id = $1 AND id = $2 FOR UPDATE",
		f.ws, f.bundle.Run.IssueID).Scan(&blockerPID); err != nil {
		t.Fatal(err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", f.server.URL+f.issuePath+"/comments", strings.NewReader(`{"body":"Must roll back"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+f.bundle.RunToken)
	type result struct {
		response *http.Response
		err      error
	}
	completed := make(chan result, 1)
	go func() {
		resp, err := f.client.Do(req)
		completed <- result{resp, err}
	}()

	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var waiting bool
		err := f.server.Pool.QueryRow(ctx, `
			SELECT EXISTS (SELECT FROM pg_stat_activity
				WHERE query LIKE '-- name: LockIssueForWrite :one%'
				  AND $1 = ANY(pg_blocking_pids(pid)))`, blockerPID).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		select {
		case early := <-completed:
			if early.response != nil {
				early.response.Body.Close()
			}
			t.Fatalf("comment returned before reaching issue lock: %+v", early)
		case <-ctx.Done():
			t.Fatal("comment did not reach the issue lock")
		case <-ticker.C:
		}
	}

	revoke()
	if err := blocker.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	ret := <-completed
	if ret.err != nil {
		t.Fatal(ret.err)
	}
	defer ret.response.Body.Close()
	var wire struct {
		Error struct{ Code string } `json:"error"`
	}
	if err := json.NewDecoder(ret.response.Body).Decode(&wire); err != nil || ret.response.StatusCode != 401 || wire.Error.Code != "unauthorized" {
		t.Fatalf("waiting comment got %d %q (decode %v)", ret.response.StatusCode, wire.Error.Code, err)
	}
	resp, body := f.request(t, "GET", strings.TrimPrefix(f.issuePath, "/api/issues")+"/comments", "")
	issueField(t, projectFields(t, resp, body, 200), "comments", "[]")
}

func TestRunLogHTTPRoutes(t *testing.T) {
	f := newRunAuthFixture(t)
	id := f.bundle.Run.ID.String()
	daemon := "/api/daemon/runs/" + id
	read := "/api/runs/" + id
	member := func(method, path, input string) (*http.Response, string) {
		t.Helper()
		return workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, method, path, input)
	}
	pat := func(method, path, input string) (*http.Response, string) {
		t.Helper()
		return f.bearer(t, f.pat, method, path, input, f.ws.String())
	}
	base := fmt.Sprintf(`"runtime_id":%q,"generation":%d`, f.bundle.Run.RuntimeID, f.bundle.Run.Generation)
	eventBody := func(seq int, payload string) string {
		return fmt.Sprintf(`{%s,"events":[{"seq":%d,"kind":"message","payload":%s}]}`, base, seq, payload)
	}
	sessionBody := fmt.Sprintf(`{%s,"session_id":"current-session"}`, base)
	usageBody := fmt.Sprintf(`{%s,"usage":[{"provider":"test","model":"m","observation_seq":1,"cost_usd":0.0}]}`, base)
	for _, route := range []struct{ method, path, input string }{
		{"POST", daemon + "/events", eventBody(1, `{}`)},
		{"POST", daemon + "/usage", usageBody},
		{"PUT", daemon + "/session", sessionBody},
	} {
		resp, body := member(route.method, route.path, route.input)
		assertStatusError(t, resp, body, 403, "forbidden", "")
	}

	resp, body := pat("POST", daemon+"/events", eventBody(1, jsonString(strings.Repeat("a", 1<<20))))
	assertStatusError(t, resp, body, 413, "body_too_large", "")

	conn := openRealtime(t, f.projectFixture)
	large := eventBody(2, jsonString(strings.Repeat("b", 70<<10)))
	resp, body = pat("POST", daemon+"/events", large)
	batch := projectFields(t, resp, body, 200)
	issueField(t, batch, "inserted", "1")
	issueField(t, batch, "acked_seq", "0")
	event := expectRealtime(t, conn, f.ws, service.EventRunEventCreated)[0]
	sameRealtimeJSON(t, event.Payload, fmt.Appendf(nil, `{"run_id":%q,"seq":2}`, id))

	resp, body = member("GET", read+"/events?after_seq=0&limit=1", "")
	page := projectFields(t, resp, body, 200)
	issueField(t, page, "events", "[]")
	issueField(t, page, "has_more", "false")
	issueField(t, page, "next_after_seq", "0")

	resp, body = pat("POST", daemon+"/events", large)
	batch = projectFields(t, resp, body, 200)
	issueField(t, batch, "inserted", "0")
	issueField(t, batch, "acked_seq", "0")
	resp, body = pat("POST", daemon+"/events", eventBody(2, `{}`))
	assertStatusError(t, resp, body, 409, "event_sequence_conflict", "")
	resp, body = pat("POST", daemon+"/events", eventBody(1, `{"text":"first"}`))
	issueField(t, projectFields(t, resp, body, 200), "acked_seq", "2")
	event = expectRealtime(t, conn, f.ws, service.EventRunEventCreated)[0]
	sameRealtimeJSON(t, event.Payload, fmt.Appendf(nil, `{"run_id":%q,"seq":1}`, id))
	resp, body = member("GET", read+"/events?limit=1", "")
	page = projectFields(t, resp, body, 200)
	issueField(t, page, "has_more", "true")
	issueField(t, page, "next_after_seq", "1")
	resp, body = member("GET", read+"/events?limit=501", "")
	assertStatusError(t, resp, body, 400, "validation", "limit")

	resp, body = pat("POST", daemon+"/usage", usageBody)
	if resp.StatusCode != 204 {
		t.Fatalf("usage report = %d %s", resp.StatusCode, body)
	}
	resp, body = member("GET", read+"/usage", "")
	usage := projectFields(t, resp, body, 200)
	var stored []protocol.UsageSnapshot
	if json.Unmarshal(usage["usage"], &stored) != nil || len(stored) != 1 || stored[0].CostUSD == nil || *stored[0].CostUSD != 0 {
		t.Fatalf("stored usage = %s", usage["usage"])
	}
	resp, body = pat("PUT", daemon+"/session", sessionBody)
	if resp.StatusCode != 204 {
		t.Fatalf("session update = %d %s", resp.StatusCode, body)
	}
	resp, body = member("POST", read+"/cancel", "")
	projectFields(t, resp, body, 200)
	resp, body = pat("PUT", daemon+"/session", sessionBody)
	assertStatusError(t, resp, body, 409, "run_not_active", "")
	resp, body = pat("POST", daemon+"/events", large)
	assertStatusError(t, resp, body, 409, "run_not_active", "")
}
