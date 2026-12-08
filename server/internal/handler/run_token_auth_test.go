package handler_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/cli"
	"baton/server/internal/service"
	"baton/server/internal/testutil"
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

func newRunAuthFixture(t *testing.T, opts ...testutil.Option) runAuthFixture {
	t.Helper()
	f := runAuthFixture{issueFixture: newIssueFixture(t, opts...)}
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

func agentListByID(t *testing.T, resp *http.Response, body string) map[string]map[string]json.RawMessage {
	t.Helper()
	var rows []map[string]json.RawMessage
	fields := projectFields(t, resp, body, http.StatusOK)
	if err := json.Unmarshal(fields["agents"], &rows); err != nil {
		t.Fatalf("decode agent list: %v", err)
	}
	byID := make(map[string]map[string]json.RawMessage, len(rows))
	for _, row := range rows {
		byID[fieldID(t, row["id"])] = row
	}
	return byID
}

func TestRunTokenAgentRuntimeStatus(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	onlineAgent := f.bundle.Run.AgentID.String()
	offline := registerTestDaemon(t, f.projectFixture, f.pat, testDaemonRegistration())
	if err := db.New(f.server.Pool).TouchRuntimeHeartbeat(t.Context(), db.TouchRuntimeHeartbeatParams{
		WorkspaceID: f.ws, ID: offline.ID, OwnerUserID: offline.OwnerUserID, Generation: offline.Generation,
		LastHeartbeatAt: f.server.Clock.Now().Add(-2 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	offlineAgent := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Offline","runtime_id":%q}`, offline.ID))
	unboundAgent := createAgent(t, f.projectFixture, `{"name":"Unbound"}`)
	other := f.projectFixture
	other.ws = f.otherWorkspace(t)
	foreign := registerTestDaemon(t, other, f.pat, testDaemonRegistration())
	if !foreign.Online {
		t.Fatal("foreign runtime must be online")
	}
	foreignBinding := createAgent(t, f.projectFixture, `{"name":"Foreign Binding"}`)
	// Agent writes reject foreign bindings, so seed the inconsistent row directly.
	if _, err := f.server.Pool.Exec(t.Context(), "UPDATE agents SET runtime_id = $3 WHERE workspace_id = $1 AND id = $2", f.ws, uuid.MustParse(foreignBinding), foreign.ID); err != nil {
		t.Fatal(err)
	}

	check := func(t *testing.T, row map[string]json.RawMessage, id, status string) {
		t.Helper()
		issueField(t, row, "id", jsonString(id))
		issueField(t, row, "runtime_status", jsonString(status))
		for key := range row {
			switch key {
			case "id", "name", "description", "avatar", "runtime_status", "is_chief_of_staff", "archived_at":
			default:
				t.Errorf("ordinary run response contains unexpected field %q", key)
			}
		}
	}
	resp, body := f.runRequest(t, http.MethodGet, "/api/agents", "")
	rows := agentListByID(t, resp, body)
	for _, tc := range []struct{ name, id, status string }{
		{"online", onlineAgent, "online"},
		{"offline", offlineAgent, "offline"},
		{"unbound", unboundAgent, "unbound"},
		{"foreign", foreignBinding, "offline"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check(t, rows[tc.id], tc.id, tc.status)
			resp, body := f.runRequest(t, http.MethodGet, "/api/agents/"+tc.id, "")
			check(t, projectFields(t, resp, body, http.StatusOK), tc.id, tc.status)
		})
	}

	checkUserAgent := func(row map[string]json.RawMessage) {
		t.Helper()
		issueField(t, row, "id", jsonString(onlineAgent))
		issueField(t, row, "runtime_id", jsonString(f.bundle.Run.RuntimeID.String()))
		issueField(t, row, "runtime_status", jsonString("online"))
	}
	resp, body = agentRequest(t, f.projectFixture, http.MethodGet, "", "")
	checkUserAgent(agentListByID(t, resp, body)[onlineAgent])
	resp, body = agentRequest(t, f.projectFixture, http.MethodGet, "/"+onlineAgent, "")
	checkUserAgent(projectFields(t, resp, body, http.StatusOK))
	resp, body = f.bearer(t, f.pat, http.MethodGet, "/api/agents", "", f.ws.String())
	checkUserAgent(agentListByID(t, resp, body)[onlineAgent])
	resp, body = f.bearer(t, f.pat, http.MethodGet, "/api/agents/"+onlineAgent, "", f.ws.String())
	checkUserAgent(projectFields(t, resp, body, http.StatusOK))
}

func TestRunTokenReadAndWriteAllowlist(t *testing.T) {
	t.Parallel()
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
		if len(row) != 7 || row["archived_at"] == nil || row["avatar"] == nil {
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
		if len(row) != 7 || row["archived_at"] == nil || row["avatar"] == nil {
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

func TestRunTokenIssueDependencyWrites(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	blocker, fields := f.create(t, `{"title":"Prerequisite"}`)
	path := f.issuePath + "/dependencies"
	resp, body := f.runRequest(t, "POST", path, fmt.Sprintf(`{"blocker":%s}`, fields["identifier"]))
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("run token add dependency = %d, want 204: %s", resp.StatusCode, body)
	}
	resp, body = f.runRequest(t, "DELETE", path+blocker, "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("run token remove dependency = %d, want 204: %s", resp.StatusCode, body)
	}

	if _, err := f.server.Pool.Exec(t.Context(), "UPDATE runs SET is_guest = true WHERE workspace_id = $1 AND id = $2", f.ws, f.bundle.Run.ID); err != nil {
		t.Fatal(err)
	}
	resp, body = f.runRequest(t, "POST", path, fmt.Sprintf(`{"blocker":%s}`, fields["identifier"]))
	assertStatusError(t, resp, body, 403, "forbidden", "")
}

func TestRunTokenUpdatesOnlyOwnIssueText(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	otherPath, _ := f.create(t, `{"title":"Another issue"}`)
	for _, tc := range []struct{ path, input string }{
		{"/api/issues" + otherPath, `{"description":"Out of scope"}`},
		{f.issuePath, `{"title":"Mixed edit","priority":"urgent"}`},
		{f.issuePath, `{"status_key":"done"}`},
	} {
		resp, body := f.runRequest(t, "PATCH", tc.path, tc.input)
		assertStatusError(t, resp, body, 403, "forbidden", "")
	}
	resp, body := f.runRequest(t, "PATCH", f.issuePath, `{"title":"Revised title","description":"Revised brief","revision":1}`)
	fields := projectFields(t, resp, body, 200)
	issueField(t, fields, "title", `"Revised title"`)
	issueField(t, fields, "description", `"Revised brief"`)
	issueField(t, fields, "revision", "2")
	resp, body = f.runRequest(t, "PATCH", f.issuePath, `{"description":"Stale edit","revision":1}`)
	assertStatusError(t, resp, body, 409, "stale_revision", "")
}

func TestRunTokenDeniedRoutesAndFields(t *testing.T) {
	t.Parallel()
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
		"GET": {"/health", f.projectPath + "/workflow-preview", resources, "/api/pins", "/api/skills", skill,
			"/api/mcp-servers", "/api/runtimes", run + "/events", run + "/usage", run + "/inputs",
			"/api/tokens", "/api/me", "/api/workspace", "/api/workspaces", "/api/realtime",
			"/api/me/invites", "/api/realtime?scope=personal",
			agent + "/skills", agent + "/mcp-servers", agent + "/private-mcp-servers",
			skill + "/revisions", skill + "/revisions/1", agent + "/prompt-revisions", agent + "/prompt-revisions/1"},
		"POST": {"/api/projects", resources, "/api/pins", "/api/statuses", "/api/workflows",
			"/api/me/invites/" + id + "/accept", "/api/me/invites/" + id + "/decline", "/api/invites/token/decline",
			"/api/agents", agent + "/archive", agent + "/restore", "/api/skills", "/api/skills/import/upload",
			"/api/skills/import/github", skill + "/refresh", "/api/mcp-servers", agent + "/private-mcp-servers",
			skill + "/revisions/1/rollback", agent + "/prompt-revisions/1/rollback",
			"/api/daemon/register", "/api/daemon/runs/claim", daemon + "/start", daemon + "/heartbeat", daemon + "/finish",
			daemon + "/events", daemon + "/usage", daemon + "/inputs/" + id + "/ack", run + "/cancel", run + "/inputs/" + id + "/fallback", "/api/tokens", "/api/tokens/renew",
			"/api/auth/send-code", "/api/auth/verify-code", "/api/auth/logout", "/api/workspaces"},
		"PATCH": {f.issuePath, f.projectPath, resources + "/" + id, "/api/statuses/todo", agent, skill, mcp,
			agent + "/private-mcp-servers/" + id, "/api/me", comment},
		"PUT": {f.projectPath + "/workflow", "/api/pins/order", "/api/statuses/order", f.workflowPath,
			skill + "/files", agent + "/skills/" + id, agent + "/mcp-servers/" + id, daemon + "/session", daemon + "/directory-wait"},
		"DELETE": {f.issuePath, attachment, f.projectPath, resources + "/" + id, "/api/pins/issue/" + id,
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
			`{"title":"x","assignee":null}`, `{"title":"x","position":null}`, `{"title":"x","attachment_ids":[]}`,
			`{"title":"x","project_id":null}`, `{"title":"x","start_date":null}`, `{"title":"x","due_date":null}`,
			`{"title":"x","parent_id":null}`, `{"title":"x","depends_on":["BAT-1"]}`,
		},
		f.issuePath + "/move": {
			`{"status_key":"todo","before_id":null}`, `{"status_key":"todo","after_id":null}`, `{"status_key":"todo","position":null}`,
			`{"status_key":"done"}`,
		},
	} {
		for _, input := range inputs {
			resp, body := f.runRequest(t, "POST", path, input)
			assertStatusError(t, resp, body, 403, "forbidden", "")
		}
	}
	// A run may attach its own uploads, so empty attachment lists are accepted.
	for path, input := range map[string]string{
		"/api/issues":             `{"title":"x","description_attachment_ids":[]}`,
		f.issuePath + "/comments": `{"body":"x","attachment_ids":[]}`,
	} {
		resp, body := f.runRequest(t, "POST", path, input)
		if resp.StatusCode != http.StatusCreated {
			t.Errorf("POST %s %s = %d %s", path, input, resp.StatusCode, body)
		}
	}
	resp, body := f.runRequest(t, "POST", f.issuePath+"/comments", `{"body":"x","attachment_ids":null}`)
	commentFromEnvelope(t, projectFields(t, resp, body, 201))

	// Fields this server does not know (a newer CLI's additions, or identity
	// fields the server never trusts) are dropped, not applied or rejected.
	resp, body = f.runRequest(t, "POST", "/api/issues", `{"title":"x","creator_id":null,"workspace_id":null}`)
	issueField(t, projectFields(t, resp, body, 201), "title", `"x"`)
	resp, body = f.runRequest(t, "POST", f.issuePath+"/comments", `{"body":"x","author":{"type":"member","id":null}}`)
	commentFromEnvelope(t, projectFields(t, resp, body, 201))

	other, otherIssue := f.create(t, `{"title":"Other task"}`)
	resp, body = f.runRequest(t, "POST", "/api/issues", fmt.Sprintf(`{"title":"x","parent_id":%s}`, otherIssue["id"]))
	assertStatusError(t, resp, body, 403, "forbidden", "")
	resp, body = f.runRequest(t, "POST", "/api/issues"+other+"/move", `{"status_key":"in_progress"}`)
	assertStatusError(t, resp, body, 403, "forbidden", "")
	resp, body = f.runRequest(t, "POST", "/api/issues"+other+"/dependencies", fmt.Sprintf(`{"blocker":%q}`, f.bundle.Run.IssueID))
	assertStatusError(t, resp, body, 403, "forbidden", "")
	resp, body = f.runRequest(t, "POST", "/api/issues"+other+"/comments", `{"body":"x"}`)
	assertStatusError(t, resp, body, 403, "forbidden", "")
	memberComment := f.createComment(t, other+"/comments", `{"body":"Different issue"}`)
	resp, body = f.runRequest(t, "POST", f.issuePath+"/comments", fmt.Sprintf(`{"body":"x","reply_to_id":%s}`, memberComment["id"]))
	assertStatusError(t, resp, body, 404, "not_found", "")

	ws := f.ws.String()
	resp, body = f.bearer(t, f.bundle.RunToken, "GET", "/api/issues", "", ws)
	projectFields(t, resp, body, 200)
	otherWorkspace := f.otherWorkspace(t)
	resp, body = f.bearer(t, f.bundle.RunToken, "GET", "/api/issues", "", otherWorkspace.String())
	assertStatusError(t, resp, body, 403, "forbidden", "")
	resp, body = workspaceResourceRequest(t, f.client, f.server, otherWorkspace, f.csrf, "POST", "/api/issues", `{"title":"Other workspace task"}`)
	foreign := projectFields(t, resp, body, 201)
	foreignDependencies := "/api/issues/" + fieldID(t, foreign["id"]) + "/dependencies"
	dependencyInput := fmt.Sprintf(`{"blocker":%s}`, otherIssue["id"])
	resp, body = f.bearer(t, f.bundle.RunToken, "POST", foreignDependencies, dependencyInput, otherWorkspace.String())
	assertStatusError(t, resp, body, 403, "forbidden", "")
	resp, body = f.runRequest(t, "POST", foreignDependencies, dependencyInput)
	assertStatusError(t, resp, body, 404, "not_found", "")
	resp, body = f.runRequest(t, "POST", f.issuePath+"/dependencies", fmt.Sprintf(`{"blocker":%s}`, foreign["id"]))
	assertStatusError(t, resp, body, 400, "validation", "blocker")
	resp, body = f.bearer(t, f.bundle.RunToken, "GET", "/api/issues", "", ws, ws)
	assertStatusError(t, resp, body, 400, "validation", "")
	resp, body = f.bearer(t, f.bundle.RunToken, "GET", "/api/issues", "", ws+", "+ws)
	assertStatusError(t, resp, body, 400, "validation", "")
}

func TestRunTokenInvalidNeverFallsBackToCookie(t *testing.T) {
	t.Parallel()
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
			resp, body := f.upload(t, f.bundle.RunToken, "late.txt", "late")
			assertStatusError(t, resp, body, 401, "unauthorized", "")
		})
	}
	var uploads int
	if err := f.server.Pool.QueryRow(t.Context(), "SELECT count(*) FROM attachments WHERE workspace_id = $1", f.ws).Scan(&uploads); err != nil || uploads != 0 {
		t.Fatalf("inactive run tokens stored %d uploads (%v)", uploads, err)
	}
}

func TestCancelRunFencesCommentAfterHTTPAuthentication(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	assertFencedComment(t, f, func() {
		resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "POST", "/api/runs/"+f.bundle.Run.ID.String()+"/cancel", "")
		issueField(t, projectFields(t, resp, body, 200), "status", `"cancelled"`)
	})
}

func TestRevokedPresentedRunTokenFencesCommentAfterHTTPAuthentication(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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

func TestSquadLeaderSubIssueDecompositionEndToEnd(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	// Register a second runtime or reuse the existing one via the registered runtime ID from f.bundle.
	rtID := f.bundle.Run.RuntimeID
	rtGen := f.bundle.Run.Generation

	leaderID := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"SquadLeader","runtime_id":%q}`, rtID))
	workerAID := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"WorkerA","runtime_id":%q}`, rtID))
	workerBID := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"WorkerB","runtime_id":%q}`, rtID))

	// Create squad with leader + workerA + workerB.
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "POST", "/api/squads", fmt.Sprintf(
		`{"name":"CoreSquad","mode":"leader_dispatch","leader_agent_id":%q,"members":[{"member_type":"agent","member_id":%q,"role":"Backend"},{"member_type":"agent","member_id":%q,"role":"Frontend"}]}`,
		leaderID, workerAID, workerBID,
	))
	var squadResp struct {
		Squad struct {
			ID string `json:"id"`
		} `json:"squad"`
	}
	if resp.StatusCode != 201 || json.Unmarshal([]byte(body), &squadResp) != nil || squadResp.Squad.ID == "" {
		t.Fatalf("create squad = %d %s", resp.StatusCode, body)
	}
	squadID := squadResp.Squad.ID

	projectID := f.projectPath[len("/api/projects/"):]
	otherProject, _ := f.projectFixture.create(t, `{"name":"OtherProject"}`)
	otherProjectID := otherProject[1:]

	// Create top-level parent issue assigned to the squad -> enqueues run for leader.
	parentPath, parentRow := f.create(t, fmt.Sprintf(`{"title":"Parent Feature","project_id":%q,"assignee":{"type":"squad","id":%q}}`, projectID, squadID))
	parentID := strings.Trim(string(parentRow["id"]), `"`)

	claimNext := func() protocol.RunExecutionBundle {
		t.Helper()
		claimBody, _ := json.Marshal(protocol.ClaimRequest{RuntimeID: rtID, Generation: rtGen})
		resp, body := f.bearer(t, f.pat, "POST", "/api/daemon/runs/claim", string(claimBody), f.ws.String())
		var b protocol.RunExecutionBundle
		if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &b) != nil || b.RunToken == "" {
			t.Fatalf("claim run = %d %s", resp.StatusCode, body)
		}
		return b
	}

	// Claim leader run on parent issue (increase max concurrency via DB so multiple runs can be active concurrently).
	if _, err := f.server.Pool.Exec(t.Context(), "UPDATE runtimes SET max_concurrency = 10 WHERE workspace_id = $1 AND id = $2", f.ws, rtID); err != nil {
		t.Fatal(err)
	}
	leaderBundle := claimNext()
	if leaderBundle.Run.AgentID.String() != leaderID || leaderBundle.Run.IssueID.String() != parentID {
		t.Fatalf("unexpected leader bundle: agent=%s issue=%s", leaderBundle.Run.AgentID, leaderBundle.Run.IssueID)
	}

	// Denied cases for squad leader run token:
	for _, badBody := range []string{
		// Top-level assigned issue without parent_id -> 403
		fmt.Sprintf(`{"title":"TopAssigned","assignee":{"type":"agent","id":%q}}`, workerAID),
		`{"title":"Top with dependencies","depends_on":[]}`,
		// Null assignee on child -> 403
		fmt.Sprintf(`{"title":"NullAssignee","parent_id":%q,"assignee":null}`, parentID),
		// Self-squad recursion -> 403
		fmt.Sprintf(`{"title":"SelfSquad","parent_id":%q,"assignee":{"type":"squad","id":%q}}`, parentID, squadID),
		// Mismatched project_id on child -> 403
		fmt.Sprintf(`{"title":"WrongProject","parent_id":%q,"project_id":%q,"assignee":{"type":"agent","id":%q}}`, parentID, otherProjectID, workerAID),
		// Clearing project_id on child -> 403
		fmt.Sprintf(`{"title":"NullProject","parent_id":%q,"project_id":null}`, parentID),
	} {
		resp, body := f.bearer(t, leaderBundle.RunToken, "POST", "/api/issues", badBody)
		assertStatusError(t, resp, body, 403, "forbidden", "")
	}
	// Top-level parent STILL cannot be moved to done by non-chief leader!
	resp, body = f.bearer(t, leaderBundle.RunToken, "POST", "/api/issues"+parentPath+"/move", `{"status_key":"done"}`)
	assertStatusError(t, resp, body, 403, "forbidden", "")

	// Allowed: create 2 parallel sub-issues (one with matching project_id, one inheriting project_id).
	resp, body = f.bearer(t, leaderBundle.RunToken, "POST", "/api/issues", fmt.Sprintf(
		`{"title":"Sub A","parent_id":%q,"project_id":%q,"status_key":"todo","assignee":{"type":"agent","id":%q}}`,
		parentID, projectID, workerAID,
	))
	subA := projectFields(t, resp, body, 201)
	subAID := strings.Trim(string(subA["id"]), `"`)
	issueField(t, subA, "project_id", jsonString(projectID))
	issueField(t, subA, "parent_id", jsonString(parentID))

	blocker, blockerFields := f.create(t, `{"title":"Prerequisite for Sub B"}`)
	resp, body = f.bearer(t, leaderBundle.RunToken, "POST", "/api/issues", fmt.Sprintf(
		`{"title":"Sub B","parent_id":%q,"assignee":{"type":"agent","id":%q},"depends_on":[%s]}`,
		parentID, workerBID, blockerFields["identifier"],
	))
	subB := projectFields(t, resp, body, 201)
	subBID := strings.Trim(string(subB["id"]), `"`)
	issueField(t, subB, "project_id", jsonString(projectID))
	issueField(t, subB, "waiting_count", "1")
	f.write(t, "POST", blocker+"/move", `{"status_key":"done"}`, 200)

	// Both sub-issues can now be claimed.
	b1 := claimNext()
	b2 := claimNext()
	bundlesByIssue := map[string]protocol.RunExecutionBundle{
		b1.Run.IssueID.String(): b1,
		b2.Run.IssueID.String(): b2,
	}
	workerABundle, okA := bundlesByIssue[subAID]
	workerBBundle, okB := bundlesByIssue[subBID]
	if !okA || !okB {
		t.Fatalf("expected claimed runs for both sub-issues (%s, %s), got (%s, %s)", subAID, subBID, b1.Run.IssueID, b2.Run.IssueID)
	}

	// Sub-issue worker (non-leader) CANNOT create an assigned sub-sub-issue.
	resp, body = f.bearer(t, workerABundle.RunToken, "POST", "/api/issues", fmt.Sprintf(
		`{"title":"SubSub","parent_id":%q,"assignee":{"type":"agent","id":%q}}`, subAID, workerBID,
	))
	assertStatusError(t, resp, body, 403, "forbidden", "")

	// Worker A completes Sub A -> moves Sub A to done (allowed for sub-issues!).
	resp, body = f.bearer(t, workerABundle.RunToken, "POST", "/api/issues/"+subAID+"/move", `{"status_key":"done"}`)
	issueField(t, projectFields(t, resp, body, 200), "status_key", `"done"`)

	// Only 1/2 done -> NO children_completed run on parent yet.
	var wakeupCount int
	if err := f.server.Pool.QueryRow(t.Context(),
		"SELECT count(*) FROM runs WHERE workspace_id = $1 AND issue_id = $2 AND trigger_kind = 'children_completed'",
		f.ws, parentID).Scan(&wakeupCount); err != nil || wakeupCount != 0 {
		t.Fatalf("after 1/2 done, wakeupCount=%d err=%v", wakeupCount, err)
	}

	// Worker B completes Sub B -> moves Sub B to done -> automatically wakes parent leader via children_completed!
	resp, body = f.bearer(t, workerBBundle.RunToken, "POST", "/api/issues/"+subBID+"/move", `{"status_key":"done"}`)
	issueField(t, projectFields(t, resp, body, 200), "status_key", `"done"`)

	var wakeupAgentID string
	if err := f.server.Pool.QueryRow(t.Context(),
		"SELECT agent_id::text FROM runs WHERE workspace_id = $1 AND issue_id = $2 AND trigger_kind = 'children_completed'",
		f.ws, parentID).Scan(&wakeupAgentID); err != nil || wakeupAgentID != leaderID {
		t.Fatalf("expected children_completed wakeup for leader %s, got %q (err=%v)", leaderID, wakeupAgentID, err)
	}
}

func TestMemberlessRunDocumentFilesAndDeliverables(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	if _, err := f.server.Pool.Exec(t.Context(), "update runs set triggered_by_type='agent',triggered_by_id=agent_id,origin_user_id=null where id=$1", f.bundle.Run.ID); err != nil {
		t.Fatal(err)
	}
	private, _ := f.projectFixture.create(t, `{"name":"Private","visibility":"private"}`)
	otherIssue, _ := f.create(t, fmt.Sprintf(`{"title":"Other private issue","project_id":%q}`, private[1:]))
	for _, tc := range []struct {
		project string
		visible bool
	}{{f.projectPath[len("/api/projects/"):], true}, {private[1:], false}} {
		att := uploadAttachment(t, f.projectFixture, "image.txt", []byte("file"))
		doc := collaborationFields(t, f.projectFixture, "POST", "/api/docs", fmt.Sprintf(`{"title":"Picture","project_id":%q,"content":"![x](/api/attachments/%s)"}`, tc.project, att), 201)
		id := fieldID(t, doc["id"])
		delivery := collaborationFields(t, f.projectFixture, "POST", f.issuePath+"/deliverables", fmt.Sprintf(`{"title":%q,"doc_id":%q}`, id, id), 201)
		delID := fieldID(t, delivery["id"])
		resp, body := f.runRequest(t, "GET", f.issuePath+"/deliverables", "")
		if resp.StatusCode != 200 || strings.Contains(body, delID) != tc.visible {
			t.Errorf("deliverable list visible=%v status=%d listed=%v", tc.visible, resp.StatusCode, strings.Contains(body, delID))
		}
		if tc.visible {
			otherPath := "/api/issues" + otherIssue + "/deliverables"
			delivery := collaborationFields(t, f.projectFixture, "POST", otherPath, fmt.Sprintf(`{"title":"Shared doc in private task","doc_id":%q}`, id), 201)
			for _, path := range []string{otherPath, "/api/deliverables/" + fieldID(t, delivery["id"]) + "/download"} {
				resp, _ := f.runRequest(t, "GET", path, "")
				if resp.StatusCode != 404 {
					t.Errorf("memberless run read doc delivery on another private issue: %s returned %d", path, resp.StatusCode)
				}
			}
		}
		for _, path := range []string{"/api/docs/" + id, "/api/attachments/" + att, "/api/deliverables/" + delID + "/download"} {
			resp, _ := f.runRequest(t, "GET", path, "")
			want := 404
			if tc.visible {
				want = 200
			}
			if resp.StatusCode != want {
				t.Errorf("%s returned %d want %d", path, resp.StatusCode, want)
			}
		}
	}
}

const runTestPNG = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"

// upload sends one file to POST /api/attachments with a bearer token.
func (f runAuthFixture) upload(t *testing.T, token, filename, payload string, workspace ...string) (*http.Response, string) {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", filename)
	if err == nil {
		_, err = io.WriteString(part, payload)
	}
	if err == nil {
		err = form.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, f.server.URL+"/api/attachments", &body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	for _, id := range workspace {
		req.Header.Add("X-Workspace-ID", id)
	}
	return performAuthRequest(t, f.client, req, "")
}

func (f runAuthFixture) runUpload(t *testing.T, token, filename, payload string) string {
	t.Helper()
	resp, body := f.upload(t, token, filename, payload)
	return fieldID(t, projectFields(t, resp, body, http.StatusCreated)["id"])
}

// attachmentState reads an attachment's uploader ("type:id") and whether it
// is bound to an issue or comment.
func (f runAuthFixture) attachmentState(t *testing.T, id string) (uploader string, bound bool) {
	t.Helper()
	err := f.server.Pool.QueryRow(t.Context(), `SELECT uploader_type || ':' || uploader_id::text, issue_id IS NOT NULL OR comment_id IS NOT NULL
		FROM attachments WHERE workspace_id = $1 AND id = $2`, f.ws, id).Scan(&uploader, &bound)
	if err != nil {
		t.Fatalf("read attachment %s: %v", id, err)
	}
	return uploader, bound
}

func (f runAuthFixture) claim(t *testing.T) protocol.RunExecutionBundle {
	t.Helper()
	claim, err := json.Marshal(protocol.ClaimRequest{RuntimeID: f.bundle.Run.RuntimeID, Generation: f.bundle.Run.Generation})
	if err != nil {
		t.Fatal(err)
	}
	resp, body := f.bearer(t, f.pat, "POST", "/api/daemon/runs/claim", string(claim), f.ws.String())
	var bundle protocol.RunExecutionBundle
	if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &bundle) != nil || bundle.RunToken == "" {
		t.Fatalf("claim run = %d %s", resp.StatusCode, body)
	}
	return bundle
}

func (f runAuthFixture) completeRun(t *testing.T, run uuid.UUID) {
	t.Helper()
	if _, err := f.server.Pool.Exec(t.Context(), "UPDATE runs SET status = 'completed' WHERE workspace_id = $1 AND id = $2", f.ws, run); err != nil {
		t.Fatal(err)
	}
}

func jsonIDs(ids ...string) string {
	data, _ := json.Marshal(ids)
	return string(data)
}

func TestRunTokenUploadsAndBindsOwnAttachments(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	token := f.bundle.RunToken
	agent := fmt.Sprintf(`{"type":"agent","id":%q}`, f.bundle.Run.AgentID)
	issue := strings.TrimPrefix(f.issuePath, "/api/issues")

	// The server records the run's agent as the uploader.
	shot := f.runUpload(t, token, "shot.png", runTestPNG)
	if uploader, bound := f.attachmentState(t, shot); uploader != "agent:"+f.bundle.Run.AgentID.String() || bound {
		t.Fatalf("run upload = %s bound=%t", uploader, bound)
	}
	resp, body := f.runRequest(t, "GET", "/api/attachments/"+shot, "")
	if resp.StatusCode != 200 || body != runTestPNG {
		t.Fatalf("run reads its own draft = %d %q", resp.StatusCode, body)
	}

	resp, body = f.runRequest(t, "POST", f.issuePath+"/comments", fmt.Sprintf(`{"body":"See ![shot](/api/attachments/%s)","attachment_ids":[%q]}`, shot, shot))
	comment := commentFromEnvelope(t, projectFields(t, resp, body, 201))
	issueField(t, comment, "author", agent)
	checkAttachmentIDs(t, comment["attachments"], shot)
	comments := attachmentRows(t, f.write(t, "GET", issue+"/comments", "", 200)["comments"])
	checkAttachmentIDs(t, comments[len(comments)-1]["attachments"], shot)
	resp, body = download(t, f.projectFixture, shot, "")
	if resp.StatusCode != 200 || body != runTestPNG || !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "inline;") {
		t.Fatalf("member image = %d %q %s", resp.StatusCode, body, resp.Header.Get("Content-Disposition"))
	}
	resp, _ = download(t, f.projectFixture, shot+"?download=1", "")
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment;") {
		t.Fatalf("member download = %d %s", resp.StatusCode, resp.Header.Get("Content-Disposition"))
	}

	// The run keeps a member's description file and adds its own.
	brief := uploadAttachment(t, f.projectFixture, "brief.txt", []byte("member brief"))
	current := f.write(t, "GET", issue, "", 200)
	current = f.write(t, "PATCH", issue, fmt.Sprintf(`{"revision":%s,"description_attachment_ids":[%q]}`, current["revision"], brief), 200)
	f.server.Clock.Advance(time.Second)
	notes := f.runUpload(t, token, "notes.txt", "run notes")
	resp, body = f.runRequest(t, "PATCH", f.issuePath, fmt.Sprintf(`{"description":"[notes](/api/attachments/%s?download=1)","revision":%s,"description_attachment_ids":[%q,%q]}`,
		notes, current["revision"], brief, notes))
	current = projectFields(t, resp, body, 200)
	checkAttachmentIDs(t, current["attachments"], brief, notes)
	resp, body = download(t, f.projectFixture, notes+"/preview", "")
	if resp.StatusCode != 200 || !strings.Contains(body, `"content":"run notes"`) {
		t.Fatalf("member preview = %d %s", resp.StatusCode, body)
	}
	f.server.Clock.Advance(time.Second)
	log := f.runUpload(t, token, "run.log", "log line")
	resp, body = f.runRequest(t, "PATCH", f.issuePath, fmt.Sprintf(`{"revision":%s,"description_attachment_ids":%s}`, current["revision"], jsonIDs(brief, notes, log)))
	current = projectFields(t, resp, body, 200)
	checkAttachmentIDs(t, current["attachments"], brief, notes, log)

	// A run adds description files but never removes one.
	for _, ids := range [][]string{{notes, log}, {brief, notes}, {}} {
		resp, body = f.runRequest(t, "PATCH", f.issuePath, fmt.Sprintf(`{"revision":%s,"description_attachment_ids":%s}`, current["revision"], jsonIDs(ids...)))
		assertStatusError(t, resp, body, 403, "forbidden", "")
	}
	checkAttachmentIDs(t, f.write(t, "GET", issue, "", 200)["attachments"], brief, notes, log)

	// It cannot bind a member's draft.
	draft := uploadAttachment(t, f.projectFixture, "draft.txt", []byte("member draft"))
	resp, body = f.runRequest(t, "POST", f.issuePath+"/comments", fmt.Sprintf(`{"body":"x","attachment_ids":[%q]}`, draft))
	assertStatusError(t, resp, body, 400, "validation", "attachment_ids")
	resp, body = f.runRequest(t, "PATCH", f.issuePath, fmt.Sprintf(`{"revision":%s,"description_attachment_ids":%s}`, current["revision"], jsonIDs(brief, notes, log, draft)))
	assertStatusError(t, resp, body, 400, "validation", "description_attachment_ids")
	resp, body = f.runRequest(t, "POST", "/api/issues", fmt.Sprintf(`{"title":"Taken","description_attachment_ids":[%q]}`, draft))
	assertStatusError(t, resp, body, 400, "validation", "description_attachment_ids")
	if _, bound := f.attachmentState(t, draft); bound {
		t.Fatal("run bound a member's draft")
	}

	// Its own upload cannot go to an issue the run may not write.
	spare := f.runUpload(t, token, "spare.txt", "spare")
	other, _ := f.create(t, `{"title":"Someone else's issue"}`)
	resp, body = f.runRequest(t, "POST", "/api/issues"+other+"/comments", fmt.Sprintf(`{"body":"x","attachment_ids":[%q]}`, spare))
	assertStatusError(t, resp, body, 403, "forbidden", "")
	resp, body = f.runRequest(t, "PATCH", "/api/issues"+other, fmt.Sprintf(`{"revision":1,"description_attachment_ids":[%q]}`, spare))
	assertStatusError(t, resp, body, 403, "forbidden", "")
	if _, bound := f.attachmentState(t, spare); bound {
		t.Fatal("run bound its upload to an issue it may not write")
	}
	resp, body = f.runRequest(t, "POST", "/api/issues", fmt.Sprintf(`{"title":"Follow-up","description":"![spare](/api/attachments/%s)","description_attachment_ids":[%q]}`, spare, spare))
	created := projectFields(t, resp, body, 201)
	issueField(t, created, "creator", agent)
	issueField(t, created, "revision", "1")
	checkAttachmentIDs(t, created["attachments"], spare)
	checkAttachmentIDs(t, f.write(t, "GET", "/"+fieldID(t, created["id"]), "", 200)["attachments"], spare)

	resp, body = f.runRequest(t, "DELETE", "/api/attachments/"+shot, "")
	assertStatusError(t, resp, body, 403, "forbidden", "")
	resp, body = f.upload(t, token, "foreign.txt", "foreign", f.otherWorkspace(t).String())
	assertStatusError(t, resp, body, 403, "forbidden", "")

	// A run without a triggering member still reads its own drafts, and only those.
	pending := f.runUpload(t, token, "pending.png", runTestPNG)
	if _, err := f.server.Pool.Exec(t.Context(), "UPDATE runs SET triggered_by_type = 'agent', triggered_by_id = agent_id, origin_user_id = NULL WHERE workspace_id = $1 AND id = $2", f.ws, f.bundle.Run.ID); err != nil {
		t.Fatal(err)
	}
	resp, body = f.runRequest(t, "GET", "/api/attachments/"+pending, "")
	if resp.StatusCode != 200 || body != runTestPNG {
		t.Fatalf("memberless run reads its draft = %d %q", resp.StatusCode, body)
	}
	resp, body = f.runRequest(t, "GET", "/api/attachments/"+draft, "")
	assertStatusError(t, resp, body, 404, "not_found", "")

	// Drafts expire like a member's.
	f.server.Clock.Advance(25 * time.Hour)
	sweepOrphanAttachments(t, f.projectFixture)
	kept := []string{shot, brief, notes, log, spare}
	slices.Sort(kept)
	var left []string
	if err := f.server.Pool.QueryRow(t.Context(), "SELECT array_agg(id::text ORDER BY id::text) FROM attachments WHERE workspace_id = $1", f.ws).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(left, kept) {
		t.Fatalf("attachments after sweep = %v, want %v", left, kept)
	}
}

func TestRunTokenCannotBindAnotherAgentsUpload(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	reviewer := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Reviewer","runtime_id":%q}`, f.bundle.Run.RuntimeID))
	review, _ := f.create(t, fmt.Sprintf(`{"title":"Review","assignee":{"type":"agent","id":%q}}`, reviewer))
	second := f.claim(t)
	if second.Run.AgentID.String() != reviewer {
		t.Fatalf("claimed run of agent %s, want %s", second.Run.AgentID, reviewer)
	}
	theirs := f.runUpload(t, second.RunToken, "review.txt", "review notes")
	if uploader, _ := f.attachmentState(t, theirs); uploader != "agent:"+reviewer {
		t.Fatalf("uploader = %s", uploader)
	}
	for _, tc := range []struct{ method, path, input, field string }{
		{"POST", f.issuePath + "/comments", fmt.Sprintf(`{"body":"x","attachment_ids":[%q]}`, theirs), "attachment_ids"},
		{"PATCH", f.issuePath, fmt.Sprintf(`{"revision":1,"description_attachment_ids":[%q]}`, theirs), "description_attachment_ids"},
		{"POST", "/api/issues", fmt.Sprintf(`{"title":"x","description_attachment_ids":[%q]}`, theirs), "description_attachment_ids"},
	} {
		resp, body := f.runRequest(t, tc.method, tc.path, tc.input)
		assertStatusError(t, resp, body, 400, "validation", tc.field)
	}
	if _, bound := f.attachmentState(t, theirs); bound {
		t.Fatal("run bound another agent's upload")
	}
	resp, body := f.bearer(t, second.RunToken, "POST", "/api/issues"+review+"/comments", fmt.Sprintf(`{"body":"Notes","attachment_ids":[%q]}`, theirs))
	checkAttachmentIDs(t, commentFromEnvelope(t, projectFields(t, resp, body, 201))["attachments"], theirs)
}

func TestRunTokenAttachmentCLIEndToEnd(t *testing.T) {
	f := newRunAuthFixture(t)
	dir := t.TempDir()
	for name, content := range map[string]string{"shot.png": runTestPNG, "arch.png": runTestPNG, "spec.txt": "API spec\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
	t.Setenv("BATON_RUN_ENV_FILE", "")
	t.Setenv("BATON_API_URL", f.server.URL)
	t.Setenv("BATON_WORKSPACE_ID", f.ws.String())
	t.Setenv("BATON_ATTACHMENT_DIR", t.TempDir())
	baton := func(token string, args ...string) (map[string]json.RawMessage, error) {
		t.Helper()
		t.Setenv("BATON_RUN_TOKEN", token)
		var out, stderr bytes.Buffer
		cmd := cli.NewRootCmd(cli.Deps{Out: &out, Err: &stderr})
		cmd.SetArgs(args)
		if err := cmd.ExecuteContext(t.Context()); err != nil {
			return nil, fmt.Errorf("%w: %s", err, stderr.String())
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(out.Bytes(), &fields); err != nil {
			t.Fatalf("baton %v printed %q: %v", args, out.String(), err)
		}
		return fields, nil
	}
	onlyAttachment := func(data json.RawMessage) string {
		t.Helper()
		rows := attachmentRows(t, data)
		if len(rows) != 1 {
			t.Fatalf("attachments = %s, want one", data)
		}
		return fieldID(t, rows[0]["id"])
	}
	memberReads := func(id, want string, inline bool) {
		t.Helper()
		resp, body := download(t, f.projectFixture, id, "")
		if resp.StatusCode != 200 || body != want || strings.HasPrefix(resp.Header.Get("Content-Disposition"), "inline;") != inline {
			t.Fatalf("member download of %s = %d %q %s", id, resp.StatusCode, body, resp.Header.Get("Content-Disposition"))
		}
	}
	issueID := f.bundle.Run.IssueID.String()

	envelope, err := baton(f.bundle.RunToken, "comment", "add", issueID, "--body", "See ![](./shot.png)", "--attachment", "./shot.png", "--output", "json")
	if err != nil {
		t.Fatal(err)
	}
	comment := nestedFields(t, envelope["comment"])
	shot := onlyAttachment(comment["attachments"])
	issueField(t, comment, "body", jsonString("See ![](/api/attachments/"+shot+")"))
	comments := attachmentRows(t, f.write(t, "GET", "/"+issueID+"/comments", "", 200)["comments"])
	issueField(t, comments[len(comments)-1], "body", jsonString("See ![](/api/attachments/"+shot+")"))
	checkAttachmentIDs(t, comments[len(comments)-1]["attachments"], shot)
	memberReads(shot, runTestPNG, true)

	updated, err := baton(f.bundle.RunToken, "issue", "update", issueID, "--description", "Updated ![](./arch.png)", "--attachment", "./arch.png", "--output", "json")
	if err != nil {
		t.Fatal(err)
	}
	arch := onlyAttachment(updated["attachments"])
	issueField(t, updated, "description", jsonString("Updated ![](/api/attachments/"+arch+")"))
	checkAttachmentIDs(t, f.write(t, "GET", "/"+issueID, "", 200)["attachments"], arch)
	memberReads(arch, runTestPNG, true)

	// An ordinary chat run has nothing to attach files to.
	chatter := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Chatter","runtime_id":%q}`, f.bundle.Run.RuntimeID))
	chat := attachmentChat(t, f.projectFixture, chatter, "private")
	collaborationFields(t, f.projectFixture, "POST", chat+"/messages", `{"body":"Any news?"}`, 201)
	chatRun := f.claim(t)
	if chatRun.Chat == nil {
		t.Fatal("claimed run is not the chat run")
	}
	if _, err := baton(chatRun.RunToken, "attachment", "upload", "spec.txt", "--json"); cli.ExitCode(err) != cli.ExitAuth || !strings.Contains(err.Error(), "forbidden") {
		t.Fatalf("ordinary chat run upload = %v", err)
	}
	f.completeRun(t, chatRun.Run.ID)

	var chief string
	resp, body := f.runRequest(t, "GET", "/api/agents", "")
	for id, row := range agentListByID(t, resp, body) {
		if string(row["is_chief_of_staff"]) == "true" {
			chief = id
		}
	}
	chiefChat := attachmentChat(t, f.projectFixture, chief, "private")
	collaborationFields(t, f.projectFixture, "POST", chiefChat+"/messages", `{"body":"File the spec review"}`, 201)
	chiefRun := f.claim(t)
	if chiefRun.Run.AgentID.String() != chief {
		t.Fatalf("claimed run of agent %s, want the Chief of Staff", chiefRun.Run.AgentID)
	}
	// The Chief of Staff adds a file to another agent's issue and keeps the files it has.
	updated, err = baton(chiefRun.RunToken, "issue", "update", issueID, "--attachment", "./spec.txt", "--output", "json")
	if err != nil {
		t.Fatal(err)
	}
	var added []string
	for _, row := range attachmentRows(t, updated["attachments"]) {
		if id := fieldID(t, row["id"]); id != arch {
			added = append(added, id)
		}
	}
	if len(added) != 1 || len(attachmentRows(t, updated["attachments"])) != 2 {
		t.Fatalf("attachments after the Chief of Staff's update = %s", updated["attachments"])
	}
	memberReads(added[0], "API spec\n", false)
	delegated := collaborationFields(t, f.projectFixture, "POST", "/api/issues/delegate", fmt.Sprintf(`{"agent_id":%q,"prompt":"File the spec"}`, chatter), 201)
	for _, tc := range []struct {
		name  string
		token func() string
		agent string
	}{
		{"chief of staff", func() string { return chiefRun.RunToken }, chief},
		{"delegated creation", func() string {
			f.completeRun(t, chiefRun.Run.ID)
			run := f.claim(t)
			if run.Run.ID.String() != fieldID(t, delegated["run_id"]) {
				t.Fatalf("claimed run %s, want the delegated run", run.Run.ID)
			}
			return run.RunToken
		}, chatter},
	} {
		created, err := baton(tc.token(), "issue", "create", "--title", "Spec review", "--description", "New ![](./spec.txt)", "--attachment", "./spec.txt", "--output", "json")
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		spec := onlyAttachment(created["attachments"])
		issueField(t, created, "description", jsonString("New ![](/api/attachments/"+spec+")"))
		issueField(t, created, "creator", fmt.Sprintf(`{"type":"agent","id":%q}`, tc.agent))
		checkAttachmentIDs(t, f.write(t, "GET", "/"+fieldID(t, created["id"]), "", 200)["attachments"], spec)
		memberReads(spec, "API spec\n", false)
	}
}
