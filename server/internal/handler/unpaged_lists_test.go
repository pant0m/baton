package handler_test

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestUnpagedListsAtAndAboveCaps(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	project, original := f.projectFixture.create(t, `{"name":"Documented","description":"A full description"}`)
	issue, _ := f.create(t, `{"title":"Files"}`)
	resp, body := f.projectFixture.request(t, "GET", "", "")
	t.Logf("project list response = %s", body)
	rows := attachmentRows(t, projectFields(t, resp, body, 200)["projects"])
	if len(rows) != 1 {
		t.Fatalf("initial projects = %d, want 1", len(rows))
	}
	delete(original, "description")
	if len(rows[0]) != len(original) || rows[0]["description"] != nil {
		t.Errorf("project list item = %v, want the full shape without description", rows[0])
	}
	for key, value := range original {
		issueField(t, rows[0], key, string(value))
	}
	resp, body = f.projectFixture.request(t, "GET", project, "")
	issueField(t, projectFields(t, resp, body, 200), "description", `"A full description"`)

	for _, tc := range []struct {
		key, path, insert string
		request           func(*testing.T, string, string, string) (*http.Response, string)
		args              []any
		cap, existing     int
	}{
		{"projects", "", `INSERT INTO projects (workspace_id, name, workflow_id, creator_type, creator_id, created_at, updated_at)
			SELECT p.workspace_id, 'Fixture project', p.workflow_id, p.creator_type, p.creator_id, p.created_at, p.updated_at
			FROM projects p CROSS JOIN generate_series(1, $3) WHERE p.workspace_id = $1 AND p.id = $2`,
			f.projectFixture.request, []any{f.ws, project[1:]}, 500, 1},
		{"resources", project + "/resources", `INSERT INTO project_resources (workspace_id, project_id, kind, ref, position, created_by, created_at, updated_at)
			SELECT p.workspace_id, p.id, 'repository', jsonb_build_object('url', 'https://example.org/repo/' || gen_random_uuid()),
			n, p.creator_id, p.created_at, p.updated_at FROM projects p CROSS JOIN generate_series(1, $3) n
			WHERE p.workspace_id = $1 AND p.id = $2`,
			f.projectFixture.request, []any{f.ws, project[1:]}, 200, 0},
		{"attachments", issue + "/attachments", `INSERT INTO attachments (id, workspace_id, uploader_type, uploader_id,
			issue_id, comment_id, filename, size, storage_key, created_at, bound_at)
			SELECT gen_random_uuid(), i.workspace_id, i.creator_type, i.creator_id, i.id, gen_random_uuid(),
			'file', 1, 'fixture', i.created_at, i.created_at FROM issues i CROSS JOIN generate_series(1, $3)
			WHERE i.workspace_id = $1 AND i.id = $2`,
			f.request, []any{f.ws, issue[1:]}, 1000, 0},
	} {
		t.Run(tc.key, func(t *testing.T) {
			for _, step := range []struct {
				add    int
				header string
			}{{tc.cap - tc.existing, ""}, {1, "true"}} {
				if _, err := f.server.Pool.Exec(t.Context(), tc.insert, append(tc.args, step.add)...); err != nil {
					t.Fatal(err)
				}
				resp, body := tc.request(t, "GET", tc.path, "")
				fields := projectFields(t, resp, body, 200)
				var rows []json.RawMessage
				if err := json.Unmarshal(fields[tc.key], &rows); err != nil {
					t.Fatal(err)
				}
				if len(rows) != tc.cap || resp.Header.Get("X-Baton-Truncated") != step.header {
					t.Errorf("items = %d and truncation = %q, want %d and %q", len(rows), resp.Header.Get("X-Baton-Truncated"), tc.cap, step.header)
				}
			}
		})
	}
}
