package handler_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/config"
	"baton/server/internal/handler"
	"baton/server/internal/realtime"
	"baton/server/internal/storage"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

func daemonJSONRequest(t *testing.T, serverURL string, wsID uuid.UUID, pat, method, path, payload string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, serverURL+path, strings.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+pat)
	req.Header.Set("X-Workspace-ID", wsID.String())
	return performAuthRequest(t, http.DefaultClient, req, "")
}

func TestV080FailoverRoutingAndRunResponseHTTP(t *testing.T) {
	t.Parallel()
	f := runAuthFixture{issueFixture: newIssueFixture(t)}
	f.pat = createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token

	rt1 := registerTestDaemon(t, f.projectFixture, f.pat, testDaemonRegistration())
	reg2 := testDaemonRegistration()
	reg2.MachineID = "machine-failover-2"
	reg2.MachineName = "Backup Box"
	rt2 := registerTestDaemon(t, f.projectFixture, f.pat, reg2)

	// Create agent with fallback_routes via HTTP POST.
	createPayload := fmt.Sprintf(`{
		"name":"Resilient Agent",
		"runtime_id":%q,
		"model":"primary-model",
		"fallback_routes":[{"runtime_id":%q,"model":"backup-model","thinking_level":"high","on_errors":["quota_exceeded"]}]
	}`, rt1.ID, rt2.ID)
	resp, body := agentRequest(t, f.projectFixture, "POST", "", createPayload)
	created := projectFields(t, resp, body, http.StatusCreated)
	agentID := fieldID(t, created["id"])
	if !strings.Contains(string(created["fallback_routes"]), `"backup-model"`) {
		t.Fatalf("fallback_routes missing on create response: %s", body)
	}

	// Reject unknown field inside fallback_routes on strict browser route.
	resp, body = agentRequest(t, f.projectFixture, "PATCH", "/"+agentID,
		fmt.Sprintf(`{"fallback_routes":[{"runtime_id":%q,"model":"x","on_errors":["quota_exceeded"],"unknown_hop_field":1}]}`, rt2.ID))
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "fallback_routes")

	// Create in_progress issue assigned to agent -> claim on rt1 -> finish with quota_exceeded.
	issuePath, _ := f.create(t, fmt.Sprintf(`{"title":"Failover HTTP","status_key":"in_progress","assignee":{"type":"agent","id":%q}}`, agentID))
	claimBody, _ := json.Marshal(protocol.ClaimRequest{RuntimeID: rt1.ID, Generation: rt1.Generation})
	resp, body = daemonJSONRequest(t, f.server.URL, f.ws, f.pat, "POST", "/api/daemon/runs/claim", string(claimBody))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("claim rt1 = %d %s", resp.StatusCode, body)
	}
	var bundle1 protocol.RunExecutionBundle
	if err := json.Unmarshal([]byte(body), &bundle1); err != nil {
		t.Fatal(err)
	}

	finishBody, _ := json.Marshal(protocol.FinishRunRequest{
		RuntimeID:   rt1.ID,
		Generation:  rt1.Generation,
		Outcome:     "failed",
		FailureKind: "permanent",
		FailureCode: "quota_exceeded",
	})
	resp, body = daemonJSONRequest(t, f.server.URL, f.ws, f.pat, "POST", "/api/daemon/runs/"+bundle1.Run.ID.String()+"/finish", string(finishBody))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("finish rt1 = %d %s", resp.StatusCode, body)
	}
	var fin protocol.FinishRunResponse
	if err := json.Unmarshal([]byte(body), &fin); err != nil || fin.RetryRunID == nil {
		t.Fatalf("expected failover retry_run_id, got %s", body)
	}

	// GET /api/runs/{id} exposes route_index, routed_from_run_id, route_reason, effective_model.
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "GET", "/api/runs/"+fin.RetryRunID.String(), "")
	runDetail := projectFields(t, resp, body, http.StatusOK)
	issueField(t, runDetail, "route_index", "1")
	issueField(t, runDetail, "route_reason", `"quota_exceeded"`)
	issueField(t, runDetail, "effective_model", `"backup-model"`)
	issueField(t, runDetail, "routed_from_run_id", fmt.Sprintf("%q", bundle1.Run.ID))

	// rt2 claims failover run and gets effective model override in RunExecutionBundle.
	claimBody2, _ := json.Marshal(protocol.ClaimRequest{RuntimeID: rt2.ID, Generation: rt2.Generation})
	resp, body = daemonJSONRequest(t, f.server.URL, f.ws, f.pat, "POST", "/api/daemon/runs/claim", string(claimBody2))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("claim rt2 = %d %s", resp.StatusCode, body)
	}
	var bundle2 protocol.RunExecutionBundle
	if err := json.Unmarshal([]byte(body), &bundle2); err != nil {
		t.Fatal(err)
	}
	if bundle2.Run.RouteIndex != 1 || bundle2.Agent.Model != "backup-model" || bundle2.Agent.ThinkingLevel != "high" {
		t.Fatalf("unexpected failover bundle: run=%+v agent=%+v", bundle2.Run, bundle2.Agent)
	}
	_ = issuePath
}

func TestV080ReviewDiffLineCommentsAndSubtaskGraphHTTP(t *testing.T) {
	t.Parallel()
	f := runAuthFixture{issueFixture: newIssueFixture(t)}
	member, _ := f.member(t, f.ws, "review-member@example.com", "member")
	f.pat = createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	rt := registerTestDaemon(t, f.projectFixture, f.pat, testDaemonRegistration())
	agentID := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Diff Agent","runtime_id":%q}`, rt.ID))

	// Create review status + workflow with review gate.
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "POST", "/api/statuses",
		`{"name":"Review Gate","category":"started","color":"#4f46e5"}`)
	stFields := projectFields(t, resp, body, http.StatusCreated)
	var reviewKey string
	_ = json.Unmarshal(stFields["key"], &reviewKey)

	// Fetch owner user ID from /api/me.
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "GET", "/api/me", "")
	meFields := projectFields(t, resp, body, http.StatusOK)
	ownerID := fieldID(t, nestedFields(t, meFields["user"])["id"])

	wfBody := fmt.Sprintf(`{
		"name":"Inline Diff WF",
		"steps":[
			{"status_key":"todo"},
			{"status_key":"in_progress","handler":{"type":"agent","id":%q}},
			{"status_key":%q,"requires_review":true,"back_status_key":"in_progress","handler":{"type":"member","id":%q}},
			{"status_key":"done"},
			{"status_key":"cancelled"}
		]
	}`, agentID, reviewKey, ownerID)
	projID, _ := f.projectWithWorkflow(t, wfBody)

	// Create issue in in_progress -> claim -> upload diff (with unknown daemon field allowed!) -> finish.
	issuePath, _ := f.create(t, fmt.Sprintf(`{"title":"Diff Task","status_key":"in_progress","project_id":%q}`, projID))
	claimBody, _ := json.Marshal(protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation})
	resp, body = daemonJSONRequest(t, f.server.URL, f.ws, f.pat, "POST", "/api/daemon/runs/claim", string(claimBody))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("claim = %d %s", resp.StatusCode, body)
	}
	var bundle protocol.RunExecutionBundle
	_ = json.Unmarshal([]byte(body), &bundle)

	diffPayload := fmt.Sprintf(`{
		"runtime_id":%q,
		"generation":%d,
		"base_sha":"1111111",
		"head_sha":"2222222",
		"branch_name":"feat/x",
		"files":[{"path":"pkg/a.go","status":"M","additions":5,"deletions":2}],
		"patch_text":"@@ -1,2 +1,5 @@\n+hello\n",
		"total_additions":5,
		"total_deletions":2,
		"future_daemon_field":true
	}`, rt.ID, rt.Generation)
	resp, body = daemonJSONRequest(t, f.server.URL, f.ws, f.pat, "PUT", "/api/daemon/runs/"+bundle.Run.ID.String()+"/diff", diffPayload)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"file_count":1`) {
		t.Fatalf("PUT diff = %d %s", resp.StatusCode, body)
	}

	finishBody, _ := json.Marshal(protocol.FinishRunRequest{RuntimeID: rt.ID, Generation: rt.Generation, Outcome: "completed"})
	resp, body = daemonJSONRequest(t, f.server.URL, f.ws, f.pat, "POST", "/api/daemon/runs/"+bundle.Run.ID.String()+"/finish", string(finishBody))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("finish = %d %s", resp.StatusCode, body)
	}

	// Move to review gate.
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "POST", "/api/issues"+issuePath+"/move",
		fmt.Sprintf(`{"status_key":%q,"review_summary":"Please review diff"}`, reviewKey))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("move to review = %d %s", resp.StatusCode, body)
	}
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "GET", "/api/issues"+issuePath+"/reviews", "")
	revList := projectFields(t, resp, body, http.StatusOK)
	var revs []struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(revList["reviews"], &revs)
	if len(revs) != 1 {
		t.Fatalf("reviews = %s", body)
	}
	reviewID := revs[0].ID

	// Create line comment -> 201 Created.
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "POST",
		"/api/issues"+issuePath+"/reviews/"+reviewID+"/line-comments",
		`{"file_path":"pkg/a.go","line_side":"new","line_number":3,"code_snippet":"+hello","body":"Use structured log"}`)
	lcFields := projectFields(t, resp, body, http.StatusCreated)
	commentID := fieldID(t, lcFields["id"])

	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "GET", "/api/issues"+issuePath+"/reviews", "")
	if resp.StatusCode != http.StatusOK || strings.Contains(body, commentID) {
		t.Fatalf("review history includes line comment=%t, status=%d", strings.Contains(body, commentID), resp.StatusCode)
	}

	// GET diff + line comments -> 200 OK.
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "GET",
		"/api/issues"+issuePath+"/reviews/"+reviewID+"/diff", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"patch_text"`) || !strings.Contains(body, commentID) {
		t.Fatalf("GET review diff = %d %s", resp.StatusCode, body)
	}

	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "GET", "/api/issues"+issuePath+"/reviews/"+reviewID+"/diff?comments_only=1", "")
	if resp.StatusCode != http.StatusOK || strings.Contains(body, `"patch_text"`) || !strings.Contains(body, commentID) {
		t.Errorf("comments-only response: status=%d, includes patch=%t, includes comment=%t", resp.StatusCode, strings.Contains(body, `"patch_text"`), strings.Contains(body, commentID))
	}
	// Non-author non-admin cannot delete line comment -> 403.
	resp, body = workspaceResourceRequest(t, member.client, f.server, f.ws, member.csrf, "DELETE",
		"/api/issues"+issuePath+"/reviews/"+reviewID+"/line-comments/"+commentID, "")
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")

	// Author deletes line comment -> 204.
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "DELETE",
		"/api/issues"+issuePath+"/reviews/"+reviewID+"/line-comments/"+commentID, "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE line comment = %d %s", resp.StatusCode, body)
	}

	// Subtask graph & Squad active graph HTTP endpoints.
	squadResp := collaborationFields(t, f.projectFixture, "POST", "/api/squads", squadRequestBody("Graph Squad", agentID), http.StatusCreated)
	squadID := fieldID(t, nestedFields(t, squadResp["squad"])["id"])
	parentPath, parentFields := f.create(t, fmt.Sprintf(`{"title":"Epic Root","assignee":{"type":"squad","id":%q}}`, squadID))
	parentID := fieldID(t, parentFields["id"])
	_, c1Fields := f.create(t, fmt.Sprintf(`{"title":"Child 1","parent_id":%q}`, parentID))
	c1Ident := strings.Trim(string(c1Fields["identifier"]), `"`)
	_, _ = f.create(t, fmt.Sprintf(`{"title":"Child 2","parent_id":%q,"depends_on":[%q]}`, parentID, c1Ident))

	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "GET", "/api/issues"+parentPath+"/subtask-graph", "")
	graphFields := projectFields(t, resp, body, http.StatusOK)
	var nodes []json.RawMessage
	var edges []json.RawMessage
	_ = json.Unmarshal(graphFields["nodes"], &nodes)
	_ = json.Unmarshal(graphFields["edges"], &edges)
	if len(nodes) != 2 || len(edges) != 1 {
		t.Fatalf("subtask graph nodes=%d edges=%d body=%s", len(nodes), len(edges), body)
	}

	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "GET", "/api/squads/"+squadID+"/active-graph", "")
	sqGraph := projectFields(t, resp, body, http.StatusOK)
	var graphs []json.RawMessage
	_ = json.Unmarshal(sqGraph["graphs"], &graphs)
	if len(graphs) != 1 {
		t.Fatalf("squad active graph count = %d body=%s", len(graphs), body)
	}
}

func TestV080GitPluginRoutesRunCompareAndChatBundleHTTP(t *testing.T) {
	t.Parallel()
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	commitSHA := "1234567890abcdef1234567890abcdef12345678"
	mockGitHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/repos/org/plug":
			_ = json.NewEncoder(w).Encode(map[string]any{"default_branch": "main"})
		case "/repos/org/plug/commits/main":
			_ = json.NewEncoder(w).Encode(map[string]any{"sha": commitSHA})
		case "/repos/org/plug/git/trees/" + commitSHA:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"truncated": false,
				"tree": []map[string]any{
					{"path": ".claude-plugin/plugin.json", "mode": "100644", "type": "blob", "sha": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "size": 80},
					{"path": ".mcp.json", "mode": "100644", "type": "blob", "sha": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "size": 80},
					{"path": "skills/review/SKILL.md", "mode": "100644", "type": "blob", "sha": "cccccccccccccccccccccccccccccccccccccccc", "size": 80},
				},
			})
		case "/repos/org/plug/git/blobs/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa":
			_ = json.NewEncoder(w).Encode(map[string]any{"encoding": "base64", "content": b64(`{"name":"http-plug","version":"1.0.0","description":"HTTP git plugin"}`)})
		case "/repos/org/plug/git/blobs/bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb":
			_ = json.NewEncoder(w).Encode(map[string]any{"encoding": "base64", "content": b64(`{"mcpServers":{"s1":{"url":"https://mcp.example.com","transport":"http"}}}`)})
		case "/repos/org/plug/git/blobs/cccccccccccccccccccccccccccccccccccccccc":
			_ = json.NewEncoder(w).Encode(map[string]any{"encoding": "base64", "content": b64("# Skill\n")})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockGitHub.Close()

	// Spin up handler with injected GitHubHTTPClient + GitHubAPIBase.
	pool := testutil.NewDB(t)
	storageDir := t.TempDir()
	files, err := storage.NewLocal(storageDir)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		Env:                 "development",
		Host:                "127.0.0.1",
		Port:                8080,
		JWTSecret:           []byte("0123456789abcdef0123456789abcdef"),
		AppURL:              url.URL{Scheme: "http", Host: "127.0.0.1:3000"},
		DevVerificationCode: "888888",
		AllowSignup:         true,
		AuthTokenTTL:        720 * time.Hour,
		StorageDir:          storageDir,
		MaxUploadMB:         25,
	}
	hub := realtime.NewHub()
	t.Cleanup(hub.Close)
	clock := func() time.Time { return time.Now().UTC().Truncate(time.Microsecond) }
	h := handler.New(handler.Deps{
		Pool:             pool,
		Realtime:         hub,
		Queries:          db.New(pool),
		Config:           cfg,
		Now:              clock,
		Logger:           slog.New(slog.NewTextHandler(io.Discard, nil)),
		Storage:          files,
		GitHubHTTPClient: mockGitHub.Client(),
		GitHubAPIBase:    mockGitHub.URL,
	})
	t.Cleanup(h.CloseWebhooks)
	t.Cleanup(h.CloseWeixin)
	t.Cleanup(h.CloseAutopilots)
	httpSrv := httptest.NewServer(h.Routes())
	t.Cleanup(httpSrv.Close)
	server := &testutil.Server{URL: httpSrv.URL, Realtime: hub, Pool: pool, StorageDir: storageDir}

	ownerClient, csrf := loginClient(t, server)
	ws := createStatusWorkspace(t, server, ownerClient, csrf)
	pf := projectFixture{server: server, client: ownerClient, csrf: csrf, ws: ws}
	admin2, _ := pf.member(t, ws, "v080-admin2@example.com", "admin")
	member, _ := pf.member(t, ws, "v080-member@example.com", "member")

	// 1) Non-admin cannot preview/install git plugins -> 403.
	resp, body := workspaceResourceRequest(t, member.client, server, ws, member.csrf, "POST", "/api/plugins/preview-git", `{"url":"https://github.com/org/plug"}`)
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")

	// 2) Admin previews git plugin -> 200 OK with requires_mcp_trust: true.
	resp, body = workspaceResourceRequest(t, ownerClient, server, ws, csrf, "POST", "/api/plugins/preview-git", `{"url":"https://github.com/org/plug"}`)
	prevFields := projectFields(t, resp, body, http.StatusOK)
	issueField(t, prevFields, "requires_mcp_trust", "true")
	issueField(t, prevFields, "mcp_count", "1")
	issueField(t, prevFields, "skill_count", "1")

	// 3) Install without expected_commit_sha -> 400 validation; install with SHA but trust_mcp=false -> 400 validation on trust_mcp.
	resp, body = workspaceResourceRequest(t, ownerClient, server, ws, csrf, "POST", "/api/plugins/install-git", `{"url":"https://github.com/org/plug","trust_mcp":true}`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "expected_commit_sha")
	resp, body = workspaceResourceRequest(t, ownerClient, server, ws, csrf, "POST", "/api/plugins/install-git",
		fmt.Sprintf(`{"url":"https://github.com/org/plug","trust_mcp":false,"expected_commit_sha":%q}`, commitSHA))
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "trust_mcp")

	// 4) Install with mismatched expected_commit_sha -> 400 validation on expected_commit_sha.
	resp, body = workspaceResourceRequest(t, ownerClient, server, ws, csrf, "POST", "/api/plugins/install-git",
		`{"url":"https://github.com/org/plug","trust_mcp":true,"expected_commit_sha":"0000000000000000000000000000000000000000"}`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "expected_commit_sha")

	// 4b) Install with matching expected_commit_sha & trust_mcp -> 201 Created, then sync -> 200 OK.
	resp, body = workspaceResourceRequest(t, ownerClient, server, ws, csrf, "POST", "/api/plugins/install-git",
		fmt.Sprintf(`{"url":"https://github.com/org/plug","trust_mcp":true,"expected_commit_sha":%q}`, commitSHA))
	plugFields := projectFields(t, resp, body, http.StatusCreated)
	plugID := fieldID(t, plugFields["id"])
	issueField(t, plugFields, "source_kind", `"git"`)
	issueField(t, plugFields, "source_ref", `"main"`)
	issueField(t, plugFields, "source_commit_sha", fmt.Sprintf("%q", commitSHA))

	commitSHA = "fedcba0987654321fedcba0987654321fedcba09"
	// Sync with stale expected_commit_sha -> 400 validation on expected_commit_sha.
	resp, body = workspaceResourceRequest(t, ownerClient, server, ws, csrf, "POST", "/api/plugins/"+plugID+"/sync-git",
		`{"trust_mcp":true,"expected_commit_sha":"1234567890abcdef1234567890abcdef12345678"}`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "expected_commit_sha")

	// Sync with matching expected_commit_sha -> 200 OK.
	resp, body = workspaceResourceRequest(t, ownerClient, server, ws, csrf, "POST", "/api/plugins/"+plugID+"/sync-git",
		fmt.Sprintf(`{"trust_mcp":true,"expected_commit_sha":%q}`, commitSHA))
	syncedFields := projectFields(t, resp, body, http.StatusOK)
	issueField(t, syncedFields, "source_ref", `"main"`)
	issueField(t, syncedFields, "source_commit_sha", fmt.Sprintf("%q", commitSHA))

	// 5) Chat synthesis + atomic issue bundle + Run compare (including private-chat cross-user denial).
	pat := createAccessToken(t, server, ownerClient, csrf, tokenPayload).Token
	rt := registerTestDaemon(t, pf, pat, testDaemonRegistration())
	agentID := createAgent(t, pf, fmt.Sprintf(`{"name":"Bundle Agent","runtime_id":%q}`, rt.ID))

	// Create private chat and send message (creates private chat run).
	createdChat := collaborationFields(t, pf, "POST", "/api/chats", fmt.Sprintf(`{"agent_id":%q,"visibility":"private"}`, agentID), http.StatusCreated)
	chatID := fieldID(t, nestedFields(t, createdChat["chat"])["id"])
	msgRes := collaborationFields(t, pf, "POST", "/api/chats/"+chatID+"/messages",
		`{"body":"# Ship v0.8.0\n\n## Plan\n1. Add API\n2. Add tests (after step 1)\n\n- [ ] Passes race tests"}`, http.StatusCreated)
	msgID := fieldID(t, nestedFields(t, msgRes["message"])["id"])
	privRunID := fieldID(t, nestedFields(t, msgRes["run"])["id"])

	// Synthesize draft -> 200 OK.
	resp, body = workspaceResourceRequest(t, ownerClient, server, ws, csrf, "POST", "/api/chats/"+chatID+"/synthesize-draft", `{}`)
	draftFields := projectFields(t, resp, body, http.StatusOK)
	if !strings.Contains(string(draftFields["acceptance_criteria"]), "Passes race tests") {
		t.Fatalf("unexpected draft: %s", body)
	}

	// Publish atomic issue bundle -> 201 Created.
	bundlePayload := fmt.Sprintf(`{
		"source_message_id":%q,
		"title":"Ship v0.8.0",
		"description":"Atomic bundle",
		"acceptance_criteria":"- [ ] Passes race tests",
		"priority":"high",
		"assignee_type":"agent",
		"assignee_id":%q,
		"subtasks":[
			{"title":"Add API","description":"Routes","depends_on_indices":[]},
			{"title":"Add tests","description":"Coverage","depends_on_indices":[0]}
		]
	}`, msgID, agentID)
	resp, body = workspaceResourceRequest(t, ownerClient, server, ws, csrf, "POST", "/api/chats/"+chatID+"/publish-issue-bundle", bundlePayload)
	bundleResp := projectFields(t, resp, body, http.StatusCreated)
	issueField(t, bundleResp, "dependencies_created", "1")
	parentID := fieldID(t, nestedFields(t, bundleResp["parent"])["id"])

	// Fetch parent's queued issue run to compare against privRunID.
	resp, body = workspaceResourceRequest(t, ownerClient, server, ws, csrf, "GET", "/api/issues/"+parentID+"/runs", "")
	runsList := projectFields(t, resp, body, http.StatusOK)
	var issueRuns []struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(runsList["runs"], &issueRuns)
	if len(issueRuns) != 1 {
		t.Fatalf("expected 1 parent run, got %s", body)
	}
	issueRunID := issueRuns[0].ID

	// Owner compares private chat run vs issue run -> 200 OK (and does NOT hit /api/runs/{id}!).
	resp, body = workspaceResourceRequest(t, ownerClient, server, ws, csrf, "GET",
		fmt.Sprintf("/api/runs/compare?left=%s&right=%s", privRunID, issueRunID), "")
	cmpFields := projectFields(t, resp, body, http.StatusOK)
	if nestedFields(t, cmpFields["left"])["run_id"] == nil || cmpFields["deltas"] == nil || cmpFields["tool_diff"] == nil {
		t.Fatalf("unexpected compare body: %s", body)
	}

	// Another workspace admin is denied comparing owner's private chat run -> 404.
	resp, body = workspaceResourceRequest(t, admin2.client, server, ws, admin2.csrf, "GET",
		fmt.Sprintf("/api/runs/compare?left=%s&right=%s", privRunID, issueRunID), "")
	assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")
}
