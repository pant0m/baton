package handler_test

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	db "baton/server/pkg/db/generated"
)

func remapTarget(t *testing.T, f issueFixture, input string) string {
	t.Helper()
	resp, body := workflowRequest(t, f.client, f.server, f.ws, f.csrf, "POST", "", input)
	return strings.Trim(string(projectFields(t, resp, body, 201)["id"]), `"`)
}

func projectCard(t *testing.T, f issueFixture, project, status string) string {
	t.Helper()
	path, _ := f.create(t, fmt.Sprintf(`{"title":%q,"project_id":%q,"status_key":%q}`, status, project, status))
	return path
}

func switchBody(workflow, remap string) string {
	return fmt.Sprintf(`{"workflow_id":%q,"remap":%s}`, workflow, remap)
}

func assertRemapConflict(t *testing.T, resp *http.Response, body, statuses string) {
	t.Helper()
	want := `{"error":{"code":"steps_in_use","message":"workflow steps are in use by issues","statuses":` + statuses + `}}`
	if resp.StatusCode != 409 || body != want {
		t.Fatalf("remap conflict = %d %s, want 409 %s", resp.StatusCode, body, want)
	}
}

func TestPreviewListsOnlyStatusesMissingFromTarget(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	project, _ := f.projectFixture.create(t, `{"name":"Project"}`)
	target := remapTarget(t, f, replacementWorkflowBody)
	for _, status := range []string{"in_review", "in_progress", "in_review", "todo"} {
		projectCard(t, f, project[1:], status)
	}
	f.create(t, `{"title":"Outside","status_key":"in_review"}`)
	member, _ := f.member(t, f.ws, "preview-reader@example.com", "member")
	resp, body := member.request(t, "GET", project+"/workflow-preview?workflow_id="+target, "")
	if resp.StatusCode != 200 || body != `{"missing":[{"status_key":"in_progress","issue_count":1},{"status_key":"in_review","issue_count":2}]}` {
		t.Fatalf("preview = %d %s", resp.StatusCode, body)
	}
	for _, query := range []string{"", "?workflow_id="} {
		resp, body = member.request(t, "GET", project+"/workflow-preview"+query, "")
		if resp.StatusCode != 200 || body != `{"missing":[]}` {
			t.Fatalf("default preview = %d %s", resp.StatusCode, body)
		}
	}
	foreign := f.projectFixture
	foreign.ws = f.otherWorkspace(t)
	foreignProject, _ := foreign.create(t, `{"name":"Foreign project"}`)
	foreignTarget := remapTarget(t, issueFixture{foreign}, replacementWorkflowBody)
	for _, pair := range [][2]string{{foreignProject, target}, {project, foreignTarget}} {
		resp, body = f.projectFixture.request(t, "GET", pair[0]+"/workflow-preview?workflow_id="+pair[1], "")
		assertStatusError(t, resp, body, 404, "not_found", "")
		resp, body = f.projectFixture.request(t, "PUT", pair[0]+"/workflow", switchBody(pair[1], "{}"))
		assertStatusError(t, resp, body, 404, "not_found", "")
	}
}

func TestSwitchRequiresACompleteRemap(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	project, _ := f.projectFixture.create(t, `{"name":"Project"}`)
	target := remapTarget(t, f, replacementWorkflowBody)
	first := projectCard(t, f, project[1:], "in_progress")
	second := projectCard(t, f, project[1:], "in_review")
	put := func(remap string) (*http.Response, string) {
		return f.projectFixture.request(t, "PUT", project+"/workflow", switchBody(target, remap))
	}
	resp, body := f.projectFixture.request(t, "PUT", project+"/workflow", `{}`)
	assertStatusError(t, resp, body, 400, "validation", "workflow_id")
	for _, malformed := range []string{"null", "[]", "42"} {
		resp, body = put(malformed)
		assertStatusError(t, resp, body, 400, "validation", "remap")
	}
	resp, body = put(`{"in_progress":"backlog"}`)
	assertStatusError(t, resp, body, 400, "validation", "remap")
	resp, body = put(`{"in_progress":"todo"}`)
	assertRemapConflict(t, resp, body, `[{"status_key":"in_review","issue_count":1}]`)
	for _, invalid := range []string{`"backlog"`, `"in_review"`, `42`, `null`} {
		resp, body = put(`{"in_progress":"todo","in_review":` + invalid + `}`)
		assertStatusError(t, resp, body, 400, "validation", "remap")
	}
	resp, body = put(`{"in_progress":"todo","in_review":"done","backlog":42}`)
	assertStatusError(t, resp, body, 400, "validation", "remap")
	resp, body = put(`{"in_progress":"todo","in_review":"done","backlog":"not-a-step","todo":"todo"}`)
	issueField(t, projectFields(t, resp, body, 200), "workflow_id", fmt.Sprintf("%q", target))
	issueField(t, f.write(t, "GET", first, "", 200), "status_key", `"todo"`)
	issueField(t, f.write(t, "GET", second, "", 200), "status_key", `"done"`)
}

func TestSwitchMovesIssuesAtomically(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	project, _ := f.projectFixture.create(t, `{"name":"Project"}`)
	target := remapTarget(t, f, replacementWorkflowBody)
	first := projectCard(t, f, project[1:], "in_progress")
	second := projectCard(t, f, project[1:], "in_review")
	before := f.write(t, "GET", first, "", 200)
	resp, body := f.projectFixture.request(t, "GET", project, "")
	original := projectFields(t, resp, body, 200)
	f.server.Clock.Advance(time.Second)
	resp, body = f.projectFixture.request(t, "PUT", project+"/workflow", switchBody(target, `{"in_progress":"done","in_review":"backlog"}`))
	assertStatusError(t, resp, body, 400, "validation", "remap")
	resp, body = f.projectFixture.request(t, "GET", project, "")
	if got := projectFields(t, resp, body, 200); !reflect.DeepEqual(got, original) {
		t.Fatalf("failed switch changed project: %v", got)
	}
	if got := f.write(t, "GET", first, "", 200); !reflect.DeepEqual(got, before) {
		t.Fatalf("failed switch changed issue: %v", got)
	}
	issueField(t, f.write(t, "GET", second, "", 200), "status_key", `"in_review"`)
	f.assertActivities(t, first, before, "", "")
}

func TestSwitchDoesNotHandOffOrReassign(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	_, handler := f.member(t, f.ws, "remap-handler@example.com", "member")
	_, assignee := f.member(t, f.ws, "remap-assignee@example.com", "member")
	project, _ := f.projectFixture.create(t, `{"name":"Project"}`)
	target := remapTarget(t, f, strings.Replace(replacementWorkflowBody, `"status_key":"todo","handler":{"type":"none"}`, fmt.Sprintf(`"status_key":"todo","handler":{"type":"member","id":%q}`, handler), 1))
	path, before := f.create(t, fmt.Sprintf(`{"title":"Card","project_id":%q,"status_key":"in_review","assignee":{"type":"member","id":%q}}`, project[1:], assignee))
	resp, body := f.projectFixture.request(t, "PUT", project+"/workflow", switchBody(target, `{"in_review":"todo"}`))
	projectFields(t, resp, body, 200)
	after := f.write(t, "GET", path, "", 200)
	issueField(t, after, "status_key", `"todo"`)
	for _, key := range []string{"assignee", "revision"} {
		issueField(t, after, key, string(before[key]))
	}
}

func TestSwitchWritesActivityWithReason(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	lead, leadID := f.member(t, f.ws, "remap-auditor@example.com", "member")
	project, _ := f.projectFixture.create(t, fmt.Sprintf(`{"name":"Project","lead":{"type":"member","id":%q}}`, leadID))
	target := remapTarget(t, f, replacementWorkflowBody)
	first := projectCard(t, f, project[1:], "in_progress")
	second := projectCard(t, f, project[1:], "in_review")
	f.server.Clock.Advance(time.Minute)
	resp, body := lead.request(t, "PUT", project+"/workflow", switchBody(target, `{"in_progress":"done","in_review":"todo"}`))
	got := projectFields(t, resp, body, 200)
	resp, body = f.projectFixture.request(t, "GET", project, "")
	if want := projectFields(t, resp, body, 200); !reflect.DeepEqual(got, want) {
		t.Fatalf("switch and GET project differ: %v / %v", got, want)
	}
	for _, card := range []struct{ path, from, to string }{{first, "in_progress", "done"}, {second, "in_review", "todo"}} {
		row := f.write(t, "GET", card.path, "", 200)
		assertIssueUpdatedAt(t, f, row)
		f.assertActivities(t, card.path, row, fmt.Sprintf(`{"type":"member","id":%q}`, leadID), string(row["updated_at"]),
			expectedActivity{"status_changed", fmt.Sprintf(`{"from":%q,"to":%q,"reason":"workflow_switch"}`, card.from, card.to)})
	}
}

func TestRemappedIssuesKeepRelativeOrderOnTop(t *testing.T) {
	t.Parallel()
	for _, rebalance := range []bool{false, true} {
		t.Run(fmt.Sprintf("rebalance=%t", rebalance), func(t *testing.T) {
			f := newIssueFixture(t)
			project, _ := f.projectFixture.create(t, `{"name":"Project"}`)
			target := remapTarget(t, f, replacementWorkflowBody)
			review := projectCard(t, f, project[1:], "in_review")  // 1
			older := projectCard(t, f, project[1:], "in_progress") // 2
			f.server.Clock.Advance(time.Second)
			newer := projectCard(t, f, project[1:], "in_progress")                // 3
			_, existing := f.create(t, `{"title":"Outside","status_key":"todo"}`) // 4
			if _, err := f.server.Pool.Exec(t.Context(), "UPDATE issues SET position=1 WHERE workspace_id=$1 AND id IN ($2,$3)", f.ws, older[1:], newer[1:]); err != nil {
				t.Fatal(err)
			}
			if rebalance {
				if _, err := f.server.Pool.Exec(t.Context(), "UPDATE issues SET position=-1e30 WHERE workspace_id=$1 AND status_key='todo'", f.ws); err != nil {
					t.Fatal(err)
				}
			}
			f.server.Clock.Advance(time.Second)
			resp, body := f.projectFixture.request(t, "PUT", project+"/workflow", switchBody(target, `{"in_progress":"todo","in_review":"todo"}`))
			projectFields(t, resp, body, 200)
			rows := f.assertColumnOrder(t, "todo", []int{3, 2, 1, 4})
			for i, path := range []string{newer, older, review} {
				issueField(t, rows[i], "id", fmt.Sprintf("%q", path[1:]))
			}
			issueField(t, rows[3], "updated_at", string(existing["updated_at"]))
			issueField(t, rows[3], "revision", string(existing["revision"]))
			if rebalance {
				issueField(t, rows[3], "position", "3072")
			}
		})
	}
}

func TestIssuesWithStatusInBothWorkflowsAreUntouched(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	projectID, _ := f.projectWithWorkflow(t, workflowBody)
	project := "/" + projectID
	path := projectCard(t, f, projectID, "todo")
	before := f.write(t, "GET", path, "", 200)
	projectCard(t, f, projectID, "in_review")
	target := remapTarget(t, f, replacementWorkflowBody)
	f.server.Clock.Advance(time.Minute)
	resp, body := f.projectFixture.request(t, "PUT", project+"/workflow", switchBody(target, `{"in_review":"todo"}`))
	switched := projectFields(t, resp, body, 200)
	if got := f.write(t, "GET", path, "", 200); !reflect.DeepEqual(got, before) {
		t.Fatalf("shared step issue changed: %v", got)
	}
	f.assertActivities(t, path, before, "", "")
	f.server.Clock.Advance(time.Minute)
	resp, body = f.projectFixture.request(t, "PUT", project+"/workflow", switchBody(target, `{"todo":"done"}`))
	if got := projectFields(t, resp, body, 200); !reflect.DeepEqual(got, switched) {
		t.Fatalf("no-op switch changed project: %v", got)
	}
}

func TestOnlyAdminsOrMemberLeadMaySwitch(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	lead, leadID := f.member(t, f.ws, "project-lead@example.com", "member")
	regular, _ := f.member(t, f.ws, "project-creator@example.com", "member")
	admin, _ := f.member(t, f.ws, "project-admin@example.com", "admin")
	project, _ := regular.create(t, fmt.Sprintf(`{"name":"Project","lead":{"type":"member","id":%q}}`, leadID))
	target := remapTarget(t, f, replacementWorkflowBody)
	resp, body := regular.request(t, "PUT", project+"/workflow", switchBody(target, "{}"))
	assertStatusError(t, resp, body, 403, "forbidden", "")
	projectID := strings.TrimPrefix(project, "/")
	if _, err := f.server.Pool.Exec(t.Context(), "UPDATE projects SET lead_type = 'agent' WHERE workspace_id = $1 AND id = $2", f.ws, projectID); err != nil {
		t.Fatal(err)
	}
	resp, body = lead.request(t, "PUT", project+"/workflow", switchBody(target, "{}"))
	assertStatusError(t, resp, body, 403, "forbidden", "")
	if _, err := f.server.Pool.Exec(t.Context(), "UPDATE projects SET lead_type = 'member' WHERE workspace_id = $1 AND id = $2", f.ws, projectID); err != nil {
		t.Fatal(err)
	}
	for _, actor := range []projectFixture{lead, admin, f.projectFixture} {
		resp, body := actor.request(t, "PUT", project+"/workflow", switchBody(target, "{}"))
		projectFields(t, resp, body, 200)
		resp, body = actor.request(t, "PUT", project+"/workflow", `{"workflow_id":null}`)
		projectFields(t, resp, body, 200)
	}
}

func TestRemovingAStepWithIssuesNeedsRemap(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	project, workflow := f.projectWithWorkflow(t, workflowBody)
	first := projectCard(t, f, project, "in_review")
	projectCard(t, f, project, "in_review")
	put := func(remap string) (*http.Response, string) {
		return workflowRequest(t, f.client, f.server, f.ws, f.csrf, "PUT", "/"+workflow, strings.TrimSuffix(replacementWorkflowBody, "}")+remap+"}")
	}
	resp, body := put("")
	assertRemapConflict(t, resp, body, `[{"status_key":"in_review","issue_count":2}]`)
	resp, body = put(`,"remap":{"in_review":null}`)
	assertStatusError(t, resp, body, 400, "validation", "remap")
	resp, body = put(`,"remap":{"in_review":"done","todo":"invalid-if-used"}`)
	projectFields(t, resp, body, 200)
	row := f.write(t, "GET", first, "", 200)
	issueField(t, row, "status_key", `"done"`)
	f.assertActivities(t, first, row, string(row["creator"]), string(row["updated_at"]),
		expectedActivity{"status_changed", `{"from":"in_review","to":"done","reason":"workflow_step_removed"}`})
}

func TestRemovingAStepOnlyAffectsProjectsUsingTheWorkflow(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	project, workflow := f.projectWithWorkflow(t, workflowBody)
	other, _ := f.projectFixture.create(t, `{"name":"Same workflow"}`)
	resp, body := f.projectFixture.request(t, "PUT", other+"/workflow", switchBody(workflow, "{}"))
	projectFields(t, resp, body, 200)
	defaultProject, _ := f.projectFixture.create(t, `{"name":"Default workflow"}`)
	a := projectCard(t, f, project, "in_review")
	b := projectCard(t, f, other[1:], "in_review")
	outside := projectCard(t, f, defaultProject[1:], "in_review")
	otherProject, _ := f.projectWithWorkflow(t, strings.Replace(workflowBody, `"Delivery"`, `"Second workflow"`, 1))
	otherCard := projectCard(t, f, otherProject, "in_review")
	loose, _ := f.create(t, `{"title":"Unassigned","status_key":"in_review"}`)
	update := strings.TrimSuffix(replacementWorkflowBody, "}") + `,"remap":{"in_review":"done"}}`
	resp, body = workflowRequest(t, f.client, f.server, f.ws, f.csrf, "PUT", "/"+workflow, update)
	projectFields(t, resp, body, 200)
	for _, path := range []string{a, b} {
		issueField(t, f.write(t, "GET", path, "", 200), "status_key", `"done"`)
	}
	for _, path := range []string{outside, loose, otherCard} {
		issueField(t, f.write(t, "GET", path, "", 200), "status_key", `"in_review"`)
	}
}

func TestSwitchBackToDefault(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	project, _ := f.projectWithWorkflow(t, workflowBody)
	defaultID, err := db.New(f.server.Pool).GetDefaultWorkflowID(t.Context(), f.ws)
	if err != nil {
		t.Fatal(err)
	}
	path := projectCard(t, f, project, "in_review")
	issue := f.write(t, "GET", path, "", 200)
	resp, body := f.projectFixture.request(t, "PUT", "/"+project+"/workflow", `{"workflow_id":null}`)
	row := projectFields(t, resp, body, 200)
	issueField(t, row, "workflow_id", fmt.Sprintf("%q", defaultID))
	if got := f.write(t, "GET", path, "", 200); !reflect.DeepEqual(got, issue) {
		t.Fatalf("switch to Default changed issue: %v", got)
	}
	f.server.Clock.Advance(time.Minute)
	resp, body = f.projectFixture.request(t, "PUT", "/"+project+"/workflow", fmt.Sprintf(`{"workflow_id":%s}`, row["workflow_id"]))
	if got := projectFields(t, resp, body, 200); !reflect.DeepEqual(got, row) {
		t.Fatalf("switch to current Default by ID changed project: %v", got)
	}
}

func forceRemapOrder(t *testing.T, f issueFixture, holdSQL string, holdID string, blockedQuery string, first, second func()) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	tx, err := f.server.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	var pid int
	if err := tx.QueryRow(ctx, holdSQL, f.ws, holdID).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	firstDone, secondDone := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(firstDone)
		first()
	}()
	firstPID := waitForIssueBlocker(t, ctx, f, pid, blockedQuery)
	go func() {
		defer close(secondDone)
		second()
	}()
	waitForIssueBlocker(t, ctx, f, firstPID, "workspaces")
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	for _, done := range []chan struct{}{firstDone, secondDone} {
		select {
		case <-done:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}

func TestWorkflowRemapConcurrentSwitchAndBoardMove(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	project, _ := f.projectWithWorkflow(t, workflowBody)
	target := remapTarget(t, f, replacementWorkflowBody)
	moving := projectCard(t, f, project, "todo")
	vacating := projectCard(t, f, project, "in_review")
	forceRemapOrder(t, f, "SELECT pg_backend_pid() FROM issues WHERE workspace_id=$1 AND id=$2 FOR UPDATE", vacating[1:], "FROM issues", func() {
		resp, body := f.projectFixture.request(t, "PUT", "/"+project+"/workflow", switchBody(target, `{"in_review":"done"}`))
		projectFields(t, resp, body, 200)
	}, func() {
		resp, body := f.request(t, "POST", moving+"/move", `{"status_key":"in_review"}`)
		assertStatusError(t, resp, body, 409, "status_not_in_workflow", "")
	})
	issueField(t, f.write(t, "GET", moving, "", 200), "status_key", `"todo"`)
	issueField(t, f.write(t, "GET", vacating, "", 200), "status_key", `"done"`)
}

func TestWorkflowRemapConcurrentSwitches(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	project, _ := f.projectWithWorkflow(t, workflowBody)
	first := remapTarget(t, f, strings.ReplaceAll(strings.Replace(workflowBody, "Delivery", "First", 1), "in_review", "in_progress"))
	second := remapTarget(t, f, strings.Replace(workflowBody, "Delivery", "Second", 1))
	card := projectCard(t, f, project, "in_review")
	forceRemapOrder(t, f, "SELECT pg_backend_pid() FROM projects WHERE workspace_id=$1 AND id=$2 FOR UPDATE", project, "FROM projects", func() {
		resp, body := f.projectFixture.request(t, "PUT", "/"+project+"/workflow", switchBody(first, `{"in_review":"in_progress"}`))
		projectFields(t, resp, body, 200)
	}, func() {
		resp, body := f.projectFixture.request(t, "PUT", "/"+project+"/workflow", switchBody(second, `{"in_progress":"done"}`))
		projectFields(t, resp, body, 200)
	})
	resp, body := f.projectFixture.request(t, "GET", "/"+project, "")
	issueField(t, projectFields(t, resp, body, 200), "workflow_id", fmt.Sprintf("%q", second))
	issueField(t, f.write(t, "GET", card, "", 200), "status_key", `"done"`)
}

func TestWorkflowRemapConcurrentEditAndCreate(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	project, workflow := f.projectWithWorkflow(t, workflowBody)
	card := projectCard(t, f, project, "in_review")
	update := strings.TrimSuffix(replacementWorkflowBody, "}") + `,"remap":{"in_review":"done"}}`
	forceRemapOrder(t, f, "SELECT pg_backend_pid() FROM issues WHERE workspace_id=$1 AND id=$2 FOR UPDATE", card[1:], "FROM issues", func() {
		resp, body := workflowRequest(t, f.client, f.server, f.ws, f.csrf, "PUT", "/"+workflow, update)
		projectFields(t, resp, body, 200)
	}, func() {
		resp, body := f.request(t, "POST", "", fmt.Sprintf(`{"title":"Later","project_id":%q,"status_key":"in_review"}`, project))
		assertStatusError(t, resp, body, 409, "status_not_in_workflow", "")
	})
	issueField(t, f.write(t, "GET", card, "", 200), "status_key", `"done"`)
}

func TestWorkflowRemapConcurrentBoardMoveBeforeSwitch(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	project, _ := f.projectWithWorkflow(t, workflowBody)
	target := remapTarget(t, f, replacementWorkflowBody)
	card := projectCard(t, f, project, "todo")
	forceRemapOrder(t, f, "SELECT pg_backend_pid() FROM issues WHERE workspace_id=$1 AND id=$2 FOR UPDATE", card[1:], "FROM issues", func() {
		resp, body := f.request(t, "POST", card+"/move", `{"status_key":"in_review"}`)
		issueField(t, projectFields(t, resp, body, 200), "status_key", `"in_review"`)
	}, func() {
		resp, body := f.projectFixture.request(t, "PUT", "/"+project+"/workflow", switchBody(target, `{"in_review":"done"}`))
		projectFields(t, resp, body, 200)
	})
	issueField(t, f.write(t, "GET", card, "", 200), "status_key", `"done"`)
}

func TestWorkflowRemapConcurrentCreateBeforeEdit(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	project, workflow := f.projectWithWorkflow(t, workflowBody)
	update := strings.TrimSuffix(replacementWorkflowBody, "}") + `,"remap":{"in_review":"done"}}`
	var card string
	forceRemapOrder(t, f, "SELECT pg_backend_pid() FROM issue_statuses WHERE workspace_id=$1 AND key=$2 FOR UPDATE", "in_review", "FROM issue_statuses", func() {
		card = projectCard(t, f, project, "in_review")
	}, func() {
		resp, body := workflowRequest(t, f.client, f.server, f.ws, f.csrf, "PUT", "/"+workflow, update)
		projectFields(t, resp, body, 200)
	})
	issueField(t, f.write(t, "GET", card, "", 200), "status_key", `"done"`)
}
