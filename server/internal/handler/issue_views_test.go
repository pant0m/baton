package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/testutil"
)

func (f projectFixture) viewRequest(t *testing.T, method, suffix, input string) (*http.Response, string) {
	t.Helper()
	return workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, method, "/api/issue-views"+suffix, input)
}

func (f projectFixture) createView(t *testing.T, input string) (string, map[string]json.RawMessage) {
	t.Helper()
	resp, body := f.viewRequest(t, "POST", "", input)
	fields := projectFields(t, resp, body, 201)
	var id uuid.UUID
	if err := json.Unmarshal(fields["id"], &id); err != nil || id == uuid.Nil {
		t.Fatalf("view id = %s", fields["id"])
	}
	return id.String(), fields
}

func (f projectFixture) viewNames(t *testing.T, query string) []string {
	t.Helper()
	resp, body := f.viewRequest(t, "GET", query, "")
	rows := attachmentRows(t, projectFields(t, resp, body, 200)["views"])
	names := make([]string, 0, len(rows))
	for _, row := range rows {
		var name string
		if err := json.Unmarshal(row["name"], &name); err != nil {
			t.Fatalf("view name = %s", row["name"])
		}
		names = append(names, name)
	}
	return names
}

func (f projectFixture) userID(t *testing.T) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := f.server.Pool.QueryRow(t.Context(), "SELECT user_id FROM members WHERE workspace_id = $1 AND role = 'owner'", f.ws).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func viewFilters(t *testing.T, fields map[string]json.RawMessage) map[string]json.RawMessage {
	t.Helper()
	var filters map[string]json.RawMessage
	if err := json.Unmarshal(fields["filters"], &filters); err != nil || filters == nil {
		t.Fatalf("filters = %s, want an object", fields["filters"])
	}
	return filters
}

func TestIssueViewCRUD(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	owner := f.userID(t)
	if names := f.viewNames(t, ""); len(names) != 0 {
		t.Fatalf("initial views = %v, want none", names)
	}
	projectPath, _ := f.create(t, `{"name":"Atlas"}`)
	projectID := strings.TrimPrefix(projectPath, "/")
	labelID, _ := f.createLabel(t, `{"name":"Bug","color":"#ff0000"}`)
	input := fmt.Sprintf(`{"name":"  Release triage  ","layout":"list","filters":{
		"q":" login ","project_id":%q,"assignee":"member:%s","priority":"high","label_id":%q,
		"status_keys":["todo","in_progress","todo"],"hidden_columns":["done","cancelled","retired"]}}`, projectID, owner, labelID)
	id, created := f.createView(t, input)
	assertWorkflowKeys(t, created, "id", "name", "project_id", "layout", "filters", "unavailable_filters", "shared", "owner", "mine", "created_at", "updated_at")
	issueField(t, created, "name", `"Release triage"`)
	issueField(t, created, "project_id", "null")
	issueField(t, created, "layout", `"list"`)
	issueField(t, created, "shared", "false")
	issueField(t, created, "mine", "true")
	issueField(t, created, "unavailable_filters", "[]")
	issueField(t, created, "owner", fmt.Sprintf(`{"id":%q,"name":"alice"}`, owner))
	filters := viewFilters(t, created)
	assertWorkflowKeys(t, filters, "q", "project_id", "assignee", "priority", "label_id", "status_keys", "hidden_columns")
	issueField(t, filters, "q", `"login"`)
	issueField(t, filters, "project_id", jsonString(projectID))
	issueField(t, filters, "assignee", jsonString("member:"+owner.String()))
	issueField(t, filters, "status_keys", `["in_progress","todo"]`)
	// Hidden columns are kept as sent: hiding a column that does not exist has no effect.
	issueField(t, filters, "hidden_columns", `["cancelled","done","retired"]`)

	resp, body := f.viewRequest(t, "GET", "/"+id, "")
	if got := projectFields(t, resp, body, 200); string(got["filters"]) != string(created["filters"]) {
		t.Errorf("GET filters = %s, want %s", got["filters"], created["filters"])
	}
	_, minimal := f.createView(t, `{"name":"All","layout":"board","filters":{}}`)
	issueField(t, minimal, "filters", `{"status_keys":[],"hidden_columns":[]}`)
	_, swimlane := f.createView(t, `{"name":"Parent lanes","layout":"swimlane","filters":{}}`)
	issueField(t, swimlane, "layout", `"swimlane"`)
	if names := f.viewNames(t, ""); !slices.Equal(names, []string{"All", "Parent lanes", "Release triage"}) {
		t.Errorf("views = %v, want name order", names)
	}

	resp, body = f.viewRequest(t, "PATCH", "/"+id, `{"name":"Triage","layout":"board","shared":true,"filters":{"priority":"low"}}`)
	updated := projectFields(t, resp, body, 200)
	issueField(t, updated, "name", `"Triage"`)
	issueField(t, updated, "layout", `"board"`)
	issueField(t, updated, "shared", "true")
	issueField(t, updated, "filters", `{"priority":"low","status_keys":[],"hidden_columns":[]}`)
	// Fields that are not sent keep their value.
	resp, body = f.viewRequest(t, "PATCH", "/"+id, `{"shared":false}`)
	kept := projectFields(t, resp, body, 200)
	issueField(t, kept, "name", `"Triage"`)
	issueField(t, kept, "shared", "false")
	issueField(t, kept, "filters", `{"priority":"low","status_keys":[],"hidden_columns":[]}`)

	resp, body = f.viewRequest(t, "DELETE", "/"+id, "")
	if resp.StatusCode != 204 || body != "" {
		t.Fatalf("DELETE = %d %s, want empty 204", resp.StatusCode, body)
	}
	for _, method := range []string{"GET", "PATCH", "DELETE"} {
		resp, body = f.viewRequest(t, method, "/"+id, `{"name":"Gone"}`)
		assertStatusError(t, resp, body, 404, "not_found", "")
		resp, body = f.viewRequest(t, method, "/not-a-uuid", `{"name":"Gone"}`)
		assertStatusError(t, resp, body, 404, "not_found", "")
	}
}

func TestIssueViewVisibility(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	owner := f.userID(t)
	other, _ := f.member(t, f.ws, "view-reader@x.com", "admin")
	outsider, _ := f.member(t, f.otherWorkspace(t), "view-outsider@x.com", "owner")
	id, _ := f.createView(t, `{"name":"Mine","layout":"board","filters":{"priority":"high"}}`)

	for _, reader := range []projectFixture{other, outsider} {
		for _, method := range []string{"GET", "PATCH", "DELETE"} {
			resp, body := reader.viewRequest(t, method, "/"+id, `{"name":"Taken over"}`)
			assertStatusError(t, resp, body, 404, "not_found", "")
		}
		if names := reader.viewNames(t, ""); len(names) != 0 {
			t.Errorf("views for another member = %v, want none", names)
		}
	}

	resp, body := f.viewRequest(t, "PATCH", "/"+id, `{"shared":true}`)
	projectFields(t, resp, body, 200)
	resp, body = other.viewRequest(t, "GET", "/"+id, "")
	shared := projectFields(t, resp, body, 200)
	issueField(t, shared, "mine", "false")
	issueField(t, shared, "shared", "true")
	issueField(t, shared, "owner", fmt.Sprintf(`{"id":%q,"name":"alice"}`, owner))
	issueField(t, shared, "filters", `{"priority":"high","status_keys":[],"hidden_columns":[]}`)
	other.createView(t, `{"name":"Another","layout":"board","filters":{}}`)
	if names := other.viewNames(t, ""); !slices.Equal(names, []string{"Another", "Mine"}) {
		t.Errorf("views with a shared one = %v, want own views first", names)
	}
	// A shared view is readable, never writable, even for a workspace admin.
	for _, method := range []string{"PATCH", "DELETE"} {
		resp, body = other.viewRequest(t, method, "/"+id, `{"name":"Taken over"}`)
		assertStatusError(t, resp, body, 403, "forbidden", "")
	}
	// Sharing is scoped to the workspace.
	resp, body = outsider.viewRequest(t, "GET", "/"+id, "")
	assertStatusError(t, resp, body, 404, "not_found", "")
	if names := outsider.viewNames(t, ""); len(names) != 0 {
		t.Errorf("views in another workspace = %v, want none", names)
	}

	resp, body = f.viewRequest(t, "PATCH", "/"+id, `{"shared":false}`)
	projectFields(t, resp, body, 200)
	resp, body = other.viewRequest(t, "GET", "/"+id, "")
	assertStatusError(t, resp, body, 404, "not_found", "")
	if names := other.viewNames(t, ""); !slices.Equal(names, []string{"Another"}) {
		t.Errorf("views after unsharing = %v", names)
	}
	resp, body = f.viewRequest(t, "GET", "/"+id, "")
	issueField(t, projectFields(t, resp, body, 200), "name", `"Mine"`)
}

func TestSharedIssueViewRemainsAvailableAfterMemberDeparture(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	author, authorID := f.member(t, f.ws, "view-author@x.com", "member")
	// Another membership keeps the author signed in, so the view's own checks answer.
	testutil.AddWorkspaceMember(t, f.server.Pool, f.otherWorkspace(t), authorID, "member")
	id, _ := author.createView(t, `{"name":"Handover","layout":"board","shared":true,"filters":{}}`)
	resp, body := f.viewRequest(t, "GET", "/"+id, "")
	projectFields(t, resp, body, 200)
	if names := f.viewNames(t, ""); !slices.Equal(names, []string{"Handover"}) {
		t.Fatalf("views = %v, want the shared view", names)
	}

	resp, body = collaborationRequest(t, f, "DELETE", "/api/members/"+authorID.String(), "")
	if resp.StatusCode != 204 {
		t.Fatalf("remove member = %d %s", resp.StatusCode, body)
	}
	resp, body = f.viewRequest(t, "GET", "/"+id, "")
	projectFields(t, resp, body, 200)
	if names := f.viewNames(t, ""); !slices.Equal(names, []string{"Handover"}) {
		t.Errorf("views after departure = %v, want the shared view", names)
	}
	for _, method := range []string{"GET", "PATCH", "DELETE"} {
		resp, _ = author.viewRequest(t, method, "/"+id, `{"shared":true}`)
		if resp.StatusCode != 403 && resp.StatusCode != 404 {
			t.Errorf("%s by the removed owner = %d, want no access", method, resp.StatusCode)
		}
	}
}

func TestIssueViewNamesAreUniquePerOwnerAndScope(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	other, _ := f.member(t, f.ws, "view-namesake@x.com", "member")
	projectPath, _ := f.create(t, `{"name":"Atlas"}`)
	projectID := strings.TrimPrefix(projectPath, "/")
	id, _ := f.createView(t, `{"name":"Triage","layout":"board","filters":{}}`)
	f.createView(t, `{"name":"Backlog","layout":"board","filters":{}}`)
	for _, name := range []string{"Triage", "triage", " TRIAGE "} {
		resp, body := f.viewRequest(t, "POST", "", fmt.Sprintf(`{"name":%q,"layout":"list","filters":{}}`, name))
		assertStatusError(t, resp, body, 409, "issue_view_name_taken", "name")
	}
	resp, body := f.viewRequest(t, "PATCH", "/"+id, `{"name":"BACKLOG"}`)
	assertStatusError(t, resp, body, 409, "issue_view_name_taken", "name")
	// Changing only the case of its own name is allowed.
	resp, body = f.viewRequest(t, "PATCH", "/"+id, `{"name":"TRIAGE"}`)
	issueField(t, projectFields(t, resp, body, 200), "name", `"TRIAGE"`)

	// Another scope and another owner each have their own namespace.
	f.createView(t, fmt.Sprintf(`{"name":"triage","layout":"board","project_id":%q,"filters":{}}`, projectID))
	resp, body = f.viewRequest(t, "POST", "", fmt.Sprintf(`{"name":"Triage","layout":"board","project_id":%q,"filters":{}}`, projectID))
	assertStatusError(t, resp, body, 409, "issue_view_name_taken", "name")
	other.createView(t, `{"name":"triage","layout":"board","shared":true,"filters":{}}`)
}

func TestIssueViewValidation(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	id, _ := f.createView(t, `{"name":"Valid","layout":"board","filters":{}}`)
	missing := uuid.NewString()
	for _, tc := range []struct{ field, input string }{
		{"name", `{"layout":"board","filters":{}}`},
		{"name", `{"name":"  ","layout":"board","filters":{}}`},
		{"name", `{"name":null,"layout":"board","filters":{}}`},
		{"name", `{"name":"bad\nname","layout":"board","filters":{}}`},
		{"name", fmt.Sprintf(`{"name":%q,"layout":"board","filters":{}}`, strings.Repeat("界", 61))},
		{"layout", `{"name":"A","filters":{}}`},
		{"layout", `{"name":"A","layout":"calendar","filters":{}}`},
		{"filters", `{"name":"A","layout":"board"}`},
		{"filters", `{"name":"A","layout":"board","filters":[]}`},
		{"filters.sort", `{"name":"A","layout":"board","filters":{"sort":"updated"}}`},
		{"filters.priority", `{"name":"A","layout":"board","filters":{"priority":"critical"}}`},
		{"shared", `{"name":"A","layout":"board","filters":{},"shared":"yes"}`},
		{"project_id", `{"name":"A","layout":"board","filters":{},"project_id":"atlas"}`},
		{"project_id", fmt.Sprintf(`{"name":"A","layout":"board","filters":{},"project_id":%q}`, missing)},
		{"owner_id", fmt.Sprintf(`{"name":"A","layout":"board","filters":{},"owner_id":%q}`, missing)},
		{"workspace_id", `{"name":"A","layout":"board","filters":{},"workspace_id":null}`},
		// References must exist when the view is written.
		{"filters.project_id", fmt.Sprintf(`{"name":"A","layout":"board","filters":{"project_id":%q}}`, missing)},
		{"filters.label_id", fmt.Sprintf(`{"name":"A","layout":"board","filters":{"label_id":%q}}`, missing)},
		{"filters.status_keys", `{"name":"A","layout":"board","filters":{"status_keys":["todo","retired"]}}`},
		{"filters.assignee", fmt.Sprintf(`{"name":"A","layout":"board","filters":{"assignee":"member:%s"}}`, missing)},
		{"filters.assignee", fmt.Sprintf(`{"name":"A","layout":"board","filters":{"assignee":"agent:%s"}}`, missing)},
		{"filters.assignee", fmt.Sprintf(`{"name":"A","layout":"board","filters":{"assignee":"squad:%s"}}`, missing)},
		{"", `[]`},
		{"", `null`},
	} {
		resp, body := f.viewRequest(t, "POST", "", tc.input)
		assertStatusError(t, resp, body, 400, "validation", tc.field)
	}
	for _, tc := range []struct{ field, input string }{
		{"name", `{"name":""}`},
		{"layout", `{"layout":"calendar"}`},
		{"filters.q", `{"filters":{"q":7}}`},
		{"shared", `{"shared":null}`},
		// A view cannot move to another page.
		{"project_id", `{"project_id":null}`},
		{"", `[]`},
	} {
		resp, body := f.viewRequest(t, "PATCH", "/"+id, tc.input)
		assertStatusError(t, resp, body, 400, "validation", tc.field)
	}
	f.createView(t, fmt.Sprintf(`{"name":%q,"layout":"board","filters":{}}`, strings.Repeat("界", 60)))
	for _, query := range []string{"?project_id=atlas", "?project_id=", "?owner=me"} {
		resp, body := f.viewRequest(t, "GET", query, "")
		if resp.StatusCode != 400 {
			t.Errorf("GET %s = %d %s, want 400", query, resp.StatusCode, body)
		}
	}
	if names := f.viewNames(t, ""); len(names) != 2 {
		t.Errorf("views after rejected writes = %v, want two", names)
	}
}

func seedViews(t *testing.T, f projectFixture, owner uuid.UUID, count int) {
	t.Helper()
	_, err := f.server.Pool.Exec(t.Context(), `INSERT INTO issue_views (workspace_id, owner_id, name, layout, filters, created_at, updated_at)
		SELECT $1, $2, 'Seed ' || n, 'board', '{"status_keys":[],"hidden_columns":[]}', now(), now() FROM generate_series(1, $3::int) AS n`, f.ws, owner, count)
	if err != nil {
		t.Fatal(err)
	}
}

func TestIssueViewLimitPerMember(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	owner := f.userID(t)
	other, _ := f.member(t, f.ws, "view-collector@x.com", "member")
	projectPath, _ := f.create(t, `{"name":"Atlas"}`)
	seedViews(t, f, owner, 49)

	// Concurrent creates cannot both take the last slot, and views of every page share the limit.
	inputs := []string{
		`{"name":"Last one","layout":"board","filters":{}}`,
		fmt.Sprintf(`{"name":"Last one","layout":"board","filters":{},"project_id":%q}`, strings.TrimPrefix(projectPath, "/")),
	}
	statuses := make([]int, len(inputs))
	var wg sync.WaitGroup
	for i, input := range inputs {
		wg.Go(func() {
			resp, _ := f.viewRequest(t, "POST", "", input)
			statuses[i] = resp.StatusCode
		})
	}
	wg.Wait()
	slices.Sort(statuses)
	if !slices.Equal(statuses, []int{201, 409}) {
		t.Fatalf("concurrent creates at the limit = %v, want one 201 and one 409", statuses)
	}
	resp, body := f.viewRequest(t, "POST", "", `{"name":"Beyond","layout":"board","filters":{}}`)
	assertStatusError(t, resp, body, 409, "issue_view_limit", "")
	var count int
	if err := f.server.Pool.QueryRow(t.Context(), "SELECT count(*) FROM issue_views WHERE workspace_id=$1 AND owner_id=$2", f.ws, owner).Scan(&count); err != nil || count != 50 {
		t.Fatalf("stored views = %d (%v), want 50", count, err)
	}
	// The limit is per member.
	other.createView(t, `{"name":"Beyond","layout":"board","filters":{}}`)
}

func TestIssueViewDropsReferencesThatNoLongerExist(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	projectPath, _ := f.create(t, `{"name":"Atlas"}`)
	projectID := strings.TrimPrefix(projectPath, "/")
	labelID, _ := f.createLabel(t, `{"name":"Bug","color":"#ff0000"}`)
	resp, body := statusRequest(t, f.client, f.server, f.ws, f.csrf, "POST", "", `{"name":"Staging","category":"started"}`)
	var status struct{ Key string }
	if err := json.Unmarshal([]byte(body), &status); err != nil || resp.StatusCode != 201 || status.Key == "" {
		t.Fatalf("create status = %d %s", resp.StatusCode, body)
	}
	departed, departedID := f.member(t, f.ws, "view-assignee@x.com", "member")
	_ = departed
	id, created := f.createView(t, fmt.Sprintf(`{"name":"Stale","layout":"board","shared":true,"filters":{
		"q":"login","project_id":%q,"label_id":%q,"assignee":"member:%s","priority":"high",
		"status_keys":["todo",%q],"hidden_columns":["done",%q]}}`, projectID, labelID, departedID, status.Key, status.Key))
	issueField(t, created, "unavailable_filters", "[]")

	resp, body = f.request(t, "DELETE", projectPath, "")
	if resp.StatusCode != 204 {
		t.Fatalf("delete project = %d %s", resp.StatusCode, body)
	}
	resp, body = f.labelRequest(t, "DELETE", "/"+labelID, "")
	if resp.StatusCode != 204 {
		t.Fatalf("delete label = %d %s", resp.StatusCode, body)
	}
	resp, body = statusRequest(t, f.client, f.server, f.ws, f.csrf, "DELETE", "/"+status.Key, "")
	if resp.StatusCode != 204 {
		t.Fatalf("archive status = %d %s", resp.StatusCode, body)
	}
	if _, err := f.server.Pool.Exec(t.Context(), "DELETE FROM members WHERE workspace_id=$1 AND user_id=$2", f.ws, departedID); err != nil {
		t.Fatal(err)
	}

	check := func(view map[string]json.RawMessage) {
		t.Helper()
		issueField(t, view, "filters", fmt.Sprintf(`{"q":"login","priority":"high","status_keys":["todo"],"hidden_columns":["done",%q]}`, status.Key))
		issueField(t, view, "unavailable_filters", `["project_id","assignee","label_id","status_keys"]`)
	}
	resp, body = f.viewRequest(t, "GET", "/"+id, "")
	check(projectFields(t, resp, body, 200))
	resp, body = f.viewRequest(t, "GET", "", "")
	rows := attachmentRows(t, projectFields(t, resp, body, 200)["views"])
	if len(rows) != 1 {
		t.Fatalf("views = %s, want one", body)
	}
	check(rows[0])
	// Renaming keeps the stored conditions; saving the conditions the reader was given clears the stale ones.
	resp, body = f.viewRequest(t, "PATCH", "/"+id, `{"name":"Still stale"}`)
	check(projectFields(t, resp, body, 200))
	resp, body = f.viewRequest(t, "PATCH", "/"+id, `{"filters":{"q":"login","priority":"high","status_keys":["todo"],"hidden_columns":["done"]}}`)
	issueField(t, projectFields(t, resp, body, 200), "unavailable_filters", "[]")
}

func TestIssueViewsAreScopedToTheirPage(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	atlasPath, _ := f.create(t, `{"name":"Atlas"}`)
	borealPath, _ := f.create(t, `{"name":"Boreal"}`)
	atlas, boreal := strings.TrimPrefix(atlasPath, "/"), strings.TrimPrefix(borealPath, "/")
	other, _ := f.member(t, f.ws, "view-project-reader@x.com", "member")

	f.createView(t, `{"name":"Workspace","layout":"board","filters":{}}`)
	id, created := f.createView(t, fmt.Sprintf(`{"name":"Atlas sprint","layout":"list","shared":true,"project_id":%q,"filters":{"priority":"high"}}`, atlas))
	issueField(t, created, "project_id", jsonString(atlas))
	f.createView(t, fmt.Sprintf(`{"name":"Boreal sprint","layout":"board","project_id":%q,"filters":{}}`, boreal))
	// The page already fixes the project, so a project view cannot also filter by one.
	resp, body := f.viewRequest(t, "POST", "", fmt.Sprintf(`{"name":"Crossed","layout":"board","project_id":%q,"filters":{"project_id":%q}}`, atlas, boreal))
	assertStatusError(t, resp, body, 400, "validation", "filters.project_id")

	for query, want := range map[string][]string{
		"":                                {"Workspace"},
		"?project_id=" + atlas:            {"Atlas sprint"},
		"?project_id=" + boreal:           {"Boreal sprint"},
		"?project_id=" + uuid.NewString(): {},
	} {
		if names := f.viewNames(t, query); !slices.Equal(names, want) {
			t.Errorf("views for %q = %v, want %v", query, names, want)
		}
	}
	if names := other.viewNames(t, "?project_id="+atlas); !slices.Equal(names, []string{"Atlas sprint"}) {
		t.Errorf("shared project views = %v", names)
	}
	if names := other.viewNames(t, ""); len(names) != 0 {
		t.Errorf("issues page views for another member = %v, want none", names)
	}

	resp, body = f.request(t, "DELETE", atlasPath, "")
	if resp.StatusCode != 204 {
		t.Fatalf("delete project = %d %s", resp.StatusCode, body)
	}
	resp, body = f.viewRequest(t, "GET", "/"+id, "")
	assertStatusError(t, resp, body, 404, "not_found", "")
	var remaining []string
	rows, err := f.server.Pool.Query(t.Context(), "SELECT name FROM issue_views WHERE workspace_id=$1 ORDER BY name", f.ws)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		remaining = append(remaining, name)
	}
	if !slices.Equal(remaining, []string{"Boreal sprint", "Workspace"}) {
		t.Errorf("views after deleting the project = %v", remaining)
	}
}

func TestIssueViewEventReachesOnlyThoseWhoCanSeeTheView(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	member, _ := f.member(t, f.ws, "realtime-view@example.com", "member")
	owner := openRealtime(t, f)
	other := openRealtime(t, member)
	id, _ := f.createView(t, `{"name":"Private","layout":"board","filters":{}}`)
	changed := fmt.Sprintf(`{"id":%q}`, id)
	expectPayload(t, owner, f.ws, "issue_view:changed", changed)
	realtimeRequest(t, f, "PATCH", "/api/issue-views/"+id, `{"name":"Still private"}`, 200)
	expectPayload(t, owner, f.ws, "issue_view:changed", changed)

	// Sharing, changing a shared view, unsharing and deleting a shared view reach the whole workspace.
	// The other member sees exactly these: an earlier private change would arrive first and fail the count.
	for _, input := range []string{`{"shared":true}`, `{"layout":"list"}`, `{"shared":false}`, `{"name":"Private again"}`, `{"shared":true}`} {
		realtimeRequest(t, f, "PATCH", "/api/issue-views/"+id, input, 200)
		expectPayload(t, owner, f.ws, "issue_view:changed", changed)
	}
	realtimeRequest(t, f, "DELETE", "/api/issue-views/"+id, "", 204)
	expectPayload(t, owner, f.ws, "issue_view:changed", changed)
	f.create(t, `{"name":"Sentinel"}`)
	expectRealtime(t, owner, f.ws, "project:created")
	for range 5 {
		expectPayload(t, other, f.ws, "issue_view:changed", changed)
	}
	expectRealtime(t, other, f.ws, "project:created")
}

func TestIssueViewTimeWindowFilters(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	labelID, _ := f.createLabel(t, `{"name":"Urgent","color":"#ff0000"}`)

	id, created := f.createView(t, fmt.Sprintf(`{"name":"Recent","layout":"list","filters":{"label_id":%q,"created_window":"7d","updated_window":"24h"}}`, labelID))
	filters := viewFilters(t, created)
	assertWorkflowKeys(t, filters, "label_id", "created_window", "updated_window", "status_keys", "hidden_columns")
	issueField(t, filters, "created_window", `"7d"`)
	issueField(t, filters, "updated_window", `"24h"`)

	resp, body := f.viewRequest(t, "GET", "/"+id, "")
	got := projectFields(t, resp, body, 200)
	if string(got["filters"]) != string(created["filters"]) {
		t.Fatalf("GET /api/issue-views/%s filters = %s, want %s", id, got["filters"], created["filters"])
	}

	// Deleting a referenced label prunes label_id while preserving created_window and updated_window untouched.
	resp, body = f.labelRequest(t, "DELETE", "/"+labelID, "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete label = %d %s", resp.StatusCode, body)
	}
	resp, body = f.viewRequest(t, "GET", "/"+id, "")
	pruned := projectFields(t, resp, body, 200)
	issueField(t, pruned, "unavailable_filters", `["label_id"]`)
	issueField(t, pruned, "filters", `{"created_window":"7d","updated_window":"24h","status_keys":[],"hidden_columns":[]}`)

	// PATCH round-trips all valid window tokens and omits unset/empty windows.
	for _, window := range []string{"24h", "7d", "30d", "90d"} {
		resp, body = f.viewRequest(t, "PATCH", "/"+id, fmt.Sprintf(`{"filters":{"created_window":%q}}`, window))
		patched := viewFilters(t, projectFields(t, resp, body, 200))
		assertWorkflowKeys(t, patched, "created_window", "status_keys", "hidden_columns")
		issueField(t, patched, "created_window", jsonString(window))
	}
	resp, body = f.viewRequest(t, "PATCH", "/"+id, `{"filters":{"created_window":"","updated_window":""}}`)
	cleared := projectFields(t, resp, body, 200)
	issueField(t, cleared, "filters", `{"status_keys":[],"hidden_columns":[]}`)

	for _, tc := range []struct {
		field, filterJSON string
	}{
		{"filters.created_window", `{"created_window":"1h"}`},
		{"filters.created_window", `{"created_window":"14d"}`},
		{"filters.created_window", `{"created_window":"7D"}`},
		{"filters.created_window", `{"created_window":null}`},
		{"filters.created_window", `{"created_window":24}`},
		{"filters.created_window", `{"created_window":["7d"]}`},
		{"filters.updated_window", `{"updated_window":"2d"}`},
		{"filters.updated_window", `{"updated_window":"yesterday"}`},
		{"filters.updated_window", `{"updated_window":null}`},
		{"filters.updated_window", `{"updated_window":false}`},
		{"filters.created_after", `{"created_after":"2026-12-01T00:00:00Z"}`},
		{"filters.updated_after", `{"updated_after":"2026-12-01T00:00:00Z"}`},
	} {
		postBody := fmt.Sprintf(`{"name":"Invalid","layout":"list","filters":%s}`, tc.filterJSON)
		resp, body = f.viewRequest(t, "POST", "", postBody)
		assertStatusError(t, resp, body, 400, "validation", tc.field)

		patchBody := fmt.Sprintf(`{"filters":%s}`, tc.filterJSON)
		resp, body = f.viewRequest(t, "PATCH", "/"+id, patchBody)
		assertStatusError(t, resp, body, 400, "validation", tc.field)
		if tc.field == "filters.created_window" || tc.field == "filters.updated_window" {
			var parsed struct {
				Error struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(body), &parsed); err != nil || parsed.Error.Message != "must be one of 24h, 7d, 30d, 90d" {
				t.Errorf("%s message = %q (%v), want %q", tc.filterJSON, parsed.Error.Message, err, "must be one of 24h, 7d, 30d, 90d")
			}
		}
	}
}
