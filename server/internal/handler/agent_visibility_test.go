package handler_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestAgentVisibilityAcrossMemberAndRunRequests(t *testing.T) {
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
