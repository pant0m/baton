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

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
)

const createWorkspaceJSON = `{"name":"Acme Inc","slug":"acme-inc"}`

func assertCreateWorkspaceError(t *testing.T, status int, body string, wantStatus int, wantCode, wantField string) {
	t.Helper()
	var data struct {
		Error struct {
			Code  string
			Field string
		}
	}
	if err := json.Unmarshal([]byte(body), &data); err != nil || status != wantStatus ||
		data.Error.Code != wantCode || data.Error.Field != wantField {
		t.Errorf("POST /api/workspaces = %d %s, want %d %s with field %q", status, body, wantStatus, wantCode, wantField)
	}
}

func TestCreateWorkspaceEndpoint(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	resp, body := authRequest(t, client, server, http.MethodPost, "/api/workspaces", createWorkspaceJSON, csrf)
	var created struct {
		ID uuid.UUID
	}
	if err := json.Unmarshal([]byte(body), &created); err != nil || resp.StatusCode != http.StatusCreated || created.ID == uuid.Nil {
		t.Fatalf("POST /api/workspaces = %d %s, want 201 with a workspace ID", resp.StatusCode, body)
	}
	want := fmt.Sprintf(`{"id":%q,"name":"Acme Inc","slug":"acme-inc","issue_prefix":"ACM","role":"owner","agent_issue_completion":"allowed"}`, created.ID.String())
	checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusCreated, want)

	resp, body = authRequest(t, client, server, http.MethodGet, "/api/me", "", "")
	var me struct {
		Workspaces []json.RawMessage
	}
	if err := json.Unmarshal([]byte(body), &me); err != nil || resp.StatusCode != http.StatusOK ||
		len(me.Workspaces) != 1 || string(me.Workspaces[0]) != want {
		t.Fatalf("GET /api/me = %d %s, want workspace %s", resp.StatusCode, body, want)
	}
}

func TestCreateWorkspaceResponseUsesIssuePrefixField(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	resp, body := authRequest(t, client, server, http.MethodPost, "/api/workspaces",
		`{"name":"Acme","slug":"acme","issue_prefix":"XY"}`, csrf)
	var created struct {
		ID uuid.UUID
	}
	if err := json.Unmarshal([]byte(body), &created); err != nil || created.ID == uuid.Nil {
		t.Fatalf("POST /api/workspaces = %d %s, want 201 with a workspace ID", resp.StatusCode, body)
	}
	checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusCreated,
		fmt.Sprintf(`{"id":%q,"name":"Acme","slug":"acme","issue_prefix":"XY","role":"owner","agent_issue_completion":"allowed"}`, created.ID.String()))
}

func TestGetWorkspaceUsesMembershipRole(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, _ := loginClient(t, server)
	q := db.New(server.Pool)
	user, err := q.GetUserByEmail(t.Context(), "alice@x.com")
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := q.CreateWorkspace(t.Context(), db.CreateWorkspaceParams{
		Name: "Acme Inc", Slug: "acme-inc", IssuePrefix: "XY",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = q.CreateMember(t.Context(), db.CreateMemberParams{WorkspaceID: workspace.ID, UserID: user.ID, Role: "member"})
	if err != nil {
		t.Fatal(err)
	}

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL+"/api/workspace", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Workspace-ID", workspace.ID.String())
	resp, body := performAuthRequest(t, client, req, "")
	checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusOK,
		fmt.Sprintf(`{"id":%q,"name":"Acme Inc","slug":"acme-inc","issue_prefix":"XY","role":"member","agent_issue_completion":"allowed"}`, workspace.ID.String()))
}

func TestCreateWorkspaceWithoutCSRFIs403(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, _ := loginClient(t, server)
	resp, body := authRequest(t, client, server, http.MethodPost, "/api/workspaces", createWorkspaceJSON, "")
	assertCreateWorkspaceError(t, resp.StatusCode, body, http.StatusForbidden, "csrf", "")

	user, err := db.New(server.Pool).GetUserByEmail(t.Context(), "alice@x.com")
	if err != nil {
		t.Fatal(err)
	}
	var workspaceCount, memberCount int
	err = server.Pool.QueryRow(t.Context(), `
		SELECT (SELECT count(*) FROM workspaces WHERE slug = $1),
		       (SELECT count(*) FROM members WHERE user_id = $2)
	`, "acme-inc", user.ID).Scan(&workspaceCount, &memberCount)
	if err != nil {
		t.Fatal(err)
	}
	if workspaceCount != 0 || memberCount != 0 {
		t.Errorf("workspace rows = %d, member rows = %d, want zero after rejected request", workspaceCount, memberCount)
	}
}

func TestTakenSlugIs409(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	resp, body := authRequest(t, client, server, http.MethodPost, "/api/workspaces", createWorkspaceJSON, csrf)
	if resp.StatusCode != http.StatusCreated {
		t.Errorf("first POST /api/workspaces = %d %s, want 201", resp.StatusCode, body)
	}
	resp, body = authRequest(t, client, server, http.MethodPost, "/api/workspaces", createWorkspaceJSON, csrf)
	assertCreateWorkspaceError(t, resp.StatusCode, body, http.StatusConflict, "slug_taken", "")
}

func TestReservedSlugIs400(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	resp, body := authRequest(t, client, server, http.MethodPost, "/api/workspaces", `{"name":"Acme","slug":"login"}`, csrf)
	assertCreateWorkspaceError(t, resp.StatusCode, body, http.StatusBadRequest, "validation", "slug")
}

func TestCreateWorkspaceRequiresJSONContentType(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+"/api/workspaces", strings.NewReader(createWorkspaceJSON))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "text/plain")
	resp, body := performAuthRequest(t, client, req, csrf)
	assertCreateWorkspaceError(t, resp.StatusCode, body, http.StatusUnsupportedMediaType, "unsupported_media_type", "")
}

func TestUpdateWorkspaceName(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	conn := openRealtime(t, f)
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPatch, "/api/workspace", `{"name":"  Renamed Inc  "}`)
	want := fmt.Sprintf(`{"id":%q,"name":"Renamed Inc","slug":"acme-inc","issue_prefix":"ACM","role":"owner","agent_issue_completion":"allowed"}`, f.ws.String())
	checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusOK, want)
	expectPayload(t, conn, f.ws, "workspace:changed", fmt.Sprintf(`{"id":%q}`, f.ws))
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, "", http.MethodGet, "/api/workspace", "")
	checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusOK, want)

	admin, _ := f.member(t, f.ws, "workspace-admin@x.com", "admin")
	resp, body = workspaceResourceRequest(t, admin.client, f.server, f.ws, admin.csrf, http.MethodPatch, "/api/workspace", `{"name":"By Admin"}`)
	checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusOK,
		fmt.Sprintf(`{"id":%q,"name":"By Admin","slug":"acme-inc","issue_prefix":"ACM","role":"admin","agent_issue_completion":"allowed"}`, f.ws.String()))

	member, _ := f.member(t, f.ws, "workspace-member@x.com", "member")
	resp, body = workspaceResourceRequest(t, member.client, f.server, f.ws, member.csrf, http.MethodPatch, "/api/workspace", `{"name":"By Member"}`)
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")

	for _, tc := range []struct{ field, input string }{
		{"name", `{"name":""}`},
		{"name", `{"name":"   "}`},
		{"name", fmt.Sprintf(`{"name":%q}`, strings.Repeat("界", 81))},
		{"name", `{"name":"bad\nname"}`},
		{"name", `{"name":null}`},
		{"name", `{"name":7}`},
		{"name", `{}`},
		{"slug", `{"name":"Valid","slug":"other"}`},
		{"name", `[]`},
	} {
		resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPatch, "/api/workspace", tc.input)
		assertStatusError(t, resp, body, http.StatusBadRequest, "validation", tc.field)
	}
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, "", http.MethodGet, "/api/workspace", "")
	if !strings.Contains(body, `"name":"By Admin"`) {
		t.Fatalf("workspace after rejected renames = %s", body)
	}
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, "", http.MethodPatch, "/api/workspace", `{"name":"No CSRF"}`)
	assertStatusError(t, resp, body, http.StatusForbidden, "csrf", "")
}

func TestUpdateWorkspaceAgentIssueCompletion(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	conn := openRealtime(t, f.projectFixture)

	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPatch, "/api/workspace", `{"agent_issue_completion":"checked"}`)
	wantChecked := fmt.Sprintf(`{"id":%q,"name":"Acme Inc","slug":"acme-inc","issue_prefix":"ACM","role":"owner","agent_issue_completion":"checked"}`, f.ws.String())
	checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusOK, wantChecked)
	expectPayload(t, conn, f.ws, "workspace:changed", fmt.Sprintf(`{"id":%q}`, f.ws))

	resp, body = authRequest(t, f.client, f.server, http.MethodGet, "/api/me", "", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"agent_issue_completion":"checked"`) {
		t.Fatalf("GET /api/me = %d %s, want agent_issue_completion=checked", resp.StatusCode, body)
	}

	admin, _ := f.member(t, f.ws, "completion-admin@x.com", "admin")
	resp, body = workspaceResourceRequest(t, admin.client, f.server, f.ws, admin.csrf, http.MethodPatch, "/api/workspace", `{"name":"Strict Inc","agent_issue_completion":"reviewed"}`)
	checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusOK,
		fmt.Sprintf(`{"id":%q,"name":"Strict Inc","slug":"acme-inc","issue_prefix":"ACM","role":"admin","agent_issue_completion":"reviewed"}`, f.ws.String()))
	expectPayload(t, conn, f.ws, "workspace:changed", fmt.Sprintf(`{"id":%q}`, f.ws))

	member, _ := f.member(t, f.ws, "completion-member@x.com", "member")
	resp, body = workspaceResourceRequest(t, member.client, f.server, f.ws, member.csrf, http.MethodPatch, "/api/workspace", `{"agent_issue_completion":"allowed"}`)
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")

	guest, _ := f.member(t, f.ws, "completion-guest@x.com", "guest")
	resp, body = workspaceResourceRequest(t, guest.client, f.server, f.ws, guest.csrf, http.MethodPatch, "/api/workspace", `{"agent_issue_completion":"allowed"}`)
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")

	resp, body = f.bearer(t, f.bundle.RunToken, http.MethodPatch, "/api/workspace", `{"agent_issue_completion":"allowed"}`, f.ws.String())
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")

	for _, input := range []string{
		`{"agent_issue_completion":""}`,
		`{"agent_issue_completion":"strict"}`,
		`{"agent_issue_completion":null}`,
		`{"agent_issue_completion":42}`,
	} {
		resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPatch, "/api/workspace", input)
		assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "agent_issue_completion")
	}
}

func TestDeleteWorkspaceEndpoint(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	const path = "/api/workspace"
	const confirm = `{"confirm_slug":"acme-inc"}`
	for _, tc := range []struct {
		input, field string
	}{
		{"", "confirm_slug"},
		{`{}`, "confirm_slug"},
		{`{"confirm_slug":"another-workspace"}`, "confirm_slug"},
		{`{"confirm_slug":null}`, "confirm_slug"},
		{`{"confirm_slug":"acme-inc","extra":true}`, "extra"},
	} {
		resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodDelete, path, tc.input)
		assertStatusError(t, resp, body, http.StatusBadRequest, "validation", tc.field)
	}
	for _, role := range []string{"admin", "member", "outsider"} {
		email := role + "@x.com"
		client, csrf := loginClientForEmail(t, f.server, email)
		user, err := db.New(f.server.Pool).GetUserByEmail(t.Context(), email)
		if err != nil {
			t.Fatal(err)
		}
		if role != "outsider" {
			testutil.AddWorkspaceMember(t, f.server.Pool, f.ws, user.ID, role)
		}
		resp, body := workspaceResourceRequest(t, client, f.server, f.ws, csrf, http.MethodDelete, path, confirm)
		assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	}
	resp, body := f.bearer(t, f.bundle.RunToken, http.MethodDelete, path, confirm, f.ws.String())
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")

	realtime := openRealtime(t, f.projectFixture)
	daemon := openDaemon(t, f.projectFixture, f.pat, service.Runtime{
		ID: f.bundle.Run.RuntimeID, Generation: f.bundle.Run.Generation,
	})
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodDelete, path, confirm)
	checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusOK, `{"deleted":true}`)
	_ = realtime.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, _, err := realtime.ReadMessage(); !websocket.IsCloseError(err, 4401) {
		t.Fatalf("deleted workspace realtime socket: %v", err)
	}
	expectDaemonClosed(t, daemon)
	resp, body = f.bearer(t, f.pat, http.MethodPost, "/api/daemon/runs/claim", "{}", f.ws.String())
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = f.runRequest(t, http.MethodGet, f.issuePath, "")
	assertStatusError(t, resp, body, http.StatusUnauthorized, "unauthorized", "")
	// RequireWorkspace rejects an already deleted workspace before the handler.
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodDelete, path, confirm)
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = authRequest(t, f.client, f.server, http.MethodGet, "/api/me", "", "")
	fields := projectFields(t, resp, body, http.StatusOK)
	issueField(t, fields, "workspaces", "[]")
}
