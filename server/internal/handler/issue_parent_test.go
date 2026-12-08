package handler_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

func parentBody(path string) string {
	return fmt.Sprintf(`{"parent_id":"%s"}`, path[1:])
}

func TestSetAndClearParent(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	project, _ := f.projectFixture.create(t, `{"name":"Parent project"}`)
	parent, _ := f.create(t, fmt.Sprintf(`{"title":"Parent","project_id":"%s"}`, project[1:]))
	child, original := f.create(t, `{"title":"Child","status_key":"in_review"}`)
	f.server.Clock.Advance(time.Second)
	row := f.write(t, "PATCH", child, parentBody(parent), 200)
	issueField(t, row, "parent_id", jsonString(parent[1:]))
	for _, key := range []string{"project_id", "status_key", "assignee", "position", "revision"} {
		issueField(t, row, key, string(original[key]))
	}
	assertIssueUpdatedAt(t, f, row)
	issueField(t, f.write(t, "GET", parent, "", 200), "sub_issue_count", "1")
	f.server.Clock.Advance(time.Second)
	row = f.write(t, "PATCH", child, `{"parent_id":null}`, 200)
	issueField(t, row, "parent_id", "null")
	issueField(t, row, "revision", "1")
	assertIssueUpdatedAt(t, f, row)
	issueField(t, f.write(t, "GET", parent, "", 200), "sub_issue_count", "0")
}

func TestSelfParentIsRejected(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	child, _ := f.create(t, `{"title":"Child"}`)
	resp, body := f.request(t, "PATCH", child, parentBody(child))
	assertStatusError(t, resp, body, 400, "validation", "parent_id")
	if !strings.Contains(body, "itself") {
		t.Errorf("expected self-parent validation, got %s", body)
	}
	issueField(t, f.write(t, "GET", child, "", 200), "parent_id", "null")
}

func TestDeepCycleIsRejected(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	root, original := f.create(t, `{"title":"Root"}`)
	chain := []string{root}
	for range 14 {
		child, _ := f.create(t, fmt.Sprintf(`{"title":"Descendant","parent_id":"%s"}`, chain[len(chain)-1][1:]))
		chain = append(chain, child)
	}
	f.server.Clock.Advance(time.Second)
	resp, body := f.request(t, "PATCH", root, parentBody(chain[len(chain)-1]))
	assertStatusError(t, resp, body, 409, "parent_cycle", "")
	row := f.write(t, "GET", root, "", 200)
	for key, value := range original {
		if key != "sub_issue_count" {
			issueField(t, row, key, string(value))
		}
	}
	for i, path := range chain[1:] {
		issueField(t, f.write(t, "GET", path, "", 200), "parent_id", jsonString(chain[i][1:]))
	}
}

func TestParentInOtherWorkspaceIsRejected(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	child, _ := f.create(t, `{"title":"Child"}`)
	other := f
	other.ws = f.otherWorkspace(t)
	parent, _ := other.create(t, `{"title":"Another workspace's issue"}`)
	resp, foreign := f.request(t, "PATCH", child, parentBody(parent))
	assertStatusError(t, resp, foreign, 400, "validation", "parent_id")
	resp, missing := f.request(t, "PATCH", child, parentBody("/"+uuid.NewString()))
	assertStatusError(t, resp, missing, 400, "validation", "parent_id")
	if !strings.Contains(foreign, "parent must be an issue in this workspace") {
		t.Errorf("expected workspace validation, got %s", foreign)
	}
	if foreign != missing {
		t.Errorf("foreign parent error %s differs from missing %s", foreign, missing)
	}
	issueField(t, f.write(t, "GET", child, "", 200), "parent_id", "null")
}

func TestChildrenListedByNumberWithCounts(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	parent, root := f.create(t, `{"title":"Parent"}`)
	done, _ := f.create(t, fmt.Sprintf(`{"title":"Done","status_key":"done","parent_id":"%s"}`, parent[1:]))
	f.create(t, fmt.Sprintf(`{"title":"Closed","status_key":"cancelled","parent_id":"%s"}`, parent[1:]))
	f.create(t, fmt.Sprintf(`{"title":"Open","parent_id":"%s"}`, parent[1:]))
	grandchild, _ := f.create(t, fmt.Sprintf(`{"title":"Grandchild","parent_id":"%s"}`, done[1:]))
	identifier := strings.Trim(string(root["identifier"]), `"`)
	resp, body := f.request(t, "GET", "/"+identifier+"/children", "")
	rows := childrenRows(t, resp, body)
	if got := issueNumbers(rows); !slices.Equal(got, []int{2, 3, 4}) {
		t.Fatalf("child numbers = %v", got)
	}
	issueField(t, rows[0], "sub_issue_count", "1")
	for _, child := range rows {
		for _, detailOnly := range []string{"attachments", "reactions", "duplicates", "done_checks"} {
			issueField(t, child, detailOnly, "")
		}
	}
	details := f.write(t, "GET", done, "", 200)
	for _, detailOnly := range []string{"attachments", "reactions", "duplicates", "done_checks"} {
		delete(details, detailOnly)
	}
	for key, value := range details {
		issueField(t, rows[0], key, string(value))
	}
	row := f.write(t, "GET", parent, "", 200)
	issueField(t, row, "sub_issue_count", "3")
	issueField(t, row, "sub_issue_done_count", "2")
	resp, body = f.request(t, "GET", grandchild+"/children", "")
	if rows := childrenRows(t, resp, body); len(rows) != 0 {
		t.Errorf("leaf has children: %v", rows)
	}
}

func childrenRows(t *testing.T, resp *http.Response, body string) []map[string]json.RawMessage {
	t.Helper()
	fields := projectFields(t, resp, body, 200)
	var rows []map[string]json.RawMessage
	if err := json.Unmarshal(fields["issues"], &rows); err != nil || rows == nil || len(fields) != 1 {
		t.Fatalf("invalid children response: %s", body)
	}
	return rows
}

func TestChildrenAreCappedAndWorkspaceScoped(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	parent, _ := f.create(t, `{"title":"Parent"}`)
	other := f
	other.ws = f.otherWorkspace(t)
	resp, body := other.request(t, "GET", parent+"/children", "")
	assertStatusError(t, resp, body, 404, "not_found", "")
	_, err := f.server.Pool.Exec(t.Context(), `
		INSERT INTO issues (workspace_id, number, title, status_key, priority, creator_type, creator_id,
			parent_id, position, created_at, updated_at)
		SELECT $1, n, 'Child', 'todo', 'none', 'member', creator_id, id, 0, created_at, updated_at
		FROM issues CROSS JOIN generate_series(2, 502) AS n WHERE workspace_id=$1 AND id=$2`, f.ws, parent[1:])
	if err != nil {
		t.Fatal(err)
	}
	resp, body = f.request(t, "GET", parent+"/children", "")
	rows := childrenRows(t, resp, body)
	if len(rows) != 500 || resp.Header.Get("X-Baton-Truncated") != "true" {
		t.Fatalf("got %d children, truncation header %q", len(rows), resp.Header.Get("X-Baton-Truncated"))
	}
	for i, number := range issueNumbers(rows) {
		if number != i+2 {
			t.Fatalf("child %d has number %d", i, number)
		}
	}
	if _, err := f.server.Pool.Exec(t.Context(), "DELETE FROM issues WHERE workspace_id=$1 AND number=502", f.ws); err != nil {
		t.Fatal(err)
	}
	resp, body = f.request(t, "GET", parent+"/children", "")
	rows = childrenRows(t, resp, body)
	if len(rows) != 500 || resp.Header.Get("X-Baton-Truncated") != "" {
		t.Fatalf("got %d children, truncation header %q", len(rows), resp.Header.Get("X-Baton-Truncated"))
	}
}

func TestDeletingParentDetachesChildren(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	parent, _ := f.create(t, `{"title":"Parent"}`)
	child, _ := f.create(t, fmt.Sprintf(`{"title":"Child","parent_id":"%s"}`, parent[1:]))
	grandchild, _ := f.create(t, fmt.Sprintf(`{"title":"Grandchild","parent_id":"%s"}`, child[1:]))
	f.server.Clock.Advance(time.Second)
	resp, body := f.request(t, "DELETE", parent, "")
	if resp.StatusCode != 204 {
		t.Fatalf("delete = %d %s", resp.StatusCode, body)
	}
	row := f.write(t, "GET", child, "", 200)
	issueField(t, row, "parent_id", "null")
	issueField(t, row, "revision", "1")
	assertIssueUpdatedAt(t, f, row)
	issueField(t, f.write(t, "GET", grandchild, "", 200), "parent_id", jsonString(child[1:]))
}

func TestParentAndChildStatusAreIndependent(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	parent, _ := f.create(t, `{"title":"Parent"}`)
	child, _ := f.create(t, `{"title":"Child","status_key":"in_review"}`)
	issueField(t, f.write(t, "PATCH", child, parentBody(parent), 200), "status_key", `"in_review"`)
	f.write(t, "PATCH", parent, `{"status_key":"done"}`, 200)
	issueField(t, f.write(t, "GET", child, "", 200), "status_key", `"in_review"`)
	f.write(t, "PATCH", child, `{"status_key":"cancelled"}`, 200)
	issueField(t, f.write(t, "GET", parent, "", 200), "status_key", `"done"`)
}

func TestConcurrentMutualReparenting(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	a, _ := f.create(t, `{"title":"A"}`)
	b, _ := f.create(t, `{"title":"B"}`)
	type result struct {
		child, parent, body string
		resp                *http.Response
	}
	results := make(chan result, 2)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for _, pair := range [][2]string{{a, b}, {b, a}} {
		wg.Go(func() {
			<-start
			resp, body := f.request(t, "PATCH", pair[0], parentBody(pair[1]))
			results <- result{pair[0], pair[1], body, resp}
		})
	}
	close(start)
	wg.Wait()
	close(results)
	successes, conflicts := 0, 0
	for got := range results {
		switch got.resp.StatusCode {
		case 200:
			successes++
			issueField(t, f.write(t, "GET", got.child, "", 200), "parent_id", jsonString(got.parent[1:]))
		case 409:
			conflicts++
			assertStatusError(t, got.resp, got.body, 409, "parent_cycle", "")
			issueField(t, f.write(t, "GET", got.child, "", 200), "parent_id", "null")
		default:
			t.Errorf("PATCH %s = %d %s", got.child, got.resp.StatusCode, got.body)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("successes = %d, cycle conflicts = %d", successes, conflicts)
	}
}

func TestParentChangeTakesWorkspaceRowLock(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	parent, _ := f.create(t, `{"title":"Parent"}`)
	child, _ := f.create(t, `{"title":"Child"}`)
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
	done := make(chan struct{})
	go func() {
		defer close(done)
		row := f.write(t, "PATCH", child, parentBody(parent), 200)
		issueField(t, row, "parent_id", jsonString(parent[1:]))
	}()
	waitForIssueBlocker(t, ctx, f, pid, "workspaces")
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	issueField(t, f.write(t, "GET", child, "", 200), "parent_id", jsonString(parent[1:]))
}
