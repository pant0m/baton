package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func collaborationRequest(t *testing.T, f projectFixture, method, path, input string) (*http.Response, string) {
	t.Helper()
	return workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, method, path, input)
}

func collaborationFields(t *testing.T, f projectFixture, method, path, input string, status int) map[string]json.RawMessage {
	t.Helper()
	resp, body := collaborationRequest(t, f, method, path, input)
	return projectFields(t, resp, body, status)
}

func nestedFields(t *testing.T, raw json.RawMessage) map[string]json.RawMessage {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		t.Fatalf("expected JSON object, got %s (%v)", raw, err)
	}
	return fields
}

func fieldID(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var id uuid.UUID
	if err := json.Unmarshal(raw, &id); err != nil || id == uuid.Nil {
		t.Fatalf("expected UUID, got %s (%v)", raw, err)
	}
	return id.String()
}

func squadRequestBody(name, leader string) string {
	return fmt.Sprintf(`{"name":%q,"mode":"leader_dispatch","leader_agent_id":%q,"members":[{"member_type":"agent","member_id":%q,"role":"lead"}]}`, name, leader, leader)
}

func TestSquadHTTPRoutes(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	member, _ := f.member(t, f.ws, "squad-member@example.com", "member")
	leader := createAgent(t, f.projectFixture, `{"name":"Squad lead"}`)
	path := "/api/squads"
	payload := squadRequestBody("Team", leader)
	issueField(t, collaborationFields(t, member, "GET", path, "", 200), "squads", "[]")

	resp, body := collaborationRequest(t, member, "POST", path, payload)
	assertStatusError(t, resp, body, 403, "forbidden", "")
	resp, body = collaborationRequest(t, f.projectFixture, "POST", path, `{}`)
	assertStatusError(t, resp, body, 400, "validation", "name")
	resp, body = collaborationRequest(t, member, "GET", path+"/"+uuid.NewString(), "")
	assertStatusError(t, resp, body, 404, "not_found", "")

	socket := openRealtime(t, member)
	created := collaborationFields(t, f.projectFixture, "POST", path, payload, 201)
	squad := nestedFields(t, created["squad"])
	id := fieldID(t, squad["id"])
	path += "/" + id
	expectPayload(t, socket, f.ws, "squad:changed", fmt.Sprintf(`{"id":%q}`, id))
	issueField(t, squad, "leader_agent_id", jsonString(leader))
	members := attachmentRows(t, squad["members"])
	if len(members) != 1 {
		t.Fatalf("members = %v", members)
	}
	issueField(t, members[0], "is_leader", "true")
	issueField(t, members[0], "position", "0")
	sameRealtimeJSON(t, collaborationFields(t, member, "GET", path, "", 200)["squad"], created["squad"])

	resp, body = collaborationRequest(t, f.projectFixture, "POST", "/api/squads", squadRequestBody("team", leader))
	assertStatusError(t, resp, body, 409, "squad_name_conflict", "")
	for _, op := range []struct{ method, path, input string }{
		{"PATCH", path, `{"name":"Unauthorized"}`},
		{"POST", path + "/archive", ""},
	} {
		resp, body = collaborationRequest(t, member, op.method, op.path, op.input)
		assertStatusError(t, resp, body, 403, "forbidden", "")
	}
	resp, body = collaborationRequest(t, f.projectFixture, "PATCH", path, `{"members":[]}`)
	assertStatusError(t, resp, body, 400, "validation", "members")
	updated := collaborationFields(t, f.projectFixture, "PATCH", path, `{"description":"Updated"}`, 200)
	issueField(t, nestedFields(t, updated["squad"]), "description", `"Updated"`)

	ref := fmt.Sprintf(`{"type":"squad","id":%q}`, id)
	issuePath, row := f.create(t, fmt.Sprintf(`{"title":"Assigned","assignee":%s}`, ref))
	issueField(t, row, "assignee", ref)
	issueField(t, f.write(t, "PATCH", issuePath, `{"assignee":null}`, 200), "assignee", "null")
	issueField(t, f.write(t, "PATCH", issuePath, fmt.Sprintf(`{"assignee":%s}`, ref), 200), "assignee", ref)
	filtered, _ := f.list(t, "?assignee=squad:"+id)
	if len(filtered) != 1 {
		t.Fatalf("squad filter = %v", filtered)
	}
	workflow := `{"name":"Squad workflow","steps":[{"status_key":"todo","handler":` + ref + `},{"status_key":"done"},{"status_key":"cancelled"}]}`
	row = collaborationFields(t, f.projectFixture, "POST", "/api/workflows", workflow, 201)
	if !strings.Contains(string(row["steps"]), ref) {
		t.Fatalf("workflow omitted squad handler: %s", row["steps"])
	}

	archived := collaborationFields(t, f.projectFixture, "POST", path+"/archive", "", 200)
	assertWorkflowKeys(t, archived, "squad", "transferred_issues", "transferred_workflow_steps")
	issueField(t, archived, "transferred_issues", "1")
	issueField(t, archived, "transferred_workflow_steps", "1")
	issueField(t, f.write(t, "GET", issuePath, "", 200), "assignee", fmt.Sprintf(`{"type":"agent","id":%q}`, leader))
	issueField(t, collaborationFields(t, member, "GET", "/api/squads", "", 200), "squads", "[]")
	list := collaborationFields(t, member, "GET", "/api/squads?include_archived=true", "", 200)
	if rows := attachmentRows(t, list["squads"]); len(rows) != 1 || fieldID(t, rows[0]["id"]) != id {
		t.Fatalf("archived squad list = %s", list["squads"])
	}
	resp, body = collaborationRequest(t, f.projectFixture, "POST", path+"/archive", "")
	assertStatusError(t, resp, body, 409, "squad_already_archived", "")
}
