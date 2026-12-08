package handler_test

import (
	"strings"
	"testing"
	"time"
)

func TestNoOpUpdatesPreserveStoredResources(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	project, _ := f.projectFixture.create(t, `{"name":"Project"}`)
	resource := f.addResource(t, project, repositoryResource)
	workflow := remapTarget(t, f, workflowBody)
	projectPath := "/api/projects" + project
	resourcePath := projectPath + "/resources" + resource
	workflowPath := "/api/workflows/" + workflow
	status := realtimeRequest(t, f.projectFixture, "POST", "/api/statuses", `{"name":"QA","category":"started","color":"#ABCDEF"}`, 201)
	statusState := func(key string) string {
		t.Helper()
		var state string
		if err := f.server.Pool.QueryRow(t.Context(), "SELECT position || ':' || updated_at::text FROM issue_statuses WHERE workspace_id = $1 AND key = $2", f.ws, key).Scan(&state); err != nil {
			t.Fatal(err)
		}
		return state
	}
	qaBefore := statusState("qa")
	if _, err := f.server.Pool.Exec(t.Context(), "UPDATE issue_statuses SET position = 8 WHERE workspace_id = $1 AND key = 'todo'", f.ws); err != nil {
		t.Fatal(err)
	}
	todoBefore := statusState("todo")
	var defaultBefore time.Time
	if err := f.server.Pool.QueryRow(t.Context(), "SELECT updated_at FROM workflows WHERE workspace_id = $1 AND is_default", f.ws).Scan(&defaultBefore); err != nil {
		t.Fatal(err)
	}
	projectBefore := realtimeRequest(t, f.projectFixture, "GET", projectPath, "", 200)
	workflowBefore := realtimeRequest(t, f.projectFixture, "GET", workflowPath, "", 200)
	resourcesBefore := realtimeRequest(t, f.projectFixture, "GET", projectPath+"/resources", "", 200)
	conn := openRealtime(t, f.projectFixture)
	f.server.Clock.Advance(time.Second)
	for _, tc := range []struct{ method, path, input, want string }{
		{"PATCH", projectPath, `{}`, projectBefore},
		{"PATCH", projectPath, `{"name":" Project "}`, projectBefore},
		{"PATCH", "/api/statuses/qa", `{}`, status},
		{"PATCH", "/api/statuses/qa", `{"name":" QA ","color":"#abcdef"}`, status},
		{"PUT", workflowPath, workflowBody, workflowBefore},
	} {
		if got := realtimeRequest(t, f.projectFixture, tc.method, tc.path, tc.input, 200); got != tc.want {
			t.Errorf("%s %s = %s, want %s", tc.method, tc.path, got, tc.want)
		}
	}
	for _, patch := range []string{`{}`, `{"kind":"repository","position":0}`} {
		got := realtimeRequest(t, f.projectFixture, "PATCH", resourcePath, patch, 200)
		if !strings.Contains(resourcesBefore, got) {
			t.Errorf("resource = %s, want same as %s", got, resourcesBefore)
		}
	}
	realtimeRequest(t, f.projectFixture, "PATCH", "/api/statuses/todo", `{"name":"Todo"}`, 200)
	realtimeRequest(t, f.projectFixture, "PUT", "/api/statuses/order", `{"category":"unstarted","keys":["backlog","todo"]}`, 204)
	if got := statusState("qa"); got != qaBefore {
		t.Errorf("QA state = %s, want %s", got, qaBefore)
	}
	if got := statusState("todo"); got != todoBefore {
		t.Errorf("Todo state = %s, want %s", got, todoBefore)
	}
	var defaultAfter time.Time
	if err := f.server.Pool.QueryRow(t.Context(), "SELECT updated_at FROM workflows WHERE workspace_id = $1 AND is_default", f.ws).Scan(&defaultAfter); err != nil || !defaultAfter.Equal(defaultBefore) {
		t.Errorf("Default updated_at = %v, %v, want %v", defaultAfter, err, defaultBefore)
	}
	f.create(t, `{"title":"Sentinel"}`)
	expectRealtime(t, conn, f.ws, "issue:created", "activity:created")
}
