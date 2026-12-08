package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
)

func agentRequest(t *testing.T, f projectFixture, method, suffix, data string) (*http.Response, string) {
	t.Helper()
	return workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, method, "/api/agents"+suffix, data)
}

func createAgent(t *testing.T, f projectFixture, data string) string {
	t.Helper()
	resp, body := agentRequest(t, f, "POST", "", data)
	fields := projectFields(t, resp, body, 201)
	var id uuid.UUID
	if err := json.Unmarshal(fields["id"], &id); err != nil || id == uuid.Nil {
		t.Fatalf("invalid agent ID %s", fields["id"])
	}
	return id.String()
}

func TestAgentEndpointsRolesAndPublicEnvironment(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	member, _ := f.member(t, f.ws, "agent-member@x.com", "member")
	admin, _ := f.member(t, f.ws, "agent-admin@x.com", "admin")
	id := createAgent(t, admin, `{"name":"Reviewer","env_vars":{"Z":"hidden-one","A":"hidden-two"},"custom_args":["--example"]}`)
	path := "/" + id
	for _, suffix := range []string{"", path} {
		resp, body := agentRequest(t, member, "GET", suffix, "")
		if resp.StatusCode != 200 || !strings.Contains(body, `"env_var_keys":["A","Z"]`) ||
			!strings.Contains(body, `"custom_args":["--example"]`) || strings.Contains(body, "hidden-") || strings.Contains(body, `"env_vars"`) {
			t.Fatalf("GET %s = %d with invalid agent projection", suffix, resp.StatusCode)
		}
	}
	for _, req := range []struct{ method, path string }{
		{"POST", ""}, {"PATCH", path}, {"POST", path + "/archive"}, {"POST", path + "/restore"},
	} {
		resp, body := agentRequest(t, member, req.method, req.path, `{"name":"Other"}`)
		assertStatusError(t, resp, body, 403, "forbidden", "")
	}
	for _, prefix := range []string{"BATON_", "PI_", "LD_", "DYLD_"} {
		resp, body := agentRequest(t, admin, "PATCH", path, fmt.Sprintf(`{"env_vars":{"%sKEY":"hidden-three"}}`, prefix))
		assertStatusError(t, resp, body, 400, "validation", "env_vars")
	}
	resp, body := agentRequest(t, admin, "PATCH", path, `{"env_vars":{"A":null,"B":"hidden-three"}}`)
	if resp.StatusCode != 200 || !strings.Contains(body, `"env_var_keys":["B","Z"]`) || strings.Contains(body, "hidden-") {
		t.Fatalf("PATCH = %d with invalid agent projection", resp.StatusCode)
	}
	resp, body = agentRequest(t, admin, "POST", path+"/archive", "")
	fields := projectFields(t, resp, body, 200)
	if string(fields["archived_at"]) == "null" {
		t.Fatal("archive response missing archive timestamp")
	}
	resp, body = agentRequest(t, admin, "POST", path+"/archive", "")
	assertStatusError(t, resp, body, 409, "agent_already_archived", "")
	resp, body = agentRequest(t, member, "GET", "", "")
	activeList := projectFields(t, resp, body, 200)
	var activeAgents []service.AgentResponse
	if err := json.Unmarshal(activeList["agents"], &activeAgents); err != nil || len(activeAgents) != 1 || !activeAgents[0].IsChiefOfStaff || activeAgents[0].ID.String() == id {
		t.Fatalf("active agents after archive = %s (err=%v), want only chief of staff", body, err)
	}
	resp, body = agentRequest(t, member, "GET", "?include_archived=true", "")
	if resp.StatusCode != 200 || !strings.Contains(body, id) {
		t.Fatalf("list with archived = %d %s", resp.StatusCode, body)
	}
	createAgent(t, f, `{"name":"REVIEWER"}`)
	resp, body = agentRequest(t, admin, "POST", path+"/restore", "")
	assertStatusError(t, resp, body, 409, "agent_name_conflict", "")
	other := f
	other.ws = f.otherWorkspace(t)
	resp, body = agentRequest(t, other, "GET", path, "")
	assertStatusError(t, resp, body, 404, "not_found", "")
}

func TestDaemonRegistrationRequiresPATAndOmitsSecret(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	member, _ := f.member(t, f.ws, "runtime-member@x.com", "member")
	token := createAccessToken(t, f.server, member.client, member.csrf, tokenPayload)
	register := func(boot uuid.UUID, expected *int64) string {
		t.Helper()
		value, err := json.Marshal(service.RegisterRuntimesInput{
			MachineID: "machine-01", MachineName: "Laptop", BootID: boot, DaemonSecret: "http-runtime-secret",
			ExpectedGeneration: expected, Runtimes: []service.RegisterRuntimeInput{{CLIKind: "test"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return string(value)
	}
	path := "/api/daemon/register"
	firstBoot := uuid.New()
	input := register(firstBoot, nil)
	resp, body := workspaceResourceRequest(t, member.client, f.server, f.ws, member.csrf, "POST", path, input)
	assertStatusError(t, resp, body, 403, "forbidden", "")

	send := func(input string) (*http.Response, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), "POST", f.server.URL+path, strings.NewReader(input))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token.Token)
		req.Header.Set("X-Workspace-ID", f.ws.String())
		return performAuthRequest(t, http.DefaultClient, req, "")
	}
	checkRuntime := func(resp *http.Response, body string, generation int64) service.Runtime {
		t.Helper()
		var result service.RegisterRuntimesResult
		if resp.StatusCode != 200 || strings.Contains(body, "secret") || json.Unmarshal([]byte(body), &result) != nil ||
			len(result.Runtimes) != 1 || result.Runtimes[0].Generation != generation || !result.Runtimes[0].Online {
			t.Fatalf("runtime response = %d with invalid runtime projection", resp.StatusCode)
		}
		return result.Runtimes[0]
	}

	resp, body = send(input)
	row := checkRuntime(resp, body, 1)
	currentBoot := uuid.New()
	resp, body = send(register(currentBoot, new(int64(1))))
	checkRuntime(resp, body, 2)
	resp, body = send(input)
	assertStatusError(t, resp, body, 409, "stale_generation", "")
	resp, body = send(register(firstBoot, new(int64(1))))
	assertStatusError(t, resp, body, 409, "stale_generation", "")
	resp, body = workspaceResourceRequest(t, member.client, f.server, f.ws, "", "GET", "/api/runtimes", "")
	if got := checkRuntime(resp, body, 2); got.BootID != currentBoot {
		t.Fatalf("current boot = %s, want %s", got.BootID, currentBoot)
	}

	agentID := createAgent(t, f, fmt.Sprintf(`{"name":"Agent","runtime_id":"%s"}`, row.ID))
	resp, body = agentRequest(t, f, "GET", "/"+agentID, "")
	issueField(t, projectFields(t, resp, body, 200), "runtime_id", fmt.Sprintf("%q", row.ID))
	resp, body = agentRequest(t, f, "PATCH", "/"+agentID, `{"runtime_id":null}`)
	issueField(t, projectFields(t, resp, body, 200), "runtime_id", "null")
}

func TestIssueAgentAssignmentAndWorkflowHandoff(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	id := createAgent(t, f.projectFixture, `{"name":"Agent"}`)
	assignee := fmt.Sprintf(`{"type":"agent","id":"%s"}`, id)
	project, _ := f.projectWithWorkflow(t, fmt.Sprintf(`{"name":"Agent workflow","steps":[
		{"status_key":"todo","handler":%s},{"status_key":"in_review","handler":%s},{"status_key":"done"},{"status_key":"cancelled"}]}`, assignee, assignee))
	path, row := f.create(t, fmt.Sprintf(`{"title":"Handoff","project_id":"%s"}`, project))
	issueField(t, row, "assignee", assignee)
	row = f.write(t, "POST", path+"/move", `{"status_key":"in_review"}`, 200)
	issueField(t, row, "assignee", assignee)

	attachmentID := uploadAttachment(t, f.projectFixture, "test.txt", []byte("test"))
	row = f.write(t, "PATCH", path, fmt.Sprintf(`{"assignee":%s,"revision":%s,"description_attachment_ids":["%s"]}`,
		assignee, row["revision"], attachmentID), 200)
	issueField(t, row, "assignee", assignee)
	_, created := f.create(t, fmt.Sprintf(`{"title":"Assigned","assignee":%s}`, assignee))
	issueField(t, created, "assignee", assignee)

	resp, body := agentRequest(t, f.projectFixture, "POST", "/"+id+"/archive", "")
	projectFields(t, resp, body, 200)
	issueField(t, f.write(t, "PATCH", path, `{"title":"Edited"}`, 200), "assignee", assignee)

	other := f.projectFixture
	other.ws = f.otherWorkspace(t)
	foreign := createAgent(t, other, `{"name":"Foreign"}`)
	var rejected string
	for _, candidate := range []string{id, foreign, uuid.NewString()} {
		resp, body := f.request(t, "POST", "", fmt.Sprintf(`{"title":"New","assignee":{"type":"agent","id":"%s"}}`, candidate))
		assertStatusError(t, resp, body, 400, "validation", "assignee")
		if rejected != "" && rejected != body {
			t.Fatal("agent reference errors must match")
		}
		rejected = body
	}
}

func TestEnableChiefOfStaffEndpoint(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	admin, _ := f.member(t, f.ws, "chief-admin@x.test", "admin")
	member, _ := f.member(t, f.ws, "chief-member@x.test", "member")
	const suffix = "/chief-of-staff"
	resp, body := f.runRequest(t, "POST", "/api/agents"+suffix, "")
	assertStatusError(t, resp, body, 403, "forbidden", "")
	resp, body = agentRequest(t, member, "POST", suffix, "{}")
	assertStatusError(t, resp, body, 403, "forbidden", "")
	resp, body = agentRequest(t, admin, "POST", suffix, `{"name":"wrong"}`)
	assertStatusError(t, resp, body, 400, "validation", "name")
	for _, input := range []string{"null", "[]", "{} {}", "{"} {
		resp, body = agentRequest(t, admin, "POST", suffix, input)
		assertStatusError(t, resp, body, 400, "validation", "")
	}
	if _, err := f.server.Pool.Exec(t.Context(), `DELETE FROM agents WHERE workspace_id=$1 AND is_chief_of_staff`, f.ws); err != nil {
		t.Fatal(err)
	}
	resp, body = agentRequest(t, admin, "POST", suffix, "")
	first := projectFields(t, resp, body, 200)
	issueField(t, first, "is_chief_of_staff", "true")
	id := fieldID(t, first["id"])
	for _, input := range []string{"{}", ""} {
		resp, body = agentRequest(t, admin, "POST", suffix, input)
		fields := projectFields(t, resp, body, 200)
		issueField(t, fields, "id", string(first["id"]))
		issueField(t, fields, "archived_at", "null")
		if input == "{}" {
			resp, body = agentRequest(t, admin, "POST", "/"+id+"/archive", "")
			projectFields(t, resp, body, 200)
		}
	}
}
