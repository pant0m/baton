package handler_test

import (
	"net/http"
	"testing"
)

// The baton CLI upgrades independently of the server, so a newer CLI may send
// fields an older server does not know yet. The routes it writes to must ignore
// them; browser-only management routes keep rejecting unknown fields.
func TestCLIWriteRoutesTolerateUnknownFields(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	created := f.write(t, "POST", "", `{"title":"From a newer CLI","added_by_newer_cli":{"x":1}}`, http.StatusCreated)
	issueField(t, created, "title", `"From a newer CLI"`)
	path, _ := f.create(t, `{"title":"Target"}`)

	updated := f.write(t, "PATCH", path, `{"title":"Renamed","added_by_newer_cli":true}`, http.StatusOK)
	issueField(t, updated, "title", `"Renamed"`)
	f.write(t, "POST", path+"/move", `{"status_key":"in_progress","added_by_newer_cli":"x"}`, http.StatusOK)
	comment := f.createComment(t, path+"/comments", `{"body":"Hello","added_by_newer_cli":[1,2]}`)
	issueField(t, comment, "body", `"Hello"`)

	for _, route := range []struct{ method, path, body string }{
		{"POST", "/api/labels", `{"name":"bug","color":"#ff0000","added_by_newer_cli":true}`},
		{"POST", "/api/projects", `{"name":"Strict","added_by_newer_cli":true}`},
		{"POST", "/api/issue-views", `{"name":"Strict","added_by_newer_cli":true}`},
		{"PATCH", "/api/workspace", `{"name":"Strict","added_by_newer_cli":true}`},
	} {
		resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, route.method, route.path, route.body)
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s %s with an unknown field = %d %s, want 400", route.method, route.path, resp.StatusCode, body)
		}
	}
}
