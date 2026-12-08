package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func (f projectFixture) labelRequest(t *testing.T, method, suffix, input string) (*http.Response, string) {
	t.Helper()
	return workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, method, "/api/labels"+suffix, input)
}

func (f projectFixture) createLabel(t *testing.T, input string) (string, map[string]json.RawMessage) {
	t.Helper()
	resp, body := f.labelRequest(t, "POST", "", input)
	fields := projectFields(t, resp, body, 201)
	var id uuid.UUID
	if err := json.Unmarshal(fields["id"], &id); err != nil || id == uuid.Nil {
		t.Fatalf("label id = %s", fields["id"])
	}
	return id.String(), fields
}

func (f projectFixture) labels(t *testing.T) []map[string]json.RawMessage {
	t.Helper()
	resp, body := f.labelRequest(t, "GET", "", "")
	return attachmentRows(t, projectFields(t, resp, body, 200)["labels"])
}

func issueLabelIDs(t *testing.T, fields map[string]json.RawMessage) []string {
	t.Helper()
	var labels []struct {
		ID    string
		Name  string
		Color string
	}
	if err := json.Unmarshal(fields["labels"], &labels); err != nil || labels == nil {
		t.Fatalf("labels = %s, want an array", fields["labels"])
	}
	out := make([]string, 0, len(labels))
	for _, label := range labels {
		if label.Name == "" || label.Color == "" {
			t.Errorf("label summary = %+v, want name and color", label)
		}
		out = append(out, label.ID)
	}
	return out
}

func assertIssueLabels(t *testing.T, fields map[string]json.RawMessage, want ...string) {
	t.Helper()
	if got := issueLabelIDs(t, fields); !slices.Equal(got, want) {
		t.Errorf("issue labels = %v, want %v", got, want)
	}
}

func TestLabelCRUD(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	if rows := f.labels(t); len(rows) != 0 {
		t.Fatalf("initial labels = %v, want none", rows)
	}
	id, created := f.createLabel(t, `{"name":"  Bug  ","color":" #FF0000 ","description":" Broken behaviour "}`)
	assertWorkflowKeys(t, created, "id", "name", "color", "description", "created_at", "updated_at")
	issueField(t, created, "name", `"Bug"`)
	issueField(t, created, "color", `"#ff0000"`)
	issueField(t, created, "description", `"Broken behaviour"`)
	f.createLabel(t, `{"name":"api","color":"#00aa00"}`)

	rows := f.labels(t)
	if len(rows) != 2 || string(rows[0]["name"]) != `"api"` || string(rows[1]["name"]) != `"Bug"` {
		t.Fatalf("labels = %v, want case-insensitive name order", rows)
	}
	issueField(t, rows[1], "description", `"Broken behaviour"`)

	resp, body := f.labelRequest(t, "PATCH", "/"+id, `{"name":"Defect","color":"#ABCDEF"}`)
	updated := projectFields(t, resp, body, 200)
	issueField(t, updated, "name", `"Defect"`)
	issueField(t, updated, "color", `"#abcdef"`)
	issueField(t, updated, "description", `"Broken behaviour"`)
	resp, body = f.labelRequest(t, "PATCH", "/"+id, `{"description":""}`)
	issueField(t, projectFields(t, resp, body, 200), "description", `""`)
	// Changing only the case of its own name is allowed.
	resp, body = f.labelRequest(t, "PATCH", "/"+id, `{"name":"DEFECT"}`)
	issueField(t, projectFields(t, resp, body, 200), "name", `"DEFECT"`)

	resp, body = f.labelRequest(t, "DELETE", "/"+id, "")
	if resp.StatusCode != 204 || body != "" {
		t.Fatalf("DELETE = %d %s, want empty 204", resp.StatusCode, body)
	}
	for _, method := range []string{"PATCH", "DELETE"} {
		resp, body = f.labelRequest(t, method, "/"+id, `{"name":"Gone"}`)
		assertStatusError(t, resp, body, 404, "not_found", "")
		resp, body = f.labelRequest(t, method, "/not-a-uuid", `{"name":"Gone"}`)
		assertStatusError(t, resp, body, 404, "not_found", "")
	}
	if rows := f.labels(t); len(rows) != 1 {
		t.Fatalf("labels after delete = %v, want one", rows)
	}
}

func TestLabelValidationAndConflicts(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	id, _ := f.createLabel(t, `{"name":"Bug","color":"#ff0000"}`)
	f.createLabel(t, `{"name":"Feature","color":"#00ff00"}`)
	for _, input := range []string{`{"name":"bug","color":"#000000"}`, `{"name":" BUG ","color":"#000000"}`} {
		resp, body := f.labelRequest(t, "POST", "", input)
		assertStatusError(t, resp, body, 409, "label_name_taken", "")
	}
	resp, body := f.labelRequest(t, "PATCH", "/"+id, `{"name":"FEATURE"}`)
	assertStatusError(t, resp, body, 409, "label_name_taken", "")

	for _, tc := range []struct{ field, input string }{
		{"color", `{"name":"A","color":"red"}`},
		{"color", `{"name":"A","color":"#fff"}`},
		{"color", `{"name":"A","color":"#gggggg"}`},
		{"color", `{"name":"A","color":"ff0000"}`},
		{"color", `{"name":"A"}`},
		{"name", `{"color":"#ff0000"}`},
		{"name", `{"name":"  ","color":"#ff0000"}`},
		{"name", fmt.Sprintf(`{"name":%q,"color":"#ff0000"}`, strings.Repeat("界", 49))},
		{"name", `{"name":"bad\u0000name","color":"#ff0000"}`},
		{"name", `{"name":"bad\nname","color":"#ff0000"}`},
		{"name", `{"name":null,"color":"#ff0000"}`},
		{"description", fmt.Sprintf(`{"name":"A","color":"#ff0000","description":%q}`, strings.Repeat("界", 201))},
		{"description", `{"name":"A","color":"#ff0000","description":"x\u0000y"}`},
		{"workspace_id", `{"name":"A","color":"#ff0000","workspace_id":null}`},
		{"", `[]`},
		{"", `null`},
	} {
		resp, body := f.labelRequest(t, "POST", "", tc.input)
		assertStatusError(t, resp, body, 400, "validation", tc.field)
	}
	f.createLabel(t, fmt.Sprintf(`{"name":%q,"color":"#ff0000"}`, strings.Repeat("界", 48)))
	for _, tc := range []struct{ field, input string }{
		{"color", `{"color":"blue"}`},
		{"name", `{"name":""}`},
		{"color", `{"color":null}`},
		{"id", `{"id":"` + uuid.NewString() + `"}`},
		{"created_at", `{"created_at":"2026-01-01T00:00:00Z"}`},
	} {
		resp, body := f.labelRequest(t, "PATCH", "/"+id, tc.input)
		assertStatusError(t, resp, body, 400, "validation", tc.field)
	}
}

func TestLabelsAreWorkspaceScoped(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	id, _ := f.createLabel(t, `{"name":"Bug","color":"#ff0000"}`)
	other := f
	other.ws = f.otherWorkspace(t)
	if rows := other.labels(t); len(rows) != 0 {
		t.Fatalf("other workspace labels = %v, want none", rows)
	}
	// The same name is free in another workspace.
	other.createLabel(t, `{"name":"bug","color":"#ff0000"}`)
	for _, method := range []string{"PATCH", "DELETE"} {
		resp, body := other.labelRequest(t, method, "/"+id, `{"name":"Stolen"}`)
		assertStatusError(t, resp, body, 404, "not_found", "")
	}
	resp, body := issueFixture{other}.request(t, "POST", "", fmt.Sprintf(`{"title":"Cross","label_ids":[%q]}`, id))
	assertStatusError(t, resp, body, 400, "validation", "label_ids")
}

func TestMemberCannotWriteLabels(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	id, _ := f.createLabel(t, `{"name":"Bug","color":"#ff0000"}`)
	member, _ := f.member(t, f.ws, "label-member@x.com", "member")
	if rows := member.labels(t); len(rows) != 1 {
		t.Fatalf("member labels = %v, want one", rows)
	}
	for _, tc := range []struct{ method, path, body string }{
		{"POST", "", `{"name":"QA","color":"#000000"}`},
		{"PATCH", "/" + id, `{"name":"Renamed"}`},
		{"DELETE", "/" + id, ""},
	} {
		resp, body := member.labelRequest(t, tc.method, tc.path, tc.body)
		assertStatusError(t, resp, body, 403, "forbidden", "")
	}
	// Members can still apply existing labels to issues.
	_, issue := issueFixture{member}.create(t, fmt.Sprintf(`{"title":"Tagged","label_ids":[%q]}`, id))
	assertIssueLabels(t, issue, id)

	admin, _ := f.member(t, f.ws, "label-admin@x.com", "admin")
	admin.createLabel(t, `{"name":"QA","color":"#000000"}`)
}

func TestRunTokenCanReadLabelsButNotWriteThem(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	id, _ := f.createLabel(t, `{"name":"Bug","color":"#ff0000"}`)
	resp, body := f.runRequest(t, "GET", "/api/labels", "")
	rows := attachmentRows(t, projectFields(t, resp, body, 200)["labels"])
	if len(rows) != 1 || string(rows[0]["id"]) != jsonString(id) {
		t.Fatalf("run token labels = %s", body)
	}
	resp, body = f.runRequest(t, "GET", f.issuePath, "")
	assertIssueLabels(t, projectFields(t, resp, body, 200))
	for _, tc := range []struct{ method, path string }{
		{"POST", "/api/labels"}, {"PATCH", "/api/labels/" + id}, {"DELETE", "/api/labels/" + id},
		{"PATCH", "/api/workspace"},
	} {
		resp, body := f.runRequest(t, tc.method, tc.path, `{"name":"x","color":"#000000"}`)
		assertStatusError(t, resp, body, 403, "forbidden", "")
	}
	resp, body = f.runRequest(t, "POST", "/api/issues", fmt.Sprintf(`{"title":"x","label_ids":[%q]}`, id))
	assertStatusError(t, resp, body, 403, "forbidden", "")
}

func TestIssueLabelsCreateUpdateAndClear(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	bug, _ := f.createLabel(t, `{"name":"bug","color":"#ff0000"}`)
	api, _ := f.createLabel(t, `{"name":"API","color":"#0000ff"}`)
	ux, _ := f.createLabel(t, `{"name":"ux","color":"#00ff00"}`)

	_, plain := f.create(t, `{"title":"Plain"}`)
	issueField(t, plain, "labels", "[]")

	path, issue := f.create(t, fmt.Sprintf(`{"title":"Tagged","label_ids":[%q,%q,%q]}`, bug, api, bug))
	assertIssueLabels(t, issue, api, bug)
	revision, updatedAt := string(issue["revision"]), string(issue["updated_at"])

	resp, body := f.request(t, "GET", path, "")
	assertIssueLabels(t, projectFields(t, resp, body, 200), api, bug)

	f.server.Clock.Advance(time.Second)
	updated := f.write(t, "PATCH", path, fmt.Sprintf(`{"label_ids":[%q]}`, ux), 200)
	assertIssueLabels(t, updated, ux)
	issueField(t, updated, "revision", revision)
	if string(updated["updated_at"]) == updatedAt {
		t.Errorf("updated_at = %s, want a new timestamp after a label change", updated["updated_at"])
	}

	// Repeating the same set is a no-op.
	f.server.Clock.Advance(time.Second)
	same := f.write(t, "PATCH", path, fmt.Sprintf(`{"label_ids":[%q]}`, ux), 200)
	issueField(t, same, "updated_at", string(updated["updated_at"]))

	// Other edits leave labels alone.
	edited := f.write(t, "PATCH", path, `{"priority":"high"}`, 200)
	assertIssueLabels(t, edited, ux)

	cleared := f.write(t, "PATCH", path, `{"label_ids":[]}`, 200)
	issueField(t, cleared, "labels", "[]")
	var count int
	if err := f.server.Pool.QueryRow(t.Context(), "SELECT count(*) FROM issue_labels WHERE workspace_id = $1", f.ws).Scan(&count); err != nil || count != 0 {
		t.Fatalf("issue_labels rows = %d, %v, want 0", count, err)
	}

	tooMany := make([]string, 21)
	for i := range tooMany {
		tooMany[i] = jsonString(uuid.NewString())
	}
	for _, input := range []string{
		`{"label_ids":null}`, `{"label_ids":"` + bug + `"}`, `{"label_ids":["not-a-uuid"]}`, `{"label_ids":[null]}`,
		`{"label_ids":[{}]}`, `{"label_ids":["00000000-0000-0000-0000-000000000000"]}`,
		`{"label_ids":["` + uuid.NewString() + `"]}`, `{"label_ids":[` + strings.Join(tooMany, ",") + `]}`,
		`{"label_ids":["` + strings.ReplaceAll(bug, "-", "") + `"]}`,
	} {
		resp, body := f.request(t, "PATCH", path, input)
		assertStatusError(t, resp, body, 400, "validation", "label_ids")
		resp, body = f.request(t, "POST", "", `{"title":"Rejected",`+strings.TrimPrefix(input, "{"))
		assertStatusError(t, resp, body, 400, "validation", "label_ids")
	}
	// A rejected create does not burn an issue number.
	_, next := f.create(t, `{"title":"Next"}`)
	issueField(t, next, "number", "3")
	resp, body = f.request(t, "GET", path, "")
	issueField(t, projectFields(t, resp, body, 200), "labels", "[]")
}

func TestIssueLabelsOnListChildrenMoveAndRealtime(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	bug, _ := f.createLabel(t, `{"name":"bug","color":"#ff0000"}`)
	api, _ := f.createLabel(t, `{"name":"api","color":"#0000ff"}`)
	parent, _ := f.create(t, fmt.Sprintf(`{"title":"Parent","label_ids":[%q]}`, bug))
	child, _ := f.create(t, fmt.Sprintf(`{"title":"Child","parent_id":%q,"label_ids":[%q,%q]}`, parent[1:], bug, api))
	f.create(t, fmt.Sprintf(`{"title":"Sibling","parent_id":%q}`, parent[1:]))

	rows, _ := f.list(t, "?sort=number")
	if len(rows) != 3 {
		t.Fatalf("issues = %d, want 3", len(rows))
	}
	assertIssueLabels(t, rows[0], bug)
	assertIssueLabels(t, rows[1], api, bug)
	assertIssueLabels(t, rows[2])

	children, _ := f.list(t, parent+"/children")
	if len(children) != 2 {
		t.Fatalf("children = %d, want 2", len(children))
	}
	assertIssueLabels(t, children[0], api, bug)
	assertIssueLabels(t, children[1])

	moved := f.write(t, "POST", child+"/move", `{"status_key":"in_progress"}`, 200)
	assertIssueLabels(t, moved, api, bug)

	conn := openRealtime(t, f.projectFixture)
	f.write(t, "PATCH", child, fmt.Sprintf(`{"label_ids":[%q]}`, api), 200)
	event := expectRealtime(t, conn, f.ws, "issue:updated")[0]
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	assertIssueLabels(t, payload, api)

	// Deleting the parent republishes its detached children with their labels.
	resp, body := f.request(t, "DELETE", parent, "")
	if resp.StatusCode != 204 {
		t.Fatalf("delete parent = %d %s", resp.StatusCode, body)
	}
	events := expectRealtime(t, conn, f.ws, "issue:deleted", "issue:updated", "issue:updated")
	seen := map[string]bool{}
	for _, event := range events[1:] {
		var issue map[string]json.RawMessage
		if err := json.Unmarshal(event.Payload, &issue); err != nil {
			t.Fatal(err)
		}
		labels := issueLabelIDs(t, issue)
		seen[strings.Join(labels, ",")] = true
	}
	if !seen[api] || !seen[""] {
		t.Errorf("detached child labels = %v, want [api] and []", seen)
	}
}

func TestDeletingLabelDetachesItFromIssues(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	bug, _ := f.createLabel(t, `{"name":"bug","color":"#ff0000"}`)
	api, _ := f.createLabel(t, `{"name":"api","color":"#0000ff"}`)
	first, _ := f.create(t, fmt.Sprintf(`{"title":"First","label_ids":[%q,%q]}`, bug, api))
	second, _ := f.create(t, fmt.Sprintf(`{"title":"Second","label_ids":[%q]}`, bug))

	conn := openRealtime(t, f.projectFixture)
	resp, body := f.labelRequest(t, "DELETE", "/"+bug, "")
	if resp.StatusCode != 204 {
		t.Fatalf("delete label = %d %s", resp.StatusCode, body)
	}
	expectPayload(t, conn, f.ws, "label:changed", fmt.Sprintf(`{"id":%q}`, bug))

	resp, body = f.request(t, "GET", first, "")
	assertIssueLabels(t, projectFields(t, resp, body, 200), api)
	resp, body = f.request(t, "GET", second, "")
	issueField(t, projectFields(t, resp, body, 200), "labels", "[]")
	var count int
	if err := f.server.Pool.QueryRow(t.Context(), "SELECT count(*) FROM issue_labels WHERE workspace_id = $1 AND label_id = $2", f.ws, bug).Scan(&count); err != nil || count != 0 {
		t.Fatalf("issue_labels for deleted label = %d, %v", count, err)
	}
	resp, body = f.request(t, "PATCH", second, fmt.Sprintf(`{"label_ids":[%q]}`, bug))
	assertStatusError(t, resp, body, 400, "validation", "label_ids")
}

func TestDeletingIssueRemovesItsLabelLinks(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	bug, _ := f.createLabel(t, `{"name":"bug","color":"#ff0000"}`)
	gone, _ := f.create(t, fmt.Sprintf(`{"title":"Gone","label_ids":[%q]}`, bug))
	kept, _ := f.create(t, fmt.Sprintf(`{"title":"Kept","label_ids":[%q]}`, bug))
	resp, body := f.request(t, "DELETE", gone, "")
	if resp.StatusCode != 204 {
		t.Fatalf("delete issue = %d %s", resp.StatusCode, body)
	}
	var issues []uuid.UUID
	rows, err := f.server.Pool.Query(t.Context(), "SELECT issue_id FROM issue_labels WHERE workspace_id = $1", f.ws)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		issues = append(issues, id)
	}
	if rows.Err() != nil || len(issues) != 1 || "/"+issues[0].String() != kept {
		t.Fatalf("remaining issue_labels = %v, %v, want only %s", issues, rows.Err(), kept)
	}
	if labels := f.labels(t); len(labels) != 1 {
		t.Fatalf("labels after issue delete = %v, want the label kept", labels)
	}
}

func TestIssueListFiltersByLabelAndCreator(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	bug, _ := f.createLabel(t, `{"name":"bug","color":"#ff0000"}`)
	api, _ := f.createLabel(t, `{"name":"api","color":"#0000ff"}`)
	f.create(t, fmt.Sprintf(`{"title":"One","label_ids":[%q]}`, bug))
	f.create(t, fmt.Sprintf(`{"title":"Two","label_ids":[%q,%q]}`, bug, api))
	member, memberID := f.member(t, f.ws, "creator-filter@x.com", "member")
	issueFixture{member}.create(t, fmt.Sprintf(`{"title":"Three","label_ids":[%q]}`, api))
	var owner uuid.UUID
	if err := f.server.Pool.QueryRow(t.Context(), "SELECT user_id FROM members WHERE workspace_id = $1 AND role = 'owner'", f.ws).Scan(&owner); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		query string
		want  []int
	}{
		{"label_id=" + bug, []int{1, 2}},
		{"label_id=" + api, []int{2, 3}},
		{"label_id=" + uuid.NewString(), []int{}},
		{"creator=member:" + owner.String(), []int{1, 2}},
		{"creator=member:" + memberID.String(), []int{3}},
		{"creator=agent:" + memberID.String(), []int{}},
		{"creator=member:" + owner.String() + "&label_id=" + api, []int{2}},
	} {
		rows, _ := f.list(t, "?sort=number&"+tc.query)
		if got := issueNumbers(rows); !slices.Equal(got, tc.want) {
			t.Errorf("%s = %v, want %v", tc.query, got, tc.want)
		}
	}
	for _, tc := range []struct{ field, query string }{
		{"label_id", "label_id=bug"},
		{"label_id", "label_id="},
		{"creator", "creator=" + owner.String()},
		{"creator", "creator=squad:" + owner.String()},
		{"creator", "creator=member:nope"},
		{"creator", "creator=none"},
	} {
		resp, body := f.request(t, "GET", "?"+tc.query, "")
		assertStatusError(t, resp, body, 400, "validation", tc.field)
	}
}

func TestLabelWritesPublishRealtime(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	conn := openRealtime(t, f)
	id, _ := f.createLabel(t, `{"name":"bug","color":"#ff0000"}`)
	want := fmt.Sprintf(`{"id":%q}`, id)
	expectPayload(t, conn, f.ws, "label:changed", want)
	// An unchanged update publishes nothing; the next event must be the real rename.
	resp, body := f.labelRequest(t, "PATCH", "/"+id, `{"name":"bug","color":"#FF0000"}`)
	projectFields(t, resp, body, 200)
	resp, body = f.labelRequest(t, "PATCH", "/"+id, `{"name":"Bug"}`)
	projectFields(t, resp, body, 200)
	expectPayload(t, conn, f.ws, "label:changed", want)
}
