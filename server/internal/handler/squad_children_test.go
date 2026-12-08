package handler_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"baton/server/pkg/protocol"
)

// The agent-facing routes (baton CLI and MCP) let a parent's run manage its sub-issues and nothing more.
func TestParentRunManagesSubIssuesOverHTTP(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	rtID, rtGen := f.bundle.Run.RuntimeID, f.bundle.Run.Generation
	leaderID := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"SquadLeader","runtime_id":%q}`, rtID))
	workerAID := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"WorkerA","runtime_id":%q}`, rtID))
	workerBID := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"WorkerB","runtime_id":%q}`, rtID))
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "POST", "/api/squads", fmt.Sprintf(
		`{"name":"CoreSquad","mode":"leader_dispatch","leader_agent_id":%q,"members":[{"member_type":"agent","member_id":%q},{"member_type":"agent","member_id":%q}]}`,
		leaderID, workerAID, workerBID,
	))
	var squad struct {
		Squad struct {
			ID string `json:"id"`
		} `json:"squad"`
	}
	if resp.StatusCode != 201 || json.Unmarshal([]byte(body), &squad) != nil {
		t.Fatalf("create squad = %d %s", resp.StatusCode, body)
	}
	if _, err := f.server.Pool.Exec(t.Context(), "UPDATE runtimes SET max_concurrency = 10 WHERE workspace_id = $1 AND id = $2", f.ws, rtID); err != nil {
		t.Fatal(err)
	}
	parentPath, parentRow := f.create(t, fmt.Sprintf(`{"title":"Parent","assignee":{"type":"squad","id":%q}}`, squad.Squad.ID))
	parentID := strings.Trim(string(parentRow["id"]), `"`)
	claimNext := func() protocol.RunExecutionBundle {
		t.Helper()
		claimBody, _ := json.Marshal(protocol.ClaimRequest{RuntimeID: rtID, Generation: rtGen})
		resp, body := f.bearer(t, f.pat, "POST", "/api/daemon/runs/claim", string(claimBody), f.ws.String())
		var b protocol.RunExecutionBundle
		if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &b) != nil || b.RunToken == "" {
			t.Fatalf("claim run = %d %s", resp.StatusCode, body)
		}
		return b
	}
	leader := claimNext()
	if leader.Run.AgentID.String() != leaderID || leader.Run.IssueID.String() != parentID {
		t.Fatalf("unexpected leader run: %+v", leader.Run)
	}
	createChild := func(title, assignee string) string {
		t.Helper()
		resp, body := f.bearer(t, leader.RunToken, "POST", "/api/issues", fmt.Sprintf(`{"title":%q,"parent_id":%q,"assignee":{"type":"agent","id":%q}}`, title, parentID, assignee))
		return strings.Trim(string(projectFields(t, resp, body, 201)["id"]), `"`)
	}
	subA := createChild("Sub A", workerAID)
	subB := createChild("Sub B", workerBID)
	workerA := claimNext()
	if workerA.Run.IssueID.String() != subA {
		workerA = claimNext()
	}
	if workerA.Run.IssueID.String() != subA {
		t.Fatalf("no run claimed for Sub A")
	}

	grandchild, _ := f.create(t, fmt.Sprintf(`{"title":"Human-created grandchild","parent_id":%q,"assignee":{"type":"agent","id":%q}}`, subA, workerAID))
	for _, op := range []struct{ method, suffix, body string }{
		{"POST", "/comments", `{"body":"Please review"}`},
		{"PATCH", "", fmt.Sprintf(`{"assignee":{"type":"agent","id":%q}}`, workerBID)},
		{"POST", "/move", `{"status_key":"cancelled"}`},
	} {
		resp, body := f.bearer(t, workerA.RunToken, op.method, "/api/issues"+grandchild+op.suffix, op.body)
		if resp.StatusCode != 403 {
			t.Errorf("non-leader %s %s = %d %s, want 403", op.method, op.suffix, resp.StatusCode, body)
		}
	}

	// The parent's run may comment on, reassign and cancel its sub-issues.
	resp, body = f.bearer(t, leader.RunToken, "POST", "/api/issues/"+subA+"/comments", `{"body":"Your run failed twice; please try again."}`)
	if resp.StatusCode != 201 {
		t.Fatalf("comment on sub-issue = %d %s", resp.StatusCode, body)
	}
	resp, body = f.bearer(t, leader.RunToken, "PATCH", "/api/issues/"+subA, fmt.Sprintf(`{"assignee":{"type":"agent","id":%q}}`, workerBID))
	issueField(t, projectFields(t, resp, body, 200), "assignee", fmt.Sprintf(`{"type":"agent","id":%q}`, workerBID))

	// Nothing else: other fields, other statuses, its own issue.
	for _, denied := range []struct{ method, path, body string }{
		{"PATCH", "/api/issues/" + subA, `{"title":"Renamed"}`},
		{"PATCH", "/api/issues/" + subA, fmt.Sprintf(`{"title":"Renamed","assignee":{"type":"agent","id":%q}}`, workerAID)},
		{"PATCH", "/api/issues/" + subA, `{"status_key":"cancelled"}`},
		{"PATCH", "/api/issues" + parentPath, fmt.Sprintf(`{"assignee":{"type":"agent","id":%q}}`, workerAID)},
		{"POST", "/api/issues/" + subA + "/move", `{"status_key":"done"}`},
		{"POST", "/api/issues/" + subA + "/move", `{"status_key":"in_review"}`},
	} {
		resp, body := f.bearer(t, leader.RunToken, denied.method, denied.path, denied.body)
		if resp.StatusCode != 403 {
			t.Fatalf("leader %s %s %s = %d %s, want 403", denied.method, denied.path, denied.body, resp.StatusCode, body)
		}
	}
	// A sub-issue's run cannot manage its sibling or its parent.
	for _, denied := range []struct{ method, path, body string }{
		{"POST", "/api/issues/" + subB + "/comments", `{"body":"hello"}`},
		{"PATCH", "/api/issues/" + subB, fmt.Sprintf(`{"assignee":{"type":"agent","id":%q}}`, workerAID)},
		{"POST", "/api/issues/" + subB + "/move", `{"status_key":"cancelled"}`},
		{"PATCH", "/api/issues" + parentPath, fmt.Sprintf(`{"assignee":{"type":"agent","id":%q}}`, workerAID)},
		{"POST", "/api/issues" + parentPath + "/move", `{"status_key":"cancelled"}`},
	} {
		resp, body := f.bearer(t, workerA.RunToken, denied.method, denied.path, denied.body)
		if resp.StatusCode != 403 {
			t.Fatalf("sub-issue run %s %s %s = %d %s, want 403", denied.method, denied.path, denied.body, resp.StatusCode, body)
		}
	}

	for _, sub := range []string{subA, subB} {
		resp, body = f.bearer(t, leader.RunToken, "POST", "/api/issues/"+sub+"/move", `{"status_key":"cancelled"}`)
		issueField(t, projectFields(t, resp, body, 200), "status_key", `"cancelled"`)
	}
	var activeStatus string
	if err := f.server.Pool.QueryRow(t.Context(), "SELECT status FROM runs WHERE workspace_id=$1 AND id=$2", f.ws, workerA.Run.ID).Scan(&activeStatus); err != nil || activeStatus != "claimed" {
		t.Fatalf("claimed child run after reassignment and cancellation = %q, %v", activeStatus, err)
	}

	var wakeups int
	if err := f.server.Pool.QueryRow(t.Context(),
		"SELECT count(*) FROM runs WHERE workspace_id = $1 AND issue_id = $2 AND agent_id = $3 AND trigger_kind = 'children_completed'",
		f.ws, parentID, leaderID).Scan(&wakeups); err != nil || wakeups != 1 {
		t.Fatalf("children_completed runs after cancelling every sub-issue = %d, %v", wakeups, err)
	}
}
