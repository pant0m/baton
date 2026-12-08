package handler_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestMCPEndpointsRolesAndWriteOnlyFields(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	admin, _ := f.member(t, f.ws, "mcp-admin@x.com", "admin")
	member, _ := f.member(t, f.ws, "mcp-member@x.com", "member")
	agent := createAgent(t, f, `{"name":"Reviewer"}`)
	otherAgent := createAgent(t, f, `{"name":"Other"}`)
	conn := openRealtime(t, f)

	sharedPath := "/api/mcp-servers"
	assignmentPath := "/api/agents/" + agent + "/mcp-servers"
	privatePath := "/api/agents/" + agent + "/private-mcp-servers"
	sharedBody := `{"name":"Review-Tools","transport":"stdio","command":"/hidden-command","args":["hidden-arg"],"cwd":"/hidden-cwd","env":{"TOKEN":"hidden-token"}}`
	privateBody := `{"name":"review_tools","transport":"http","url":"https://example.test/hidden-url","headers":{"Authorization":"hidden-header"}}`
	request := func(f projectFixture, method, path, input string) (*http.Response, string) {
		t.Helper()
		return workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, method, path, input)
	}
	project := func(resp *http.Response, body string, status int, fields string) map[string]json.RawMessage {
		t.Helper()
		if strings.Contains(body, "hidden-") {
			t.Fatal("MCP response contains a write-only value")
		}
		row := projectFields(t, resp, body, status)
		if got := strings.Join(slices.Sorted(maps.Keys(row)), " "); got != fields {
			t.Fatalf("MCP public fields = %q, want %q", got, fields)
		}
		return row
	}
	list := func(path, key, fields string, count int) []map[string]json.RawMessage {
		t.Helper()
		resp, body := request(member, "GET", path, "")
		if strings.Contains(body, "hidden-") {
			t.Fatal("MCP list contains a write-only value")
		}
		wrapper := projectFields(t, resp, body, 200)
		var rows []map[string]json.RawMessage
		if err := json.Unmarshal(wrapper[key], &rows); err != nil || rows == nil || len(rows) != count {
			t.Fatalf("MCP list %s does not contain %d rows: %v", path, count, err)
		}
		for _, row := range rows {
			if got := strings.Join(slices.Sorted(maps.Keys(row)), " "); got != fields {
				t.Fatalf("MCP list fields = %q, want %q", got, fields)
			}
		}
		return rows
	}
	event := func(id json.RawMessage) {
		t.Helper()
		got := expectRealtime(t, conn, f.ws, "mcp:changed")
		sameRealtimeJSON(t, got[0].Payload, []byte(fmt.Sprintf(`{"id":%s}`, id)))
	}

	sharedFields := "allowed_accounts assigned_agent_count created_at description env_keys header_keys id name oauth_auth_url oauth_client_id oauth_enabled oauth_expires_at oauth_last_error oauth_scopes oauth_status oauth_token_url transport updated_at"
	assignmentFields := "account_scope description enabled env_keys header_keys mcp_server_id name transport updated_at"
	privateFields := "agent_id created_at description enabled env_keys header_keys id name transport updated_at"
	resp, body := request(admin, "POST", sharedPath, sharedBody)
	shared := project(resp, body, 201, sharedFields)
	issueField(t, shared, "env_keys", `["TOKEN"]`)
	issueField(t, shared, "assigned_agent_count", "0")
	event(shared["id"])
	sharedItem := sharedPath + "/" + strings.Trim(string(shared["id"]), `"`)
	assignmentItem := assignmentPath + "/" + strings.Trim(string(shared["id"]), `"`)

	resp, body = request(admin, "POST", privatePath, privateBody)
	private := project(resp, body, 201, privateFields)
	issueField(t, private, "header_keys", `["Authorization"]`)
	issueField(t, private, "enabled", "true")
	event(private["id"])
	privateID := strings.Trim(string(private["id"]), `"`)
	privateItem := privatePath + "/" + privateID

	for _, write := range []struct{ method, path, input string }{
		{"POST", sharedPath, sharedBody}, {"PATCH", sharedItem, "{}"}, {"DELETE", sharedItem, ""},
		{"PUT", assignmentItem, `{"enabled":true}`}, {"DELETE", assignmentItem, ""},
		{"POST", privatePath, privateBody}, {"PATCH", privateItem, "{}"}, {"DELETE", privateItem, ""},
	} {
		resp, body := request(member, write.method, write.path, write.input)
		assertStatusError(t, resp, body, 403, "forbidden", "")
	}
	resp, body = request(admin, "POST", sharedPath, strings.Replace(sharedBody, "Review-Tools", "review_tools", 1))
	assertStatusError(t, resp, body, 409, "mcp_name_conflict", "")
	resp, body = request(admin, "PUT", assignmentItem, "{}")
	assertStatusError(t, resp, body, 400, "validation", "enabled")
	resp, body = request(admin, "PATCH", "/api/agents/"+otherAgent+"/private-mcp-servers/"+privateID, "{}")
	assertStatusError(t, resp, body, 404, "not_found", "")

	foreign := f
	foreign.ws = f.otherWorkspace(t)
	resp, body = request(foreign, "PATCH", sharedItem, "{}")
	assertStatusError(t, resp, body, 404, "not_found", "")
	resp, body = request(foreign, "GET", privatePath, "")
	assertStatusError(t, resp, body, 404, "not_found", "")
	foreignAgent := createAgent(t, foreign, `{"name":"Foreign"}`)
	resp, body = request(foreign, "PUT", "/api/agents/"+foreignAgent+"/mcp-servers/"+strings.Trim(string(shared["id"]), `"`), `{"enabled":true}`)
	assertStatusError(t, resp, body, 404, "not_found", "")

	resp, body = request(admin, "PUT", assignmentItem, `{"enabled":false}`)
	binding := project(resp, body, 200, assignmentFields)
	issueField(t, binding, "enabled", "false")
	event(shared["id"])
	issueField(t, list(sharedPath, "mcp_servers", sharedFields, 1)[0], "assigned_agent_count", "1")
	issueField(t, list(assignmentPath, "mcp_servers", assignmentFields, 1)[0], "env_keys", `["TOKEN"]`)
	issueField(t, list(privatePath, "private_mcp_servers", privateFields, 1)[0], "header_keys", `["Authorization"]`)

	resp, body = request(admin, "PATCH", sharedItem, `{"env":{"TOKEN":null,"NEW":"hidden-new"}}`)
	issueField(t, project(resp, body, 200, sharedFields), "env_keys", `["NEW"]`)
	event(shared["id"])
	resp, body = request(admin, "PATCH", privateItem, `{"enabled":false,"headers":{"Authorization":null}}`)
	private = project(resp, body, 200, privateFields)
	issueField(t, private, "header_keys", "[]")
	issueField(t, private, "enabled", "false")
	event(private["id"])

	for _, item := range []struct {
		path string
		id   json.RawMessage
	}{{assignmentItem, shared["id"]}, {privateItem, private["id"]}, {sharedItem, shared["id"]}} {
		resp, body := request(admin, "DELETE", item.path, "")
		if resp.StatusCode != 204 || body != "" {
			t.Fatalf("DELETE %s = %d %s", item.path, resp.StatusCode, body)
		}
		event(item.id)
	}
	list(sharedPath, "mcp_servers", sharedFields, 0)
	list(assignmentPath, "mcp_servers", assignmentFields, 0)
	list(privatePath, "private_mcp_servers", privateFields, 0)
}

func TestMCPArgumentNull(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	path := "/api/mcp-servers"
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "POST", path,
		`{"name":"tool","transport":"stdio","command":"tool","args":[null]}`)
	assertStatusError(t, resp, body, 400, "validation", "args")
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "POST", path,
		`{"name":"tool","transport":"stdio","command":"tool","args":[""]}`)
	projectFields(t, resp, body, 201)
}
