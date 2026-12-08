package handler_test

import (
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestIssueListMultiDimensionalFiltersAndCardMeta(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	owner := f.userID(t)
	ctx := t.Context()
	now := f.server.Clock.Now().UTC()
	today := now.Format(time.DateOnly)
	yesterday := now.AddDate(0, 0, -1).Format(time.DateOnly)
	inThreeDays := now.AddDate(0, 0, 3).Format(time.DateOnly)
	inTwentyDays := now.AddDate(0, 0, 20).Format(time.DateOnly)

	// Projects with different statuses.
	pActivePath, _ := f.projectFixture.create(t, `{"name":"ActiveProj","status":"in_progress"}`)
	pActiveID := strings.TrimPrefix(pActivePath, "/")
	pPlannedPath, _ := f.projectFixture.create(t, `{"name":"PlannedProj","status":"planned"}`)
	pPlannedID := strings.TrimPrefix(pPlannedPath, "/")

	// Labels.
	lblBugID, _ := f.createLabel(t, `{"name":"Bug","color":"#e11d48"}`)
	lblFeatID, _ := f.createLabel(t, `{"name":"Feat","color":"#2563eb"}`)

	// Agent for agent_status + assignee_type + active run metadata.
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "POST", "/api/agents", `{"name":"RunnerBot","max_concurrency":2}`)
	agentFields := projectFields(t, resp, body, 201)
	var agentID uuid.UUID
	if err := json.Unmarshal(agentFields["id"], &agentID); err != nil {
		t.Fatal(err)
	}

	// Issue 1: assigned to member, project ActiveProj, priority urgent, label Bug, due yesterday (overdue), parent of Issue 2.
	p1Path, p1Fields := f.create(t, `{"title":"Alpha overdue","priority":"urgent","project_id":"`+pActiveID+`","assignee":{"type":"member","id":"`+owner.String()+`"},"label_ids":["`+lblBugID+`"],"due_date":"`+yesterday+`"}`)
	p1ID := strings.TrimPrefix(p1Path, "/")
	_ = p1Fields

	// Issue 2: subtask of Issue 1, assigned to agent, project PlannedProj, priority high, label Feat, due today.
	p2Path, _ := f.create(t, `{"title":"Beta child running","priority":"high","project_id":"`+pPlannedID+`","parent_id":"`+p1ID+`","assignee":{"type":"agent","id":"`+agentID.String()+`"},"label_ids":["`+lblFeatID+`"],"due_date":"`+today+`"}`)
	p2ID := strings.TrimPrefix(p2Path, "/")

	// Issue 3: unassigned, no project, priority low, due in 3 days (week), blocked by Issue 1.
	p3Path, _ := f.create(t, `{"title":"Gamma blocked","priority":"low","due_date":"`+inThreeDays+`","depends_on":["ACM-1"]}`)
	p3ID := strings.TrimPrefix(p3Path, "/")

	// Issue 4: unassigned, priority medium, due in 20 days, duplicate of Issue 1, has linked open PR.
	p4Path, _ := f.create(t, `{"title":"Delta dup pr","priority":"medium","due_date":"`+inTwentyDays+`"}`)
	p4ID := strings.TrimPrefix(p4Path, "/")
	resp, body = f.request(t, "POST", "/"+p4ID+"/duplicate", `{"duplicate_of":"ACM-1"}`)
	if resp.StatusCode != 200 {
		t.Fatalf("duplicate = %d %s", resp.StatusCode, body)
	}
	resp, body = f.request(t, "POST", "/"+p4ID+"/pull-requests", `{"url":"https://github.com/acme/repo/pull/42","title":"Fix delta","state":"open"}`)
	if resp.StatusCode != 200 && resp.StatusCode != 201 {
		t.Fatalf("link pr = %d %s", resp.StatusCode, body)
	}

	// Issue 5: no due date, has failed run.
	p5Path, _ := f.create(t, `{"title":"Epsilon failed","priority":"none"}`)
	p5ID := strings.TrimPrefix(p5Path, "/")

	// Insert an active running run on Issue 2 and a failed run on Issue 5 directly in DB for deterministic testing.
	if _, err := f.server.Pool.Exec(ctx,
		`INSERT INTO runs (workspace_id, issue_id, agent_id, status, trigger_kind, triggered_by_type, triggered_by_id, created_at, updated_at)
		 VALUES ($1, $2, $3, 'running', 'assign', 'member', $6, $4, $4),
		        ($1, $5, $3, 'failed', 'assign', 'member', $6, $4, $4)`,
		f.ws, uuid.MustParse(p2ID), agentID, now, uuid.MustParse(p5ID), owner,
	); err != nil {
		t.Fatalf("insert runs: %v", err)
	}

	// Unsubscribe owner from Issue 3 so subscribed=true excludes Issue 3.
	resp, body = f.request(t, "POST", "/"+p3ID+"/subscribe", `{"subscribed":false}`)
	if resp.StatusCode != 200 {
		t.Fatalf("unsubscribe = %d %s", resp.StatusCode, body)
	}

	// Advance clock and update Issue 1 so it becomes unread for owner; mark Issue 2 as read.
	f.server.Clock.Advance(time.Minute)
	f.write(t, "PATCH", "/"+p1ID, `{"priority":"urgent","due_date":"`+yesterday+`"}`, 200)
	// Trigger an updated_at change on Issue 1 by changing title slightly.
	f.write(t, "PATCH", "/"+p1ID, `{"title":"Alpha overdue edited","revision":1}`, 200)
	resp, body = f.request(t, "POST", "/"+p2ID+"/read", `{}`)
	if resp.StatusCode != 200 {
		t.Fatalf("mark read = %d %s", resp.StatusCode, body)
	}

	for path, want := range map[string][]int{
		"?sort=number&assignee_type=member":                                     {1},
		"?sort=number&assignee_type=agent":                                      {2},
		"?sort=number&assignee_type=unassigned":                                 {3, 4, 5},
		"?sort=number&agent_status=running":                                     {2},
		"?sort=number&agent_status=waiting":                                     {3},
		"?sort=number&agent_status=failed":                                      {5},
		"?sort=number&agent_status=idle":                                        {1, 4},
		"?sort=number&subscribed=true":                                          {1, 2, 4, 5},
		"?sort=number&read_state=unread":                                        {1},
		"?sort=number&read_state=read":                                          {2, 3, 4, 5},
		"?sort=number&relation=blocking":                                        {1},
		"?sort=number&relation=blocked":                                         {3},
		"?sort=number&relation=has_subtasks":                                    {1},
		"?sort=number&relation=duplicate":                                       {4},
		"?sort=number&project_status=in_progress":                               {1},
		"?sort=number&project_status=planned":                                   {2},
		"?sort=number&due=overdue":                                              {1},
		"?sort=number&due=today":                                                {2},
		"?sort=number&due=week":                                                 {2, 3},
		"?sort=number&due=none":                                                 {5},
		"?sort=number&include_subtasks=false":                                   {1, 3, 4, 5},
		"?sort=number&priority=urgent&priority=high":                            {1, 2},
		"?sort=number&label_id=" + lblBugID + "&label_id=" + lblFeatID:          {1, 2},
		"?sort=number&project_id=" + pActiveID + "&project_id=" + pPlannedID:    {1, 2},
		"?sort=number&assignee=member:" + owner.String() + "&assignee=agent:" + agentID.String(): {1, 2},
		"?sort=number&filter_rules=" + url.QueryEscape(`{"op":"or","conditions":[{"field":"priority","op":"is","value":"urgent"},{"field":"relation","op":"is","value":"duplicate"}]}`): {1, 4},
		"?sort=number&filter_rules=" + url.QueryEscape(`{"op":"and","conditions":[{"field":"assignee_type","op":"is","value":"unassigned"},{"field":"priority","op":"is_not","value":"none"}]}`): {3, 4},
	} {
		t.Run(path, func(t *testing.T) {
			rows, _ := f.list(t, path)
			if got := issueNumbers(rows); !slices.Equal(got, want) {
				t.Errorf("numbers = %v, want %v", got, want)
			}
		})
	}

	// Verify card metadata enrichment on Issue 2 (active run) and Issue 4 (linked PR), and omission on Issue 1.
	rows, _ := f.list(t, "?sort=number")
	byNum := make(map[int]map[string]json.RawMessage, len(rows))
	for _, r := range rows {
		var n int
		_ = json.Unmarshal(r["number"], &n)
		byNum[n] = r
	}
	issueField(t, byNum[2], "active_run_status", `"running"`)
	issueField(t, byNum[2], "active_agent_name", `"RunnerBot"`)
	if _, exists := byNum[1]["active_run_status"]; exists {
		t.Errorf("expected active_run_status omitted on idle issue, got %s", byNum[1]["active_run_status"])
	}
	issueField(t, byNum[4], "pr_count", `1`)
	issueField(t, byNum[4], "pr_state", `"open"`)
	if _, exists := byNum[1]["pr_count"]; exists {
		t.Errorf("expected pr_count omitted on issue without PRs, got %s", byNum[1]["pr_count"])
	}

	// Validation errors return HTTP 400 validation with field.
	for _, tc := range []struct {
		query string
		field string
	}{
		{"?assignee_type=bogus", "assignee_type"},
		{"?agent_status=bogus", "agent_status"},
		{"?read_state=bogus", "read_state"},
		{"?subscribed=maybe", "subscribed"},
		{"?relation=bogus", "relation"},
		{"?project_status=bogus", "project_status"},
		{"?due=bogus", "due"},
		{"?include_subtasks=maybe", "include_subtasks"},
		{"?filter_rules=not-json", "filter_rules"},
		{"?filter_rules=" + url.QueryEscape(`{"op":"xor","conditions":[]}`), "filter_rules"},
		{"?filter_rules=" + url.QueryEscape(`{"op":"and","conditions":[{"field":"evil","op":"is","value":"1"}]}`), "filter_rules"},
	} {
		resp, body := f.request(t, "GET", tc.query, "")
		assertStatusError(t, resp, body, 400, "validation", tc.field)
	}
}
