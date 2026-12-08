package handler_test

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSkillRevisionRoutes(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	admin, adminID := f.member(t, f.ws, "skill-history-admin@x.com", "admin")
	member, _ := f.member(t, f.ws, "skill-history-member@x.com", "member")
	resp, body := skillRequest(t, admin, "POST", "/api/skills",
		`{"name":"triage","description":"Sort reports","content":"# Triage","files":[{"rel_path":"labels.md","content":"bug"}]}`)
	id := fieldID(t, projectFields(t, resp, body, 201)["id"])
	path := "/api/skills/" + id
	resp, body = skillRequest(t, admin, "PATCH", path, `{"description":"Sort and label reports"}`)
	projectFields(t, resp, body, 200)

	resp, body = skillRequest(t, member, "GET", path+"/revisions", "")
	list := projectFields(t, resp, body, 200)
	revisions := attachmentRows(t, list["revisions"])
	if len(revisions) != 2 || string(revisions[0]["revision"]) != "2" || string(revisions[0]["source_kind"]) != `"update"` ||
		string(revisions[1]["source_kind"]) != `"create"` || string(revisions[1]["file_count"]) != "1" ||
		string(list["current_sha256"]) != string(revisions[0]["content_sha256"]) || revisions[0]["content"] != nil {
		t.Fatalf("revision list = %s", body)
	}
	issueField(t, revisions[0], "created_by_type", `"member"`)
	issueField(t, revisions[0], "created_by_id", `"`+adminID.String()+`"`)

	resp, body = skillRequest(t, member, "GET", path+"/revisions/1", "")
	first := projectFields(t, resp, body, 200)
	issueField(t, first, "description", `"Sort reports"`)
	issueField(t, first, "files", `[{"rel_path":"labels.md","content":"bug"}]`)
	if !strings.Contains(string(first["content"]), "# Triage") {
		t.Fatalf("revision 1 content = %s", first["content"])
	}

	for _, bad := range []string{"0", "-1", "abc", "2147483648"} {
		resp, body = skillRequest(t, member, "GET", path+"/revisions/"+bad, "")
		assertStatusError(t, resp, body, 400, "validation", "revision")
		resp, body = skillRequest(t, admin, "POST", path+"/revisions/"+bad+"/rollback", "")
		assertStatusError(t, resp, body, 400, "validation", "revision")
	}
	resp, body = skillRequest(t, member, "GET", path+"/revisions/9", "")
	assertStatusError(t, resp, body, 404, "not_found", "")
	resp, body = skillRequest(t, member, "POST", path+"/revisions/1/rollback", "")
	assertStatusError(t, resp, body, 403, "forbidden", "")
	resp, body = skillRequest(t, admin, "POST", path+"/revisions/9/rollback", "")
	assertStatusError(t, resp, body, 404, "not_found", "")

	resp, body = skillRequest(t, admin, "POST", path+"/revisions/1/rollback", "")
	restored := projectFields(t, resp, body, 200)
	issueField(t, restored, "description", `"Sort reports"`)
	resp, body = skillRequest(t, member, "GET", path+"/revisions", "")
	revisions = attachmentRows(t, projectFields(t, resp, body, 200)["revisions"])
	if len(revisions) != 3 || string(revisions[0]["source_kind"]) != `"rollback"` ||
		string(revisions[0]["content_sha256"]) != string(revisions[2]["content_sha256"]) {
		t.Fatalf("revision list after rollback = %s", body)
	}

	other := f
	other.ws = f.otherWorkspace(t)
	for _, route := range []struct{ method, path string }{
		{"GET", path + "/revisions"}, {"GET", path + "/revisions/1"}, {"POST", path + "/revisions/1/rollback"},
	} {
		resp, body = skillRequest(t, other, route.method, route.path, "")
		assertStatusError(t, resp, body, 404, "not_found", "")
	}
	resp, body = skillRequest(t, admin, "DELETE", path, "")
	if resp.StatusCode != 204 {
		t.Fatalf("delete skill = %d %s", resp.StatusCode, body)
	}
	resp, body = skillRequest(t, admin, "GET", path+"/revisions/1", "")
	assertStatusError(t, resp, body, 404, "not_found", "")
}

func TestAgentPromptRevisionRoutes(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	admin, _ := f.member(t, f.ws, "prompt-history-admin@x.com", "admin")
	member, _ := f.member(t, f.ws, "prompt-history-member@x.com", "member")
	agent := createAgent(t, admin, `{"name":"Planner","description":"Plans work","instructions":"Write a plan first."}`)
	prompts := "/" + agent + "/prompt-revisions"
	resp, body := agentRequest(t, admin, "PATCH", "/"+agent, `{"model":"sonnet","max_concurrency":2}`)
	projectFields(t, resp, body, 200)
	resp, body = agentRequest(t, admin, "PATCH", "/"+agent,
		`{"instructions":"Write a plan first.\nList risks.","conversation_starters":[{"label":"Plan","prompt":"Plan the next release"}]}`)
	projectFields(t, resp, body, 200)

	resp, body = agentRequest(t, member, "GET", prompts, "")
	list := projectFields(t, resp, body, 200)
	revisions := attachmentRows(t, list["revisions"])
	if len(revisions) != 2 || string(revisions[0]["source_kind"]) != `"update"` || string(revisions[1]["source_kind"]) != `"create"` ||
		string(revisions[0]["conversation_starter_count"]) != "1" || revisions[0]["instructions"] != nil ||
		string(list["current_sha256"]) != string(revisions[0]["content_sha256"]) {
		t.Fatalf("prompt revision list = %s", body)
	}
	resp, body = agentRequest(t, member, "GET", prompts+"/2", "")
	second := projectFields(t, resp, body, 200)
	issueField(t, second, "instructions", `"Write a plan first.\nList risks."`)
	issueField(t, second, "conversation_starters", `[{"label":"Plan","prompt":"Plan the next release"}]`)

	resp, body = agentRequest(t, member, "GET", prompts+"/0", "")
	assertStatusError(t, resp, body, 400, "validation", "revision")
	resp, body = agentRequest(t, member, "GET", prompts+"/7", "")
	assertStatusError(t, resp, body, 404, "not_found", "")
	resp, body = agentRequest(t, member, "POST", prompts+"/1/rollback", "")
	assertStatusError(t, resp, body, 403, "forbidden", "")

	resp, body = agentRequest(t, admin, "POST", prompts+"/1/rollback", "")
	restored := projectFields(t, resp, body, 200)
	issueField(t, restored, "instructions", `"Write a plan first."`)
	issueField(t, restored, "conversation_starters", `[]`)
	issueField(t, restored, "model", `"sonnet"`)
	resp, body = agentRequest(t, member, "GET", prompts, "")
	revisions = attachmentRows(t, projectFields(t, resp, body, 200)["revisions"])
	if len(revisions) != 3 || string(revisions[0]["source_kind"]) != `"rollback"` {
		t.Fatalf("prompt revision list after rollback = %s", body)
	}

	// Another owner or member must not learn that a private agent's history exists.
	private := createAgent(t, admin, `{"name":"Private planner","instructions":"Only for me","visibility":"private"}`)
	for _, route := range []struct{ method, suffix string }{
		{"GET", "/prompt-revisions"}, {"GET", "/prompt-revisions/1"}, {"POST", "/prompt-revisions/1/rollback"},
	} {
		resp, body = agentRequest(t, f, route.method, "/"+private+route.suffix, "")
		assertStatusError(t, resp, body, 404, "not_found", "")
		if route.method == "GET" {
			resp, body = agentRequest(t, member, route.method, "/"+private+route.suffix, "")
			assertStatusError(t, resp, body, 404, "not_found", "")
		}
	}
	resp, body = agentRequest(t, admin, "GET", "/"+private+"/prompt-revisions/1", "")
	var own struct {
		Instructions string `json:"instructions"`
	}
	if err := json.Unmarshal([]byte(body), &own); resp.StatusCode != 200 || err != nil || own.Instructions != "Only for me" {
		t.Fatalf("owner revision = %d %s", resp.StatusCode, body)
	}
}
