package handler_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestAgentVisibilityAcrossMemberAndRunRequests(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	admin, _ := f.member(t, f.ws, "visibility-admin@example.com", "admin")
	member, _ := f.member(t, f.ws, "visibility-member@example.com", "member")
	hidden := createAgent(t, admin, `{"name":"Private collaborator","visibility":"private"}`)
	own := createAgent(t, f.projectFixture, `{"name":"My private collaborator","visibility":"private"}`)

	read := func(who projectFixture, method, path, input string) (int, string) {
		t.Helper()
		resp, body := workspaceResourceRequest(t, who.client, who.server, who.ws, who.csrf, method, path, input)
		return resp.StatusCode, body
	}
	for _, who := range []projectFixture{f.projectFixture, member} {
		for _, path := range []string{"/api/agents?include_archived=true", "/api/agents/workload"} {
			status, body := read(who, "GET", path, "")
			if status != 200 || strings.Contains(body, hidden) {
				t.Fatalf("%s exposed another member's agent: %d %s", path, status, body)
			}
		}
		for _, suffix := range []string{"", "/skills", "/private-mcp-servers"} {
			status, body := read(who, "GET", "/api/agents/"+hidden+suffix, "")
			if status != 404 {
				t.Fatalf("private agent GET %s = %d %s", suffix, status, body)
			}
		}
	}
	for _, tc := range []struct {
		method, path, data, field string
		status                    int
	}{
		{"PATCH", "/api/agents/" + hidden, `{"description":"Unauthorized edit"}`, "", 404},
		{"POST", "/api/agents/" + hidden + "/archive", "", "", 404},
		{"POST", "/api/chats", fmt.Sprintf(`{"agent_id":%q}`, hidden), "agent_id", 400},
		{"POST", "/api/chats", fmt.Sprintf(`{"agent_id":%q,"visibility":"workspace"}`, own), "visibility", 400},
		{"POST", "/api/issues", fmt.Sprintf(`{"title":"Invalid assignment","status_key":"backlog","assignee":{"type":"agent","id":%q}}`, hidden), "assignee", 400},
		{"PATCH", f.issuePath, fmt.Sprintf(`{"assignee":{"type":"agent","id":%q}}`, hidden), "assignee", 400},
		{"POST", "/api/agents", `{"name":"Invalid","visibility":"public"}`, "visibility", 400},
		{"POST", "/api/agents", `{"name":"Null visibility","visibility":null}`, "visibility", 400},
	} {
		resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, tc.method, tc.path, tc.data)
		code := "validation"
		if tc.status == 404 {
			code = "not_found"
		}
		assertStatusError(t, resp, body, tc.status, code, tc.field)
	}
	ownChat := collaborationFields(t, f.projectFixture, "POST", "/api/chats", fmt.Sprintf(`{"agent_id":%q}`, own), 201)
	chatID := fieldID(t, nestedFields(t, ownChat["chat"])["id"])
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "PATCH", "/api/chats/"+chatID, `{"visibility":"workspace"}`)
	assertStatusError(t, resp, body, 400, "validation", "visibility")
	f.create(t, fmt.Sprintf(`{"title":"Allowed assignment","status_key":"backlog","assignee":{"type":"agent","id":%q}}`, own))

	resp, body = f.runRequest(t, "GET", "/api/agents", "")
	roster := agentListByID(t, resp, body)
	if roster[own] == nil || roster[hidden] != nil {
		t.Fatalf("unexpected agent visibility on the owner's run: %s", body)
	}
	resp, body = f.runRequest(t, "GET", "/api/agents/"+hidden, "")
	assertStatusError(t, resp, body, 404, "not_found", "")
	mention, _ := json.Marshal(map[string]string{"body": "[Private collaborator](mention://agent/" + hidden + ")"})
	preview := collaborationFields(t, f.projectFixture, "POST", f.issuePath+"/comments/preview", string(mention), 200)
	if strings.Contains(string(preview["recipients"]), hidden) {
		t.Fatalf("preview mentions private agent: %s", preview["recipients"])
	}
	resp, body = f.runRequest(t, "POST", f.issuePath+"/comments", string(mention))
	issueField(t, projectFields(t, resp, body, 201), "triggered_runs", "[]")

	resp, body = agentRequest(t, admin, "PATCH", "/"+hidden, `{"description":"Owned update"}`)
	issueField(t, projectFields(t, resp, body, 200), "visibility", `"private"`)

	for id, row := range roster {
		if string(row["is_chief_of_staff"]) == "true" {
			resp, body = agentRequest(t, f.projectFixture, "PATCH", "/"+id, `{"visibility":"private"}`)
			assertStatusError(t, resp, body, 400, "validation", "visibility")
			break
		}
	}
	public := createAgent(t, f.projectFixture, `{"name":"Shared collaborator"}`)
	collaborationFields(t, member, "POST", "/api/chats", fmt.Sprintf(`{"agent_id":%q,"visibility":"workspace"}`, public), 201)
	resp, body = agentRequest(t, f.projectFixture, "PATCH", "/"+public, `{"visibility":"private"}`)
	assertStatusError(t, resp, body, 400, "validation", "visibility")
}

func TestNamedAgentGrantsAndRevocation(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	admin, _ := f.member(t, f.ws, "grant-admin@example.com", "admin")
	listed, listedID := f.member(t, f.ws, "grant-member@example.com", "member")
	other, otherID := f.member(t, f.ws, "grant-other@example.com", "member")
	guest, guestID := f.member(t, f.ws, "grant-guest@example.com", "guest")
	agent := createAgent(t, admin, `{"name":"Review assistant"}`)
	resp, body := agentRequest(t, listed, "PATCH", "/"+agent, `{"description":"Change workspace agent"}`)
	assertStatusError(t, resp, body, 403, "forbidden", "")
	pin := fmt.Sprintf(`{"agent_id":%q}`, agent)
	for _, who := range []projectFixture{admin, listed, other, f.projectFixture} {
		collaborationFields(t, who, "POST", "/api/chat/pinned-agents", pin, 201)
	}
	grants := fmt.Sprintf(`{"visibility":"members","shared_user_ids":[%q]}`, listedID)
	resp, body = agentRequest(t, admin, "PATCH", "/"+agent, grants)
	projectFields(t, resp, body, 200)
	for _, who := range []projectFixture{admin, f.projectFixture, listed} {
		fields := collaborationFields(t, who, "GET", "/api/agents/"+agent, "", 200)
		_, hasList := fields["shared_user_ids"]
		if hasList != (who.client != listed.client) {
			t.Fatalf("unexpected grant list disclosure: %s", fields["shared_user_ids"])
		}
		collaborationFields(t, who, "POST", "/api/chats", pin, 201)
		pins := collaborationFields(t, who, "GET", "/api/chat/pinned-agents", "", 200)
		raw, err := json.Marshal(pins)
		if err != nil || !strings.Contains(string(raw), agent) {
			t.Fatalf("lost authorized pin: %s", raw)
		}
	}
	resp, body = agentRequest(t, other, "GET", "/"+agent, "")
	assertStatusError(t, resp, body, 404, "not_found", "")
	resp, body = collaborationRequest(t, other, "POST", "/api/chats", pin)
	assertStatusError(t, resp, body, 400, "validation", "agent_id")
	resp, body = collaborationRequest(t, other, "GET", "/api/chat/pinned-agents", "")
	if resp.StatusCode != 200 || strings.Contains(body, agent) {
		t.Fatalf("revoked pin: %d %s", resp.StatusCode, body)
	}
	resp, body = agentRequest(t, admin, "PATCH", "/"+agent, fmt.Sprintf(`{"shared_user_ids":[%q]}`, guestID))
	assertStatusError(t, resp, body, 400, "validation", "shared_user_ids")

	for _, tc := range []struct {
		who    projectFixture
		status int
	}{{listed, 201}, {other, 400}} {
		resp, body := collaborationRequest(t, tc.who, "POST", "/api/issues", fmt.Sprintf(`{"title":"Named assignment","status_key":"backlog","assignee":{"type":"agent","id":%q}}`, agent))
		if resp.StatusCode != tc.status {
			t.Fatalf("named assignment: %d %s", resp.StatusCode, body)
		}
	}
	quick := collaborationFields(t, listed, "POST", "/api/quick-actions", fmt.Sprintf(`{"name":"Personal review","prompt":"Please review","visibility":"private","target_agent_id":%q}`, agent), 201)
	resp, body = collaborationRequest(t, admin, "POST", "/api/quick-actions", fmt.Sprintf(`{"name":"Team review","prompt":"Please review","visibility":"workspace","target_agent_id":%q}`, agent))
	assertStatusError(t, resp, body, 400, "validation", "target_agent_id")
	resp, body = agentRequest(t, listed, "PATCH", "/"+agent, `{"shared_user_ids":[]}`)
	assertStatusError(t, resp, body, 403, "forbidden", "")

	setRunInitiator := func(id string) {
		t.Helper()
		if _, err := f.server.Pool.Exec(t.Context(), `UPDATE runs SET triggered_by_type = 'member', triggered_by_id = $3, origin_user_id = $3 WHERE workspace_id = $1 AND id = $2`, f.ws, f.bundle.Run.ID, id); err != nil {
			t.Fatal(err)
		}
	}
	setRunInitiator(otherID.String())
	resp, body = f.runRequest(t, "GET", "/api/agents/"+agent, "")
	assertStatusError(t, resp, body, 404, "not_found", "")
	setRunInitiator(listedID.String())
	resp, body = f.runRequest(t, "GET", "/api/agents/"+agent, "")
	if resp.StatusCode != 200 || strings.Contains(body, "shared_user_ids") {
		t.Fatalf("named run read: %d %s", resp.StatusCode, body)
	}
	mention := fmt.Sprintf(`{"body":"[Review assistant](mention://agent/%s) please review"}`, agent)
	resp, body = f.runRequest(t, "POST", f.issuePath+"/comments", mention)
	fields := projectFields(t, resp, body, 201)
	if len(attachmentRows(t, fields["triggered_runs"])) != 1 {
		t.Fatalf("named agent run mention: %s", body)
	}
	var triggerType, triggerID, origin string
	if err := f.server.Pool.QueryRow(t.Context(), `SELECT triggered_by_type, triggered_by_id, origin_user_id FROM runs WHERE workspace_id = $1 AND agent_id = $2 AND issue_id = $3`, f.ws, agent, f.bundle.Issue.ID).Scan(&triggerType, &triggerID, &origin); err != nil ||
		triggerType != "agent" || triggerID != f.bundle.Run.AgentID.String() || origin != listedID.String() {
		t.Fatalf("delegated run: trigger %s %s, origin %s, %v", triggerType, triggerID, origin, err)
	}

	chat := collaborationFields(t, listed, "POST", "/api/chats", pin, 201)
	chatID := fieldID(t, nestedFields(t, chat["chat"])["id"])
	collaborationFields(t, admin, "PATCH", "/api/agents/"+agent, `{"shared_user_ids":[]}`, 200)
	resp, body = agentRequest(t, listed, "GET", "/"+agent, "")
	assertStatusError(t, resp, body, 404, "not_found", "")
	resp, body = collaborationRequest(t, listed, "POST", "/api/chats/"+chatID+"/messages", `{"body":"Continue"}`)
	if resp.StatusCode < 400 {
		t.Fatalf("revoked chat send: %s", body)
	}
	resp, body = collaborationRequest(t, listed, "POST", f.issuePath+"/quick-actions/"+fieldID(t, quick["id"])+"/run", "")
	assertStatusError(t, resp, body, 400, "validation", "target_agent_id")
	resp, body = f.runRequest(t, "GET", "/api/agents/"+agent, "")
	assertStatusError(t, resp, body, 404, "not_found", "")
	resp, body = collaborationRequest(t, guest, "POST", "/api/chats", pin)
	assertStatusError(t, resp, body, 403, "guest_agent_forbidden", "")
	public := createAgent(t, admin, `{"name":"Bound assistant"}`)
	collaborationFields(t, admin, "POST", "/api/squads", squadRequestBody("Shared squad", public), 201)
	resp, body = agentRequest(t, admin, "PATCH", "/"+public, grants)
	assertStatusError(t, resp, body, 400, "validation", "visibility")
	collaborationFields(t, admin, "PATCH", "/api/agents/"+agent, grants, 200)
	resp, body = collaborationRequest(t, f.projectFixture, "DELETE", "/api/members/"+listedID.String(), "")
	if resp.StatusCode != 204 {
		t.Fatalf("member departure: %d %s", resp.StatusCode, body)
	}
	fields = collaborationFields(t, admin, "GET", "/api/agents/"+agent, "", 200)
	issueField(t, fields, "shared_user_ids", "[]")
}

func TestNamedAgentDiscussionAndHeldStartUseCurrentGrant(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	creator, creatorID := f.member(t, f.ws, "named-creator@example.com", "admin")
	recipient, recipientID := f.member(t, f.ws, "named-recipient@example.com", "member")
	other, _ := f.member(t, f.ws, "named-colleague@example.com", "member")
	agent := createAgent(t, creator, fmt.Sprintf(`{"name":"Shared editor","visibility":"members","shared_user_ids":[%q],"runtime_id":%q}`, recipientID, f.bundle.Run.RuntimeID))
	collaborationFields(t, f.projectFixture, "PATCH", "/api/members/"+creatorID.String(), `{"role":"member"}`, 200)
	doc := collaborationFields(t, f.projectFixture, "POST", "/api/docs", `{"title":"Outline"}`, 201)
	path := "/api/docs/" + fieldID(t, doc["id"]) + "/comments"
	mention := fmt.Sprintf(`{"body":"[@Editor](mention://agent/%s) review the outline"}`, agent)
	allowed := collaborationFields(t, recipient, "POST", path, mention, 201)
	fieldID(t, allowed["run_id"])
	denied := collaborationFields(t, other, "POST", path, mention, 201)
	if len(denied["run_id"]) != 0 && string(denied["run_id"]) != "null" {
		t.Fatalf("document discussion started for an unlisted member: %s", denied["run_id"])
	}

	blocker, _ := f.create(t, `{"title":"Prerequisite","status_key":"todo"}`)
	createHeld := func() string {
		t.Helper()
		issue := collaborationFields(t, recipient, "POST", "/api/issues", fmt.Sprintf(`{"title":"Wait for prerequisite","status_key":"todo","depends_on":[%q],"assignee":{"type":"agent","id":%q}}`, blocker[1:], agent), 201)
		id := fieldID(t, issue["id"])
		var userID string
		if err := f.server.Pool.QueryRow(t.Context(), `SELECT dependency_start_user_id FROM issues WHERE workspace_id = $1 AND id = $2 AND dependency_start_held`, f.ws, id).Scan(&userID); err != nil || userID != recipientID.String() {
			t.Fatalf("held start initiator: %q %v", userID, err)
		}
		return id
	}
	held := createHeld()
	collaborationFields(t, other, "PATCH", "/api/issues"+blocker, `{"status_key":"done"}`, 200)
	var who string
	if err := f.server.Pool.QueryRow(t.Context(), `SELECT triggered_by_id FROM runs WHERE workspace_id = $1 AND issue_id = $2 AND trigger_kind = 'dependency' AND triggered_by_type = 'member'`, f.ws, held).Scan(&who); err != nil || who != recipientID.String() {
		t.Fatalf("released start initiator: %q %v", who, err)
	}
	collaborationFields(t, f.projectFixture, "PATCH", "/api/issues"+blocker, `{"status_key":"todo"}`, 200)
	revoked := createHeld()
	collaborationFields(t, creator, "PATCH", "/api/agents/"+agent, `{"shared_user_ids":[]}`, 200)
	collaborationFields(t, f.projectFixture, "PATCH", "/api/issues"+blocker, `{"status_key":"done"}`, 200)
	var deferred bool
	var count int
	if err := f.server.Pool.QueryRow(t.Context(), `SELECT i.start_deferred, (SELECT count(*) FROM runs r WHERE r.workspace_id = i.workspace_id AND r.issue_id = i.id) FROM issues i WHERE i.workspace_id = $1 AND i.id = $2`, f.ws, revoked).Scan(&deferred, &count); err != nil || !deferred || count != 0 {
		t.Fatalf("revoked start: deferred %v, runs %d, %v", deferred, count, err)
	}
	collaborationFields(t, creator, "POST", "/api/issues/"+revoked+"/start", "", 200)
}

func TestNamedAgentRevocationFencesQueuedAndActiveRuns(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	member, userID := f.member(t, f.ws, "dispatch-member@example.com", "member")
	agent := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Named worker","visibility":"members","shared_user_ids":[%q],"runtime_id":%q}`, userID, f.bundle.Run.RuntimeID))
	for _, title := range []string{"First task", "Next task"} {
		collaborationFields(t, member, "POST", "/api/issues", fmt.Sprintf(`{"title":%q,"status_key":"todo","assignee":{"type":"agent","id":%q}}`, title, agent), 201)
	}
	active := f.claim(t)
	resp, body := f.bearer(t, active.RunToken, "GET", "/api/agents/"+agent, "")
	if resp.StatusCode != 200 {
		t.Fatalf("active authorized run: %d %s", resp.StatusCode, body)
	}
	collaborationFields(t, f.projectFixture, "PATCH", "/api/agents/"+agent, `{"shared_user_ids":[]}`, 200)
	resp, body = f.bearer(t, active.RunToken, "GET", "/api/agents/"+agent, "")
	if resp.StatusCode != 401 {
		t.Fatalf("revoked active run: %d %s", resp.StatusCode, body)
	}
	if _, err := f.server.Pool.Exec(t.Context(), `UPDATE runs SET status = 'completed' WHERE workspace_id = $1 AND id = $2`, f.ws, f.bundle.Run.ID); err != nil {
		t.Fatal(err)
	}
	resp, body = f.bearer(t, f.pat, "POST", "/api/daemon/runs/claim", fmt.Sprintf(`{"runtime_id":%q,"generation":%d}`, f.bundle.Run.RuntimeID, f.bundle.Run.Generation), f.ws.String())
	if resp.StatusCode != 204 {
		t.Fatalf("revoked queued run delivery: %d %s", resp.StatusCode, body)
	}
	var failure string
	if err := f.server.Pool.QueryRow(t.Context(), `SELECT failure_message FROM runs WHERE workspace_id = $1 AND agent_id = $2 AND id <> $3 AND status = 'failed'`, f.ws, agent, active.Run.ID).Scan(&failure); err != nil || failure != "agent_access_revoked" {
		t.Fatalf("undelivered run: %q %v", failure, err)
	}
}

func TestNamedAgentVisibilityTransitionsWithPersonalWork(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	listed, listedID := f.member(t, f.ws, "personal-target@example.com", "member")
	agent := createAgent(t, f.projectFixture, `{"name":"Personal reviewer","visibility":"private"}`)
	issue, _ := f.create(t, fmt.Sprintf(`{"title":"Review","status_key":"todo","assignee":{"type":"agent","id":%q}}`, agent))
	grants := fmt.Sprintf(`{"visibility":"members","shared_user_ids":[%q]}`, listedID)
	collaborationFields(t, f.projectFixture, "PATCH", "/api/agents/"+agent, grants, 200)
	action := collaborationFields(t, listed, "POST", "/api/quick-actions", fmt.Sprintf(`{"name":"My review","prompt":"Review this","visibility":"private","target_agent_id":%q}`, agent), 201)
	resp, body := agentRequest(t, f.projectFixture, "PATCH", "/"+agent, `{"visibility":"private"}`)
	assertStatusError(t, resp, body, 400, "validation", "visibility")
	f.write(t, "PATCH", issue, `{"status_key":"cancelled"}`, 200)
	collaborationFields(t, f.projectFixture, "PATCH", "/api/agents/"+agent, `{"visibility":"private"}`, 200)
	resp, body = collaborationRequest(t, listed, "POST", "/api/issues"+issue+"/quick-actions/"+fieldID(t, action["id"])+"/run", "")
	assertStatusError(t, resp, body, 400, "validation", "target_agent_id")
	var count int
	if err := f.server.Pool.QueryRow(t.Context(), `SELECT count(*) FROM agent_shared_members WHERE workspace_id = $1 AND agent_id = $2`, f.ws, agent).Scan(&count); err != nil || count != 0 {
		t.Fatalf("remaining grants: %d, %v", count, err)
	}
}
