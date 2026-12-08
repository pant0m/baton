package handler_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/testutil"
)

type issueFixture struct{ projectFixture }

func newIssueFixture(t *testing.T, opts ...testutil.Option) issueFixture {
	return issueFixture{newProjectFixture(t, opts...)}
}

func (f issueFixture) request(t *testing.T, method, suffix, input string) (*http.Response, string) {
	t.Helper()
	return workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, method, "/api/issues"+suffix, input)
}

func (f issueFixture) write(t *testing.T, method, path, input string, status int) map[string]json.RawMessage {
	t.Helper()
	resp, body := f.request(t, method, path, input)
	return projectFields(t, resp, body, status)
}

func (f issueFixture) create(t *testing.T, input string) (string, map[string]json.RawMessage) {
	t.Helper()
	fields := f.write(t, "POST", "", input, 201)
	var id uuid.UUID
	if err := json.Unmarshal(fields["id"], &id); err != nil || id == uuid.Nil {
		t.Fatalf("issue id = %s", fields["id"])
	}
	return "/" + id.String(), fields
}

func issueField(t *testing.T, fields map[string]json.RawMessage, key, want string) {
	t.Helper()
	if got := string(fields[key]); got != want {
		t.Errorf("%s = %s, want %s", key, got, want)
	}
}

func (f issueFixture) list(t *testing.T, path string) ([]map[string]json.RawMessage, *string) {
	t.Helper()
	resp, body := f.request(t, "GET", path, "")
	var result struct {
		Issues []map[string]json.RawMessage
		Next   *string `json:"next_cursor"`
	}
	if err := json.Unmarshal([]byte(body), &result); err != nil || resp.StatusCode != 200 || result.Issues == nil {
		t.Fatalf("list = %d %s", resp.StatusCode, body)
	}
	return result.Issues, result.Next
}

func issueNumbers(rows []map[string]json.RawMessage) []int {
	out := make([]int, len(rows))
	for i, row := range rows {
		_ = json.Unmarshal(row["number"], &out[i])
	}
	return out
}

func TestCreateIssueDefaultsAndNumbering(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	_, first := f.create(t, `{"title":" First "}`)
	_, second := f.create(t, `{"title":"Second"}`)
	var owner uuid.UUID
	if err := f.server.Pool.QueryRow(t.Context(), "SELECT user_id FROM members WHERE workspace_id=$1 AND role='owner'", f.ws).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	assertWorkflowKeys(t, first, "id", "number", "identifier", "title", "description", "status_key", "priority", "assignee",
		"creator", "project_id", "parent_id", "start_date", "due_date", "duplicate_of_id", "duplicate_of_identifier",
		"unread", "subscribed", "subscriber_ids", "position", "revision", "title_revision", "description_revision", "created_at", "updated_at",
		"sub_issue_count", "sub_issue_done_count", "waiting_count", "has_cancelled_blocker", "labels", "property_values", "attachments", "reactions", "duplicates", "done_checks")
	for key, want := range map[string]string{"number": "1", "title": `"First"`, "identifier": `"ACM-1"`, "status_key": `"todo"`,
		"priority": `"none"`, "assignee": "null", "position": "0", "revision": "1", "waiting_count": "0", "has_cancelled_blocker": "false", "property_values": "{}", "creator": fmt.Sprintf(`{"type":"member","id":"%s"}`, owner)} {
		issueField(t, first, key, want)
	}
	for _, key := range []string{"created_at", "updated_at"} {
		var at time.Time
		if err := json.Unmarshal(first[key], &at); err != nil || !at.Equal(f.server.Clock.Now()) {
			t.Errorf("%s = %s, want %s", key, first[key], f.server.Clock.Now())
		}
	}
	issueField(t, second, "number", "2")
}

func TestConcurrentCreatesGetDistinctConsecutiveNumbers(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	var wg sync.WaitGroup
	start := make(chan struct{})
	results := make(chan int, 16)
	for range 16 {
		wg.Go(func() {
			<-start
			resp, body := f.request(t, "POST", "", `{"title":"Concurrent"}`)
			var row struct{ Number int }
			if err := json.Unmarshal([]byte(body), &row); err != nil || resp.StatusCode != 201 {
				t.Errorf("create = %d %s", resp.StatusCode, body)
				return
			}
			results <- row.Number
		})
	}
	close(start)
	wg.Wait()
	close(results)
	var got []int
	for n := range results {
		got = append(got, n)
	}
	slices.Sort(got)
	if !slices.Equal(got, []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}) {
		t.Fatalf("numbers = %v", got)
	}
}

func TestFailedCreateDoesNotBurnANumber(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	f.create(t, `{"title":"One"}`)
	for _, body := range []string{`{"title":""}`, `{"title":"Invalid status","status_key":"unknown"}`} {
		resp, got := f.request(t, "POST", "", body)
		if resp.StatusCode != 400 {
			t.Fatalf("create = %d %s", resp.StatusCode, got)
		}
	}
	_, second := f.create(t, `{"title":"Two"}`)
	issueField(t, second, "number", "2")
}

func TestDeletedNumberIsNotReused(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, _ := f.create(t, `{"title":"Gone"}`)
	resp, body := f.request(t, "DELETE", path, "")
	if resp.StatusCode != 204 {
		t.Fatalf("delete = %d %s", resp.StatusCode, body)
	}
	_, row := f.create(t, `{"title":"New"}`)
	issueField(t, row, "number", "2")
}

func TestTitleRules(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	for _, title := range []string{"", "  ", strings.Repeat("界", 201), "bad\nname"} {
		resp, body := f.request(t, "POST", "", fmt.Sprintf(`{"title":%s}`, jsonString(title)))
		assertStatusError(t, resp, body, 400, "validation", "title")
	}
	_, row := f.create(t, `{"title":"  A\u0000B  ", "description":"one\u0000two"}`)
	issueField(t, row, "title", `"AB"`)
	issueField(t, row, "description", `"onetwo"`)
	resp, body := f.request(t, "POST", "", fmt.Sprintf(`{"title":"A","description":"%s"}`, strings.Repeat("界", 100001)))
	assertStatusError(t, resp, body, 400, "validation", "description")
}

func TestIssueDoneChecksRoute(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	for _, input := range []string{
		`{"title":"A","done_checks":[{"name":"unit","command":"make test","when":"always"}]}`,
		`{"title":"A","done_checks":null}`,
		`{"title":"A","done_checks":[{"name":"unit","command":""}]}`,
		`{"title":"A","done_checks":[{"name":"a","command":"a"},{"name":"b","command":"b"},{"name":"c","command":"c"},{"name":"d","command":"d"}]}`,
	} {
		resp, body := f.request(t, "POST", "", input)
		assertStatusError(t, resp, body, 400, "validation", "done_checks")
	}
	for _, timeout := range []string{"0", "-1", "4", "601"} {
		resp, body := f.request(t, "POST", "", `{"title":"A","done_checks":[{"name":"unit","command":"make test","timeout_seconds":`+timeout+`}]}`)
		assertStatusError(t, resp, body, 400, "validation", "done_checks")
		if !strings.Contains(body, "between 5 and 600") {
			t.Errorf("timeout_seconds %s: body %s does not state the allowed range", timeout, body)
		}
	}
	_, defaulted := f.create(t, `{"title":"A","done_checks":[{"name":"unit","command":"make test"}]}`)
	var defaultChecks []map[string]json.RawMessage
	if err := json.Unmarshal(defaulted["done_checks"], &defaultChecks); err != nil || len(defaultChecks) != 1 {
		t.Fatalf("done_checks = %s", defaulted["done_checks"])
	}
	issueField(t, defaultChecks[0], "timeout_seconds", "120")
	id, row := f.create(t, `{"title":"A","done_checks":[{"name":"unit","command":"make test","timeout_seconds":60}]}`)
	var checks []map[string]json.RawMessage
	if err := json.Unmarshal(row["done_checks"], &checks); err != nil || len(checks) != 1 {
		t.Fatalf("done_checks = %s", row["done_checks"])
	}
	assertWorkflowKeys(t, checks[0], "name", "command", "timeout_seconds", "set_at", "passed_at_baseline")
	issueField(t, checks[0], "timeout_seconds", "60")
	resp, body := f.request(t, "PATCH", id, `{"done_checks":[{"name":"unit","command":"make test","timeout_seconds":0}]}`)
	assertStatusError(t, resp, body, 400, "validation", "done_checks")
	updated := f.write(t, "PATCH", id, `{"done_checks":[]}`, 200)
	issueField(t, updated, "done_checks", "[]")
}

func jsonString(value string) string {
	raw, _ := json.Marshal(value)
	return string(raw)
}

func TestNewIssueGoesToTopOfItsColumn(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	f.create(t, `{"title":"Old"}`)
	_, row := f.create(t, `{"title":"New"}`)
	issueField(t, row, "position", "-1024")
	rows, _ := f.list(t, "?status_key=todo")
	if got := issueNumbers(rows); !slices.Equal(got, []int{2, 1}) {
		t.Errorf("numbers = %v", got)
	}
}

func TestIdentifierAndUUIDBothResolve(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	f.create(t, `{"title":"First"}`)
	id, _ := f.create(t, `{"title":"Second"}`)
	for _, path := range []string{id, "/acm-2", "/ACM-2"} {
		issueField(t, f.write(t, "GET", path, "", 200), "number", "2")
	}
	for _, path := range []string{"/ACM-999", "/XYZ-1", "/ACM-+1", "/ACM-01"} {
		resp, body := f.request(t, "GET", path, "")
		assertStatusError(t, resp, body, 404, "not_found", "")
	}
	if _, err := f.server.Pool.Exec(t.Context(), "UPDATE workspaces SET issue_prefix='NEW' WHERE id=$1", f.ws); err != nil {
		t.Fatal(err)
	}
	issueField(t, f.write(t, "GET", "/new-2", "", 200), "identifier", `"NEW-2"`)
	resp, body := f.request(t, "GET", "/acm-2", "")
	assertStatusError(t, resp, body, 404, "not_found", "")
}

func TestPartialUpdateAndNullClears(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	parent, _ := f.create(t, `{"title":"Parent"}`)
	project, _ := f.projectFixture.create(t, `{"name":"P"}`)
	_, member := f.member(t, f.ws, "issue-member@x.com", "member")
	path, _ := f.create(t, fmt.Sprintf(`{"title":"First","description":"Original","project_id":"%s","parent_id":"%s","start_date":"2026-11-27","due_date":"2026-12-01","assignee":{"type":"member","id":"%s"}}`, project[1:], parent[1:], member))
	row := f.write(t, "PATCH", path, `{"title":"New","start_date":null,"due_date":null,"assignee":null,"project_id":null,"parent_id":null}`, 200)
	for _, key := range []string{"start_date", "due_date", "assignee", "project_id", "parent_id"} {
		issueField(t, row, key, "null")
	}
	issueField(t, row, "title", `"New"`)
	issueField(t, row, "description", `"Original"`)
}

func TestStaleRevisionIsRejected(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, _ := f.create(t, `{"title":"First"}`)
	f.write(t, "PATCH", path, `{"title":"Second","description":"current","revision":1}`, 200)
	resp, body := f.request(t, "PATCH", path, `{"description":"lost","revision":1}`)
	assertStatusError(t, resp, body, 409, "stale_revision", "")
	var errBody struct {
		Error struct {
			Message string
			Current map[string]json.RawMessage
		}
	}
	if err := json.Unmarshal([]byte(body), &errBody); err != nil {
		t.Fatal(err)
	}
	if errBody.Error.Message != "issue revision is stale" {
		t.Errorf("stale revision message = %q", errBody.Error.Message)
	}
	assertWorkflowKeys(t, errBody.Error.Current, "title", "description", "revision", "title_revision", "description_revision")
	for _, row := range []map[string]json.RawMessage{errBody.Error.Current, f.write(t, "GET", path, "", 200)} {
		issueField(t, row, "title", `"Second"`)
		issueField(t, row, "description", `"current"`)
		issueField(t, row, "revision", "2")
	}
	// Echoing the current text is not a text change.
	issueField(t, f.write(t, "PATCH", path, `{"title":"Second","priority":"high","revision":1}`, 200), "revision", "2")
}

func TestRevisionNotRequiredForNonTextFields(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, _ := f.create(t, `{"title":"First"}`)
	for _, input := range []string{`{"priority":"high"}`, `{"priority":"low","revision":0}`} {
		f.server.Clock.Advance(time.Second)
		row := f.write(t, "PATCH", path, input, 200)
		issueField(t, row, "revision", "1")
		assertIssueUpdatedAt(t, f, row)
	}
	before := f.write(t, "GET", path, "", 200)
	f.server.Clock.Advance(time.Second)
	after := f.write(t, "PATCH", path, `{}`, 200)
	issueField(t, after, "updated_at", string(before["updated_at"]))
	issueField(t, after, "revision", string(before["revision"]))
}

func assertIssueUpdatedAt(t *testing.T, f issueFixture, row map[string]json.RawMessage) {
	t.Helper()
	var got time.Time
	if err := json.Unmarshal(row["updated_at"], &got); err != nil || !got.Equal(f.server.Clock.Now()) {
		t.Errorf("updated_at = %s, want %s", row["updated_at"], f.server.Clock.Now())
	}
}

func TestPriorityChangeDoesNotConflictWithDescriptionEdit(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, original := f.create(t, `{"title":"Issue","description":"Original"}`)
	f.write(t, "PATCH", path, `{"priority":"high"}`, 200)
	row := f.write(t, "PATCH", path, fmt.Sprintf(`{"description":"Edited","revision":%s}`, original["revision"]), 200)
	issueField(t, row, "description", `"Edited"`)
	issueField(t, row, "priority", `"high"`)
	issueField(t, row, "revision", "2")
}

func TestConcurrentIssuePatchesPreserveBothChanges(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, _ := f.create(t, `{"title":"Issue"}`)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for _, input := range []string{`{"priority":"high"}`, `{"due_date":"2026-12-01"}`} {
		wg.Go(func() {
			<-start
			resp, body := f.request(t, "PATCH", path, input)
			if resp.StatusCode != http.StatusOK {
				t.Errorf("PATCH %s = %d %s", input, resp.StatusCode, body)
			}
		})
	}
	close(start)
	wg.Wait()
	row := f.write(t, "GET", path, "", 200)
	issueField(t, row, "priority", `"high"`)
	issueField(t, row, "due_date", `"2026-12-01"`)
	issueField(t, row, "revision", "1")
}

func TestIssuePatchWithoutPlacementChangeDoesNotLockWorkspace(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, _ := f.create(t, `{"title":"Issue"}`)
	tx, err := f.server.Pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	if err := tx.QueryRow(t.Context(), "SELECT id FROM workspaces WHERE id=$1 FOR UPDATE", f.ws).Scan(new(uuid.UUID)); err != nil {
		t.Fatal(err)
	}

	for _, input := range []string{`{"priority":"high"}`, `{"priority":"low","status_key":"todo","project_id":null}`} {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		req, err := http.NewRequestWithContext(ctx, http.MethodPatch, f.server.URL+"/api/issues"+path, strings.NewReader(input))
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Workspace-ID", f.ws.String())
		resp, body := performAuthRequest(t, f.client, req, f.csrf)
		cancel()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("PATCH %s = %d %s", input, resp.StatusCode, body)
		}
	}
}

func TestIssuePatchRechecksPlacementAfterWaitingForIssueLock(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, _ := f.create(t, `{"title":"Issue"}`)
	f.create(t, `{"title":"Top of todo"}`)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	tx, err := f.server.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	var pid int
	if err := tx.QueryRow(ctx, "SELECT pg_backend_pid() FROM workspaces WHERE id=$1 FOR UPDATE", f.ws).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "UPDATE issues SET status_key='in_review' WHERE workspace_id=$1 AND id=$2", f.ws, path[1:]); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	wg.Go(func() {
		row := f.write(t, "PATCH", path, `{"status_key":"todo","priority":"high"}`, 200)
		issueField(t, row, "status_key", `"todo"`)
		issueField(t, row, "priority", `"high"`)
		issueField(t, row, "position", "-2048")
	})
	waitForIssueBlocker(t, ctx, f, pid, "FROM issues")
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
}

func TestAssigneeMustBeAnEligibleWorkspaceActor(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	_, outside := f.member(t, f.otherWorkspace(t), "issue-outside@x.com", "member")
	for _, kind := range []string{"member", "agent", "squad", "other"} {
		resp, body := f.request(t, "POST", "", fmt.Sprintf(`{"title":"Issue","assignee":{"type":"%s","id":"%s"}}`, kind, outside))
		assertStatusError(t, resp, body, 400, "validation", "assignee")
	}
}

func TestDeleteRequiresCreatorOrAdmin(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, _ := f.create(t, `{"title":"Parent"}`)
	child, _ := f.create(t, fmt.Sprintf(`{"title":"Child","parent_id":"%s"}`, path[1:]))
	member, _ := f.member(t, f.ws, "issue-delete-member@x.com", "member")
	admin, _ := f.member(t, f.ws, "issue-delete-admin@x.com", "admin")
	resp, body := (issueFixture{member}).request(t, "DELETE", path, "")
	assertStatusError(t, resp, body, 403, "forbidden", "")
	f.server.Clock.Advance(time.Second)
	resp, body = (issueFixture{admin}).request(t, "DELETE", path, "")
	if resp.StatusCode != 204 {
		t.Fatalf("admin delete = %d %s", resp.StatusCode, body)
	}
	detached := f.write(t, "GET", child, "", 200)
	issueField(t, detached, "parent_id", "null")
	issueField(t, detached, "revision", "1")
	assertIssueUpdatedAt(t, f, detached)
	own, _ := (issueFixture{member}).create(t, `{"title":"Own"}`)
	resp, body = (issueFixture{member}).request(t, "DELETE", own, "")
	if resp.StatusCode != 204 {
		t.Fatalf("creator delete = %d %s", resp.StatusCode, body)
	}
}

func TestIssuesAreWorkspaceScoped(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, _ := f.create(t, `{"title":"Private"}`)
	other := f
	other.ws = f.otherWorkspace(t)
	for _, method := range []string{"GET", "PATCH", "DELETE"} {
		resp, body := other.request(t, method, path, `{"title":"Change"}`)
		assertStatusError(t, resp, body, 404, "not_found", "")
	}
	resp, body := other.request(t, "POST", "", fmt.Sprintf(`{"title":"Child","parent_id":"%s"}`, path[1:]))
	assertStatusError(t, resp, body, 400, "validation", "parent_id")
	rows, _ := other.list(t, "")
	if len(rows) != 0 {
		t.Errorf("other workspace sees %v", rows)
	}
}

func TestIssuePatchRejectsAssigneeFromAnotherWorkspace(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	_, outsider := f.member(t, f.otherWorkspace(t), "issue-patch-outsider@x.com", "member")
	path, _ := f.create(t, `{"title":"Issue"}`)
	resp, body := f.request(t, "PATCH", path, fmt.Sprintf(`{"assignee":{"type":"member","id":"%s"}}`, outsider))
	assertStatusError(t, resp, body, 400, "validation", "assignee")
}

func TestIssueProjectMustExistInItsWorkspace(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	other := f.projectFixture
	other.ws = f.otherWorkspace(t)
	foreignProject, _ := other.create(t, `{"name":"Foreign project"}`)
	path, _ := f.create(t, `{"title":"Issue"}`)
	unknownID := uuid.NewString()
	for _, tc := range []struct{ method, path, input string }{
		{"POST", "", `{"title":"Issue","project_id":"%s"}`},
		{"PATCH", path, `{"project_id":"%s"}`},
	} {
		t.Run(tc.method, func(t *testing.T) {
			resp, foreign := f.request(t, tc.method, tc.path, fmt.Sprintf(tc.input, foreignProject[1:]))
			assertStatusError(t, resp, foreign, 400, "validation", "project_id")
			resp, unknown := f.request(t, tc.method, tc.path, fmt.Sprintf(tc.input, unknownID))
			assertStatusError(t, resp, unknown, 400, "validation", "project_id")
			if foreign != unknown {
				t.Errorf("foreign project = %s, unknown project = %s", foreign, unknown)
			}
		})
	}
}

func TestIssueIdentifierIsScopedWhenWorkspacePrefixesCollide(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	other := f
	other.ws = f.otherWorkspace(t)
	if _, err := f.server.Pool.Exec(t.Context(), "UPDATE workspaces SET issue_prefix='ACM' WHERE id=$1", other.ws); err != nil {
		t.Fatal(err)
	}
	_, first := f.create(t, `{"title":"First workspace"}`)
	_, second := other.create(t, `{"title":"Second workspace"}`)

	for _, tc := range []struct {
		workspace issueFixture
		issue     map[string]json.RawMessage
	}{{f, first}, {other, second}} {
		row := tc.workspace.write(t, "GET", "/ACM-1", "", 200)
		issueField(t, row, "identifier", `"ACM-1"`)
		issueField(t, row, "id", string(tc.issue["id"]))
	}
}

func TestIssueListRejectsForeignAndMalformedCursors(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	other := f
	other.ws = f.otherWorkspace(t)
	f.create(t, `{"title":"First source issue"}`)
	f.create(t, `{"title":"Second source issue"}`)
	other.create(t, `{"title":"First destination issue"}`)
	other.create(t, `{"title":"Second destination issue"}`)
	const query = "?sort=number&limit=1"
	_, next := f.list(t, query)
	if next == nil {
		t.Fatal("source workspace did not return a next cursor")
	}
	resp, body := other.request(t, "GET", query+"&cursor="+url.QueryEscape(*next), "")
	assertStatusError(t, resp, body, 400, "validation", "cursor")

	resp, body = f.request(t, "GET", query+"&cursor=%21", "")
	assertStatusError(t, resp, body, 400, "validation", "cursor")
}

func TestListFiltersAndSorts(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	p, _ := f.projectFixture.create(t, `{"name":"Project"}`)
	_, member := f.member(t, f.ws, "issue-filter-member@x.com", "member")
	parent, _ := f.create(t, fmt.Sprintf(`{"title":"Alpha","priority":"low","project_id":"%s"}`, p[1:]))
	f.create(t, fmt.Sprintf(`{"title":"Child","status_key":"done","priority":"urgent","parent_id":"%s","assignee":{"type":"member","id":"%s"}}`, parent[1:], member))
	f.create(t, `{"title":"Plain","priority":"none"}`)
	f.create(t, `{"title":"Literal %_\\ Marker","status_key":"in_review","priority":"high"}`)
	f.create(t, `{"title":"Literal XX Marker","priority":"medium"}`)
	for path, want := range map[string][]int{
		"?sort=priority": {2, 4, 5, 1, 3}, "?sort=priority&order=asc": {2, 4, 5, 1, 3}, "?sort=priority&order=desc": {3, 1, 5, 4, 2},
		"?sort=number&project_id=" + p[1:]: {1, 2}, "?sort=number&project_id=none": {3, 4, 5},
		"?sort=number&status_key=done&status_key=in_review": {2, 4}, "?sort=number&assignee=member:" + member.String(): {2},
		"?sort=number&assignee=none": {1, 3, 4, 5}, "?priority=high": {4}, "?parent_id=" + parent[1:]: {2},
		"?q=aLpHa": {1}, "?q=" + url.QueryEscape(`%_\`): {4},
		"?q=%25": {4}, "?q=_": {4}, "?q=%5C": {4},
	} {
		t.Run(path, func(t *testing.T) {
			rows, _ := f.list(t, path)
			if got := issueNumbers(rows); !slices.Equal(got, want) {
				t.Errorf("numbers = %v, want %v", got, want)
			}
		})
	}
	for _, field := range []string{"status_key", "project_id", "parent_id", "assignee", "priority", "sort", "order", "limit", "cursor"} {
		resp, body := f.request(t, "GET", "?"+field+"=invalid", "")
		assertStatusError(t, resp, body, 400, "validation", field)
	}
	for _, limit := range []string{"0", "201"} {
		resp, body := f.request(t, "GET", "?limit="+limit, "")
		assertStatusError(t, resp, body, 400, "validation", "limit")
	}
	for _, query := range []string{"?q=%00", "?q=%FF"} {
		resp, body := f.request(t, "GET", query, "")
		assertStatusError(t, resp, body, 400, "validation", "q")
	}
	for _, order := range []string{"asc", "desc", ""} {
		resp, body := f.request(t, "GET", "?sort=position&order="+order, "")
		assertStatusError(t, resp, body, 400, "validation", "order")
	}
}

func TestIssueCursorStabilityForEverySort(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	f.create(t, `{"title":"1","status_key":"todo","priority":"urgent"}`)
	f.create(t, `{"title":"2","status_key":"done","priority":"urgent"}`)
	f.create(t, `{"title":"3","status_key":"in_progress","priority":"none"}`)
	f.server.Clock.Advance(time.Second)
	path, _ := f.create(t, `{"title":"4","status_key":"in_review","priority":"high"}`)
	f.create(t, `{"title":"5","status_key":"todo","priority":"urgent"}`)
	f.server.Clock.Advance(time.Second)
	f.write(t, "PATCH", path, `{"description":"changed"}`, 200)
	for _, order := range []string{"position", "updated", "updated&order=asc", "updated&order=desc", "created", "created&order=asc", "created&order=desc", "priority", "priority&order=desc", "number", "number&order=desc"} {
		t.Run(order, func(t *testing.T) {
			path := "?sort=" + order
			all, _ := f.list(t, path)
			if len(all) != 5 {
				t.Fatalf("all = %v", issueNumbers(all))
			}
			if order == "number" || order == "number&order=desc" {
				want := []int{1, 2, 3, 4, 5}
				if order != "number" {
					slices.Reverse(want)
				}
				if got := issueNumbers(all); !slices.Equal(got, want) {
					t.Errorf("numbers = %v, want %v", got, want)
				}
			}
			if order == "updated" || order == "updated&order=desc" || order == "updated&order=asc" {
				i := 0
				if order == "updated&order=asc" {
					i = 4
				}
				issueField(t, all[i], "number", "4")
			}
			if order == "position" {
				issueField(t, all[0], "number", "5")
				issueField(t, all[1], "number", "4")
			}
			var got []int
			cursor := ""
			for range 4 {
				query := path + "&limit=2"
				if cursor != "" {
					query += "&cursor=" + url.QueryEscape(cursor)
				}
				rows, next := f.list(t, query)
				got = append(got, issueNumbers(rows)...)
				if next == nil {
					break
				}
				cursor = *next
			}
			if !slices.Equal(got, issueNumbers(all)) {
				t.Errorf("paged %v, want %v", got, issueNumbers(all))
			}
		})
	}
	first, next := f.list(t, "?sort=number&limit=1")
	num := issueNumbers(first)[0]
	path = "/ACM-" + fmt.Sprint(num)
	resp, body := f.request(t, "DELETE", path, "")
	if resp.StatusCode != 204 {
		t.Fatalf("delete = %d %s", resp.StatusCode, body)
	}
	rows, _ := f.list(t, "?sort=number&cursor="+url.QueryEscape(*next))
	if got := issueNumbers(rows); !slices.Equal(got, []int{2, 3, 4, 5}) {
		t.Errorf("after deleting anchor: %v", got)
	}
}

func TestChildTakesParentProjectOnceAtCreate(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	p, _ := f.projectFixture.create(t, `{"name":"A"}`)
	parent, _ := f.create(t, fmt.Sprintf(`{"title":"Parent","project_id":"%s"}`, p[1:]))
	child, row := f.create(t, fmt.Sprintf(`{"title":"Child","parent_id":"%s","status_key":"cancelled"}`, parent[1:]))
	issueField(t, row, "project_id", jsonString(p[1:]))
	unassigned, explicit := f.create(t, fmt.Sprintf(`{"title":"Unassigned","parent_id":"%s","project_id":null}`, parent[1:]))
	issueField(t, explicit, "parent_id", jsonString(parent[1:]))
	issueField(t, explicit, "project_id", "null")
	f.write(t, "PATCH", parent, `{"project_id":null}`, 200)
	issueField(t, f.write(t, "GET", child, "", 200), "project_id", jsonString(p[1:]))
	issueField(t, f.write(t, "GET", unassigned, "", 200), "project_id", "null")
	parentRow := f.write(t, "GET", parent, "", 200)
	issueField(t, parentRow, "sub_issue_count", "2")
	issueField(t, parentRow, "sub_issue_done_count", "1")
}

func TestProjectProgress(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	p, empty := f.projectFixture.create(t, `{"name":"A"}`)
	issueField(t, empty, "progress", `{"done":0,"total":0,"cancelled":0,"percent":0}`)
	for _, status := range []string{"done", "done", "in_progress", "cancelled"} {
		f.create(t, fmt.Sprintf(`{"title":"Issue","project_id":"%s","status_key":"%s"}`, p[1:], status))
	}
	const want = `{"done":2,"total":3,"cancelled":1,"percent":66}`
	resp, body := f.projectFixture.request(t, "GET", p, "")
	issueField(t, projectFields(t, resp, body, 200), "progress", want)
	resp, body = f.projectFixture.request(t, "GET", "", "")
	var list struct{ Projects []map[string]json.RawMessage }
	if err := json.Unmarshal([]byte(body), &list); err != nil || resp.StatusCode != 200 || len(list.Projects) != 1 {
		t.Fatalf("projects = %d %s", resp.StatusCode, body)
	}
	issueField(t, list.Projects[0], "progress", want)
}

func TestDeletingProjectDetachesIssues(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	p, _ := f.projectFixture.create(t, `{"name":"A"}`)
	path, _ := f.create(t, fmt.Sprintf(`{"title":"Issue","project_id":"%s"}`, p[1:]))
	f.server.Clock.Advance(time.Second)
	resp, body := f.projectFixture.request(t, "DELETE", p, "")
	if resp.StatusCode != 204 {
		t.Fatalf("delete = %d %s", resp.StatusCode, body)
	}
	detached := f.write(t, "GET", path, "", 200)
	issueField(t, detached, "project_id", "null")
	issueField(t, detached, "revision", "1")
	assertIssueUpdatedAt(t, f, detached)
}

func TestIssueWritesUseAuthenticatedMemberActor(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	const input = `{"title":"From bearer token"}`
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, f.server.URL+"/api/issues", strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Workspace-ID", f.ws.String())
	req.Header.Set("Content-Type", "application/json")
	resp, body := performAuthRequest(t, f.client, req, "")
	assertStatusError(t, resp, body, 403, "csrf", "")

	member, userID := f.member(t, f.ws, "issue-bearer@x.com", "member")
	token := createAccessToken(t, f.server, member.client, member.csrf, tokenPayload)
	req, err = http.NewRequestWithContext(t.Context(), http.MethodPost, f.server.URL+"/api/issues", strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Workspace-ID", f.ws.String())
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token.Token)
	resp, body = performAuthRequest(t, http.DefaultClient, req, "")
	issueField(t, projectFields(t, resp, body, 201), "creator", fmt.Sprintf(`{"type":"member","id":"%s"}`, userID))
}

func TestIssueDateOrder(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	resp, body := f.request(t, "POST", "", `{"title":"Reversed","start_date":"2026-12-03","due_date":"2026-12-02"}`)
	assertStatusError(t, resp, body, 400, "validation", "due_date")
	path, _ := f.create(t, `{"title":"Ordered","start_date":"2026-12-02","due_date":"2026-12-02"}`)
	for _, patch := range []string{`{"start_date":"2026-12-03"}`, `{"due_date":"2026-12-01"}`} {
		resp, body := f.request(t, "PATCH", path, patch)
		assertStatusError(t, resp, body, 400, "validation", "due_date")
	}
	row := f.write(t, "PATCH", path, `{"start_date":null,"due_date":"2026-12-01"}`, 200)
	issueField(t, row, "start_date", "null")
	issueField(t, row, "due_date", `"2026-12-01"`)
	row = f.write(t, "PATCH", path, `{"start_date":"2026-12-03","due_date":null}`, 200)
	issueField(t, row, "start_date", `"2026-12-03"`)
	issueField(t, row, "due_date", "null")
}

func TestListIssuesByAssigneeAcrossPages(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	project, _ := f.projectFixture.create(t, `{"name":"Mixed"}`)
	_, member := f.member(t, f.ws, "mixed-assignees@x.com", "member")
	active := createAgent(t, f.projectFixture, `{"name":"Active agent"}`)
	archived := createAgent(t, f.projectFixture, `{"name":"Archived agent"}`)
	assign := func(kind, id string) {
		f.create(t, fmt.Sprintf(`{"title":"Assigned","status_key":"backlog","project_id":%q,"assignee":{"type":%q,"id":%q}}`, project[1:], kind, id))
	}
	assign("agent", active)
	assign("member", member.String())
	assign("agent", archived)
	f.create(t, fmt.Sprintf(`{"title":"Unassigned","project_id":%q}`, project[1:]))
	assign("agent", active)
	assign("agent", archived)
	resp, body := agentRequest(t, f.projectFixture, "POST", "/"+archived+"/archive", "")
	projectFields(t, resp, body, 200)
	for filter, want := range map[string][]int{
		"agent:" + active: {1, 5}, "agent:" + archived: {3, 6},
		"member:" + member.String(): {2}, "none": {4},
	} {
		for _, projectFilter := range []string{"", "&project_id=" + project[1:]} {
			query := "?sort=number&limit=1&assignee=" + filter + projectFilter
			var got []int
			for page := query; ; {
				rows, next := f.list(t, page)
				got = append(got, issueNumbers(rows)...)
				if next == nil {
					break
				}
				if len(got) >= len(want) {
					t.Fatalf("%s returned extra pages after %v", query, got)
				}
				page = query + "&cursor=" + url.QueryEscape(*next)
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s got %v, want %v", query, got, want)
			}
		}
	}
}

func TestIssueListTimeWindowAndAfterQueryParams(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	pat := createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	f.server.Clock.Advance(-(90*24 + 12) * time.Hour)
	req := func(method, suffix, input string) (*http.Response, string) {
		t.Helper()
		r, err := http.NewRequestWithContext(t.Context(), method, f.server.URL+"/api/issues"+suffix, strings.NewReader(input))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("X-Workspace-ID", f.ws.String())
		r.Header.Set("Authorization", "Bearer "+pat)
		if input != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		return performAuthRequest(t, http.DefaultClient, r, "")
	}
	create := func(title string) string {
		t.Helper()
		resp, body := req(http.MethodPost, "", fmt.Sprintf(`{"title":%q}`, title))
		fields := projectFields(t, resp, body, 201)
		var id uuid.UUID
		if err := json.Unmarshal(fields["id"], &id); err != nil || id == uuid.Nil {
			t.Fatalf("issue id = %s", fields["id"])
		}
		return "/" + id.String()
	}
	list := func(query string) ([]map[string]json.RawMessage, *string) {
		t.Helper()
		resp, body := req(http.MethodGet, query, "")
		var result struct {
			Issues []map[string]json.RawMessage
			Next   *string `json:"next_cursor"`
		}
		if err := json.Unmarshal([]byte(body), &result); err != nil || resp.StatusCode != 200 || result.Issues == nil {
			t.Fatalf("list %s = %d %s", query, resp.StatusCode, body)
		}
		return result.Issues, result.Next
	}

	firstPath := create("Oldest") // #1 at T0 (90d12h before final clock)
	t0 := f.server.Clock.Now()

	f.server.Clock.Advance(61 * 24 * time.Hour)
	create("Within 30d") // #2 at T0+61d (29d12h before final clock)
	t2 := f.server.Clock.Now()

	f.server.Clock.Advance(23 * 24 * time.Hour)
	create("Within 7d") // #3 at T0+84d (6d12h before final clock)
	t3 := f.server.Clock.Now()

	f.server.Clock.Advance(6 * 24 * time.Hour)
	create("Within 24h") // #4 at T0+90d (12h before final clock)
	t4 := f.server.Clock.Now()

	f.server.Clock.Advance(12 * time.Hour)
	create("Just created") // #5 at T0+90d12h (now)
	patchResp, patchBody := req(http.MethodPatch, firstPath, `{"priority":"high"}`)
	projectFields(t, patchResp, patchBody, 200) // bumps #1 updated_at to now
	now := f.server.Clock.Now()

	plus8 := time.FixedZone("UTC+8", 8*3600)
	for query, want := range map[string][]int{
		"?sort=number":                                                                                         {1, 2, 3, 4, 5},
		"?sort=number&created_window=&updated_window=&created_after=&updated_after=":                           {1, 2, 3, 4, 5},
		"?sort=number&created_window=24h":                                                                      {4, 5},
		"?sort=number&created_window=7d":                                                                       {3, 4, 5},
		"?sort=number&created_window=30d":                                                                      {2, 3, 4, 5},
		"?sort=number&created_window=90d":                                                                      {2, 3, 4, 5},
		"?sort=number&updated_window=24h":                                                                      {1, 4, 5},
		"?sort=number&updated_window=7d":                                                                       {1, 3, 4, 5},
		"?sort=number&updated_window=30d":                                                                      {1, 2, 3, 4, 5},
		"?sort=number&updated_window=90d":                                                                      {1, 2, 3, 4, 5},
		"?sort=number&created_window=7d&updated_window=24h":                                                    {4, 5},
		"?sort=number&created_after=" + url.QueryEscape(t3.Format(time.RFC3339)):                               {3, 4, 5},
		"?sort=number&created_after=" + url.QueryEscape(t4.Add(time.Nanosecond*1000).Format(time.RFC3339Nano)): {5},
		"?sort=number&created_after=" + url.QueryEscape(t4.In(plus8).Format(time.RFC3339)):                     {4, 5},
		"?sort=number&updated_after=" + url.QueryEscape(now.Format(time.RFC3339Nano)):                          {1, 5},
		// Both *_window and *_after provided: the later (max) cutoff wins.
		"?sort=number&created_window=30d&created_after=" + url.QueryEscape(t4.Format(time.RFC3339)):  {4, 5},
		"?sort=number&created_window=24h&created_after=" + url.QueryEscape(t2.Format(time.RFC3339)):  {4, 5},
		"?sort=number&updated_window=30d&updated_after=" + url.QueryEscape(now.Format(time.RFC3339)): {1, 5},
		"?sort=number&updated_window=24h&updated_after=" + url.QueryEscape(t0.Format(time.RFC3339)):  {1, 4, 5},
	} {
		t.Run(query, func(t *testing.T) {
			rows, _ := list(query)
			if got := issueNumbers(rows); !slices.Equal(got, want) {
				t.Errorf("%s numbers = %v, want %v", query, got, want)
			}
		})
	}

	// Cursor pagination preserves rolling window filtering.
	var paged []int
	for cursor := ""; ; {
		query := "?sort=number&created_window=7d&limit=1"
		if cursor != "" {
			query += "&cursor=" + url.QueryEscape(cursor)
		}
		rows, next := list(query)
		paged = append(paged, issueNumbers(rows)...)
		if next == nil {
			break
		}
		cursor = *next
	}
	if !slices.Equal(paged, []int{3, 4, 5}) {
		t.Errorf("paged created_window=7d = %v, want [3 4 5]", paged)
	}

	for _, tc := range []struct {
		query, field string
	}{
		{"?created_window=1h", "created_window"},
		{"?created_window=14d", "created_window"},
		{"?created_window=7D", "created_window"},
		{"?created_window=7d&created_window=30d", "created_window"},
		{"?updated_window=2h", "updated_window"},
		{"?updated_window=invalid", "updated_window"},
		{"?updated_window=24h&updated_window=7d", "updated_window"},
		{"?created_after=2026-12-01", "created_after"},
		{"?created_after=not-a-timestamp", "created_after"},
		{"?created_after=2026-12-01T00:00:00Z&created_after=2026-12-02T00:00:00Z", "created_after"},
		{"?updated_after=yesterday", "updated_after"},
		{"?updated_after=2026/12/01T00:00:00Z", "updated_after"},
		{"?updated_after=2026-12-01T00:00:00Z&updated_after=2026-12-02T00:00:00Z", "updated_after"},
	} {
		resp, body := req(http.MethodGet, tc.query, "")
		assertStatusError(t, resp, body, 400, "validation", tc.field)
	}
}
