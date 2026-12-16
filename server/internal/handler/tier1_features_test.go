package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"baton/server/internal/config"
	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

func wsAuthRequest(t *testing.T, client *http.Client, server *testutil.Server, method, path, payload, csrf string, wsID uuid.UUID) (*http.Response, string) {
	t.Helper()
	var bodyReader io.Reader
	if payload != "" {
		bodyReader = strings.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, server.URL+path, bodyReader)
	if err != nil {
		t.Fatal(err)
	}
	if payload != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if wsID != uuid.Nil {
		req.Header.Set("X-Workspace-ID", wsID.String())
	}
	return performAuthRequest(t, client, req, csrf)
}

func tier1BearerRequest(t *testing.T, server *testutil.Server, token string, wsID uuid.UUID, method, path, payload string) (*http.Response, string) {
	t.Helper()
	var bodyReader io.Reader
	if payload != "" {
		bodyReader = strings.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, server.URL+path, bodyReader)
	if err != nil {
		t.Fatal(err)
	}
	if payload != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if wsID != uuid.Nil {
		req.Header.Set("X-Workspace-ID", wsID.String())
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(raw)
}

func createWorkspaceForClient(t *testing.T, client *http.Client, server *testutil.Server, csrf, name, slug string) uuid.UUID {
	t.Helper()
	resp, body := authRequest(t, client, server, http.MethodPost, "/api/workspaces",
		fmt.Sprintf(`{"name":%q,"slug":%q}`, name, slug), csrf)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create workspace = %d %s", resp.StatusCode, body)
	}
	var out struct {
		ID uuid.UUID `json:"id"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatal(err)
	}
	return out.ID
}

func currentUserID(t *testing.T, client *http.Client, server *testutil.Server) uuid.UUID {
	t.Helper()
	resp, body := wsAuthRequest(t, client, server, http.MethodGet, "/api/me", "", "", uuid.Nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/me = %d %s", resp.StatusCode, body)
	}
	var me struct {
		User struct {
			ID uuid.UUID `json:"id"`
		} `json:"user"`
	}
	if err := json.Unmarshal([]byte(body), &me); err != nil {
		t.Fatal(err)
	}
	return me.User.ID
}

func TestCLIRemoteLoginLifecycleAndSessionSerialization(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	aliceClient, aliceCSRF := loginClientForEmail(t, server, "alice@x.com")

	// Strict JSON checks: null body, unknown field, and 75-rune device_name (74 max so "CLI (<name>)" <= 80).
	resp, _ := authRequest(t, http.DefaultClient, server, http.MethodPost, "/api/auth/cli-remote", `null`, "")
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("null body status = %d, want 400", resp.StatusCode)
	}
	resp, _ = authRequest(t, http.DefaultClient, server, http.MethodPost, "/api/auth/cli-remote", `{"device_name":"dev","extra":1}`, "")
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown field status = %d, want 400", resp.StatusCode)
	}
	tooLong := strings.Repeat("a", 75)
	resp, body := authRequest(t, http.DefaultClient, server, http.MethodPost, "/api/auth/cli-remote", fmt.Sprintf(`{"device_name":%q}`, tooLong), "")
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, `"device_name"`) {
		t.Fatalf("75-rune device_name = %d %s, want 400 validation on device_name", resp.StatusCode, body)
	}

	// Create pairing request #1 and test session-logout revocation before exchange.
	maxName := strings.Repeat("n", 74)
	resp, body = authRequest(t, http.DefaultClient, server, http.MethodPost, "/api/auth/cli-remote", fmt.Sprintf(`{"device_name":%q}`, maxName), "")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create remote login = %d %s", resp.StatusCode, body)
	}
	var created1 struct {
		Code       string `json:"code"`
		PollSecret string `json:"poll_secret"`
	}
	if err := json.Unmarshal([]byte(body), &created1); err != nil {
		t.Fatal(err)
	}

	// Poll before approval -> 202 pending.
	resp, body = authRequest(t, http.DefaultClient, server, http.MethodPost, "/api/auth/cli-remote/exchange",
		fmt.Sprintf(`{"code":%q,"poll_secret":%q}`, created1.Code, created1.PollSecret), "")
	if resp.StatusCode != http.StatusAccepted || !strings.Contains(body, `"pending"`) {
		t.Fatalf("pre-approve exchange = %d %s, want 202 pending", resp.StatusCode, body)
	}

	// PAT cannot read or approve remote login (Cookie session required!).
	resp, patBody := authRequest(t, aliceClient, server, http.MethodPost, "/api/tokens", `{"name":"bootstrap","expires_in_days":30}`, aliceCSRF)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create PAT = %d %s", resp.StatusCode, patBody)
	}
	var patOut struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(patBody), &patOut); err != nil {
		t.Fatal(err)
	}
	resp, _ = tier1BearerRequest(t, server, patOut.Token, uuid.Nil, http.MethodGet, "/api/auth/cli-remote/"+created1.Code, "")
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("PAT GET cli-remote = %d, want 403", resp.StatusCode)
	}
	resp, _ = tier1BearerRequest(t, server, patOut.Token, uuid.Nil, http.MethodPost, "/api/auth/cli-remote/"+created1.Code+"/approve", `{}`)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("PAT approve cli-remote = %d, want 403", resp.StatusCode)
	}

	// Approve with real Cookie session, then sign out BEFORE CLI exchanges -> exchange must be 410!
	resp, body = authRequest(t, aliceClient, server, http.MethodPost, "/api/auth/cli-remote/"+created1.Code+"/approve", `{}`, aliceCSRF)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"approved"`) {
		t.Fatalf("approve #1 = %d %s", resp.StatusCode, body)
	}
	resp, _ = authRequest(t, aliceClient, server, http.MethodPost, "/api/auth/logout", `{}`, aliceCSRF)
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		t.Fatalf("logout = %d", resp.StatusCode)
	}
	resp, body = authRequest(t, http.DefaultClient, server, http.MethodPost, "/api/auth/cli-remote/exchange",
		fmt.Sprintf(`{"code":%q,"poll_secret":%q}`, created1.Code, created1.PollSecret), "")
	if resp.StatusCode != http.StatusGone {
		t.Fatalf("exchange after approving session logout = %d %s, want 410", resp.StatusCode, body)
	}

	// Create pairing request #2, approve from fresh session, exchange once -> 200 with working PAT, replay -> 410.
	aliceClient2, aliceCSRF2 := loginClientForEmail(t, server, "alice@x.com")
	resp, body = authRequest(t, http.DefaultClient, server, http.MethodPost, "/api/auth/cli-remote", `{"device_name":"prod-box"}`, "")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create #2 = %d %s", resp.StatusCode, body)
	}
	var created2 struct {
		Code       string `json:"code"`
		PollSecret string `json:"poll_secret"`
	}
	if err := json.Unmarshal([]byte(body), &created2); err != nil {
		t.Fatal(err)
	}
	// Strict `{}` body check on approve (`null` and extra fields rejected).
	resp, _ = authRequest(t, aliceClient2, server, http.MethodPost, "/api/auth/cli-remote/"+created2.Code+"/approve", `null`, aliceCSRF2)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("approve null body = %d, want 400", resp.StatusCode)
	}
	resp, body = authRequest(t, aliceClient2, server, http.MethodPost, "/api/auth/cli-remote/"+created2.Code+"/approve", `{}`, aliceCSRF2)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("approve #2 = %d %s", resp.StatusCode, body)
	}
	resp, body = authRequest(t, http.DefaultClient, server, http.MethodPost, "/api/auth/cli-remote/exchange",
		fmt.Sprintf(`{"code":%q,"poll_secret":%q}`, created2.Code, created2.PollSecret), "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("exchange #2 = %d %s", resp.StatusCode, body)
	}
	var exchanged struct {
		Status string `json:"status"`
		Token  string `json:"token"`
	}
	if err := json.Unmarshal([]byte(body), &exchanged); err != nil {
		t.Fatal(err)
	}
	if exchanged.Status != "approved" || !strings.HasPrefix(exchanged.Token, "bat_") {
		t.Fatalf("unexpected exchanged payload: %+v", exchanged)
	}
	// Verify minted PAT authenticates as Alice.
	resp, meBody := tier1BearerRequest(t, server, exchanged.Token, uuid.Nil, http.MethodGet, "/api/me", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(meBody, "alice@x.com") {
		t.Fatalf("GET /api/me with minted token = %d %s", resp.StatusCode, meBody)
	}
	// Replay exchange must fail with 410.
	resp, _ = authRequest(t, http.DefaultClient, server, http.MethodPost, "/api/auth/cli-remote/exchange",
		fmt.Sprintf(`{"code":%q,"poll_secret":%q}`, created2.Code, created2.PollSecret), "")
	if resp.StatusCode != http.StatusGone {
		t.Fatalf("replayed exchange = %d, want 410", resp.StatusCode)
	}
}

func TestPrivateDocsVisibilityMatrixAndDeparturePurge(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	ownerClient, ownerCSRF := loginClientForEmail(t, server, "owner@x.com")
	aliceClient, aliceCSRF := loginClientForEmail(t, server, "alice@x.com")
	guestClient, guestCSRF := loginClientForEmail(t, server, "guest@x.com")

	wsID := createWorkspaceForClient(t, ownerClient, server, ownerCSRF, "Team", "team-priv-docs")
	aliceID := currentUserID(t, aliceClient, server)
	guestID := currentUserID(t, guestClient, server)
	testutil.AddWorkspaceMember(t, server.Pool, wsID, aliceID, service.RoleMember)
	testutil.AddWorkspaceMember(t, server.Pool, wsID, guestID, service.RoleGuest)

	// Guest cannot create private docs (403).
	resp, _ := wsAuthRequest(t, guestClient, server, http.MethodPost, "/api/docs/private", `{"title":"Guest secret"}`, guestCSRF, wsID)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("guest POST /api/docs/private = %d, want 403", resp.StatusCode)
	}

	// Alice creates a private doc and a public doc.
	resp, body := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/docs/private", `{"title":"Alice Private Notes","content":"topsecretkeyword"}`, aliceCSRF, wsID)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create private doc = %d %s", resp.StatusCode, body)
	}
	var privDoc struct {
		ID         uuid.UUID `json:"id"`
		Visibility string    `json:"visibility"`
		Revision   int32     `json:"revision"`
	}
	if err := json.Unmarshal([]byte(body), &privDoc); err != nil {
		t.Fatal(err)
	}
	if privDoc.Visibility != "private" {
		t.Fatalf("expected visibility=private, got %q", privDoc.Visibility)
	}

	resp, pubBody := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/docs", `{"title":"Alice Shared Runbook","content":"shared content"}`, aliceCSRF, wsID)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create public doc = %d %s", resp.StatusCode, pubBody)
	}
	var pubDoc struct {
		ID       uuid.UUID `json:"id"`
		Revision int32     `json:"revision"`
	}
	if err := json.Unmarshal([]byte(pubBody), &pubDoc); err != nil {
		t.Fatal(err)
	}

	// Workspace owner CANNOT see Alice's private doc across GET, list, search, reference, or collab-ticket!
	resp, _ = wsAuthRequest(t, ownerClient, server, http.MethodGet, "/api/docs/"+privDoc.ID.String(), "", "", wsID)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("owner GET Alice private doc = %d, want 404", resp.StatusCode)
	}
	resp, listBody := wsAuthRequest(t, ownerClient, server, http.MethodGet, "/api/docs", "", "", wsID)
	if resp.StatusCode != http.StatusOK || strings.Contains(listBody, privDoc.ID.String()) {
		t.Fatalf("owner list docs leaked private doc: %d %s", resp.StatusCode, listBody)
	}
	resp, searchBody := wsAuthRequest(t, ownerClient, server, http.MethodGet, "/api/search?q=topsecretkeyword", "", "", wsID)
	if resp.StatusCode != http.StatusOK || strings.Contains(searchBody, privDoc.ID.String()) {
		t.Fatalf("owner search leaked private doc: %d %s", resp.StatusCode, searchBody)
	}
	resp, refBody := wsAuthRequest(t, ownerClient, server, http.MethodGet, "/api/docs/"+privDoc.ID.String()+"/reference", "", "", wsID)
	if resp.StatusCode != http.StatusOK || !strings.Contains(refBody, `"forbidden"`) || strings.Contains(refBody, "Alice Private Notes") {
		t.Fatalf("owner doc reference leaked private doc: %d %s", resp.StatusCode, refBody)
	}

	// Alice CAN see her private doc in list, search, and reference.
	resp, aliceSearch := wsAuthRequest(t, aliceClient, server, http.MethodGet, "/api/search?q=topsecretkeyword", "", "", wsID)
	if resp.StatusCode != http.StatusOK || !strings.Contains(aliceSearch, privDoc.ID.String()) {
		t.Fatalf("alice search missing own private doc: %d %s", resp.StatusCode, aliceSearch)
	}

	// Alice creates an issue; binding her private doc as an issue deliverable is rejected (400 validation).
	resp, issueBody := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/issues", `{"title":"Alice Task"}`, aliceCSRF, wsID)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create issue = %d %s", resp.StatusCode, issueBody)
	}
	var aliceIssue struct {
		ID uuid.UUID `json:"id"`
	}
	if err := json.Unmarshal([]byte(issueBody), &aliceIssue); err != nil {
		t.Fatal(err)
	}
	resp, delivBody := wsAuthRequest(t, aliceClient, server, http.MethodPost,
		"/api/issues/"+aliceIssue.ID.String()+"/deliverables",
		fmt.Sprintf(`{"title":"Report","doc_id":%q}`, privDoc.ID), aliceCSRF, wsID)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bind private doc as deliverable = %d %s, want 400", resp.StatusCode, delivBody)
	}

	// Publish private -> workspace, verify owner can now read it, then reclaim workspace -> private!
	resp, body = wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/docs/"+privDoc.ID.String()+"/visibility",
		fmt.Sprintf(`{"visibility":"workspace","expected_revision":%d}`, privDoc.Revision), aliceCSRF, wsID)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"visibility":"workspace"`) {
		t.Fatalf("publish private doc = %d %s", resp.StatusCode, body)
	}
	var publishedPrivDoc struct {
		Revision int32 `json:"revision"`
	}
	if err := json.Unmarshal([]byte(body), &publishedPrivDoc); err != nil {
		t.Fatal(err)
	}
	resp, _ = wsAuthRequest(t, ownerClient, server, http.MethodGet, "/api/docs/"+privDoc.ID.String(), "", "", wsID)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("owner GET after publish = %d, want 200", resp.StatusCode)
	}
	// Owner cannot make Alice's published doc private (403).
	resp, _ = wsAuthRequest(t, ownerClient, server, http.MethodPost, "/api/docs/"+privDoc.ID.String()+"/visibility",
		fmt.Sprintf(`{"visibility":"private","expected_revision":%d}`, publishedPrivDoc.Revision), ownerCSRF, wsID)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("owner reclaim Alice doc = %d, want 403", resp.StatusCode)
	}
	// Alice reclaims workspace -> private.
	resp, body = wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/docs/"+privDoc.ID.String()+"/visibility",
		fmt.Sprintf(`{"visibility":"private","expected_revision":%d}`, publishedPrivDoc.Revision), aliceCSRF, wsID)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"visibility":"private"`) {
		t.Fatalf("alice reclaim doc = %d %s", resp.StatusCode, body)
	}
	resp, _ = wsAuthRequest(t, ownerClient, server, http.MethodGet, "/api/docs/"+privDoc.ID.String(), "", "", wsID)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("owner GET after reclaim = %d, want 404", resp.StatusCode)
	}

	// Departure two-phase purge: remove Alice from workspace while she also owns an issue.
	// lockOrderTracer runs automatically on server.Pool and verifies zero rank-50 conflicts!
	resp, rmBody := wsAuthRequest(t, ownerClient, server, http.MethodDelete, "/api/members/"+aliceID.String(), "", ownerCSRF, wsID)
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		t.Fatalf("remove member Alice = %d %s", resp.StatusCode, rmBody)
	}
	// Wait briefly for the nudged background doc purger (StartWorkers runs in testutil.NewServer, or poll DB).
	q := db.New(server.Pool)
	docSvc := service.NewDocService(server.Pool, q, nil, nil, time.Now)
	if err := docSvc.PurgePendingDocs(t.Context()); err != nil {
		t.Fatalf("PurgePendingDocs: %v", err)
	}
	var privCount, pubCount int
	if err := server.Pool.QueryRow(t.Context(), `SELECT count(*) FROM docs WHERE id = $1`, privDoc.ID).Scan(&privCount); err != nil {
		t.Fatal(err)
	}
	if err := server.Pool.QueryRow(t.Context(), `SELECT count(*) FROM docs WHERE id = $1`, pubDoc.ID).Scan(&pubCount); err != nil {
		t.Fatal(err)
	}
	if privCount != 0 {
		t.Fatalf("departed member's private doc still exists (count=%d)", privCount)
	}
	if pubCount != 1 {
		t.Fatalf("departed member's workspace doc should remain (count=%d)", pubCount)
	}
}

func TestCommentSourceRunProjectionAndGuestIsolation(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	ownerClient, ownerCSRF := loginClientForEmail(t, server, "owner@x.com")
	guestClient, guestCSRF := loginClientForEmail(t, server, "guest@x.com")

	wsID := createWorkspaceForClient(t, ownerClient, server, ownerCSRF, "Ops", "ops-run-comments")
	ownerID := currentUserID(t, ownerClient, server)
	guestID := currentUserID(t, guestClient, server)
	testutil.AddWorkspaceMember(t, server.Pool, wsID, guestID, service.RoleGuest)

	// Create a project and grant guest access to it.
	resp, projBody := wsAuthRequest(t, ownerClient, server, http.MethodPost, "/api/projects", `{"name":"RedTeam"}`, ownerCSRF, wsID)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create project = %d %s", resp.StatusCode, projBody)
	}
	var proj struct {
		ID uuid.UUID `json:"id"`
	}
	if err := json.Unmarshal([]byte(projBody), &proj); err != nil {
		t.Fatal(err)
	}
	resp, pmBody := wsAuthRequest(t, ownerClient, server, http.MethodPost, "/api/projects/"+proj.ID.String()+"/members",
		fmt.Sprintf(`{"user_id":%q}`, guestID), ownerCSRF, wsID)
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		t.Fatalf("add guest to project = %d %s", resp.StatusCode, pmBody)
	}

	// Create an issue in that project.
	resp, issBody := wsAuthRequest(t, ownerClient, server, http.MethodPost, "/api/issues",
		fmt.Sprintf(`{"title":"Scan Target","project_id":%q}`, proj.ID), ownerCSRF, wsID)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create issue = %d %s", resp.StatusCode, issBody)
	}
	var iss struct {
		ID uuid.UUID `json:"id"`
	}
	if err := json.Unmarshal([]byte(issBody), &iss); err != nil {
		t.Fatal(err)
	}

	// Seed an agent, an active issue run, and a valid run token for that issue run.
	now := time.Now().UTC()
	resp, agBody := wsAuthRequest(t, ownerClient, server, http.MethodPost, "/api/agents",
		`{"name":"EASM Bot"}`, ownerCSRF, wsID)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create agent = %d %s", resp.StatusCode, agBody)
	}
	var ag struct {
		ID uuid.UUID `json:"id"`
	}
	if err := json.Unmarshal([]byte(agBody), &ag); err != nil {
		t.Fatal(err)
	}
	runID := uuid.New()
	if _, err := server.Pool.Exec(t.Context(), `
		INSERT INTO runs (id, workspace_id, issue_id, agent_id, status, trigger_kind, triggered_by_type, triggered_by_id, attempt, trigger_context, created_at, updated_at)
		VALUES ($1, $2, $3, $4, 'running', 'assign', 'member', $5, 1, '{}'::jsonb, $6, $6)`,
		runID, wsID, iss.ID, ag.ID, ownerID, now,
	); err != nil {
		t.Fatal(err)
	}
	rawRunToken := "bat_run_" + strings.Repeat("b", 40)
	// Insert run token hash matching runTokenHash.
	if _, err := server.Pool.Exec(t.Context(), `
		INSERT INTO run_tokens (workspace_id, run_id, agent_id, issue_id, scope, token_hash, expires_at, created_at)
		VALUES ($1, $2, $3, $4, 'issue', encode(sha256($5::bytea), 'hex'), $6, $7)`,
		wsID, runID, ag.ID, iss.ID, []byte(rawRunToken), now.Add(time.Hour), now,
	); err != nil {
		t.Fatal(err)
	}

	// Connect both owner and guest to realtime WebSocket!
	dialRealtime := func(client *http.Client) *websocket.Conn {
		u, parseErr := url.Parse(server.URL)
		if parseErr != nil {
			t.Fatal(parseErr)
		}
		headers := http.Header{"Origin": {realtimeOrigin}}
		for _, cookie := range client.Jar.Cookies(u) {
			headers.Add("Cookie", cookie.String())
		}
		wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/api/realtime?workspace_id=" + wsID.String()
		conn, _, dialErr := websocket.DefaultDialer.DialContext(t.Context(), wsURL, headers)
		if dialErr != nil {
			t.Fatalf("dial realtime: %v", dialErr)
		}
		t.Cleanup(func() { _ = conn.Close() })
		return conn
	}
	ownerWS := dialRealtime(ownerClient)
	guestWS := dialRealtime(guestClient)

	// Agent run posts a comment via run token.
	resp, createCommentBody := tier1BearerRequest(t, server, rawRunToken, wsID, http.MethodPost,
		"/api/issues/"+iss.ID.String()+"/comments", `{"body":"Subdomain enumeration complete"}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("agent create comment = %d %s", resp.StatusCode, createCommentBody)
	}

	readCommentEvent := func(conn *websocket.Conn) string {
		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		for {
			_, msg, rErr := conn.ReadMessage()
			if rErr != nil {
				t.Fatalf("read ws comment event: %v", rErr)
			}
			text := string(msg)
			if strings.Contains(text, `"comment:created"`) {
				return text
			}
		}
	}
	ownerEvent := readCommentEvent(ownerWS)
	guestEvent := readCommentEvent(guestWS)
	if !strings.Contains(ownerEvent, runID.String()) {
		t.Fatalf("owner WS comment:created missing source_run_id %s: %s", runID, ownerEvent)
	}
	if strings.Contains(guestEvent, "source_run_id") || strings.Contains(guestEvent, runID.String()) {
		t.Fatalf("guest WS comment:created leaked source_run_id: %s", guestEvent)
	}

	// HTTP GET /api/issues/{issue}/comments: owner sees source_run_id, guest does NOT!
	resp, ownerList := wsAuthRequest(t, ownerClient, server, http.MethodGet, "/api/issues/"+iss.ID.String()+"/comments", "", "", wsID)
	if resp.StatusCode != http.StatusOK || !strings.Contains(ownerList, runID.String()) {
		t.Fatalf("owner GET comments missing source_run_id: %d %s", resp.StatusCode, ownerList)
	}
	resp, guestList := wsAuthRequest(t, guestClient, server, http.MethodGet, "/api/issues/"+iss.ID.String()+"/comments", "", "", wsID)
	if resp.StatusCode != http.StatusOK || strings.Contains(guestList, "source_run_id") || strings.Contains(guestList, runID.String()) {
		t.Fatalf("guest GET comments leaked source_run_id: %d %s", resp.StatusCode, guestList)
	}
	_ = guestCSRF
}

func TestIssueSnoozeAndUnsnooze(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	aliceClient, aliceCSRF := loginClientForEmail(t, server, "alice@x.com")
	guestClient, guestCSRF := loginClientForEmail(t, server, "guest@x.com")

	wsID := createWorkspaceForClient(t, aliceClient, server, aliceCSRF, "Triage", "triage-snooze")
	guestID := currentUserID(t, guestClient, server)
	testutil.AddWorkspaceMember(t, server.Pool, wsID, guestID, service.RoleGuest)

	// Create an unassigned workspace issue (invisible to guest) and a guest-project issue.
	resp, iss1Body := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/issues", `{"title":"Follow up tomorrow"}`, aliceCSRF, wsID)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create issue = %d %s", resp.StatusCode, iss1Body)
	}
	var iss1 struct {
		ID         uuid.UUID `json:"id"`
		Identifier string    `json:"identifier"`
	}
	if err := json.Unmarshal([]byte(iss1Body), &iss1); err != nil {
		t.Fatal(err)
	}

	// Strict JSON checks on snooze / unsnooze.
	resp, _ = wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/issues/"+iss1.Identifier+"/snooze", `null`, aliceCSRF, wsID)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("snooze null = %d, want 400", resp.StatusCode)
	}
	resp, _ = wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/issues/"+iss1.Identifier+"/unsnooze", `{"extra":true}`, aliceCSRF, wsID)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("unsnooze extra field = %d, want 400", resp.StatusCode)
	}

	// Guest cannot snooze an issue outside their authorized projects (404).
	until := time.Now().UTC().Add(2 * time.Hour).Truncate(time.Second)
	snoozePayload := fmt.Sprintf(`{"until":%q}`, until.Format(time.RFC3339))
	resp, _ = wsAuthRequest(t, guestClient, server, http.MethodPost, "/api/issues/"+iss1.ID.String()+"/snooze", snoozePayload, guestCSRF, wsID)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("guest snooze unauthorized issue = %d, want 404", resp.StatusCode)
	}

	// Concurrent double-snooze on an issue with ZERO inbox items must create at most 1 reminder row!
	var wg sync.WaitGroup
	statuses := make([]int, 2)
	for idx := range 2 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r, _ := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/issues/"+iss1.Identifier+"/snooze", snoozePayload, aliceCSRF, wsID)
			statuses[i] = r.StatusCode
		}(idx)
	}
	wg.Wait()
	for i, code := range statuses {
		if code != http.StatusOK {
			t.Fatalf("concurrent snooze[%d] = %d, want 200", i, code)
		}
	}
	var reminderCount int
	if err := server.Pool.QueryRow(t.Context(),
		`SELECT count(*) FROM inbox_items WHERE workspace_id = $1 AND issue_id = $2`,
		wsID, iss1.ID,
	).Scan(&reminderCount); err != nil {
		t.Fatal(err)
	}
	if reminderCount != 1 {
		t.Fatalf("expected exactly 1 reminder row after concurrent double-snooze, got %d", reminderCount)
	}

	// Verify it appears in tab=snoozed and sets next_snooze_wake_at.
	resp, snoozedList := wsAuthRequest(t, aliceClient, server, http.MethodGet, "/api/inbox?tab=snoozed", "", "", wsID)
	if resp.StatusCode != http.StatusOK || !strings.Contains(snoozedList, iss1.ID.String()) {
		t.Fatalf("snoozed tab missing issue: %d %s", resp.StatusCode, snoozedList)
	}
	resp, countBody := wsAuthRequest(t, aliceClient, server, http.MethodGet, "/api/inbox/count", "", "", wsID)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("inbox count = %d %s", resp.StatusCode, countBody)
	}
	var countResp struct {
		NextSnoozeWakeAt *time.Time `json:"next_snooze_wake_at"`
	}
	if err := json.Unmarshal([]byte(countBody), &countResp); err != nil {
		t.Fatal(err)
	}
	if countResp.NextSnoozeWakeAt == nil || !countResp.NextSnoozeWakeAt.UTC().Equal(until) {
		t.Fatalf("inbox count next_snooze_wake_at = %v, want %v (%s)", countResp.NextSnoozeWakeAt, until, countBody)
	}

	// Simulate natural expiry (set snoozed_until in the past) -> appears unread in tab=inbox!
	past := time.Now().UTC().Add(-time.Minute)
	if _, err := server.Pool.Exec(t.Context(),
		`UPDATE inbox_items SET snoozed_until = $1, returned_at = $1 WHERE workspace_id = $2 AND issue_id = $3`,
		pgconv.Timestamptz(past), wsID, iss1.ID,
	); err != nil {
		t.Fatal(err)
	}
	resp, inboxList := wsAuthRequest(t, aliceClient, server, http.MethodGet, "/api/inbox?tab=inbox", "", "", wsID)
	if resp.StatusCode != http.StatusOK || !strings.Contains(inboxList, iss1.ID.String()) || !strings.Contains(inboxList, `"unread":true`) {
		t.Fatalf("natural wake missing unread item in inbox: %d %s", resp.StatusCode, inboxList)
	}

	// Snooze again, then unsnooze via POST /api/issues/{issue}/unsnooze -> immediately wakes back to inbox!
	resp, _ = wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/issues/"+iss1.Identifier+"/snooze", snoozePayload, aliceCSRF, wsID)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("re-snooze = %d", resp.StatusCode)
	}
	resp, unsnoozeBody := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/issues/"+iss1.Identifier+"/unsnooze", `{}`, aliceCSRF, wsID)
	if resp.StatusCode != http.StatusOK || !strings.Contains(unsnoozeBody, `"changed":1`) {
		t.Fatalf("unsnooze issue = %d %s", resp.StatusCode, unsnoozeBody)
	}

	// Regression: a stale reassigned review_requested row (archived_at IS NULL, hidden by visible_inbox_items)
	// must NOT block creating a visible issue_reminder when Alice snoozes iss2!
	aliceID := currentUserID(t, aliceClient, server)
	resp, iss2Body := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/issues",
		`{"title":"Reassigned Review Issue"}`, aliceCSRF, wsID)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create iss2 = %d %s", resp.StatusCode, iss2Body)
	}
	var iss2 struct {
		ID         uuid.UUID `json:"id"`
		Identifier string    `json:"identifier"`
	}
	if err := json.Unmarshal([]byte(iss2Body), &iss2); err != nil {
		t.Fatal(err)
	}
	staleReviewID := uuid.New()
	if _, err := server.Pool.Exec(t.Context(), `
		INSERT INTO inbox_items (workspace_id, user_id, issue_id, kind, title, body, actor_type, details, created_at)
		VALUES ($1, $2, $3, 'review_requested', 'Old review', '', 'member', $4::jsonb, now())`,
		wsID, aliceID, iss2.ID, fmt.Sprintf(`{"review_id":%q}`, staleReviewID),
	); err != nil {
		t.Fatal(err)
	}
	resp, snooze2Body := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/issues/"+iss2.Identifier+"/snooze", snoozePayload, aliceCSRF, wsID)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("snooze iss2 with stale reassigned review = %d %s", resp.StatusCode, snooze2Body)
	}
	resp, snoozedList2 := wsAuthRequest(t, aliceClient, server, http.MethodGet, "/api/inbox?tab=snoozed", "", "", wsID)
	if resp.StatusCode != http.StatusOK || !strings.Contains(snoozedList2, iss2.ID.String()) {
		t.Fatalf("snoozed tab missing iss2 when stale reassigned review existed: %d %s", resp.StatusCode, snoozedList2)
	}
}

func TestTier1ReviewRegressions_RunPrincipalMatrix_RevokeOthers_ReclaimInbox_AndConcurrentPurge(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)

	ownerClient, ownerCSRF := loginClientForEmail(t, server, "owner-reg@example.com")
	ownerID := currentUserID(t, ownerClient, server)
	wsID := createWorkspaceForClient(t, ownerClient, server, ownerCSRF, "Regression Team", "reg-team")

	// Multi-session POST /api/sessions/revoke-others cancels remote logins approved by revoked sessions
	// while keeping remote logins approved by the current session!
	ownerClientB, ownerCSRFB := loginClientForEmail(t, server, "owner-reg@example.com")
	createRemote := func(device string) (string, string) {
		r, b := authRequest(t, http.DefaultClient, server, http.MethodPost, "/api/auth/cli-remote", fmt.Sprintf(`{"device_name":%q}`, device), "")
		if r.StatusCode != http.StatusCreated {
			t.Fatalf("create remote = %d %s", r.StatusCode, b)
		}
		var out struct {
			Code       string `json:"code"`
			PollSecret string `json:"poll_secret"`
		}
		if err := json.Unmarshal([]byte(b), &out); err != nil {
			t.Fatal(err)
		}
		return out.Code, out.PollSecret
	}
	codeKept, secretKept := createRemote("Kept Session CLI")
	codeOther, secretOther := createRemote("Revoked Session CLI")

	resp, _ := authRequest(t, ownerClient, server, http.MethodPost, "/api/auth/cli-remote/"+codeKept+"/approve", `{}`, ownerCSRF)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("approve codeKept = %d", resp.StatusCode)
	}
	resp, _ = authRequest(t, ownerClientB, server, http.MethodPost, "/api/auth/cli-remote/"+codeOther+"/approve", `{}`, ownerCSRFB)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("approve codeOther = %d", resp.StatusCode)
	}
	resp, revBody := authRequest(t, ownerClient, server, http.MethodPost, "/api/sessions/revoke-others", `{}`, ownerCSRF)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("revoke-others = %d %s", resp.StatusCode, revBody)
	}
	var statusOther string
	if err := server.Pool.QueryRow(t.Context(),
		`SELECT status FROM cli_remote_logins WHERE device_name = 'Revoked Session CLI'`,
	).Scan(&statusOther); err != nil || statusOther != "cancelled" {
		t.Fatalf("other session remote login status after revoke-others = %q, err=%v; want cancelled", statusOther, err)
	}
	resp, exOther := authRequest(t, http.DefaultClient, server, http.MethodPost, "/api/auth/cli-remote/exchange",
		fmt.Sprintf(`{"code":%q,"poll_secret":%q}`, codeOther, secretOther), "")
	if resp.StatusCode != http.StatusGone || !strings.Contains(exOther, `"remote_login_cancelled"`) {
		t.Fatalf("exchange revoked-other remote login = %d %s, want 410 remote_login_cancelled", resp.StatusCode, exOther)
	}
	resp, exKept := authRequest(t, http.DefaultClient, server, http.MethodPost, "/api/auth/cli-remote/exchange",
		fmt.Sprintf(`{"code":%q,"poll_secret":%q}`, codeKept, secretKept), "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(exKept, `"token":"bat_`) {
		t.Fatalf("exchange kept-session remote login = %d %s, want 200 with token", resp.StatusCode, exKept)
	}

	// Add Alice as a regular member.
	aliceClient, aliceCSRF := loginClientForEmail(t, server, "alice-reg@example.com")
	aliceID := currentUserID(t, aliceClient, server)
	testutil.AddWorkspaceMember(t, server.Pool, wsID, aliceID, "member")

	// Upload an attachment as Alice and embed it ONLY in Alice's private doc!
	var uploadBuf bytes.Buffer
	mw := multipart.NewWriter(&uploadBuf)
	fw, err := mw.CreateFormFile("file", "secret.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write([]byte("private-doc-only-secret"))
	_ = mw.Close()
	upReq, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+"/api/attachments", &uploadBuf)
	if err != nil {
		t.Fatal(err)
	}
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	upReq.Header.Set("X-CSRF-Token", aliceCSRF)
	upReq.Header.Set("X-Workspace-Id", wsID.String())
	upResp, err := aliceClient.Do(upReq)
	if err != nil {
		t.Fatal(err)
	}
	upBodyBytes, _ := io.ReadAll(upResp.Body)
	upResp.Body.Close()
	if upResp.StatusCode != http.StatusCreated {
		t.Fatalf("upload attachment = %d %s", upResp.StatusCode, string(upBodyBytes))
	}
	var att struct {
		ID uuid.UUID `json:"id"`
	}
	if err := json.Unmarshal(upBodyBytes, &att); err != nil {
		t.Fatal(err)
	}

	privContent := fmt.Sprintf("Top secret attachment: [secret.txt](/api/attachments/%s)", att.ID)
	resp, privBody := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/docs/private",
		fmt.Sprintf(`{"title":"Alice Vault","content":%q}`, privContent), aliceCSRF, wsID)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create Alice Vault = %d %s", resp.StatusCode, privBody)
	}
	var vaultDoc struct {
		ID       uuid.UUID `json:"id"`
		Revision int32     `json:"revision"`
	}
	if err := json.Unmarshal([]byte(privBody), &vaultDoc); err != nil {
		t.Fatal(err)
	}

	resp, priv2Body := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/docs/private",
		`{"title":"Alice Second Private","content":"Other secret"}`, aliceCSRF, wsID)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create second private doc = %d %s", resp.StatusCode, priv2Body)
	}
	var secondPrivDoc struct {
		ID uuid.UUID `json:"id"`
	}
	if err := json.Unmarshal([]byte(priv2Body), &secondPrivDoc); err != nil {
		t.Fatal(err)
	}

	// Seed 4 run tokens all triggered by Alice:
	// 1) Ordinary task run
	// 2) Ordinary non-chief private chat run
	// 3) Chief-of-Staff private chat run
	// 4) Doc discussion run on vaultDoc
	resp, normAgBody := wsAuthRequest(t, ownerClient, server, http.MethodPost, "/api/agents",
		`{"name":"Normal Helper"}`, ownerCSRF, wsID)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create normal agent = %d %s", resp.StatusCode, normAgBody)
	}
	var normalAg struct {
		ID uuid.UUID `json:"id"`
	}
	_ = json.Unmarshal([]byte(normAgBody), &normalAg)

	resp, chiefAgBody := wsAuthRequest(t, ownerClient, server, http.MethodPost, "/api/agents/chief-of-staff", `{}`, ownerCSRF, wsID)
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		t.Fatalf("enable chief of staff = %d %s", resp.StatusCode, chiefAgBody)
	}
	var chiefAg struct {
		ID uuid.UUID `json:"id"`
	}
	_ = json.Unmarshal([]byte(chiefAgBody), &chiefAg)

	resp, issBody := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/issues",
		`{"title":"Alice Task"}`, aliceCSRF, wsID)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create Alice Task = %d %s", resp.StatusCode, issBody)
	}
	var aliceTask struct {
		ID uuid.UUID `json:"id"`
	}
	_ = json.Unmarshal([]byte(issBody), &aliceTask)

	now := time.Now().UTC()
	seedIssueRunToken := func(agentID, issueID uuid.UUID, suffix string) string {
		rID := uuid.New()
		raw := "bat_run_" + suffix + strings.Repeat("a", 40-len(suffix))
		if _, execErr := server.Pool.Exec(t.Context(), `
			INSERT INTO runs (id, workspace_id, issue_id, agent_id, status, trigger_kind, triggered_by_type, triggered_by_id, origin_user_id, attempt, trigger_context, created_at, updated_at)
			VALUES ($1, $2, $3, $4, 'running', 'assign', 'member', $5, $5, 1, '{}'::jsonb, $6, $6)`,
			rID, wsID, issueID, agentID, aliceID, now,
		); execErr != nil {
			t.Fatal(execErr)
		}
		if _, execErr := server.Pool.Exec(t.Context(), `
			INSERT INTO run_tokens (workspace_id, run_id, agent_id, issue_id, scope, token_hash, expires_at, created_at)
			VALUES ($1, $2, $3, $4, 'issue', encode(sha256($5::bytea), 'hex'), $6, $7)`,
			wsID, rID, agentID, issueID, []byte(raw), now.Add(time.Hour), now,
		); execErr != nil {
			t.Fatal(execErr)
		}
		return raw
	}
	seedChatRunToken := func(agentID uuid.UUID, docID, threadID *uuid.UUID, issueCreation bool, suffix string) (uuid.UUID, string) {
		chatID := uuid.New()
		rID := uuid.New()
		msgID := uuid.New()
		raw := "bat_run_" + suffix + strings.Repeat("c", 40-len(suffix))
		if _, execErr := server.Pool.Exec(t.Context(), `
			INSERT INTO chats (id, workspace_id, agent_id, owner_user_id, visibility, title, doc_id, doc_thread_id, issue_creation, created_at, updated_at)
			VALUES ($1, $2, $3, $4, 'private', 'Chat', $5, $6, $7, $8, $8)`,
			chatID, wsID, agentID, aliceID, pgconv.UUIDPtr(docID), pgconv.UUIDPtr(threadID), issueCreation, now,
		); execErr != nil {
			t.Fatal(execErr)
		}
		mentionBody := fmt.Sprintf("Check [doc](mention://doc/%s)", vaultDoc.ID)
		if _, execErr := server.Pool.Exec(t.Context(), `
			INSERT INTO chat_messages (id, workspace_id, chat_id, turn_seq, role, author_type, author_id, body, status, created_at, updated_at)
			VALUES ($1, $2, $3, 1, 'user', 'member', $4, $5, 'committed', $6, $6)`,
			msgID, wsID, chatID, aliceID, mentionBody, now,
		); execErr != nil {
			t.Fatal(execErr)
		}
		trig := fmt.Sprintf(`{"user_message_id":%q,"turn_seq":1}`, msgID)
		if _, execErr := server.Pool.Exec(t.Context(), `
			INSERT INTO runs (id, workspace_id, chat_id, chat_turn_seq, agent_id, status, trigger_kind, triggered_by_type, triggered_by_id, origin_user_id, attempt, trigger_context, created_at, updated_at)
			VALUES ($1, $2, $3, 1, $4, 'running', 'chat', 'member', $5, $5, 1, $6::jsonb, $7, $7)`,
			rID, wsID, chatID, agentID, aliceID, trig, now,
		); execErr != nil {
			t.Fatal(execErr)
		}
		if _, execErr := server.Pool.Exec(t.Context(), `
			INSERT INTO run_tokens (workspace_id, run_id, agent_id, chat_id, scope, token_hash, expires_at, created_at)
			VALUES ($1, $2, $3, $4, 'chat', encode(sha256($5::bytea), 'hex'), $6, $7)`,
			wsID, rID, agentID, chatID, []byte(raw), now.Add(time.Hour), now,
		); execErr != nil {
			t.Fatal(execErr)
		}
		return chatID, raw
	}

	// Create a root comment on vaultDoc so we have a valid doc_thread_id.
	resp, dcBody := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/docs/"+vaultDoc.ID.String()+"/comments",
		`{"body":"Discuss this vault"}`, aliceCSRF, wsID)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create vault doc comment = %d %s", resp.StatusCode, dcBody)
	}
	var vaultThread struct {
		ID uuid.UUID `json:"id"`
	}
	_ = json.Unmarshal([]byte(dcBody), &vaultThread)

	taskToken := seedIssueRunToken(normalAg.ID, aliceTask.ID, "0001")
	_, normalChatToken := seedChatRunToken(normalAg.ID, nil, nil, false, "0002")
	_, chiefChatToken := seedChatRunToken(chiefAg.ID, nil, nil, false, "0003")
	_, docDiscToken := seedChatRunToken(normalAg.ID, &vaultDoc.ID, &vaultThread.ID, false, "0004")
	_, delegatedChiefToken := seedChatRunToken(chiefAg.ID, nil, nil, true, "0005")
	_, chiefDocDiscToken := seedChatRunToken(chiefAg.ID, &vaultDoc.ID, &vaultThread.ID, false, "0006")

	// 1) Ordinary task run, 2) Ordinary non-chief private chat run, & 5) Delegated issue-creation chat run (even on Chief)
	// MUST BE DENIED private docs, list, search, & attachment!
	for _, tc := range []struct {
		name  string
		token string
	}{
		{"ordinary_task_run", taskToken},
		{"ordinary_private_chat_run", normalChatToken},
		{"delegated_issue_creation_chief_run", delegatedChiefToken},
	} {
		r, _ := tier1BearerRequest(t, server, tc.token, wsID, http.MethodGet, "/api/docs/"+vaultDoc.ID.String(), "")
		if r.StatusCode != http.StatusNotFound {
			t.Fatalf("%s GET private doc = %d, want 404", tc.name, r.StatusCode)
		}
		r, listB := tier1BearerRequest(t, server, tc.token, wsID, http.MethodGet, "/api/docs", "")
		if r.StatusCode != http.StatusOK || strings.Contains(listB, vaultDoc.ID.String()) {
			t.Fatalf("%s LIST docs leaked private doc: %d %s", tc.name, r.StatusCode, listB)
		}
		r, searchB := tier1BearerRequest(t, server, tc.token, wsID, http.MethodGet, "/api/search?q=Vault&category=doc", "")
		if r.StatusCode != http.StatusOK && r.StatusCode != http.StatusForbidden {
			t.Fatalf("%s SEARCH unexpected status %d: %s", tc.name, r.StatusCode, searchB)
		}
		if r.StatusCode == http.StatusOK && strings.Contains(searchB, vaultDoc.ID.String()) {
			t.Fatalf("%s SEARCH leaked private doc: %s", tc.name, searchB)
		}
		r, _ = tier1BearerRequest(t, server, tc.token, wsID, http.MethodGet, "/api/attachments/"+att.ID.String(), "")
		if r.StatusCode != http.StatusNotFound {
			t.Fatalf("%s GET private-doc attachment = %d, want 404", tc.name, r.StatusCode)
		}
	}

	// 3) Chief-of-Staff private chat run initiated by Alice MUST BE ALLOWED across GET, LIST, SEARCH, & attachment!
	r, _ := tier1BearerRequest(t, server, chiefChatToken, wsID, http.MethodGet, "/api/docs/"+vaultDoc.ID.String(), "")
	if r.StatusCode != http.StatusOK {
		t.Fatalf("chief-of-staff GET private doc = %d, want 200", r.StatusCode)
	}
	r, chiefList := tier1BearerRequest(t, server, chiefChatToken, wsID, http.MethodGet, "/api/docs", "")
	if r.StatusCode != http.StatusOK || !strings.Contains(chiefList, vaultDoc.ID.String()) {
		t.Fatalf("chief-of-staff LIST docs missing private doc: %d %s", r.StatusCode, chiefList)
	}
	r, chiefSearch := tier1BearerRequest(t, server, chiefChatToken, wsID, http.MethodGet, "/api/search?q=Vault&category=doc", "")
	if r.StatusCode != http.StatusOK || !strings.Contains(chiefSearch, vaultDoc.ID.String()) {
		t.Fatalf("chief-of-staff SEARCH missing private doc: %d %s", r.StatusCode, chiefSearch)
	}
	r, _ = tier1BearerRequest(t, server, chiefChatToken, wsID, http.MethodGet, "/api/attachments/"+att.ID.String(), "")
	if r.StatusCode != http.StatusOK {
		t.Fatalf("chief-of-staff GET private-doc attachment = %d, want 200", r.StatusCode)
	}

	// 4) & 6) Doc discussion runs on vaultDoc (both normal agent AND Chief-of-Staff agent):
	// ALLOWED on vaultDoc + its attachment, DENIED on secondPrivDoc, LIST, and SEARCH of secondPrivDoc!
	for _, tc := range []struct {
		name  string
		token string
	}{
		{"normal_doc_discussion", docDiscToken},
		{"chief_doc_discussion", chiefDocDiscToken},
	} {
		r, _ = tier1BearerRequest(t, server, tc.token, wsID, http.MethodGet, "/api/docs/"+vaultDoc.ID.String(), "")
		if r.StatusCode != http.StatusOK {
			t.Fatalf("%s GET bound private doc = %d, want 200", tc.name, r.StatusCode)
		}
		r, _ = tier1BearerRequest(t, server, tc.token, wsID, http.MethodGet, "/api/attachments/"+att.ID.String(), "")
		if r.StatusCode != http.StatusOK {
			t.Fatalf("%s GET bound private-doc attachment = %d, want 200", tc.name, r.StatusCode)
		}
		r, _ = tier1BearerRequest(t, server, tc.token, wsID, http.MethodGet, "/api/docs/"+secondPrivDoc.ID.String(), "")
		if r.StatusCode != http.StatusNotFound {
			t.Fatalf("%s GET OTHER private doc = %d, want 404", tc.name, r.StatusCode)
		}
		r, discList := tier1BearerRequest(t, server, tc.token, wsID, http.MethodGet, "/api/docs", "")
		if r.StatusCode != http.StatusOK || strings.Contains(discList, secondPrivDoc.ID.String()) {
			t.Fatalf("%s LIST docs leaked other private doc: %d %s", tc.name, r.StatusCode, discList)
		}
		r, discSearch := tier1BearerRequest(t, server, tc.token, wsID, http.MethodGet, "/api/search?q=Second&category=doc", "")
		if r.StatusCode != http.StatusOK && r.StatusCode != http.StatusForbidden {
			t.Fatalf("%s SEARCH unexpected status %d: %s", tc.name, r.StatusCode, discSearch)
		}
		if r.StatusCode == http.StatusOK && strings.Contains(discSearch, secondPrivDoc.ID.String()) {
			t.Fatalf("%s SEARCH leaked other private doc: %s", tc.name, discSearch)
		}
	}

	// Also verify Claim-time @doc mention expansion (docRunViewer) denies non-chief private chat and allows Chief-of-Staff!
	q := db.New(server.Pool)
	runSvc := service.NewRunService(server.Pool, q, time.Now)
	runtimeRow, err := q.CreateRuntime(t.Context(), db.CreateRuntimeParams{
		WorkspaceID:      wsID,
		OwnerUserID:      aliceID,
		MachineID:        "m1",
		MachineName:      "dev",
		CliKind:          "claude",
		CliVersion:       "1.0.0",
		MaxConcurrency:   4,
		Capabilities:     []byte("{}"),
		DaemonSecretHash: "hash",
		BootID:           uuid.New(),
		Generation:       1,
		LastHeartbeatAt:  now,
		SharingMode:      "workspace",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.Pool.Exec(t.Context(), `UPDATE agents SET runtime_id = $1 WHERE workspace_id = $2`, runtimeRow.ID, wsID); err != nil {
		t.Fatal(err)
	}
	enqueueClaimableChat := func(agentID uuid.UUID, issueCreation bool) *protocol.RunExecutionBundle {
		cID := uuid.New()
		mID := uuid.New()
		rID := uuid.New()
		if _, execErr := server.Pool.Exec(t.Context(), `
			INSERT INTO chats (id, workspace_id, agent_id, owner_user_id, visibility, title, issue_creation, created_at, updated_at)
			VALUES ($1, $2, $3, $4, 'private', 'Claim Chat', $5, $6, $6)`,
			cID, wsID, agentID, aliceID, issueCreation, now,
		); execErr != nil {
			t.Fatal(execErr)
		}
		if _, execErr := server.Pool.Exec(t.Context(), `
			INSERT INTO chat_messages (id, workspace_id, chat_id, turn_seq, role, author_type, author_id, body, status, created_at, updated_at)
			VALUES ($1, $2, $3, 1, 'user', 'member', $4, $5, 'committed', $6, $6)`,
			mID, wsID, cID, aliceID, fmt.Sprintf("Expand [doc](mention://doc/%s)", vaultDoc.ID), now,
		); execErr != nil {
			t.Fatal(execErr)
		}
		if _, execErr := server.Pool.Exec(t.Context(), `
			INSERT INTO runs (id, workspace_id, chat_id, chat_turn_seq, agent_id, runtime_id, status, trigger_kind, triggered_by_type, triggered_by_id, origin_user_id, attempt, trigger_context, created_at, updated_at)
			VALUES ($1, $2, $3, 1, $4, $5, 'queued', 'chat', 'member', $6, $6, 1, $7::jsonb, $8, $8)`,
			rID, wsID, cID, agentID, runtimeRow.ID, aliceID, fmt.Sprintf(`{"user_message_id":%q,"turn_seq":1}`, mID), now,
		); execErr != nil {
			t.Fatal(execErr)
		}
		bundle, claimErr := runSvc.Claim(t.Context(), wsID, aliceID, protocol.ClaimRequest{
			RuntimeID:  runtimeRow.ID,
			Generation: runtimeRow.Generation,
		})
		if claimErr != nil || bundle == nil {
			t.Fatalf("claim chat run = %v, bundle=%v", claimErr, bundle)
		}
		return bundle
	}
	normBundle := enqueueClaimableChat(normalAg.ID, false)
	for _, item := range normBundle.Chat.ContextItems {
		if item.ID == vaultDoc.ID.String() {
			t.Fatalf("ordinary private chat Claim expanded private @doc mention: %+v", item)
		}
	}
	delegatedBundle := enqueueClaimableChat(chiefAg.ID, true)
	for _, item := range delegatedBundle.Chat.ContextItems {
		if item.ID == vaultDoc.ID.String() {
			t.Fatalf("delegated issue-creation Chief Claim expanded private @doc mention: %+v", item)
		}
	}
	chiefBundle := enqueueClaimableChat(chiefAg.ID, false)
	foundChiefDoc := false
	for _, item := range chiefBundle.Chat.ContextItems {
		if item.ID == vaultDoc.ID.String() {
			foundChiefDoc = true
		}
	}
	if !foundChiefDoc {
		t.Fatalf("chief-of-staff Claim did not expand creator's private @doc mention: %+v", chiefBundle.Chat.ContextItems)
	}

	// Reclaim deletes non-creator inbox_items, increments revision + creates contiguous doc_revisions,
	// and rejects stale concurrent visibility requests!
	resp, pubBody := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/docs",
		`{"title":"Shared Draft","content":"hello"}`, aliceCSRF, wsID)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create Shared Draft = %d %s", resp.StatusCode, pubBody)
	}
	var sharedDraft struct {
		ID       uuid.UUID `json:"id"`
		Revision int32     `json:"revision"`
	}
	_ = json.Unmarshal([]byte(pubBody), &sharedDraft)
	// Post a comment mentioning owner so owner gets a real doc_comment inbox_items row (without starting any agent chat!).
	resp, _ = wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/docs/"+sharedDraft.ID.String()+"/comments",
		fmt.Sprintf(`{"body":"Please review [Owner](mention://member/%s)"}`, ownerID), aliceCSRF, wsID)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("comment mentioning owner = %d", resp.StatusCode)
	}
	var ownerDocInbox int
	_ = server.Pool.QueryRow(t.Context(),
		`SELECT count(*) FROM inbox_items WHERE workspace_id = $1 AND user_id = $2 AND details->>'doc_id' = $3`,
		wsID, ownerID, sharedDraft.ID.String(),
	).Scan(&ownerDocInbox)
	if ownerDocInbox == 0 {
		t.Fatal("expected owner to receive doc_comment inbox notification before reclaim")
	}
	// Reclaim to private -> owner's inbox_items row must be deleted AND revision increments from 1 -> 2!
	resp, reclaimBody := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/docs/"+sharedDraft.ID.String()+"/visibility",
		fmt.Sprintf(`{"visibility":"private","expected_revision":%d}`, sharedDraft.Revision), aliceCSRF, wsID)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("reclaim Shared Draft = %d %s", resp.StatusCode, reclaimBody)
	}
	var reclaimedDraft struct {
		Revision int32 `json:"revision"`
	}
	_ = json.Unmarshal([]byte(reclaimBody), &reclaimedDraft)
	if reclaimedDraft.Revision != sharedDraft.Revision+1 {
		t.Fatalf("reclaim revision = %d, want %d", reclaimedDraft.Revision, sharedDraft.Revision+1)
	}
	_ = server.Pool.QueryRow(t.Context(),
		`SELECT count(*) FROM inbox_items WHERE workspace_id = $1 AND user_id = $2 AND details->>'doc_id' = $3`,
		wsID, ownerID, sharedDraft.ID.String(),
	).Scan(&ownerDocInbox)
	if ownerDocInbox != 0 {
		t.Fatalf("expected 0 non-creator doc inbox_items after reclaim, got %d", ownerDocInbox)
	}
	// Stale expected_revision (1) MUST now be rejected with 409 revision_conflict!
	resp, staleBody := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/docs/"+sharedDraft.ID.String()+"/visibility",
		fmt.Sprintf(`{"visibility":"workspace","expected_revision":%d}`, sharedDraft.Revision), aliceCSRF, wsID)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("stale republish with old revision = %d %s, want 409", resp.StatusCode, staleBody)
	}
	// Republish back to workspace with fresh revision (2) -> advances to revision 3, and stale notification does NOT resurrect!
	resp, repubBody := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/docs/"+sharedDraft.ID.String()+"/visibility",
		fmt.Sprintf(`{"visibility":"workspace","expected_revision":%d}`, reclaimedDraft.Revision), aliceCSRF, wsID)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("republish Shared Draft = %d %s", resp.StatusCode, repubBody)
	}
	var repubDraft struct {
		Revision int32 `json:"revision"`
	}
	_ = json.Unmarshal([]byte(repubBody), &repubDraft)
	if repubDraft.Revision != reclaimedDraft.Revision+1 {
		t.Fatalf("republish revision = %d, want %d", repubDraft.Revision, reclaimedDraft.Revision+1)
	}
	var revCount int
	if err := server.Pool.QueryRow(t.Context(),
		`SELECT count(*) FROM doc_revisions WHERE workspace_id = $1 AND doc_id = $2 AND revision IN (1, 2, 3)`,
		wsID, sharedDraft.ID,
	).Scan(&revCount); err != nil || revCount != 3 {
		t.Fatalf("expected contiguous doc_revisions 1..3 after visibility changes, got count=%d err=%v", revCount, err)
	}
	resp, ownerInboxBody := wsAuthRequest(t, ownerClient, server, http.MethodGet, "/api/inbox?tab=inbox", "", "", wsID)
	if resp.StatusCode != http.StatusOK || strings.Contains(ownerInboxBody, sharedDraft.ID.String()) {
		t.Fatalf("stale doc notification resurrected after republish: %s", ownerInboxBody)
	}

	// Dual-client interleaved publish test (P1-new-2):
	// Client A publishes a private doc (rev 1) into Alice's private project -> rev 2, project_id = aliceProj.ID.
	// Client B holding stale expected_revision: 1 tries to publish to workspace root (project_id: null) -> MUST 409 and NOT clear project_id!
	resp, aliceProjBody := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/projects",
		`{"name":"Alice Scoped Target","visibility":"private"}`, aliceCSRF, wsID)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create Alice private project = %d %s", resp.StatusCode, aliceProjBody)
	}
	var aliceProj struct {
		ID uuid.UUID `json:"id"`
	}
	_ = json.Unmarshal([]byte(aliceProjBody), &aliceProj)
	resp, dualBody := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/docs/private",
		`{"title":"Dual Tab Draft","content":"scoped"}`, aliceCSRF, wsID)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create Dual Tab Draft = %d %s", resp.StatusCode, dualBody)
	}
	var dualDoc struct {
		ID       uuid.UUID `json:"id"`
		Revision int32     `json:"revision"`
	}
	_ = json.Unmarshal([]byte(dualBody), &dualDoc)
	resp, pubScopedBody := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/docs/"+dualDoc.ID.String()+"/visibility",
		fmt.Sprintf(`{"visibility":"workspace","project_id":%q,"expected_revision":%d}`, aliceProj.ID, dualDoc.Revision), aliceCSRF, wsID)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("client A publish to project = %d %s", resp.StatusCode, pubScopedBody)
	}
	resp, staleRootBody := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/docs/"+dualDoc.ID.String()+"/visibility",
		fmt.Sprintf(`{"visibility":"workspace","expected_revision":%d}`, dualDoc.Revision), aliceCSRF, wsID)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("client B stale publish to root = %d %s, want 409", resp.StatusCode, staleRootBody)
	}
	// Defense-in-depth: even if a client submits the fresh revision (2) with visibility="workspace"
	// while omitting project_id, an already-published scoped doc MUST preserve its existing project_id!
	resp, omitProjBody := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/docs/"+dualDoc.ID.String()+"/visibility",
		fmt.Sprintf(`{"visibility":"workspace","expected_revision":%d}`, dualDoc.Revision+1), aliceCSRF, wsID)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("idempotent workspace visibility without project_id = %d %s, want 200", resp.StatusCode, omitProjBody)
	}
	resp, dualGetBody := wsAuthRequest(t, aliceClient, server, http.MethodGet, "/api/docs/"+dualDoc.ID.String(), "", "", wsID)
	if resp.StatusCode != http.StatusOK || !strings.Contains(dualGetBody, aliceProj.ID.String()) {
		t.Fatalf("dualDoc project_id was lost after concurrent/omitted-project publish: %d %s", resp.StatusCode, dualGetBody)
	}

	// Solo 3-way auto-merge MUST refuse to merge a stale private-doc draft (expected_revision: 1)
	// into an already-published workspace document (dualDoc is now workspace at revision 2, scope_changed_revision = 2)!
	for _, patchPayload := range []string{
		`{"expected_revision":1,"content":"Leaked private draft paragraph"}`,
		`{"expected_revision":1,"title":"Leaked Private Draft Title"}`,
	} {
		resp, leakBody := wsAuthRequest(t, aliceClient, server, http.MethodPatch, "/api/docs/"+dualDoc.ID.String(), patchPayload, aliceCSRF, wsID)
		if resp.StatusCode != http.StatusConflict {
			t.Fatalf("stale solo PATCH across private->workspace boundary = %d %s, want 409 conflict", resp.StatusCode, leakBody)
		}
	}
	resp, dualAfterPatch := wsAuthRequest(t, aliceClient, server, http.MethodGet, "/api/docs/"+dualDoc.ID.String(), "", "", wsID)
	if strings.Contains(dualAfterPatch, "Leaked") {
		t.Fatalf("private draft leaked into published workspace doc: %s", dualAfterPatch)
	}

	// Cross-issue source_run_id across multiple private-project issues uses batch FilterViewerVisibleIssueIDs!
	bobClient, bobCSRF := loginClientForEmail(t, server, "bob-reg@example.com")
	_ = bobCSRF
	bobID := currentUserID(t, bobClient, server)
	testutil.AddWorkspaceMember(t, server.Pool, wsID, bobID, "member")
	var secretRunIDs []uuid.UUID
	for idx := range 4 {
		resp, privProjBody := wsAuthRequest(t, ownerClient, server, http.MethodPost, "/api/projects",
			fmt.Sprintf(`{"name":"Restricted Ops %d","visibility":"private"}`, idx), ownerCSRF, wsID)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create private project %d = %d %s", idx, resp.StatusCode, privProjBody)
		}
		var privProj struct {
			ID uuid.UUID `json:"id"`
		}
		_ = json.Unmarshal([]byte(privProjBody), &privProj)
		resp, secretIssBody := wsAuthRequest(t, ownerClient, server, http.MethodPost, "/api/issues",
			fmt.Sprintf(`{"title":"Secret Run Host %d","project_id":%q}`, idx, privProj.ID), ownerCSRF, wsID)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create secret issue %d = %d %s", idx, resp.StatusCode, secretIssBody)
		}
		var secretIss struct {
			ID uuid.UUID `json:"id"`
		}
		_ = json.Unmarshal([]byte(secretIssBody), &secretIss)
		secretRunID := uuid.New()
		secretRunIDs = append(secretRunIDs, secretRunID)
		if _, err := server.Pool.Exec(t.Context(), `
			INSERT INTO runs (id, workspace_id, issue_id, agent_id, status, trigger_kind, triggered_by_type, triggered_by_id, attempt, trigger_context, created_at, updated_at)
			VALUES ($1, $2, $3, $4, 'completed', 'assign', 'member', $5, 1, '{}'::jsonb, $6, $6)`,
			secretRunID, wsID, secretIss.ID, normalAg.ID, ownerID, now,
		); err != nil {
			t.Fatal(err)
		}
		if _, err := server.Pool.Exec(t.Context(), `
			INSERT INTO comments (id, workspace_id, issue_id, author_type, author_id, source_run_id, body, created_at, updated_at)
			VALUES ($1, $2, $3, 'agent', $4, $5, $6, $7, $7)`,
			uuid.New(), wsID, aliceTask.ID, normalAg.ID, secretRunID, fmt.Sprintf("Cross-issue summary %d", idx), now,
		); err != nil {
			t.Fatal(err)
		}
	}
	_, ownerComments := wsAuthRequest(t, ownerClient, server, http.MethodGet, "/api/issues/"+aliceTask.ID.String()+"/comments", "", "", wsID)
	_, bobComments := wsAuthRequest(t, bobClient, server, http.MethodGet, "/api/issues/"+aliceTask.ID.String()+"/comments", "", "", wsID)
	for _, sRunID := range secretRunIDs {
		if !strings.Contains(ownerComments, sRunID.String()) {
			t.Fatalf("owner (can see private projects) should see cross-issue source_run_id %s: %s", sRunID, ownerComments)
		}
		if strings.Contains(bobComments, sRunID.String()) {
			t.Fatalf("bob (cannot see private projects) saw unauthorized cross-issue source_run_id %s: %s", sRunID, bobComments)
		}
	}

	// Real background StartPurgeWorker + NudgePurgeWorker:
	// Deterministic barrier-synchronized concurrent POST /api/docs/private vs DELETE /api/members/{aliceID}!
	docSvc := service.NewDocService(server.Pool, q, nil, nil, time.Now)
	workerCtx, stopWorker := context.WithCancel(t.Context())
	workerDone := docSvc.StartPurgeWorker(workerCtx, nil)
	t.Cleanup(func() {
		stopWorker()
		<-workerDone
	})

	var readyWG sync.WaitGroup
	var raceWG sync.WaitGroup
	startBarrier := make(chan struct{})
	for worker := range 4 {
		readyWG.Add(1)
		raceWG.Add(1)
		go func(w int) {
			defer raceWG.Done()
			readyWG.Done()
			<-startBarrier
			for iter := range 3 {
				r, b := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/docs/private",
					fmt.Sprintf(`{"title":"Concurrent Note %d-%d","content":"racing"}`, w, iter), aliceCSRF, wsID)
				switch r.StatusCode {
				case http.StatusCreated, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
				default:
					t.Errorf("unexpected status during concurrent CreatePrivate: %d %s", r.StatusCode, b)
				}
			}
		}(worker)
	}
	readyWG.Add(1)
	raceWG.Add(1)
	go func() {
		defer raceWG.Done()
		readyWG.Done()
		<-startBarrier
		r, b := wsAuthRequest(t, ownerClient, server, http.MethodDelete, "/api/members/"+aliceID.String(), "", ownerCSRF, wsID)
		if r.StatusCode != http.StatusNoContent && r.StatusCode != http.StatusOK {
			t.Errorf("concurrent remove Alice = %d %s", r.StatusCode, b)
		}
		docSvc.NudgePurgeWorker()
	}()
	readyWG.Wait()
	close(startBarrier)
	raceWG.Wait()
	docSvc.NudgePurgeWorker()

	deadline := time.Now().Add(3 * time.Second)
	var remainingAlicePriv int
	for {
		if err := server.Pool.QueryRow(t.Context(),
			`SELECT count(*) FROM docs WHERE workspace_id = $1 AND created_by_type = 'member' AND created_by_id = $2 AND (visibility = 'private' OR purge_pending_at IS NOT NULL)`,
			wsID, aliceID,
		).Scan(&remainingAlicePriv); err != nil {
			t.Fatal(err)
		}
		if remainingAlicePriv == 0 || time.Now().After(deadline) {
			break
		}
		docSvc.NudgePurgeWorker()
		time.Sleep(25 * time.Millisecond)
	}
	if remainingAlicePriv != 0 {
		t.Fatalf("orphaned private docs left after concurrent create + departure + background worker: %d", remainingAlicePriv)
	}
}

func TestPrivateDocLiveCollaborationAndVisibilityFlush(t *testing.T) {
	t.Parallel()
	const collabSecret = "test-only-secret-at-least-32-bytes"

	var serverRef atomic.Pointer[testutil.Server]
	var pendingFlush sync.Map // docID string -> func() error
	var failFlush503 atomic.Bool
	var refusedDirty atomic.Bool
	var fenceBeforeCommit atomic.Bool
	var lastLateCommitStatus atomic.Int32
	var commitHook atomic.Value // func(opKey string)
	var lastStrictParam atomic.Value
	var lastRotatedHeader atomic.Value
	var lastNotifiedScope atomic.Value
	type mockDraft struct {
		ID        string `json:"id"`
		Epoch     string `json:"epoch"`
		UpdatedAt string `json:"updated_at"`
		Content   string `json:"-"`
		ScopeJSON string `json:"-"`
	}
	var mockDrafts sync.Map // docID string -> []mockDraft

	sidecar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Collab-Secret") != collabSecret {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		w.Header().Set("X-Baton-Collab", "1")
		if r.URL.Path == "/internal/scope" {
			raw, _ := io.ReadAll(r.Body)
			lastNotifiedScope.Store(string(raw))
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.URL.Path == "/internal/draft" {
			docID := r.URL.Query().Get("id")
			epoch := r.URL.Query().Get("epoch")
			rawList, _ := mockDrafts.Load(docID)
			items, _ := rawList.([]mockDraft)
			if epoch == "" {
				var out []map[string]any
				for _, item := range items {
					entry := map[string]any{
						"id":         item.ID,
						"epoch":      item.Epoch,
						"updated_at": item.UpdatedAt,
					}
					if item.ScopeJSON != "" {
						var scope map[string]any
						_ = json.Unmarshal([]byte(item.ScopeJSON), &scope)
						entry["scope"] = scope
					}
					out = append(out, entry)
				}
				if out == nil {
					out = []map[string]any{}
				}
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				_ = json.NewEncoder(w).Encode(out)
				return
			}
			for _, item := range items {
				if item.ID == epoch || item.Epoch == epoch {
					if item.ScopeJSON != "" {
						w.Header().Set("X-Baton-Draft-Scope", item.ScopeJSON)
					}
					w.Header().Set("Content-Type", "text/plain; charset=utf-8")
					_, _ = io.WriteString(w, item.Content)
					return
				}
			}
			w.WriteHeader(http.StatusNotFound)
			return
		}
		isFlush := r.URL.Path == "/internal/flush"
		isApply := strings.HasPrefix(r.URL.Path, "/internal/apply/")
		if isFlush || isApply {
			strict := r.URL.Query().Get("strict") == "1"
			lastStrictParam.Store(r.URL.Query().Get("strict"))
			if failFlush503.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			// Simulate refused dirty state: non-strict flush returns 204, strict=1 flush/apply returns 503!
			if refusedDirty.Load() {
				if strict {
					w.WriteHeader(http.StatusServiceUnavailable)
				} else {
					w.WriteHeader(http.StatusNoContent)
				}
				return
			}
			docID := r.URL.Query().Get("id")
			if fn, ok := pendingFlush.LoadAndDelete(docID); ok {
				if err := fn.(func() error)(); err != nil {
					http.Error(w, err.Error(), http.StatusServiceUnavailable)
					return
				}
			}
			if isApply {
				opKey := strings.TrimPrefix(r.URL.Path, "/internal/apply/")
				srv := serverRef.Load()
				if fenceBeforeCommit.Load() {
					wsQ := r.URL.Query().Get("workspace")
					settleReq, _ := http.NewRequestWithContext(r.Context(), http.MethodPost,
						fmt.Sprintf("%s/internal/commits/%s/settle?workspace=%s&id=%s", srv.Internal, opKey, wsQ, docID), nil)
					settleReq.Header.Set("X-Collab-Secret", collabSecret)
					settleResp, sErr := http.DefaultClient.Do(settleReq)
					if sErr != nil {
						http.Error(w, sErr.Error(), http.StatusServiceUnavailable)
						return
					}
					_ = settleResp.Body.Close()

					// Late `/internal/commits/{opKey}` MUST now be fenced with 404!
					lateReq, _ := http.NewRequestWithContext(r.Context(), http.MethodPost, srv.Internal+"/internal/commits/"+opKey, nil)
					lateReq.Header.Set("X-Collab-Secret", collabSecret)
					lateResp, lErr := http.DefaultClient.Do(lateReq)
					if lErr != nil {
						http.Error(w, lErr.Error(), http.StatusServiceUnavailable)
						return
					}
					_ = lateResp.Body.Close()
					lastLateCommitStatus.Store(int32(lateResp.StatusCode))
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				if hookFn, ok := commitHook.Load().(func(string)); ok && hookFn != nil {
					hookFn(opKey)
				}
				commitReq, reqErr := http.NewRequestWithContext(r.Context(), http.MethodPost, srv.Internal+"/internal/commits/"+opKey, nil)
				if reqErr != nil {
					http.Error(w, reqErr.Error(), http.StatusServiceUnavailable)
					return
				}
				commitReq.Header.Set("X-Collab-Secret", collabSecret)
				commitResp, doErr := http.DefaultClient.Do(commitReq)
				if doErr != nil {
					http.Error(w, doErr.Error(), http.StatusServiceUnavailable)
					return
				}
				_ = commitResp.Body.Close()
				lastRotatedHeader.Store(commitResp.Header.Get("X-Baton-Epoch-Rotated"))
				if commitResp.StatusCode != http.StatusNoContent && commitResp.StatusCode != http.StatusConflict {
					http.Error(w, "commit unavailable", http.StatusServiceUnavailable)
					return
				}
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(sidecar.Close)

	server := testutil.NewServer(t, testutil.WithConfig(func(cfg *config.Config) {
		cfg.CollabSecret = collabSecret
		cfg.CollabURL = sidecar.URL
	}))
	serverRef.Store(server)

	ownerClient, ownerCSRF := loginClientForEmail(t, server, "owner-collab@example.com")
	ownerID := currentUserID(t, ownerClient, server)
	wsID := createWorkspaceForClient(t, ownerClient, server, ownerCSRF, "Collab Private", "collab-priv")

	aliceClient, aliceCSRF := loginClientForEmail(t, server, "alice-collab@example.com")
	aliceID := currentUserID(t, aliceClient, server)
	testutil.AddWorkspaceMember(t, server.Pool, wsID, aliceID, "member")

	// Alice creates a private doc (revision 1).
	resp, createBody := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/docs/private",
		`{"title":"Live Private Doc","content":"Initial draft"}`, aliceCSRF, wsID)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create private doc = %d %s", resp.StatusCode, createBody)
	}
	var doc struct {
		ID       uuid.UUID `json:"id"`
		Revision int32     `json:"revision"`
	}
	if err := json.Unmarshal([]byte(createBody), &doc); err != nil {
		t.Fatal(err)
	}

	// Mint a real collab ticket for Alice on her private doc (initializes doc_collab_states & epoch).
	resp, ticketBody := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/docs/"+doc.ID.String()+"/collab-ticket", `{}`, aliceCSRF, wsID)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("mint private doc collab ticket = %d %s", resp.StatusCode, ticketBody)
	}
	var grant struct {
		Enabled bool      `json:"enabled"`
		Ticket  string    `json:"ticket"`
		Epoch   uuid.UUID `json:"epoch"`
	}
	if err := json.Unmarshal([]byte(ticketBody), &grant); err != nil || !grant.Enabled {
		t.Fatalf("invalid collab ticket response: err=%v body=%s", err, ticketBody)
	}

	callInternal := func(memberID uuid.UUID, action, payload string) (*http.Response, string) {
		var rdr io.Reader
		if payload != "" {
			rdr = strings.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost,
			server.Internal+"/internal/docs/"+doc.ID.String()+"/"+action, rdr)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Collab-Secret", collabSecret)
		req.Header.Set("X-Workspace-ID", wsID.String())
		req.Header.Set("X-Member-ID", memberID.String())
		if payload != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		return res, string(raw)
	}

	makeSavePayload := func(epoch uuid.UUID, baseRev int32, content string) string {
		acceptedAt := time.Now().Add(-time.Second).UnixMilli()
		return fmt.Sprintf(`{
			"epoch": %q,
			"revision": %d,
			"content": %q,
			"state": "AQID",
			"contributors": [{"type":"member","id":%q}],
			"writers": [],
			"proofs": [{"token":%q,"acceptedAt":%d}]
		}`, epoch, baseRev, content, aliceID, grant.Ticket, acceptedAt)
	}

	// Outsider (workspace owner) MUST be rejected with 404 on internal check, head, recover, AND save!
	for _, action := range []string{"check", "head", "recover"} {
		r, b := callInternal(ownerID, action, "")
		if r.StatusCode != http.StatusNotFound {
			t.Fatalf("outsider internal %s on private doc = %d %s, want 404", action, r.StatusCode, b)
		}
	}
	rOutSave, bOutSave := callInternal(ownerID, "save", makeSavePayload(grant.Epoch, 1, "Outsider injection"))
	if rOutSave.StatusCode != http.StatusNotFound {
		t.Fatalf("outsider internal save on private doc = %d %s, want 404", rOutSave.StatusCode, bOutSave)
	}

	// Creator (Alice) succeeds on internal check, head, and recover!
	for _, action := range []string{"check", "head", "recover"} {
		r, b := callInternal(aliceID, action, "")
		if r.StatusCode != http.StatusOK {
			t.Fatalf("creator internal %s on private doc = %d %s, want 200", action, r.StatusCode, b)
		}
	}

	// When the sidecar returns 503 during /internal/flush:
	// - A solo private doc that has NEVER initialized collab (head.Epoch == uuid.Nil) STILL publishes cleanly (solo mode unaffected).
	// - A live-collaborative private doc (head.Epoch != uuid.Nil) REFUSES visibility change with 503 collab_flush_failed,
	//   keeping its visibility private, its revision unchanged, and its epoch unrotated!
	resp, soloBody := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/docs/private",
		`{"title":"Solo Private Doc","content":"Never joined collab"}`, aliceCSRF, wsID)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create solo private doc = %d %s", resp.StatusCode, soloBody)
	}
	var soloDoc struct {
		ID uuid.UUID `json:"id"`
	}
	_ = json.Unmarshal([]byte(soloBody), &soloDoc)

	failFlush503.Store(true)
	resp, soloPubBody := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/docs/"+soloDoc.ID.String()+"/visibility",
		`{"visibility":"workspace","expected_revision":1}`, aliceCSRF, wsID)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("solo private doc publish while sidecar 503 = %d %s, want 200", resp.StatusCode, soloPubBody)
	}
	resp, failPubBody := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/docs/"+doc.ID.String()+"/visibility",
		`{"visibility":"workspace","expected_revision":1}`, aliceCSRF, wsID)
	if resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(failPubBody, `"collab_flush_failed"`) {
		t.Fatalf("live private doc publish while sidecar 503 = %d %s, want 503 collab_flush_failed", resp.StatusCode, failPubBody)
	}
	if gotStrict, _ := lastStrictParam.Load().(string); gotStrict != "1" {
		t.Fatalf("setDocVisibility flush strict query param = %q, want \"1\"", gotStrict)
	}
	failFlush503.Store(false)

	// Consecutive flush test (GET non-strict followed by POST /visibility strict=1 when refused dirty edits exist):
	refusedDirty.Store(true)
	resp, _ = wsAuthRequest(t, aliceClient, server, http.MethodGet, "/api/docs/"+doc.ID.String(), "", "", wsID)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET doc during refusedDirty = %d, want 200", resp.StatusCode)
	}
	resp, refusedPubBody := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/docs/"+doc.ID.String()+"/visibility",
		`{"visibility":"workspace","expected_revision":1}`, aliceCSRF, wsID)
	if resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(refusedPubBody, `"collab_flush_failed"`) {
		t.Fatalf("publish during refusedDirty strict=1 = %d %s, want 503 collab_flush_failed", resp.StatusCode, refusedPubBody)
	}
	refusedDirty.Store(false)

	pendingFlush.Store(doc.ID.String(), func() error {
		r, b := callInternal(aliceID, "save", makeSavePayload(grant.Epoch, 1, "Live collaborative private notes"))
		if r.StatusCode != http.StatusOK {
			return fmt.Errorf("internal save = %d %s", r.StatusCode, b)
		}
		return nil
	})

	// GET /api/docs/{id} triggers flushVisible -> sidecar saves rev 2 -> returns latest content & revision 2!
	resp, flushedBody := wsAuthRequest(t, aliceClient, server, http.MethodGet, "/api/docs/"+doc.ID.String(), "", "", wsID)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET private doc with live flush = %d %s", resp.StatusCode, flushedBody)
	}
	var flushedDoc struct {
		Revision int32  `json:"revision"`
		Content  string `json:"content"`
	}
	_ = json.Unmarshal([]byte(flushedBody), &flushedDoc)
	if flushedDoc.Revision != 2 || flushedDoc.Content != "Live collaborative private notes" {
		t.Fatalf("after live flush got rev=%d content=%q, want rev=2", flushedDoc.Revision, flushedDoc.Content)
	}

	// If an in-room edit is flushed inside sealAndApply right before SetVisibility runs
	// (advancing rev 2 -> 3 while the caller still passed expected_revision: 2), SetVisibility returns 409 revision_conflict
	// WITHOUT rotating epoch, and then publishing with expected_revision: 3 commits rev 4 atomically!
	pendingFlush.Store(doc.ID.String(), func() error {
		r, b := callInternal(aliceID, "save", makeSavePayload(grant.Epoch, 2, "Live collaborative private notes v2"))
		if r.StatusCode != http.StatusOK {
			return fmt.Errorf("internal save during sealAndApply = %d %s", r.StatusCode, b)
		}
		return nil
	})
	resp, racePubBody := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/docs/"+doc.ID.String()+"/visibility",
		`{"visibility":"workspace","expected_revision":2}`, aliceCSRF, wsID)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("publish racing in-room flush = %d %s, want 409 revision_conflict", resp.StatusCode, racePubBody)
	}

	// Alice publishes the private doc at expected_revision: 3 -> advances to revision 4 AND rotates epoch!
	resp, pubRespBody := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/docs/"+doc.ID.String()+"/visibility",
		`{"visibility":"workspace","expected_revision":3}`, aliceCSRF, wsID)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("publish live-edited private doc = %d %s", resp.StatusCode, pubRespBody)
	}
	var publishedDoc struct {
		Revision   int32  `json:"revision"`
		Visibility string `json:"visibility"`
		Content    string `json:"content"`
	}
	_ = json.Unmarshal([]byte(pubRespBody), &publishedDoc)
	if publishedDoc.Revision != 4 || publishedDoc.Visibility != "workspace" || publishedDoc.Content != "Live collaborative private notes v2" {
		t.Fatalf("published doc = %+v, want rev=4 workspace with live content v2", publishedDoc)
	}

	// An internal save still carrying the pre-publish epoch ticket MUST now fail with 409 stale_epoch!
	rOldEpoch, oldEpochBody := callInternal(aliceID, "save", makeSavePayload(grant.Epoch, 4, "Stale epoch write"))
	if rOldEpoch.StatusCode != http.StatusConflict || !strings.Contains(oldEpochBody, `"stale_epoch"`) {
		t.Fatalf("save with pre-publish epoch = %d %s, want 409 stale_epoch", rOldEpoch.StatusCode, oldEpochBody)
	}
	if gotRot, _ := lastRotatedHeader.Load().(string); gotRot != "1" {
		t.Fatalf("actual visibility change X-Baton-Epoch-Rotated = %q, want \"1\"", gotRot)
	}

	// Idempotent visibility call (already workspace, same project/folder) keeps epoch unchanged and sets X-Baton-Epoch-Rotated: 0!
	var epochAfterPublish uuid.UUID
	if err := server.Pool.QueryRow(t.Context(), `SELECT epoch FROM doc_collab_states WHERE workspace_id = $1 AND doc_id = $2`, wsID, doc.ID).Scan(&epochAfterPublish); err != nil {
		t.Fatal(err)
	}
	resp, idemBody := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/docs/"+doc.ID.String()+"/visibility",
		`{"visibility":"workspace","expected_revision":4}`, aliceCSRF, wsID)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("idempotent visibility call = %d %s, want 200", resp.StatusCode, idemBody)
	}
	if gotRot, _ := lastRotatedHeader.Load().(string); gotRot != "0" {
		t.Fatalf("idempotent visibility X-Baton-Epoch-Rotated = %q, want \"0\"", gotRot)
	}
	var epochAfterIdempotent uuid.UUID
	if err := server.Pool.QueryRow(t.Context(), `SELECT epoch FROM doc_collab_states WHERE workspace_id = $1 AND doc_id = $2`, wsID, doc.ID).Scan(&epochAfterIdempotent); err != nil {
		t.Fatal(err)
	}
	if epochAfterIdempotent != epochAfterPublish {
		t.Fatalf("idempotent visibility call rotated epoch from %s to %s", epochAfterPublish, epochAfterIdempotent)
	}

	// Registered `/settle` verification (A: fences a registered unstarted callback; B: blocks until an in-flight callback transaction finishes!):
	fenceBeforeCommit.Store(true)
	resp, fencedBody := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/docs/"+doc.ID.String()+"/visibility",
		`{"visibility":"private","expected_revision":4}`, aliceCSRF, wsID)
	fenceBeforeCommit.Store(false)
	if resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(fencedBody, `"collab_flush_failed"`) {
		t.Fatalf("fenced visibility write = %d %s, want 503 collab_flush_failed", resp.StatusCode, fencedBody)
	}
	if gotLate := lastLateCommitStatus.Load(); gotLate != http.StatusNotFound {
		t.Fatalf("late commit after /settle on registered opKey = %d, want 404", gotLate)
	}

	// B: Hold a PostgreSQL row lock on `docs` while `commitLiveWrite` runs `SetVisibilityWithMeta`,
	// verifying `/settle` blocks while the DB transaction is in flight and returns the NEW rotated epoch once released!
	lockTx, err := server.Pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var lockedID uuid.UUID
	if err := lockTx.QueryRow(t.Context(), `SELECT id FROM docs WHERE workspace_id = $1 AND id = $2 FOR UPDATE`, wsID, doc.ID).Scan(&lockedID); err != nil {
		_ = lockTx.Rollback(t.Context())
		t.Fatal(err)
	}
	settleResultCh := make(chan string, 1)
	commitHook.Store(func(opKey string) {
		go func() {
			time.Sleep(40 * time.Millisecond)
			sReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPost,
				fmt.Sprintf("%s/internal/commits/%s/settle?workspace=%s&id=%s", server.Internal, opKey, wsID, doc.ID), nil)
			sReq.Header.Set("X-Collab-Secret", collabSecret)
			doneCh := make(chan string, 1)
			go func() {
				sResp, sErr := http.DefaultClient.Do(sReq)
				if sErr != nil {
					doneCh <- "ERR:" + sErr.Error()
					return
				}
				raw, _ := io.ReadAll(sResp.Body)
				_ = sResp.Body.Close()
				doneCh <- string(raw)
			}()
			// While lockTx still holds the row lock on `docs`, `/settle` MUST remain blocked!
			select {
			case early := <-doneCh:
				settleResultCh <- "RETURNED_EARLY:" + early
				_ = lockTx.Rollback(t.Context())
				return
			case <-time.After(60 * time.Millisecond):
			}
			_ = lockTx.Rollback(t.Context())
			settleResultCh <- <-doneCh
		}()
	})
	resp, reclaimBody := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/docs/"+doc.ID.String()+"/visibility",
		`{"visibility":"private","expected_revision":4}`, aliceCSRF, wsID)
	commitHook.Store((func(string))(nil))
	if resp.StatusCode != http.StatusOK {
		_ = lockTx.Rollback(t.Context())
		t.Fatalf("reclaim after releasing lockTx = %d %s, want 200", resp.StatusCode, reclaimBody)
	}
	settleOut := <-settleResultCh
	var epochAfterReclaim uuid.UUID
	if err := server.Pool.QueryRow(t.Context(), `SELECT epoch FROM doc_collab_states WHERE workspace_id = $1 AND doc_id = $2`, wsID, doc.ID).Scan(&epochAfterReclaim); err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(settleOut, "RETURNED_EARLY:") || !strings.Contains(settleOut, epochAfterReclaim.String()) || epochAfterReclaim == epochAfterPublish {
		t.Fatalf("in-flight /settle result = %s, want new rotated epoch %s (prev %s)", settleOut, epochAfterReclaim, epochAfterPublish)
	}

	// Re-publish back to workspace (revision 5 -> 6) so we can verify project scope notification & draft isolation!
	resp, repubBody := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/docs/"+doc.ID.String()+"/visibility",
		`{"visibility":"workspace","expected_revision":5}`, aliceCSRF, wsID)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("republish doc = %d %s", resp.StatusCode, repubBody)
	}

	// Moving a workspace doc into a private project notifies `/internal/scope` with the new project_id scope!
	resp, projBody := wsAuthRequest(t, ownerClient, server, http.MethodPost, "/api/projects",
		`{"name":"Restricted Ops","visibility":"private"}`, ownerCSRF, wsID)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create private project = %d %s", resp.StatusCode, projBody)
	}
	var privProj struct {
		ID uuid.UUID `json:"id"`
	}
	_ = json.Unmarshal([]byte(projBody), &privProj)

	resp, moveInBody := wsAuthRequest(t, ownerClient, server, http.MethodPatch, "/api/docs/"+doc.ID.String(),
		fmt.Sprintf(`{"expected_revision":6,"project_id":%q}`, privProj.ID), ownerCSRF, wsID)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("move doc into private project = %d %s", resp.StatusCode, moveInBody)
	}
	if gotScope, _ := lastNotifiedScope.Load().(string); !strings.Contains(gotScope, privProj.ID.String()) {
		t.Fatalf("PATCH project_id /internal/scope payload = %s, want project_id %s", gotScope, privProj.ID)
	}
	// Move back out to workspace root (revision 7 -> 8) so Alice can read the doc again, while a draft formed inside `privProj` remains hidden from Alice!
	resp, moveOutBody := wsAuthRequest(t, ownerClient, server, http.MethodPatch, "/api/docs/"+doc.ID.String(),
		`{"expected_revision":7,"project_id":null}`, ownerCSRF, wsID)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("move doc out of private project = %d %s", resp.StatusCode, moveOutBody)
	}

	// Historical private-era AND private-project-era recovery drafts remain isolated from unauthorized viewers!
	privateDraftID := uuid.NewString()
	workspaceDraftID := uuid.NewString()
	privProjDraftID := uuid.NewString()
	mockDrafts.Store(doc.ID.String(), []mockDraft{
		{
			ID:        privateDraftID,
			Epoch:     grant.Epoch.String(),
			UpdatedAt: "2026-12-15T10:00:00Z",
			Content:   "TOP SECRET UNSAVED PRIVATE DRAFT",
			ScopeJSON: fmt.Sprintf(`{"visibility":"private","owner_user_id":%q}`, aliceID),
		},
		{
			ID:        workspaceDraftID,
			Epoch:     epochAfterPublish.String(),
			UpdatedAt: "2026-12-15T10:05:00Z",
			Content:   "Shared workspace crash draft",
			ScopeJSON: `{"visibility":"workspace"}`,
		},
		{
			ID:        privProjDraftID,
			Epoch:     uuid.NewString(),
			UpdatedAt: "2026-12-15T10:06:00Z",
			Content:   "RESTRICTED PROJECT DRAFT",
			ScopeJSON: fmt.Sprintf(`{"visibility":"workspace","project_id":%q}`, privProj.ID),
		},
	})

	// Workspace owner (member of privProj, NOT owner of Alice's private draft) sees workspaceDraftID + privProjDraftID, NEVER privateDraftID!
	resp, ownerListBody := wsAuthRequest(t, ownerClient, server, http.MethodGet, "/api/docs/"+doc.ID.String()+"/recovered-drafts", "", "", wsID)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("owner list recovered drafts on published doc = %d %s", resp.StatusCode, ownerListBody)
	}
	if strings.Contains(ownerListBody, privateDraftID) || !strings.Contains(ownerListBody, workspaceDraftID) || !strings.Contains(ownerListBody, privProjDraftID) || strings.Contains(ownerListBody, "owner_user_id") {
		t.Fatalf("owner draft list unexpected filtering: %s", ownerListBody)
	}
	// Workspace owner fetching privateDraftID directly MUST get 404 with zero private text leaked!
	resp, ownerPrivDraft := wsAuthRequest(t, ownerClient, server, http.MethodGet, "/api/docs/"+doc.ID.String()+"/recovered-drafts/"+privateDraftID, "", "", wsID)
	if resp.StatusCode != http.StatusNotFound || strings.Contains(ownerPrivDraft, "TOP SECRET") {
		t.Fatalf("owner direct fetch of private-era recovery draft = %d %s, want 404", resp.StatusCode, ownerPrivDraft)
	}
	// Workspace owner fetching workspaceDraftID succeeds!
	resp, ownerWsDraft := wsAuthRequest(t, ownerClient, server, http.MethodGet, "/api/docs/"+doc.ID.String()+"/recovered-drafts/"+workspaceDraftID, "", "", wsID)
	if resp.StatusCode != http.StatusOK || ownerWsDraft != "Shared workspace crash draft" {
		t.Fatalf("owner direct fetch of workspace-era draft = %d %q", resp.StatusCode, ownerWsDraft)
	}
	// Alice (NOT a member of privProj!) sees privateDraftID + workspaceDraftID, NEVER privProjDraftID, and gets 404 on privProjDraftID!
	resp, aliceListBody := wsAuthRequest(t, aliceClient, server, http.MethodGet, "/api/docs/"+doc.ID.String()+"/recovered-drafts", "", "", wsID)
	if resp.StatusCode != http.StatusOK || !strings.Contains(aliceListBody, privateDraftID) || !strings.Contains(aliceListBody, workspaceDraftID) || strings.Contains(aliceListBody, privProjDraftID) {
		t.Fatalf("creator Alice list recovered drafts = %d %s, want own private + workspace without privProj", resp.StatusCode, aliceListBody)
	}
	resp, aliceProjDraft := wsAuthRequest(t, aliceClient, server, http.MethodGet, "/api/docs/"+doc.ID.String()+"/recovered-drafts/"+privProjDraftID, "", "", wsID)
	if resp.StatusCode != http.StatusNotFound || strings.Contains(aliceProjDraft, "RESTRICTED PROJECT") {
		t.Fatalf("Alice direct fetch of private-project-era draft = %d %s, want 404", resp.StatusCode, aliceProjDraft)
	}
	resp, alicePrivDraft := wsAuthRequest(t, aliceClient, server, http.MethodGet, "/api/docs/"+doc.ID.String()+"/recovered-drafts/"+privateDraftID, "", "", wsID)
	if resp.StatusCode != http.StatusOK || alicePrivDraft != "TOP SECRET UNSAVED PRIVATE DRAFT" {
		t.Fatalf("creator Alice fetch own private-era draft = %d %q", resp.StatusCode, alicePrivDraft)
	}
}

func TestTier1ConcurrentDatabaseLockOrderNoDeadlock(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)

	ownerClient, ownerCSRF := loginClientForEmail(t, server, "owner-lockstress@example.com")
	wsID := createWorkspaceForClient(t, ownerClient, server, ownerCSRF, "Lock Stress", "lock-stress")

	aliceClient, aliceCSRF := loginClientForEmail(t, server, "alice-lockstress@example.com")
	aliceID := currentUserID(t, aliceClient, server)
	testutil.AddWorkspaceMember(t, server.Pool, wsID, aliceID, "member")

	resp, docBody := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/docs/private",
		`{"title":"Concurrent Stress Doc","content":"Line 1\nLine 2"}`, aliceCSRF, wsID)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create private doc = %d %s", resp.StatusCode, docBody)
	}
	var doc struct {
		ID uuid.UUID `json:"id"`
	}
	_ = json.Unmarshal([]byte(docBody), &doc)

	resp, issueBody := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/issues",
		fmt.Sprintf(`{"title":"Stress Issue","assignee_type":"member","assignee_id":%q}`, aliceID), aliceCSRF, wsID)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create issue = %d %s", resp.StatusCode, issueBody)
	}
	var issue struct {
		ID uuid.UUID `json:"id"`
	}
	_ = json.Unmarshal([]byte(issueBody), &issue)

	var serverErrCount atomic.Int32
	var visibilityOK, patchOK, commentOK, snoozeOK, unsnoozeOK, cliOK atomic.Int32
	doReq := func(client *http.Client, method, path, payload, csrf string, workspaceID uuid.UUID) (int, string, error) {
		var bodyReader io.Reader
		if payload != "" {
			bodyReader = strings.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(t.Context(), method, server.URL+path, bodyReader)
		if err != nil {
			return 0, "", err
		}
		if payload != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if csrf != "" {
			req.Header.Set("X-CSRF-Token", csrf)
		}
		if workspaceID != uuid.Nil {
			req.Header.Set("X-Workspace-ID", workspaceID.String())
		}
		resp, err := client.Do(req)
		if err != nil {
			return 0, "", err
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			return 0, "", err
		}
		return resp.StatusCode, string(raw), nil
	}

	var wg sync.WaitGroup
	// Concurrent visibility toggles, doc edits, doc comments, issue snooze/unsnooze, and full CLI remote login pairing
	// (create -> approve -> exchange) under testutil lockorder enforcement!
	for worker := range 5 {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for step := range 8 {
				switch w {
				case 0:
					target := "workspace"
					if step%2 == 1 {
						target = "private"
					}
					for range 4 {
						gCode, gBody, err := doReq(aliceClient, http.MethodGet, "/api/docs/"+doc.ID.String(), "", "", wsID)
						if err != nil || gCode != http.StatusOK {
							t.Errorf("GET doc before visibility: code=%d err=%v body=%s", gCode, err, gBody)
							serverErrCount.Add(1)
							break
						}
						var cur struct {
							Revision int32 `json:"revision"`
						}
						_ = json.Unmarshal([]byte(gBody), &cur)
						code, b, err := doReq(aliceClient, http.MethodPost, "/api/docs/"+doc.ID.String()+"/visibility",
							fmt.Sprintf(`{"visibility":%q,"expected_revision":%d}`, target, cur.Revision), aliceCSRF, wsID)
						if err != nil {
							t.Errorf("visibility err: %v", err)
							serverErrCount.Add(1)
							break
						}
						if code == http.StatusOK {
							visibilityOK.Add(1)
							break
						}
						if code != http.StatusConflict {
							t.Errorf("unexpected visibility status: %d %s", code, b)
							serverErrCount.Add(1)
							break
						}
					}
				case 1:
					for range 4 {
						gCode, gBody, err := doReq(aliceClient, http.MethodGet, "/api/docs/"+doc.ID.String(), "", "", wsID)
						if err != nil || gCode != http.StatusOK {
							t.Errorf("GET doc before patch: code=%d err=%v body=%s", gCode, err, gBody)
							serverErrCount.Add(1)
							break
						}
						var cur struct {
							Revision int32 `json:"revision"`
						}
						_ = json.Unmarshal([]byte(gBody), &cur)
						code, b, err := doReq(aliceClient, http.MethodPatch, "/api/docs/"+doc.ID.String(),
							fmt.Sprintf(`{"expected_revision":%d,"content":"Edit %d"}`, cur.Revision, step), aliceCSRF, wsID)
						if err != nil {
							t.Errorf("patch doc err: %v", err)
							serverErrCount.Add(1)
							break
						}
						if code == http.StatusOK {
							patchOK.Add(1)
							break
						}
						if code != http.StatusConflict {
							t.Errorf("unexpected patch doc status: %d %s", code, b)
							serverErrCount.Add(1)
							break
						}
					}
				case 2:
					code, b, err := doReq(aliceClient, http.MethodPost, "/api/docs/"+doc.ID.String()+"/comments",
						fmt.Sprintf(`{"body":"Concurrent comment %d"}`, step), aliceCSRF, wsID)
					if err != nil || code != http.StatusCreated {
						t.Errorf("doc comment failed: code=%d err=%v body=%s", code, err, b)
						serverErrCount.Add(1)
						continue
					}
					commentOK.Add(1)
				case 3:
					if step%2 == 0 {
						until := time.Now().UTC().Add(2 * time.Hour).Format(time.RFC3339)
						code, b, err := doReq(aliceClient, http.MethodPost, "/api/issues/"+issue.ID.String()+"/snooze",
							fmt.Sprintf(`{"until":%q}`, until), aliceCSRF, wsID)
						if err != nil || code != http.StatusOK {
							t.Errorf("snooze failed: code=%d err=%v body=%s", code, err, b)
							serverErrCount.Add(1)
							continue
						}
						snoozeOK.Add(1)
					} else {
						code, b, err := doReq(aliceClient, http.MethodPost, "/api/issues/"+issue.ID.String()+"/unsnooze", `{}`, aliceCSRF, wsID)
						if err != nil || code != http.StatusOK {
							t.Errorf("unsnooze failed: code=%d err=%v body=%s", code, err, b)
							serverErrCount.Add(1)
							continue
						}
						unsnoozeOK.Add(1)
					}
				case 4:
					cCode, cBody, err := doReq(http.DefaultClient, http.MethodPost, "/api/auth/cli-remote", `{"device_name":"stress-box"}`, "", uuid.Nil)
					if err != nil || cCode != http.StatusCreated {
						t.Errorf("cli-remote create failed: code=%d err=%v body=%s", cCode, err, cBody)
						serverErrCount.Add(1)
						continue
					}
					var created struct {
						Code       string `json:"code"`
						PollSecret string `json:"poll_secret"`
					}
					if err := json.Unmarshal([]byte(cBody), &created); err != nil {
						t.Errorf("cli-remote unmarshal err: %v", err)
						serverErrCount.Add(1)
						continue
					}
					aCode, aBody, err := doReq(aliceClient, http.MethodPost, "/api/auth/cli-remote/"+created.Code+"/approve", `{}`, aliceCSRF, uuid.Nil)
					if err != nil || aCode != http.StatusOK {
						t.Errorf("cli-remote approve failed: code=%d err=%v body=%s", aCode, err, aBody)
						serverErrCount.Add(1)
						continue
					}
					eCode, eBody, err := doReq(http.DefaultClient, http.MethodPost, "/api/auth/cli-remote/exchange",
						fmt.Sprintf(`{"code":%q,"poll_secret":%q}`, created.Code, created.PollSecret), "", uuid.Nil)
					if err != nil || eCode != http.StatusOK {
						t.Errorf("cli-remote exchange failed: code=%d err=%v body=%s", eCode, err, eBody)
						serverErrCount.Add(1)
						continue
					}
					cliOK.Add(1)
				}
			}
		}(worker)
	}
	wg.Wait()
	if serverErrCount.Load() != 0 {
		t.Fatalf("concurrent lock-order stress produced %d errors", serverErrCount.Load())
	}
	if visibilityOK.Load() == 0 || patchOK.Load() == 0 || commentOK.Load() == 0 || snoozeOK.Load() == 0 || unsnoozeOK.Load() == 0 || cliOK.Load() == 0 {
		t.Fatalf("expected all concurrent paths to execute successfully: visibility=%d patch=%d comment=%d snooze=%d unsnooze=%d cli=%d",
			visibilityOK.Load(), patchOK.Load(), commentOK.Load(), snoozeOK.Load(), unsnoozeOK.Load(), cliOK.Load())
	}
}

func TestProjectDeleteAdvancesDocScopeRevisionAndReminderReuseOrder(t *testing.T) {
	t.Parallel()
	collabSecret := "tier1-project-delete-collab-secret-at-least-32-bytes"
	var scopeNotifies, preDeleteFlushes atomic.Int32
	var archivedDraftMu sync.Mutex
	var archivedDraftEpoch string
	var archivedDraftScope *service.CollabDraftScope
	var archivedDraftContributors []string
	const archivedDraftContent = "alice unsaved edit before project delete"

	mockSidecar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Baton-Collab", "1")
		switch r.URL.Path {
		case "/internal/scope":
			scopeNotifies.Add(1)
			w.WriteHeader(http.StatusNoContent)
			return
		case "/internal/flush":
			preDeleteFlushes.Add(1)
			w.WriteHeader(http.StatusNoContent)
			return
		case "/internal/draft":
			archivedDraftMu.Lock()
			ep := archivedDraftEpoch
			sc := archivedDraftScope
			contribs := append([]string(nil), archivedDraftContributors...)
			archivedDraftMu.Unlock()
			if ep == "" {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, "[]")
				return
			}
			reqEpoch := r.URL.Query().Get("epoch")
			if reqEpoch == "" {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode([]map[string]any{{
					"id":           ep,
					"epoch":        ep,
					"updated_at":   "2026-12-15T12:00:00Z",
					"scope":        sc,
					"contributors": contribs,
				}})
				return
			}
			if reqEpoch != ep {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if sc != nil {
				rawScope, _ := json.Marshal(sc)
				w.Header().Set("X-Baton-Draft-Scope", string(rawScope))
			}
			if len(contribs) > 0 {
				rawContribs, _ := json.Marshal(contribs)
				w.Header().Set("X-Baton-Draft-Contributors", string(rawContribs))
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = io.WriteString(w, archivedDraftContent)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer mockSidecar.Close()

	server := testutil.NewServer(t, testutil.WithConfig(func(cfg *config.Config) {
		cfg.CollabURL = mockSidecar.URL
		cfg.CollabSecret = collabSecret
	}))

	ownerClient, ownerCSRF := loginClientForEmail(t, server, "owner-projdel@example.com")
	aliceClient, aliceCSRF := loginClientForEmail(t, server, "alice-projdel@example.com")
	bobClient, bobCSRF := loginClientForEmail(t, server, "bob-projdel@example.com")
	wsID := createWorkspaceForClient(t, ownerClient, server, ownerCSRF, "ProjDeleteScope", "proj-delete-scope")
	ownerID := currentUserID(t, ownerClient, server)
	aliceID := currentUserID(t, aliceClient, server)
	bobID := currentUserID(t, bobClient, server)
	testutil.AddWorkspaceMember(t, server.Pool, wsID, aliceID, service.RoleMember)
	testutil.AddWorkspaceMember(t, server.Pool, wsID, bobID, service.RoleMember)
	_ = bobCSRF

	// 1. Create a private project, add Alice as a project member (Bob stays an outsider!), and create a doc inside it (revision 1).
	resp, projBody := wsAuthRequest(t, ownerClient, server, http.MethodPost, "/api/projects",
		`{"name":"Ephemeral Restricted","visibility":"private"}`, ownerCSRF, wsID)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create project = %d %s", resp.StatusCode, projBody)
	}
	var proj struct {
		ID uuid.UUID `json:"id"`
	}
	if err := json.Unmarshal([]byte(projBody), &proj); err != nil {
		t.Fatal(err)
	}
	resp, addMemBody := wsAuthRequest(t, ownerClient, server, http.MethodPost, "/api/projects/"+proj.ID.String()+"/members",
		fmt.Sprintf(`{"user_id":%q,"role":"member"}`, aliceID), ownerCSRF, wsID)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("add alice to project = %d %s", resp.StatusCode, addMemBody)
	}

	resp, docBody := wsAuthRequest(t, ownerClient, server, http.MethodPost, "/api/docs",
		fmt.Sprintf(`{"title":"Scoped Doc","content":"project baseline","project_id":%q}`, proj.ID), ownerCSRF, wsID)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create project doc = %d %s", resp.StatusCode, docBody)
	}
	var createdDoc struct {
		ID       uuid.UUID `json:"id"`
		Revision int32     `json:"revision"`
	}
	if err := json.Unmarshal([]byte(docBody), &createdDoc); err != nil {
		t.Fatal(err)
	}
	if createdDoc.Revision != 1 {
		t.Fatalf("initial revision = %d, want 1", createdDoc.Revision)
	}

	// Mint pre-delete collaborative ticket (`scope.project_id == proj.ID`).
	resp, preTicketBody := wsAuthRequest(t, ownerClient, server, http.MethodPost, "/api/docs/"+createdDoc.ID.String()+"/collab-ticket", `{}`, ownerCSRF, wsID)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("pre-delete collab-ticket = %d %s", resp.StatusCode, preTicketBody)
	}
	var preTicket struct {
		Epoch  uuid.UUID                `json:"epoch"`
		Ticket string                   `json:"ticket"`
		Scope  service.CollabDraftScope `json:"scope"`
	}
	if err := json.Unmarshal([]byte(preTicketBody), &preTicket); err != nil {
		t.Fatal(err)
	}
	if preTicket.Scope.ProjectID == nil || *preTicket.Scope.ProjectID != proj.ID {
		t.Fatalf("expected pre-delete ticket scope to carry project_id=%s, got %+v", proj.ID, preTicket.Scope)
	}

	// 2. Simulate an unsaved collaborative edit typed by Alice (non-creator project member) in the debounce window
	// right as the private project is deleted (acknowledging 1 retained doc).
	flushesBeforeDelete := preDeleteFlushes.Load()
	archivedDraftMu.Lock()
	archivedDraftEpoch = preTicket.Epoch.String()
	copiedScope := preTicket.Scope
	archivedDraftScope = &copiedScope
	archivedDraftContributors = []string{aliceID.String()}
	archivedDraftMu.Unlock()

	resp, delBody := wsAuthRequest(t, ownerClient, server, http.MethodDelete,
		"/api/projects/"+proj.ID.String()+"?acknowledge_public_tasks=0&acknowledge_public_docs=1",
		"", ownerCSRF, wsID)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete project = %d %s, want 204", resp.StatusCode, delBody)
	}
	if preDeleteFlushes.Load() <= flushesBeforeDelete {
		t.Fatalf("expected deleteProject to pre-flush active collaborative project docs before deleting")
	}

	// 2b. Verify in-app draft recovery after physical project deletion!
	// - Non-creator contributor Alice CAN list & fetch her archived draft (`scope` and `contributors` stripped from public JSON)!
	// - Doc creator Owner CAN ALSO list & fetch the archived draft!
	// - Workspace outsider Bob (who CAN now read the committed detached doc, but neither created the doc nor contributed
	//   to the project-era draft) gets `[]` on list and `404` on fetch!
	resp, aliceDraftList := wsAuthRequest(t, aliceClient, server, http.MethodGet, "/api/docs/"+createdDoc.ID.String()+"/recovered-drafts", "", "", wsID)
	if resp.StatusCode != http.StatusOK || !strings.Contains(aliceDraftList, preTicket.Epoch.String()) || strings.Contains(aliceDraftList, "contributors") || strings.Contains(aliceDraftList, "scope") {
		t.Fatalf("contributor Alice GET /recovered-drafts = %d %s", resp.StatusCode, aliceDraftList)
	}
	resp, aliceDraftContent := wsAuthRequest(t, aliceClient, server, http.MethodGet, "/api/docs/"+createdDoc.ID.String()+"/recovered-drafts/"+preTicket.Epoch.String(), "", "", wsID)
	if resp.StatusCode != http.StatusOK || aliceDraftContent != archivedDraftContent {
		t.Fatalf("contributor Alice GET /recovered-drafts/{epoch} = %d %q, want 200 %q", resp.StatusCode, aliceDraftContent, archivedDraftContent)
	}

	resp, ownerDraftContent := wsAuthRequest(t, ownerClient, server, http.MethodGet, "/api/docs/"+createdDoc.ID.String()+"/recovered-drafts/"+preTicket.Epoch.String(), "", "", wsID)
	if resp.StatusCode != http.StatusOK || ownerDraftContent != archivedDraftContent {
		t.Fatalf("creator Owner GET /recovered-drafts/{epoch} = %d %q, want 200", resp.StatusCode, ownerDraftContent)
	}

	resp, bobDocRead := wsAuthRequest(t, bobClient, server, http.MethodGet, "/api/docs/"+createdDoc.ID.String(), "", "", wsID)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("outsider Bob GET committed detached doc = %d %s, want 200", resp.StatusCode, bobDocRead)
	}
	resp, bobDraftList := wsAuthRequest(t, bobClient, server, http.MethodGet, "/api/docs/"+createdDoc.ID.String()+"/recovered-drafts", "", "", wsID)
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(bobDraftList) != "[]" {
		t.Fatalf("outsider Bob GET /recovered-drafts = %d %s, want 200 []", resp.StatusCode, bobDraftList)
	}
	resp, bobDraftFetch := wsAuthRequest(t, bobClient, server, http.MethodGet, "/api/docs/"+createdDoc.ID.String()+"/recovered-drafts/"+preTicket.Epoch.String(), "", "", wsID)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("outsider Bob GET /recovered-drafts/{epoch} = %d %s, want 404", resp.StatusCode, bobDraftFetch)
	}

	// 3. Verify `docs.revision` and `scope_changed_revision` advanced to 2 with a contiguous `doc_revisions` row!
	resp, afterDocBody := wsAuthRequest(t, ownerClient, server, http.MethodGet, "/api/docs/"+createdDoc.ID.String(), "", "", wsID)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET doc after project delete = %d %s", resp.StatusCode, afterDocBody)
	}
	var afterDoc struct {
		Revision  int32      `json:"revision"`
		ProjectID *uuid.UUID `json:"project_id"`
	}
	if err := json.Unmarshal([]byte(afterDocBody), &afterDoc); err != nil {
		t.Fatal(err)
	}
	if afterDoc.Revision != 2 || afterDoc.ProjectID != nil {
		t.Fatalf("after project delete: revision=%d project_id=%v, want revision=2 project_id=nil", afterDoc.Revision, afterDoc.ProjectID)
	}
	resp, rev2Body := wsAuthRequest(t, ownerClient, server, http.MethodGet, "/api/docs/"+createdDoc.ID.String()+"/revisions/2", "", "", wsID)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /revisions/2 after project delete = %d %s, want 200", resp.StatusCode, rev2Body)
	}

	// 4. Scenario A (REST save): stale solo draft formed at revision 1 MUST NOT auto-merge across project deletion (409)!
	resp, stalePatchBody := wsAuthRequest(t, ownerClient, server, http.MethodPatch, "/api/docs/"+createdDoc.ID.String(),
		`{"expected_revision":1,"content":"stale project secret"}`, ownerCSRF, wsID)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("stale solo PATCH across project delete = %d %s, want 409", resp.StatusCode, stalePatchBody)
	}

	// 5. Scenario B (Offline recovery & sidecar `/save`): `/recover` reports `revision: 2`, `scope_changed_revision: 2`,
	// cleared `scope.project_id`, and `/save` with the pre-delete project proof ticket is rejected with `409 stale_epoch`!
	recReq, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.Internal+"/internal/docs/"+createdDoc.ID.String()+"/recover", nil)
	if err != nil {
		t.Fatal(err)
	}
	recReq.Header.Set("X-Collab-Secret", collabSecret)
	recReq.Header.Set("X-Workspace-ID", wsID.String())
	recReq.Header.Set("X-Member-ID", ownerID.String())
	recRes, err := http.DefaultClient.Do(recReq)
	if err != nil {
		t.Fatal(err)
	}
	recRaw, _ := io.ReadAll(recRes.Body)
	_ = recRes.Body.Close()
	if recRes.StatusCode != http.StatusOK {
		t.Fatalf("internal /recover = %d %s", recRes.StatusCode, string(recRaw))
	}
	var snap service.CollabSnapshot
	if err := json.Unmarshal(recRaw, &snap); err != nil {
		t.Fatal(err)
	}
	if snap.Revision != 2 || snap.ScopeChangedRevision != 2 || snap.Scope.ProjectID != nil {
		t.Fatalf("unexpected /recover snapshot after project delete: %+v", snap)
	}

	savePayload, _ := json.Marshal(map[string]any{
		"epoch":        preTicket.Epoch,
		"revision":     2,
		"content":      "leaked from pre-delete project ticket",
		"state":        []byte("non-empty-yjs-state"),
		"contributors": []map[string]any{{"type": "member", "id": ownerID}},
		"proofs": []map[string]any{
			{"token": preTicket.Ticket, "acceptedAt": time.Now().Add(-time.Second).UnixMilli()},
		},
	})
	saveReq, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.Internal+"/internal/docs/"+createdDoc.ID.String()+"/save", bytes.NewReader(savePayload))
	if err != nil {
		t.Fatal(err)
	}
	saveReq.Header.Set("Content-Type", "application/json")
	saveReq.Header.Set("X-Collab-Secret", collabSecret)
	saveReq.Header.Set("X-Workspace-ID", wsID.String())
	saveReq.Header.Set("X-Member-ID", ownerID.String())
	saveRes, err := http.DefaultClient.Do(saveReq)
	if err != nil {
		t.Fatal(err)
	}
	saveRaw, _ := io.ReadAll(saveRes.Body)
	_ = saveRes.Body.Close()
	if saveRes.StatusCode != http.StatusConflict || !strings.Contains(string(saveRaw), "stale_epoch") {
		t.Fatalf("internal /save with pre-delete project ticket = %d %s, want 409 stale_epoch", saveRes.StatusCode, string(saveRaw))
	}

	// 6. Scenario C (Online ticket renewal & un-scoped legacy draft creator gate):
	// Renewed collab-ticket carries the cleared workspace-root scope, while non-creator Alice cannot authorize a `nil`-scope legacy recovery draft!
	resp, postTicketBody := wsAuthRequest(t, ownerClient, server, http.MethodPost, "/api/docs/"+createdDoc.ID.String()+"/collab-ticket", `{}`, ownerCSRF, wsID)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("post-delete collab-ticket = %d %s", resp.StatusCode, postTicketBody)
	}
	var postTicket struct {
		Epoch uuid.UUID                `json:"epoch"`
		Scope service.CollabDraftScope `json:"scope"`
	}
	if err := json.Unmarshal([]byte(postTicketBody), &postTicket); err != nil {
		t.Fatal(err)
	}
	if postTicket.Epoch != preTicket.Epoch || postTicket.Scope.ProjectID != nil {
		t.Fatalf("expected online renewal on same epoch with nil project_id, got %+v", postTicket)
	}

	aliceViewerCtx := service.WithViewer(service.WithMemberActor(t.Context(), aliceID), aliceID, service.RoleMember)
	allowed, err := service.NewDocService(server.Pool, db.New(server.Pool), nil, nil, time.Now).
		AuthorizeRecoveredDrafts(aliceViewerCtx, wsID, createdDoc.ID, []*service.CollabDraftScope{nil})
	if err != nil {
		t.Fatalf("AuthorizeRecoveredDrafts err: %v", err)
	}
	if len(allowed) != 1 || allowed[0] {
		t.Fatalf("non-creator Alice must NOT be authorized for un-scoped legacy recovery draft, got %v", allowed)
	}

	// Still-existing private project guard: if a private project STILL EXISTS and Alice is NOT a member of it,
	// being listed in `Contributors` MUST NOT bypass the live project's ACL!
	resp, aliveProjBody := wsAuthRequest(t, ownerClient, server, http.MethodPost, "/api/projects",
		`{"name":"Still Existing Private","visibility":"private"}`, ownerCSRF, wsID)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create alive private project = %d %s", resp.StatusCode, aliveProjBody)
	}
	var aliveProj struct {
		ID uuid.UUID `json:"id"`
	}
	_ = json.Unmarshal([]byte(aliveProjBody), &aliveProj)
	aliveScope := service.CollabDraftScope{
		Visibility:  service.DocVisibilityWorkspace,
		OwnerUserID: &ownerID,
		ProjectID:   &aliveProj.ID,
	}
	allowedAlive, err := service.NewDocService(server.Pool, db.New(server.Pool), nil, nil, time.Now).
		AuthorizeRecoveredDraftEntries(aliceViewerCtx, wsID, createdDoc.ID, []service.RecoveredDraftAuthEntry{{
			Scope:        &aliveScope,
			Contributors: []uuid.UUID{aliceID},
		}})
	if err != nil {
		t.Fatalf("AuthorizeRecoveredDraftEntries alive project err: %v", err)
	}
	if len(allowedAlive) != 1 || allowedAlive[0] {
		t.Fatalf("member excluded from a STILL-EXISTING private project must NOT recover its draft: got %v", allowedAlive)
	}

	// Historical contributor is a Guest (`guestClient`), original project `proj` was physically deleted,
	// and the retained document is subsequently moved into another project (`guestAccessibleProj`) where the Guest IS a member!
	// Even though the Guest can read the document in `guestAccessibleProj` and is in `archivedDraftContributors`,
	// deleted-project draft recovery MUST reject guests (`[]` on list and `404` on single-draft fetch)!
	guestClient, guestCSRF := loginClientForEmail(t, server, "guest-projdel@example.com")
	_ = guestCSRF
	guestID := currentUserID(t, guestClient, server)
	testutil.AddWorkspaceMember(t, server.Pool, wsID, guestID, service.RoleGuest)

	resp, guestProjBody := wsAuthRequest(t, ownerClient, server, http.MethodPost, "/api/projects",
		`{"name":"Guest Accessible Destination","visibility":"private"}`, ownerCSRF, wsID)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create guest destination project = %d %s", resp.StatusCode, guestProjBody)
	}
	var guestProj struct {
		ID uuid.UUID `json:"id"`
	}
	if err := json.Unmarshal([]byte(guestProjBody), &guestProj); err != nil {
		t.Fatal(err)
	}
	resp, addGuestBody := wsAuthRequest(t, ownerClient, server, http.MethodPost, "/api/projects/"+guestProj.ID.String()+"/members",
		fmt.Sprintf(`{"user_id":%q,"role":"member"}`, guestID), ownerCSRF, wsID)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("add guest to destination project = %d %s", resp.StatusCode, addGuestBody)
	}

	archivedDraftMu.Lock()
	archivedDraftContributors = []string{aliceID.String(), guestID.String()}
	archivedDraftMu.Unlock()

	resp, moveToGuestProjBody := wsAuthRequest(t, ownerClient, server, http.MethodPatch, "/api/docs/"+createdDoc.ID.String(),
		fmt.Sprintf(`{"expected_revision":2,"project_id":%q}`, guestProj.ID), ownerCSRF, wsID)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("move detached doc into guest destination project = %d %s", resp.StatusCode, moveToGuestProjBody)
	}

	// Guest CAN read the document in `guestProj`, proving `visibleDoc` passes:
	resp, guestDocRead := wsAuthRequest(t, guestClient, server, http.MethodGet, "/api/docs/"+createdDoc.ID.String(), "", "", wsID)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("guest GET doc in guestProj = %d %s, want 200", resp.StatusCode, guestDocRead)
	}
	// Guest MUST NOT recover the archived draft from the deleted project (`200 []` on list, `404` on single draft):
	resp, guestDraftList := wsAuthRequest(t, guestClient, server, http.MethodGet, "/api/docs/"+createdDoc.ID.String()+"/recovered-drafts", "", "", wsID)
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(guestDraftList) != "[]" {
		t.Fatalf("guest GET /recovered-drafts = %d %s, want 200 []", resp.StatusCode, guestDraftList)
	}
	resp, guestDraftFetch := wsAuthRequest(t, guestClient, server, http.MethodGet, "/api/docs/"+createdDoc.ID.String()+"/recovered-drafts/"+preTicket.Epoch.String(), "", "", wsID)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("guest GET /recovered-drafts/{epoch} = %d %s, want 404", resp.StatusCode, guestDraftFetch)
	}
	// Also assert service-level `AuthorizeRecoveredDraftEntries` explicitly denies the guest viewer (`[false]`):
	guestViewerCtx := service.WithViewer(service.WithMemberActor(t.Context(), guestID), guestID, service.RoleGuest)
	allowedGuest, err := service.NewDocService(server.Pool, db.New(server.Pool), nil, nil, time.Now).
		AuthorizeRecoveredDraftEntries(guestViewerCtx, wsID, createdDoc.ID, []service.RecoveredDraftAuthEntry{{
			Scope:        archivedDraftScope,
			Contributors: []uuid.UUID{guestID},
		}})
	if err != nil {
		t.Fatalf("AuthorizeRecoveredDraftEntries guest err: %v", err)
	}
	if len(allowedGuest) != 1 || allowedGuest[0] {
		t.Fatalf("guest historical contributor must NOT recover deleted-project draft: got %v", allowedGuest)
	}

	// 7. Verify `ReuseArchivedIssueReminder` reuses the MOST RECENTLY archived `issue_reminder`!
	resp, issueBody := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/issues",
		`{"title":"Reminder Reuse Order"}`, aliceCSRF, wsID)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create issue = %d %s", resp.StatusCode, issueBody)
	}
	var remIssue struct {
		ID uuid.UUID `json:"id"`
	}
	_ = json.Unmarshal([]byte(issueBody), &remIssue)

	q := db.New(server.Pool)
	t0 := time.Now().UTC().Truncate(time.Second)
	older, err := q.CreateSnoozedIssueReminder(t.Context(), db.CreateSnoozedIssueReminderParams{
		WorkspaceID: wsID, UserID: aliceID, IssueID: pgconv.UUID(remIssue.ID),
		Title: "Older Reminder", Until: pgconv.Timestamptz(t0.Add(time.Hour)), Now: t0.Add(-2 * time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	newer, err := q.CreateSnoozedIssueReminder(t.Context(), db.CreateSnoozedIssueReminderParams{
		WorkspaceID: wsID, UserID: aliceID, IssueID: pgconv.UUID(remIssue.ID),
		Title: "Newer Reminder", Until: pgconv.Timestamptz(t0.Add(time.Hour)), Now: t0.Add(-time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = server.Pool.Exec(t.Context(),
		`UPDATE inbox_items SET archived_at = $1, snoozed_until = NULL WHERE id = $2`,
		t0.Add(-30*time.Minute), older.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = server.Pool.Exec(t.Context(),
		`UPDATE inbox_items SET archived_at = $1, snoozed_until = NULL WHERE id = $2`,
		t0.Add(-5*time.Minute), newer.ID)
	if err != nil {
		t.Fatal(err)
	}

	snoozeUntil := t0.Add(4 * time.Hour).Format(time.RFC3339)
	resp, snoozeBody := wsAuthRequest(t, aliceClient, server, http.MethodPost, "/api/issues/"+remIssue.ID.String()+"/snooze",
		fmt.Sprintf(`{"until":%q}`, snoozeUntil), aliceCSRF, wsID)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("snooze issue = %d %s", resp.StatusCode, snoozeBody)
	}

	var olderArchived, newerArchived *time.Time
	if err := server.Pool.QueryRow(t.Context(), `SELECT archived_at FROM inbox_items WHERE id = $1`, older.ID).Scan(&olderArchived); err != nil {
		t.Fatal(err)
	}
	if err := server.Pool.QueryRow(t.Context(), `SELECT archived_at FROM inbox_items WHERE id = $1`, newer.ID).Scan(&newerArchived); err != nil {
		t.Fatal(err)
	}
	if olderArchived == nil || newerArchived != nil {
		t.Fatalf("expected newer archived reminder (%s) to be unarchived/reused and older (%s) to remain archived: older=%v newer=%v",
			newer.ID, older.ID, olderArchived, newerArchived)
	}
}
