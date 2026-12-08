package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func errorMessageFromBody(t *testing.T, body string) string {
	t.Helper()
	var env struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &env); err != nil {
		t.Fatalf("decode error envelope %s: %v", body, err)
	}
	return env.Error.Message
}

func TestRunTokenRefusalReasonsAndUnknownRoute(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	otherWorkspace := f.otherWorkspace(t)

	// Mint a Chief of Staff chat run with no originating member to exercise inbox refusal.
	var chiefID uuid.UUID
	if err := f.server.Pool.QueryRow(t.Context(),
		"SELECT id FROM agents WHERE workspace_id = $1 AND is_chief_of_staff = true", f.ws,
	).Scan(&chiefID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.server.Pool.Exec(t.Context(),
		"UPDATE agents SET runtime_id = $3 WHERE workspace_id = $1 AND id = $2",
		f.ws, chiefID, f.bundle.Run.RuntimeID,
	); err != nil {
		t.Fatal(err)
	}
	chiefChat := attachmentChat(t, f.projectFixture, chiefID.String(), "private")
	collaborationFields(t, f.projectFixture, "POST", chiefChat+"/messages", `{"body":"Check inbox"}`, 201)
	chiefBundle := f.claim(t)
	if _, err := f.server.Pool.Exec(t.Context(),
		"UPDATE runs SET triggered_by_type = 'agent', triggered_by_id = agent_id WHERE workspace_id = $1 AND id = $2",
		f.ws, chiefBundle.Run.ID,
	); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name      string
		token     string
		method    string
		path      string
		body      string
		workspace []string
		mustHave  []string
	}{
		{
			name:     "unknown route with run token explains route missing or closed to runs",
			token:    f.bundle.RunToken,
			method:   http.MethodGet,
			path:     "/api/does-not-exist",
			mustHave: []string{"route", "does not exist", "run token"},
		},
		{
			name:     "personal login endpoint explains login requirement",
			token:    f.bundle.RunToken,
			method:   http.MethodGet,
			path:     "/api/me",
			mustHave: []string{"personal login", "run token"},
		},
		{
			name:     "rejectRun member route explains personal login requirement",
			token:    f.bundle.RunToken,
			method:   http.MethodPost,
			path:     f.issuePath + "/summon",
			body:     `{}`,
			mustHave: []string{"personal login", "run token"},
		},
		{
			name:      "workspace mismatch names token workspace",
			token:     f.bundle.RunToken,
			method:    http.MethodGet,
			path:      "/api/issues",
			workspace: []string{otherWorkspace.String()},
			mustHave:  []string{f.ws.String(), "X-Workspace-ID"},
		},
		{
			name:     "admin or chief route explains required role",
			token:    f.bundle.RunToken,
			method:   http.MethodPost,
			path:     "/api/agents",
			body:     `{"name":"Nope"}`,
			mustHave: []string{"admin", "Chief of Staff"},
		},
		{
			name:     "user or chief route explains required role",
			token:    f.bundle.RunToken,
			method:   http.MethodGet,
			path:     "/api/workspace",
			mustHave: []string{"workspace member", "Chief of Staff"},
		},
		{
			name:     "create issue disallowed field names field and allowed fields",
			token:    f.bundle.RunToken,
			method:   http.MethodPost,
			path:     "/api/issues",
			body:     `{"title":"x","assignee":null}`,
			mustHave: []string{"assignee", "allowed fields", "title", "status_key"},
		},
		{
			name:     "patch issue disallowed status_key names field, allowed fields, and how to change status",
			token:    f.bundle.RunToken,
			method:   http.MethodPatch,
			path:     f.issuePath,
			body:     `{"status_key":"done"}`,
			mustHave: []string{"status_key", "allowed fields", "title", "description", "baton issue status"},
		},
		{
			name:     "move issue disallowed review_summary names field and allowed fields",
			token:    f.bundle.RunToken,
			method:   http.MethodPost,
			path:     f.issuePath + "/move",
			body:     fmt.Sprintf(`{"status_key":"todo","review_summary":"ship it"}`),
			mustHave: []string{"review_summary", "allowed fields", "status_key", "review_comment_id"},
		},
		{
			name:     "inbox without originating member explains why refused",
			token:    chiefBundle.RunToken,
			method:   http.MethodGet,
			path:     "/api/inbox",
			mustHave: []string{"member", "inbox"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, respBody := f.bearer(t, tc.token, tc.method, tc.path, tc.body, tc.workspace...)
			assertStatusError(t, resp, respBody, http.StatusForbidden, "forbidden", "")
			msg := errorMessageFromBody(t, respBody)
			if msg == "forbidden" {
				t.Fatalf("got bare %q, want actionable reason", msg)
			}
			for _, want := range tc.mustHave {
				if !strings.Contains(msg, want) {
					t.Errorf("message = %q, missing %q", msg, want)
				}
			}
			if strings.Contains(msg, otherWorkspace.String()) {
				t.Errorf("message = %q, must not leak foreign workspace ID %s", msg, otherWorkspace)
			}
		})
	}
}
