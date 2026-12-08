package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

type expectedActivity struct{ action, details string }

func (f issueFixture) activities(t *testing.T, path string) ([]map[string]json.RawMessage, string) {
	t.Helper()
	resp, body := f.request(t, "GET", path+"/activities", "")
	fields := projectFields(t, resp, body, 200)
	var rows []map[string]json.RawMessage
	if err := json.Unmarshal(fields["activities"], &rows); err != nil || rows == nil || len(fields) != 1 {
		t.Fatalf("invalid activities response: %s", body)
	}
	return rows, resp.Header.Get("X-Baton-Truncated")
}

func (f issueFixture) assertActivities(t *testing.T, path string, issue map[string]json.RawMessage, actor, timestamp string, want ...expectedActivity) {
	t.Helper()
	rows, truncated := f.activities(t, path)
	if len(rows) != len(want)+1 || truncated != "" {
		t.Fatalf("got %d activities with truncation %q, want %d activities: %v", len(rows), truncated, len(want)+1, rows)
	}
	for i, row := range rows {
		if len(row) != 6 {
			t.Errorf("activity has wrong fields: %v", row)
		}
		var id uuid.UUID
		if err := json.Unmarshal(row["id"], &id); err != nil || id == uuid.Nil {
			t.Errorf("invalid activity ID: %s", row["id"])
		}
		issueField(t, row, "issue_id", string(issue["id"]))
		if i == 0 {
			assertActivity(t, row, string(issue["creator"]), string(issue["created_at"]), expectedActivity{"created", "{}"})
		} else {
			assertActivity(t, row, actor, timestamp, want[i-1])
		}
	}
}

func assertActivity(t *testing.T, row map[string]json.RawMessage, actor, timestamp string, want expectedActivity) {
	t.Helper()
	issueField(t, row, "actor", actor)
	issueField(t, row, "action", jsonString(want.action))
	issueField(t, row, "created_at", timestamp)
	var gotDetails, wantDetails map[string]any
	if err := json.Unmarshal(row["details"], &gotDetails); err != nil || gotDetails == nil {
		t.Fatalf("details is not an object: %s", row["details"])
	}
	if err := json.Unmarshal([]byte(want.details), &wantDetails); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotDetails, wantDetails) {
		t.Errorf("%s details = %s, want %s", want.action, row["details"], want.details)
	}
}

func TestCreateWritesCreatedActivity(t *testing.T) {
	t.Parallel()
	f, project, source, _ := handoffFixture(t)
	_, issue := f.create(t, fmt.Sprintf(`{"title":"Issue","project_id":"%s"}`, project))
	issueField(t, issue, "assignee", fmt.Sprintf(`{"type":"member","id":"%s"}`, source))
	path := "/" + strings.Trim(string(issue["identifier"]), `"`)
	f.assertActivities(t, path, issue, "", "")
}

func TestEachChangedFieldWritesOneEntry(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, issue := f.create(t, `{"title":"Before"}`)
	member, actorID := f.member(t, f.ws, "activity-editor@x.com", "member")
	editor := issueFixture{member}
	f.server.Clock.Advance(time.Second)
	row := editor.write(t, "PATCH", path, `{"title":"After","priority":"high","due_date":"2026-12-01"}`, 200)
	issueField(t, row, "revision", "2")
	assertIssueUpdatedAt(t, f, row)
	actor := fmt.Sprintf(`{"type":"member","id":"%s"}`, actorID)
	editor.assertActivities(t, path, issue, actor, string(row["updated_at"]),
		expectedActivity{"priority_changed", `{"from":"none","to":"high"}`},
		expectedActivity{"title_changed", `{"from":"Before","to":"After"}`},
		expectedActivity{"due_date_changed", `{"from":null,"to":"2026-12-01"}`})
}

func TestUnchangedFieldsWriteNothing(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, issue := f.create(t, `{"title":"Issue","priority":"high","due_date":"2026-12-01"}`)
	f.server.Clock.Advance(time.Second)
	updated := f.write(t, "PATCH", path, `{"title":" Issue ","priority":"high","due_date":"2026-12-01","assignee":null}`, 200)
	issueField(t, updated, "revision", "1")
	issueField(t, updated, "updated_at", string(issue["updated_at"]))
	f.assertActivities(t, path, issue, "", "")
}

func TestStatusChangeWithHandoffIsOneEntry(t *testing.T) {
	t.Parallel()
	f, project, source, target := handoffFixture(t)
	member, actorID := f.member(t, f.ws, "handoff-activity-editor@x.com", "member")
	editor := issueFixture{member}
	actor := fmt.Sprintf(`{"type":"member","id":"%s"}`, actorID)
	for _, method := range []string{"PATCH", "move"} {
		t.Run(method, func(t *testing.T) {
			path, issue := f.create(t, fmt.Sprintf(`{"title":"Issue","project_id":"%s"}`, project))
			f.server.Clock.Advance(time.Second)
			var row map[string]json.RawMessage
			if method == "move" {
				row = editor.move(t, path, "in_review", "", "")
			} else {
				row = editor.write(t, "PATCH", path, `{"status_key":"in_review"}`, 200)
			}
			issueField(t, row, "revision", "1")
			f.assertActivities(t, path, issue, actor, string(row["updated_at"]),
				expectedActivity{"status_changed", fmt.Sprintf(`{"from":"todo","to":"in_review","handoff":{"type":"member","id":"%s","from":{"type":"member","id":"%s"}}}`, target, source)})
		})
	}
}

func TestExplicitAssigneeChangeProducesItsOwnActivity(t *testing.T) {
	t.Parallel()
	f, project, source, target := handoffFixture(t)
	path, issue := f.create(t, fmt.Sprintf(`{"title":"Issue","project_id":"%s"}`, project))
	row := f.write(t, "PATCH", path, fmt.Sprintf(`{"status_key":"in_review","assignee":{"type":"member","id":"%s"}}`, target), 200)
	f.assertActivities(t, path, issue, string(issue["creator"]), string(row["updated_at"]),
		expectedActivity{"status_changed", `{"from":"todo","to":"in_review"}`},
		expectedActivity{"assignee_changed", fmt.Sprintf(`{"from":{"type":"member","id":"%s"},"to":{"type":"member","id":"%s"},"from_name":"issue-handler","to_name":"issue-reviewer"}`, source, target)})
}

func TestPrivateAssigneeNamesFollowViewerAccess(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	member, _ := f.member(t, f.ws, "activity-reader@example.test", "member")
	project, fields := f.projectFixture.create(t, `{"name":"Dispatch"}`)
	path, _ := f.create(t, fmt.Sprintf(`{"title":"Review","project_id":%s}`, fields["id"]))
	agent := createAgent(t, f.projectFixture, `{"name":"Private reviewer","visibility":"private"}`)
	f.write(t, "PATCH", path, fmt.Sprintf(`{"assignee":{"type":"agent","id":"%s"}}`, agent), http.StatusOK)
	f.write(t, "PATCH", path, `{"assignee":null}`, http.StatusOK)
	for _, api := range []string{"/api/issues" + path + "/activities", "/api/projects" + project + "/activities"} {
		for _, viewer := range []struct {
			fixture projectFixture
			want    string
		}{{f.projectFixture, "Private reviewer"}, {member, ""}} {
			result := collaborationFields(t, viewer.fixture, http.MethodGet, api, "", http.StatusOK)
			var rows []struct {
				Action  string
				Details struct {
					From, To *struct{ ID string }
					FromName string `json:"from_name"`
					ToName   string `json:"to_name"`
				}
			}
			if err := json.Unmarshal(result["activities"], &rows); err != nil {
				t.Fatal(err)
			}
			checked := 0
			for _, row := range rows {
				d := row.Details
				if row.Action != "assignee_changed" {
					continue
				}
				if d.From != nil && d.From.ID == agent {
					checked++
					if d.FromName != viewer.want {
						t.Errorf("%s from_name = %q, want %q", api, d.FromName, viewer.want)
					}
				}
				if d.To != nil && d.To.ID == agent {
					checked++
					if d.ToName != viewer.want {
						t.Errorf("%s to_name = %q, want %q", api, d.ToName, viewer.want)
					}
				}
			}
			if checked != 2 {
				t.Fatalf("%s returned %d matching assignee changes", api, checked)
			}
		}
	}
}

func TestNamedAssigneeActivityUsesCurrentGrants(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	listed, listedID := f.member(t, f.ws, "activity-recipient@example.test", "member")
	other, _ := f.member(t, f.ws, "activity-colleague@example.test", "member")
	path, _ := f.create(t, `{"title":"Review"}`)
	agent := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Named reviewer","visibility":"members","shared_user_ids":[%q]}`, listedID))
	f.write(t, "PATCH", path, fmt.Sprintf(`{"assignee":{"type":"agent","id":%q}}`, agent), http.StatusOK)
	f.write(t, "PATCH", path, `{"assignee":null}`, http.StatusOK)
	check := func(reader projectFixture, count int) {
		t.Helper()
		fields := collaborationFields(t, reader, http.MethodGet, "/api/issues"+path+"/activities", "", http.StatusOK)
		if got := strings.Count(string(fields["activities"]), `"Named reviewer"`); got != count {
			t.Errorf("visible assignee names = %d, want %d", got, count)
		}
	}
	check(listed, 2)
	check(other, 0)
	collaborationFields(t, f.projectFixture, "PATCH", "/api/agents/"+agent, `{"shared_user_ids":[]}`, http.StatusOK)
	check(listed, 0)
}

func TestHandoffToCurrentAssigneeWritesOnlyStatusChange(t *testing.T) {
	t.Parallel()
	f, project, _, target := handoffFixture(t)
	path, issue := f.create(t, fmt.Sprintf(`{"title":"Issue","project_id":"%s","assignee":{"type":"member","id":"%s"}}`, project, target))
	f.server.Clock.Advance(time.Second)
	row := f.move(t, path, "in_review", "", "")
	f.assertActivities(t, path, issue, string(issue["creator"]), string(row["updated_at"]),
		expectedActivity{"status_changed", `{"from":"todo","to":"in_review"}`})
}

func TestMoveWithinColumnWritesNothing(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	bottom, bottomIssue := f.create(t, `{"title":"Bottom"}`)
	f.server.Clock.Advance(time.Second)
	top, topIssue := f.create(t, `{"title":"Top"}`)
	path, issue := f.create(t, `{"title":"Issue"}`)
	f.move(t, path, "todo", bottom, "")
	if _, err := f.server.Pool.Exec(t.Context(), "UPDATE issues SET position=0 WHERE workspace_id=$1 AND id=$2", f.ws, top[1:]); err != nil {
		t.Fatal(err)
	}
	row := f.move(t, path, "todo", top, bottom)
	issueField(t, row, "rebalanced", "true")
	f.assertActivities(t, path, issue, "", "")
	f.assertActivities(t, bottom, bottomIssue, "", "")
	f.assertActivities(t, top, topIssue, "", "")
}

func TestParentAndProjectChangesAreRecorded(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	parent, _ := f.create(t, `{"title":"Parent"}`)
	project, _ := f.projectFixture.create(t, `{"name":"Project"}`)
	path, issue := f.create(t, `{"title":"Issue"}`)
	f.server.Clock.Advance(time.Second)
	row := f.write(t, "PATCH", path, fmt.Sprintf(`{"parent_id":"%s","project_id":"%s"}`, parent[1:], project[1:]), 200)
	issueField(t, row, "revision", "1")
	f.assertActivities(t, path, issue, string(issue["creator"]), string(row["updated_at"]),
		expectedActivity{"parent_changed", fmt.Sprintf(`{"from":null,"to":"%s"}`, parent[1:])},
		expectedActivity{"project_changed", fmt.Sprintf(`{"from":null,"to":"%s"}`, project[1:])})
}

func TestProjectMoveStatusReason(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	project, _ := f.projectWithWorkflow(t, replacementWorkflowBody)
	for _, tc := range []struct{ name, extra, statusDetails string }{
		{"remap", "", `{"from":"in_progress","to":"todo","reason":"project_move"}`},
		{"explicit", `,"status_key":"done"`, `{"from":"in_progress","to":"done"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, issue := f.create(t, `{"title":"Issue","status_key":"in_progress"}`)
			f.server.Clock.Advance(time.Second)
			row := f.write(t, "PATCH", path, fmt.Sprintf(`{"project_id":"%s"%s}`, project, tc.extra), 200)
			f.assertActivities(t, path, issue, string(issue["creator"]), string(row["updated_at"]),
				expectedActivity{"status_changed", tc.statusDetails},
				expectedActivity{"project_changed", fmt.Sprintf(`{"from":null,"to":"%s"}`, project)})
		})
	}
}

func TestDescriptionChangeStoresNoText(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, issue := f.create(t, `{"title":"Issue","description":"Before"}`)
	f.server.Clock.Advance(time.Second)
	row := f.write(t, "PATCH", path, `{"description":"After"}`, 200)
	issueField(t, row, "revision", "2")
	f.assertActivities(t, path, issue, string(issue["creator"]), string(row["updated_at"]),
		expectedActivity{"description_changed", "{}"})
}

func TestActivitiesRollBackWithTheUpdate(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, issue := f.create(t, `{"title":"Before"}`)
	f.server.Clock.Advance(time.Second)
	resp, body := f.request(t, "PATCH", path, `{"title":"After","priority":"high","revision":2}`)
	assertStatusError(t, resp, body, 409, "stale_revision", "")
	f.assertActivities(t, path, issue, "", "")
	issueField(t, f.write(t, "GET", path, "", 200), "priority", `"none"`)
}

func TestActivityInsertFailureRollsBackEveryIssueWrite(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	project, projectRow := f.projectFixture.create(t, `{"name":"Project"}`)
	parent, _ := f.create(t, `{"title":"Parent"}`)
	child, childRow := f.create(t, fmt.Sprintf(`{"title":"Child","parent_id":"%s","project_id":"%s"}`, parent[1:], project[1:]))
	parentRow := f.write(t, "GET", parent, "", 200)
	f.server.Clock.Advance(time.Second)

	// NOT VALID leaves the fixture's entries intact and rejects all new entries.
	if _, err := f.server.Pool.Exec(t.Context(), "ALTER TABLE issue_activities ADD CHECK (false) NOT VALID"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, method, path, body string
		request                  func(*testing.T, string, string, string) (*http.Response, string)
	}{
		{"create", "POST", "", `{"title":"Should roll back"}`, f.request},
		{"update", "PATCH", child, `{"title":"Edited","priority":"high"}`, f.request},
		{"move", "POST", child + "/move", `{"status_key":"done"}`, f.request},
		{"delete project", "DELETE", project, "", f.projectFixture.request},
		{"delete parent", "DELETE", parent, "", f.request},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp, body := tc.request(t, tc.method, tc.path, tc.body)
			assertStatusError(t, resp, body, 500, "internal", "")
			for path, want := range map[string]map[string]json.RawMessage{parent: parentRow, child: childRow} {
				if got := f.write(t, "GET", path, "", 200); !reflect.DeepEqual(got, want) {
					t.Errorf("issue %s changed: %v, want %v", path, got, want)
				}
				f.assertActivities(t, path, want, "", "")
			}
			resp, body = f.projectFixture.request(t, "GET", project, "")
			// The project's progress changed when its issue was created.
			issueField(t, projectFields(t, resp, body, 200), "id", string(projectRow["id"]))
			issues, _ := f.list(t, "?sort=number&limit=200")
			if len(issues) != 2 {
				t.Errorf("got %d issues, want the original two", len(issues))
			}
		})
	}
}

func TestActivitiesOrderedAndCappedWithHeader(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, _ := f.create(t, `{"title":"Issue"}`)
	f.activities(t, path)
	_, err := f.server.Pool.Exec(t.Context(), "DELETE FROM issue_activities WHERE workspace_id=$1 AND issue_id=$2", f.ws, path[1:])
	if err != nil {
		t.Fatal(err)
	}
	// Insert 1 last, with the oldest timestamp. IDs order the other 500 ties.
	_, err = f.server.Pool.Exec(t.Context(), `
		INSERT INTO issue_activities (workspace_id, issue_id, actor_type, actor_id, action, details, created_at)
		SELECT workspace_id, id, creator_type, creator_id, 'title_changed', jsonb_build_object('from', '', 'to', n::text),
		       created_at + CASE WHEN n=1 THEN interval '0 seconds' ELSE interval '1 second' END
		FROM issues CROSS JOIN generate_series(1, 501) AS n WHERE workspace_id=$1 AND id=$2
		ORDER BY n=1, n`, f.ws, path[1:])
	if err != nil {
		t.Fatal(err)
	}
	check := func(wantHeader string) {
		t.Helper()
		rows, truncated := f.activities(t, path)
		if len(rows) != 500 || truncated != wantHeader {
			t.Fatalf("got %d rows and header %q, want 500 rows and %q", len(rows), truncated, wantHeader)
		}
		for i, row := range rows {
			var details struct{ To string }
			if err := json.Unmarshal(row["details"], &details); err != nil || details.To != fmt.Sprint(i+2) {
				t.Fatalf("activity %d details = %s, want to=%d", i, row["details"], i+2)
			}
		}
	}
	check("true")
	_, err = f.server.Pool.Exec(t.Context(), "DELETE FROM issue_activities WHERE workspace_id=$1 AND issue_id=$2 AND details->>'to'='1'", f.ws, path[1:])
	if err != nil {
		t.Fatal(err)
	}
	check("")
}

func TestDeletingIssueRemovesActivities(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, issue := f.create(t, `{"title":"Issue"}`)
	f.assertActivities(t, path, issue, "", "")
	resp, body := f.request(t, "DELETE", path, "")
	if resp.StatusCode != 204 {
		t.Fatalf("delete = %d %s", resp.StatusCode, body)
	}
	var count int
	err := f.server.Pool.QueryRow(t.Context(), "SELECT count(*) FROM issue_activities WHERE workspace_id=$1 AND issue_id=$2", f.ws, path[1:]).Scan(&count)
	if err != nil || count != 0 {
		t.Fatalf("after delete: %d activities, %v", count, err)
	}
	resp, body = f.request(t, "GET", path+"/activities", "")
	assertStatusError(t, resp, body, 404, "not_found", "")
}

func TestActivitiesAreWorkspaceScoped(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, issue := f.create(t, `{"title":"Issue"}`)
	other := f
	other.ws = f.otherWorkspace(t)
	resp, body := other.request(t, "GET", path+"/activities", "")
	assertStatusError(t, resp, body, 404, "not_found", "")
	f.assertActivities(t, path, issue, "", "")
	// A legacy issue can have an empty timeline. Rows tagged to another workspace stay invisible.
	legacy, _ := f.create(t, `{"title":"Legacy issue"}`)
	_, err := f.server.Pool.Exec(t.Context(), "UPDATE issue_activities SET workspace_id=$3 WHERE workspace_id=$1 AND issue_id=$2", f.ws, legacy[1:], other.ws)
	if err != nil {
		t.Fatal(err)
	}
	rows, truncated := f.activities(t, legacy)
	if len(rows) != 0 || truncated != "" {
		t.Fatalf("legacy issue returned %d activities with header %q", len(rows), truncated)
	}
	resp, body = other.request(t, "GET", "/"+strings.Trim(string(issue["identifier"]), `"`)+"/activities", "")
	assertStatusError(t, resp, body, 404, "not_found", "")
}

func TestDeletingProjectRecordsDetachActivities(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	project, _ := f.projectFixture.create(t, `{"name":"Project"}`)
	admin, actorID := f.member(t, f.ws, "delete-project-activity@x.com", "admin")
	first, firstIssue := f.create(t, fmt.Sprintf(`{"title":"First","project_id":"%s"}`, project[1:]))
	second, secondIssue := f.create(t, fmt.Sprintf(`{"title":"Second","project_id":"%s"}`, project[1:]))
	unrelated, unrelatedIssue := f.create(t, `{"title":"Unrelated"}`)
	f.server.Clock.Advance(time.Second)
	resp, body := admin.request(t, "DELETE", project, "")
	if resp.StatusCode != 204 {
		t.Fatalf("delete = %d %s", resp.StatusCode, body)
	}
	assertDetachActivities(t, f, actorID, "project", project, first, firstIssue)
	assertDetachActivities(t, f, actorID, "project", project, second, secondIssue)
	f.assertActivities(t, unrelated, unrelatedIssue, "", "")
}

func TestDeletingParentRecordsDetachActivities(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	parent, _ := f.create(t, `{"title":"Parent"}`)
	admin, actorID := f.member(t, f.ws, "delete-parent-activity@x.com", "admin")
	first, firstIssue := f.create(t, fmt.Sprintf(`{"title":"First","parent_id":"%s"}`, parent[1:]))
	second, secondIssue := f.create(t, fmt.Sprintf(`{"title":"Second","parent_id":"%s"}`, parent[1:]))
	grandchild, grandchildIssue := f.create(t, fmt.Sprintf(`{"title":"Grandchild","parent_id":"%s"}`, first[1:]))
	f.server.Clock.Advance(time.Second)
	resp, body := (issueFixture{admin}).request(t, "DELETE", parent, "")
	if resp.StatusCode != 204 {
		t.Fatalf("delete = %d %s", resp.StatusCode, body)
	}
	assertDetachActivities(t, f, actorID, "parent", parent, first, firstIssue)
	assertDetachActivities(t, f, actorID, "parent", parent, second, secondIssue)
	f.assertActivities(t, grandchild, grandchildIssue, "", "")
}

func assertDetachActivities(t *testing.T, f issueFixture, actor uuid.UUID, field, from, path string, issue map[string]json.RawMessage) {
	t.Helper()
	row := f.write(t, "GET", path, "", 200)
	issueField(t, row, field+"_id", "null")
	issueField(t, row, "revision", "1")
	assertIssueUpdatedAt(t, f, row)
	f.assertActivities(t, path, issue, fmt.Sprintf(`{"type":"member","id":"%s"}`, actor), string(row["updated_at"]),
		expectedActivity{field + "_changed", fmt.Sprintf(`{"from":"%s","to":null}`, from[1:])})
}
