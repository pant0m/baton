package handler_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"
)

func TestListWorkspaceMembers(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	other := f.otherWorkspace(t)
	_, a := f.member(t, f.ws, "first-member@example.com", "admin")
	_, b := f.member(t, f.ws, "second-member@example.com", "member")
	outsider, c := f.member(t, other, "other-member@example.com", "member")
	if _, err := f.server.Pool.Exec(t.Context(), `UPDATE users SET name = CASE id
		WHEN $1 THEN 'aLpha' WHEN $2 THEN 'ALPHA' WHEN $3 THEN 'Zzz other' ELSE 'Omega owner' END
		WHERE id IN ($1, $2, $3) OR id = (SELECT user_id FROM members WHERE workspace_id = $4 AND role = 'owner')`, a, b, c, f.ws); err != nil {
		t.Fatal(err)
	}
	read := func(f projectFixture, ws uuid.UUID) []map[string]json.RawMessage {
		t.Helper()
		resp, body := workspaceResourceRequest(t, f.client, f.server, ws, "", http.MethodGet, "/api/members", "")
		fields := projectFields(t, resp, body, 200)
		var rows []map[string]json.RawMessage
		if err := json.Unmarshal(fields["members"], &rows); err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			assertWorkflowKeys(t, row, "user_id", "name", "email", "avatar", "role", "created_at")
		}
		return rows
	}
	primary := read(f, f.ws)
	if len(primary) != 3 {
		t.Fatalf("primary members = %v", primary)
	}
	if a.String() > b.String() {
		a, b = b, a
	}
	issueField(t, primary[0], "user_id", `"`+a.String()+`"`)
	issueField(t, primary[1], "user_id", `"`+b.String()+`"`)
	issueField(t, primary[2], "role", `"owner"`)
	secondary := read(outsider, other)
	if len(secondary) != 2 {
		t.Fatalf("secondary members = %v", secondary)
	}
	issueField(t, secondary[1], "user_id", `"`+c.String()+`"`)
	resp, body := workspaceResourceRequest(t, outsider.client, f.server, f.ws, "", http.MethodGet, "/api/members", "")
	assertStatusError(t, resp, body, 403, "forbidden", "")
}

func TestListWorkspaceMembersTruncates(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	_, err := f.server.Pool.Exec(t.Context(), `
		WITH added AS (
			INSERT INTO users (email, name)
			SELECT 'bulk-' || i || '@example.com', 'Bulk ' || i FROM generate_series(1, 1000) i
			RETURNING id
		)
		INSERT INTO members (workspace_id, user_id, role) SELECT $1, id, 'member' FROM added`, f.ws)
	if err != nil {
		t.Fatal(err)
	}
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, "", http.MethodGet, "/api/members", "")
	fields := projectFields(t, resp, body, 200)
	var rows []json.RawMessage
	if err := json.Unmarshal(fields["members"], &rows); err != nil || len(rows) != 1000 || resp.Header.Get("X-Baton-Truncated") != "true" {
		t.Fatalf("rows = %d, truncation = %q, decode error = %v", len(rows), resp.Header.Get("X-Baton-Truncated"), err)
	}
}
