package handler_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func (f issueFixture) createIssueStatus(t *testing.T, name, category string) string {
	t.Helper()
	resp, body := statusRequest(t, f.client, f.server, f.ws, f.csrf, "POST", "", fmt.Sprintf(`{"name":%s,"category":%s}`, jsonString(name), jsonString(category)))
	return strings.Trim(string(projectFields(t, resp, body, 201)["key"]), `"`)
}

func (f issueFixture) projectWithWorkflow(t *testing.T, input string) (project, workflow string) {
	t.Helper()
	resp, body := workflowRequest(t, f.client, f.server, f.ws, f.csrf, "POST", "", input)
	workflow = strings.Trim(string(projectFields(t, resp, body, 201)["id"]), `"`)
	p, _ := f.projectFixture.create(t, `{"name":"Custom Workflow Project"}`)
	project = p[1:]
	if _, err := f.server.Pool.Exec(t.Context(), "UPDATE projects SET workflow_id=$1 WHERE workspace_id=$2 AND id=$3", workflow, f.ws, project); err != nil {
		t.Fatal(err)
	}
	return project, workflow
}

func TestStatusMustBeInApplicableWorkflow(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	p, _ := f.projectWithWorkflow(t, replacementWorkflowBody)
	input := fmt.Sprintf(`{"title":"Issue","project_id":"%s","status_key":"in_review"}`, p)
	resp, body := f.request(t, "POST", "", input)
	assertStatusError(t, resp, body, 409, "status_not_in_workflow", "")
	path, _ := f.create(t, fmt.Sprintf(`{"title":"Issue","project_id":"%s"}`, p))
	resp, body = f.request(t, "PATCH", path, `{"status_key":"in_review"}`)
	assertStatusError(t, resp, body, 409, "status_not_in_workflow", "")
	archived := f.createIssueStatus(t, "Archived", "started")
	resp, body = statusRequest(t, f.client, f.server, f.ws, f.csrf, "DELETE", "/"+archived, "")
	if resp.StatusCode != 204 {
		t.Fatalf("archive = %d %s", resp.StatusCode, body)
	}
	for _, key := range []string{archived, "unknown"} {
		resp, body = f.request(t, "POST", "", fmt.Sprintf(`{"title":"Issue","status_key":"%s"}`, key))
		assertStatusError(t, resp, body, 400, "validation", "status_key")
		resp, body = f.request(t, "PATCH", path, fmt.Sprintf(`{"status_key":"%s"}`, key))
		assertStatusError(t, resp, body, 400, "validation", "status_key")
	}
}

func TestKeepingAStaleStatusIsLegal(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	p, w := f.projectWithWorkflow(t, workflowBody)
	path, _ := f.create(t, fmt.Sprintf(`{"title":"Issue","project_id":"%s","status_key":"in_review"}`, p))
	resp, body := workflowRequest(t, f.client, f.server, f.ws, f.csrf, "PUT", "/"+w, replacementWorkflowBody)
	assertStatusError(t, resp, body, 409, "steps_in_use", "")
	// Simulate a previously persisted issue whose workflow no longer has its step.
	if _, err := f.server.Pool.Exec(t.Context(), "DELETE FROM workflow_steps WHERE workspace_id=$1 AND workflow_id=$2 AND status_key='in_review'", f.ws, w); err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{`{"title":"Edited"}`, `{"title":"Edited again","status_key":"in_review"}`} {
		issueField(t, f.write(t, "PATCH", path, input, 200), "status_key", `"in_review"`)
	}
}

func TestStatusChangeMovesToTopOfTargetColumn(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	f.create(t, `{"title":"Existing","status_key":"done"}`)
	path, _ := f.create(t, `{"title":"Moved"}`)
	issueField(t, f.write(t, "PATCH", path, `{"status_key":"done"}`, 200), "position", "-1024")
	issueField(t, f.write(t, "PATCH", path, `{"status_key":"done","title":"Renamed"}`, 200), "position", "-1024")
}

func TestIssuePatchRejectsRawPosition(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, _ := f.create(t, `{"title":"Issue"}`)
	for _, input := range []string{`{"status_key":"in_review","position":42.5}`, `{"position":17}`} {
		resp, body := f.request(t, "PATCH", path, input)
		assertStatusError(t, resp, body, 400, "validation", "position")
	}
	issueField(t, f.write(t, "GET", path, "", 200), "status_key", `"todo"`)
}

func TestMoveIntoProjectRemapsMissingStatus(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	second := f.createIssueStatus(t, "Second Started", "started")
	p, _ := f.projectWithWorkflow(t, strings.Replace(workflowBody, `{"status_key":"in_review","handler":{"type":"none"}}`,
		fmt.Sprintf(`{"status_key":"in_review"},{"status_key":"%s"}`, second), 1))
	for current, want := range map[string]string{"in_progress": "in_review", "backlog": "todo", "done": "done"} {
		path, _ := f.create(t, fmt.Sprintf(`{"title":"Issue","status_key":"%s"}`, current))
		row := f.write(t, "PATCH", path, fmt.Sprintf(`{"project_id":"%s"}`, p), 200)
		issueField(t, row, "status_key", jsonString(want))
		issueField(t, row, "project_id", jsonString(p))
	}
}

func TestMoveIntoProjectFallsBackToTodoWithoutMatchingCategory(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	p, _ := f.projectWithWorkflow(t, replacementWorkflowBody)
	path, _ := f.create(t, `{"title":"Issue","status_key":"in_progress"}`)
	row := f.write(t, "PATCH", path, fmt.Sprintf(`{"project_id":"%s"}`, p), 200)
	issueField(t, row, "status_key", `"todo"`)
	issueField(t, row, "project_id", jsonString(p))
}

func TestExplicitStatusOnProjectChangeUsesTargetWorkflow(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	p, _ := f.projectWithWorkflow(t, replacementWorkflowBody)
	path, _ := f.create(t, `{"title":"Issue","status_key":"in_review"}`)
	for _, key := range []string{"in_review", "in_progress"} {
		resp, body := f.request(t, "PATCH", path, fmt.Sprintf(`{"project_id":"%s","status_key":"%s"}`, p, key))
		assertStatusError(t, resp, body, 409, "status_not_in_workflow", "")
	}
	row := f.write(t, "PATCH", path, fmt.Sprintf(`{"project_id":"%s","status_key":"done"}`, p), 200)
	issueField(t, row, "status_key", `"done"`)
	issueField(t, row, "project_id", jsonString(p))
	issueField(t, f.write(t, "PATCH", path, `{"project_id":null,"status_key":"in_review"}`, 200), "status_key", `"in_review"`)
}

func TestStatusUsedByAnIssueCannotBeArchived(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	key := f.createIssueStatus(t, "Used", "started")
	path, _ := f.create(t, `{"title":"Issue"}`)
	// Simulate a stored issue whose status is no longer in its workflow.
	if _, err := f.server.Pool.Exec(t.Context(), "UPDATE issues SET status_key=$3 WHERE workspace_id=$1 AND id=$2", f.ws, path[1:], key); err != nil {
		t.Fatal(err)
	}
	_, workflowID := f.projectWithWorkflow(t, strings.Replace(workflowBody, `{"status_key":"in_review","handler":{"type":"none"}}`, fmt.Sprintf(`{"status_key":%q}`, key), 1))
	resp, body := statusRequest(t, f.client, f.server, f.ws, f.csrf, "DELETE", "/"+key, "")
	assertStatusError(t, resp, body, 409, "status_in_use", "")
	var payload struct {
		Error struct {
			Details struct {
				IssueCount int64 `json:"issue_count"`
				Workflows  []struct {
					ID, Name  string
					IsDefault *bool `json:"is_default"`
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(body), &payload); err != nil || payload.Error.Details.IssueCount != 1 || len(payload.Error.Details.Workflows) != 1 {
		t.Fatalf("usage details: %s (%v)", body, err)
	}
	usage := payload.Error.Details.Workflows[0]
	if usage.ID != workflowID || usage.Name == "" || usage.IsDefault == nil || *usage.IsDefault {
		t.Fatalf("workflow usage: %+v", usage)
	}
}

func TestCreateVersusStatusArchiveLockOrder(t *testing.T) {
	t.Parallel()
	for _, archiveFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("archiveFirst=%t", archiveFirst), func(t *testing.T) {
			f := newIssueFixture(t)
			key := f.createIssueStatus(t, "Contended", "started")
			input := fmt.Sprintf(`{"title":"Issue","status_key":%q}`, key)
			if !archiveFirst {
				workflow := strings.Replace(workflowBody, `{"status_key":"in_review","handler":{"type":"none"}}`, fmt.Sprintf(`{"status_key":%q}`, key), 1)
				project, _ := f.projectWithWorkflow(t, workflow)
				input = fmt.Sprintf(`{"title":"Issue","status_key":%q,"project_id":%q}`, key, project)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			tx, err := f.server.Pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(t.Context())
			var pid int
			if err := tx.QueryRow(ctx, "SELECT pg_backend_pid() FROM issue_statuses WHERE workspace_id=$1 AND key=$2 FOR UPDATE", f.ws, key).Scan(&pid); err != nil {
				t.Fatal(err)
			}
			type result struct {
				code int
				body string
			}
			create, archive := make(chan result, 1), make(chan result, 1)
			startCreate := func() {
				go func() {
					r, b := f.request(t, "POST", "", input)
					create <- result{r.StatusCode, b}
				}()
			}
			startArchive := func() {
				go func() {
					r, b := statusRequest(t, f.client, f.server, f.ws, f.csrf, "DELETE", "/"+key, "")
					archive <- result{r.StatusCode, b}
				}()
			}
			if archiveFirst {
				startArchive()
			} else {
				startCreate()
			}
			firstPID := waitForIssueBlocker(t, ctx, f, pid, "FROM issue_statuses")
			if archiveFirst {
				startCreate()
			} else {
				startArchive()
			}
			waitForIssueBlocker(t, ctx, f, firstPID, "workspaces")
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				select {
				case r := <-create:
					want := 201
					if archiveFirst {
						want = 400
					}
					if r.code != want {
						t.Errorf("create = %d %s, want %d", r.code, r.body, want)
					}
				case r := <-archive:
					want := 409
					if archiveFirst {
						want = 204
					}
					if r.code != want {
						t.Errorf("archive = %d %s, want %d", r.code, r.body, want)
					}
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
			}
		})
	}
}

func waitForIssueBlocker(t *testing.T, ctx context.Context, f issueFixture, blocker int, queryPart string) int {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var pid int
		err := f.server.Pool.QueryRow(ctx, `SELECT COALESCE(min(pid),0) FROM pg_stat_activity
			WHERE datname=current_database() AND $1=ANY(pg_blocking_pids(pid)) AND query LIKE '%'||$2||'%'`, blocker, queryPart).Scan(&pid)
		if err != nil {
			t.Fatal(err)
		}
		if pid != 0 {
			return pid
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatalf("no waiter on pid %d for %s: %v", blocker, queryPart, ctx.Err())
		}
	}
}
