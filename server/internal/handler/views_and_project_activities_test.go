package handler_test

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestIssueViewsIncludeCountsAndExtendedDisplayFilters(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	owner := f.userID(t)

	// Create 2 urgent issues and 1 low issue.
	f.create(t, `{"title":"Urgent 1","priority":"urgent"}`)
	f.create(t, `{"title":"Urgent 2","priority":"urgent"}`)
	f.create(t, `{"title":"Low 1","priority":"low"}`)

	// Save a view with layout "table", extended display options, pinned=true, and filter_rules.
	id, created := f.createView(t, `{
		"name": "Urgent Table",
		"layout": "table",
		"shared": true,
		"filters": {
			"priority": "urgent",
			"group_by": "priority",
			"sort_by": "updated",
			"sort_dir": "desc",
			"include_subtasks": false,
			"card_properties": ["priority", "dueDate", "pr"],
			"pinned": true,
			"assignee_type": "unassigned",
			"due": "none",
			"status_keys": [],
			"hidden_columns": []
		}
	}`)
	_ = owner
	issueField(t, created, "layout", `"table"`)
	filters := viewFilters(t, created)
	issueField(t, filters, "group_by", `"priority"`)
	issueField(t, filters, "sort_by", `"updated"`)
	issueField(t, filters, "sort_dir", `"desc"`)
	issueField(t, filters, "include_subtasks", `false`)
	issueField(t, filters, "pinned", `true`)
	issueField(t, filters, "assignee_type", `"unassigned"`)
	issueField(t, filters, "due", `"none"`)

	// Without include_counts, issue_count is omitted.
	resp, body := f.viewRequest(t, "GET", "", "")
	rows := attachmentRows(t, projectFields(t, resp, body, 200)["views"])
	if len(rows) != 1 {
		t.Fatalf("views len = %d, want 1", len(rows))
	}
	if _, exists := rows[0]["issue_count"]; exists {
		t.Fatalf("expected issue_count omitted without include_counts=1, got %s", rows[0]["issue_count"])
	}

	// With include_counts=1, issue_count equals 2.
	resp, body = f.viewRequest(t, "GET", "?include_counts=1", "")
	rows = attachmentRows(t, projectFields(t, resp, body, 200)["views"])
	if len(rows) != 1 {
		t.Fatalf("views len = %d, want 1", len(rows))
	}
	issueField(t, rows[0], "issue_count", `2`)

	// Update pinned back to false and verify validation rejects bogus group_by.
	resp, body = f.viewRequest(t, "PATCH", "/"+id, `{"filters":{"group_by":"bogus"}}`)
	assertStatusError(t, resp, body, 400, "validation", "filters.group_by")
}

func TestIssueViewsReadCardDisplayPreferences(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	id, _ := f.createView(t, `{"name":"Metadata only","layout":"board","filters":{"card_properties":[],"card_updated_at":true}}`)
	resp, body := f.viewRequest(t, "GET", "/"+id, "")
	filters := viewFilters(t, projectFields(t, resp, body, 200))
	issueField(t, filters, "card_properties", `[]`)
	issueField(t, filters, "card_updated_at", `true`)
}

func TestProjectActivitiesEndpoint(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	projPath, _ := f.projectFixture.create(t, `{"name":"AlphaProj"}`)
	projID := strings.TrimPrefix(projPath, "/")
	otherProjPath, _ := f.projectFixture.create(t, `{"name":"OtherProj"}`)
	otherProjID := strings.TrimPrefix(otherProjPath, "/")

	issPath, _ := f.create(t, `{"title":"In Alpha","project_id":"`+projID+`"}`)
	f.write(t, "PATCH", issPath, `{"priority":"high"}`, 200)
	f.create(t, `{"title":"In Other","project_id":"`+otherProjID+`"}`)

	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "GET", "/api/projects/"+projID+"/activities", "")
	if resp.StatusCode != 200 {
		t.Fatalf("project activities = %d %s", resp.StatusCode, body)
	}
	var payload struct {
		Activities []struct {
			Action          string `json:"action"`
			IssueIdentifier string `json:"issue_identifier"`
			IssueTitle      string `json:"issue_title"`
		} `json:"activities"`
	}
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(payload.Activities) < 2 {
		t.Fatalf("expected >= 2 activities in AlphaProj, got %d (%s)", len(payload.Activities), body)
	}
	for _, a := range payload.Activities {
		if a.IssueTitle != "In Alpha" || a.IssueIdentifier != "ACM-1" {
			t.Errorf("unexpected activity from outside project: %+v", a)
		}
	}
}
