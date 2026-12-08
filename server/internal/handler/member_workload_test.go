package handler_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestMemberAndSquadWorkloadRespectViewerAccess(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	viewer, viewerID := f.member(t, f.ws, "workload-viewer@example.com", "member")
	guest, _ := f.member(t, f.ws, "workload-guest@example.com", "guest")
	var owner uuid.UUID
	if err := f.server.Pool.QueryRow(t.Context(), `SELECT created_by FROM agents WHERE workspace_id = $1 AND id = $2`, f.ws, f.bundle.Agent.ID).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	directory := collaborationFields(t, viewer, "GET", "/api/members?q=WORKLOAD-VIEWER%40&group=members", "", 200)
	matches := attachmentRows(t, directory["members"])
	if len(matches) != 1 || fieldID(t, matches[0]["user_id"]) != viewerID.String() {
		t.Fatalf("directory email search: %s", directory["members"])
	}
	directory = collaborationFields(t, viewer, "GET", "/api/members?q=WORKLOAD-GUEST&group=members", "", 200)
	issueField(t, directory, "members", "[]")
	bad, data := collaborationRequest(t, viewer, "GET", "/api/members?group=other", "")
	assertStatusError(t, bad, data, 400, "validation", "group")
	privateProject, _ := f.projectFixture.create(t, `{"name":"Restricted work","visibility":"private"}`)
	hiddenIssue, _ := f.create(t, fmt.Sprintf(`{"title":"Restricted assignment","status_key":"todo","project_id":%q,"assignee":{"type":"member","id":%q},"owner_id":%q}`, privateProject[1:], owner, owner))
	f.create(t, fmt.Sprintf(`{"title":"Owned planning","status_key":"backlog","owner_id":%q}`, owner))
	f.create(t, fmt.Sprintf(`{"title":"Finished work","status_key":"done","owner_id":%q}`, owner))
	for i := 1; i <= 4; i++ {
		f.create(t, fmt.Sprintf(`{"title":"Active item %d","status_key":"todo","assignee":{"type":"member","id":%q}}`, i, owner))
	}
	named := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Named collaborator","visibility":"members","shared_user_ids":[%q]}`, viewerID))
	private := createAgent(t, f.projectFixture, `{"name":"Private collaborator","visibility":"private"}`)
	idle := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Idle agent","runtime_id":%q}`, f.bundle.Run.RuntimeID))
	offline := createAgent(t, f.projectFixture, `{"name":"Offline agent"}`)
	if _, err := f.server.Pool.Exec(t.Context(), `UPDATE runtimes SET sharing_mode = 'private' WHERE workspace_id = $1 AND id = $2`, f.ws, f.bundle.Run.RuntimeID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.server.Pool.Exec(t.Context(), `INSERT INTO runs (workspace_id, issue_id, agent_id, runtime_id, status, trigger_kind, triggered_by_type, triggered_by_id, created_at, updated_at)
		SELECT workspace_id, $3, agent_id, runtime_id, 'running', trigger_kind, triggered_by_type, triggered_by_id, created_at, updated_at FROM runs WHERE workspace_id = $1 AND id = $2`, f.ws, f.bundle.Run.ID, hiddenIssue[1:]); err != nil {
		t.Fatal(err)
	}

	squad := collaborationFields(t, f.projectFixture, "POST", "/api/squads", fmt.Sprintf(`{"name":"Roster","mode":"direct_handoff","leader_agent_id":%q,"members":[{"member_type":"agent","member_id":%q,"role":"lead"},{"member_type":"agent","member_id":%q,"role":"review"},{"member_type":"agent","member_id":%q,"role":"edit"},{"member_type":"member","member_id":%q,"role":"planning"}]}`, f.bundle.Agent.ID, f.bundle.Agent.ID, idle, offline, owner), 201)
	squadID := fieldID(t, nestedFields(t, squad["squad"])["id"])
	resp, body := collaborationRequest(t, viewer, "GET", "/api/squads/"+squadID, "")
	if strings.Contains(body, "Restricted assignment") || strings.Contains(body, hiddenIssue[1:]) || strings.Contains(body, "Test machine") {
		t.Fatalf("roster disclosed private work or machine: %s", body)
	}
	rows := attachmentRows(t, nestedFields(t, projectFields(t, resp, body, 200)["squad"])["members"])
	if len(rows) != 4 {
		t.Fatalf("roster: %s", body)
	}
	for _, row := range rows {
		w := nestedFields(t, row["workload"])
		switch fieldID(t, row["member_id"]) {
		case f.bundle.Agent.ID.String():
			issueField(t, w, "online", "true")
			issueField(t, w, "active_run_count", "1")
			issueField(t, w, "issue_count", "1")
			issues := attachmentRows(t, w["issues"])
			if len(issues) != 1 || fieldID(t, issues[0]["id"]) != f.bundle.Issue.ID.String() {
				t.Fatalf("running visible issues: %s", w["issues"])
			}
		case owner.String():
			issueField(t, w, "issue_count", "4")
			if len(attachmentRows(t, w["issues"])) != 3 {
				t.Fatalf("human issue links: %s", w["issues"])
			}
		case idle:
			issueField(t, w, "online", "true")
			issueField(t, w, "active_run_count", "0")
		case offline:
			issueField(t, w, "online", "false")
		}
	}
	path := "/api/members/" + owner.String() + "/overview"
	resp, body = collaborationRequest(t, viewer, "GET", path, "")
	overview := projectFields(t, resp, body, 200)
	issueField(t, nestedFields(t, overview["member"]), "user_id", jsonString(owner.String()))
	if !strings.Contains(body, named) || !strings.Contains(body, "Owned planning") || !strings.Contains(body, "Active item 1") || strings.Contains(body, private) || strings.Contains(body, hiddenIssue[1:]) || strings.Contains(body, "Finished work") {
		t.Fatalf("member workload for colleague: %s", body)
	}
	resp, body = collaborationRequest(t, f.projectFixture, "GET", path, "")
	if resp.StatusCode != 200 || !strings.Contains(body, private) || !strings.Contains(body, hiddenIssue[1:]) {
		t.Fatalf("member workload for owner: %d %s", resp.StatusCode, body)
	}
	resp, body = collaborationRequest(t, guest, "GET", path, "")
	assertStatusError(t, resp, body, 403, "forbidden", "")
	resp, body = f.runRequest(t, "GET", path, "")
	if resp.StatusCode != 403 {
		t.Fatalf("run can read member workload: %d %s", resp.StatusCode, body)
	}
}
