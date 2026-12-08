package middleware_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
)

func getWorkspace(t *testing.T, server *testutil.Server, id string, cookies []*http.Cookie) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL+"/api/workspace", nil)
	if err != nil {
		t.Fatal(err)
	}
	if id != "" {
		req.Header.Set("X-Workspace-ID", id)
	}
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var data json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		t.Fatalf("GET /api/workspace = %d, decode response: %v", resp.StatusCode, err)
	}
	return resp.StatusCode, string(data)
}

func createOtherWorkspace(t *testing.T, server *testutil.Server) db.Workspace {
	t.Helper()
	q := db.New(server.Pool)
	owner, err := q.CreateUser(t.Context(), db.CreateUserParams{Name: "Other Owner", Email: "other@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := q.CreateWorkspace(t.Context(), db.CreateWorkspaceParams{Name: "Acme", Slug: "acme", IssuePrefix: "ACM"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = q.CreateMember(t.Context(), db.CreateMemberParams{WorkspaceID: workspace.ID, UserID: owner.ID, Role: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	return workspace
}

func assertWorkspaceError(t *testing.T, status int, body string, wantStatus int, wantCode string) {
	t.Helper()
	var data struct {
		Error struct {
			Code string
		}
	}
	if err := json.Unmarshal([]byte(body), &data); err != nil || status != wantStatus || data.Error.Code != wantCode {
		t.Errorf("GET /api/workspace = %d %s, want %d %s", status, body, wantStatus, wantCode)
	}
}

func TestWorkspaceHeaderRequired(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	cookies := login(t, server)
	for _, id := range []string{"", "abc"} {
		status, body := getWorkspace(t, server, id, cookies)
		assertWorkspaceError(t, status, body, http.StatusBadRequest, "workspace_required")
	}
}

func TestNonMemberIsForbidden(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	cookies := login(t, server)
	workspace := createOtherWorkspace(t, server)
	status, body := getWorkspace(t, server, workspace.ID.String(), cookies)
	assertWorkspaceError(t, status, body, http.StatusForbidden, "forbidden")
}

func TestUnknownWorkspaceIsForbiddenNotNotFound(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	cookies := login(t, server)
	workspace := createOtherWorkspace(t, server)
	_, nonMemberBody := getWorkspace(t, server, workspace.ID.String(), cookies)
	status, body := getWorkspace(t, server, uuid.NewString(), cookies)
	assertWorkspaceError(t, status, body, http.StatusForbidden, "forbidden")
	if body != nonMemberBody {
		t.Errorf("unknown workspace body = %s, want identical to non-member body %s", body, nonMemberBody)
	}
}
