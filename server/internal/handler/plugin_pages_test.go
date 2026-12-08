package handler_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestPluginDataWriteCredentials(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	cookie := func(method, path, body string) (*http.Response, string) {
		return workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, method, path, body)
	}
	if resp, body := cookie("POST", "/api/plugins/install-template", `{"template_key":"issue-insights"}`); resp.StatusCode != 400 || !strings.Contains(body, "confirm_pages") {
		t.Fatalf("unconfirmed install: %d %s", resp.StatusCode, body)
	}
	resp, body := cookie("POST", "/api/plugins/install-template", `{"template_key":"issue-insights","confirm_pages":true}`)
	var plugin struct{ ID string }
	if json.Unmarshal([]byte(body), &plugin) != nil || resp.StatusCode != 201 {
		t.Fatalf("install: %d %s", resp.StatusCode, body)
	}
	path := "/api/plugins/" + plugin.ID + "/data/sample"
	payload := `{"value":{"value":7}}`
	if resp, _ := cookie("PUT", path, payload); resp.StatusCode != 403 {
		t.Fatalf("cookie write: %d", resp.StatusCode)
	}
	if resp, body := f.bearer(t, f.pat, "PUT", path, payload, f.ws.String()); resp.StatusCode != 204 {
		t.Fatalf("personal token: %d %s", resp.StatusCode, body)
	}
	if resp, _ := f.runRequest(t, "PUT", path, payload); resp.StatusCode != 403 {
		t.Fatalf("unbound run: %d", resp.StatusCode)
	}
	if resp, _ := f.bearer(t, f.pat, "PUT", path, `{"value":{},"agent_id":"other"}`, f.ws.String()); resp.StatusCode != 400 {
		t.Fatalf("unknown identity: %d", resp.StatusCode)
	}
}

func TestPluginDataErrorsExplainTheRequirement(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	cookie := func(method, path, body string) (*http.Response, string) {
		return workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, method, path, body)
	}
	resp, body := cookie("POST", "/api/plugins/install-template", `{"template_key":"issue-insights","confirm_pages":true}`)
	var plugin struct{ ID string }
	if json.Unmarshal([]byte(body), &plugin) != nil || resp.StatusCode != 201 {
		t.Fatalf("install: %d %s", resp.StatusCode, body)
	}
	path := "/api/plugins/" + plugin.ID + "/data/sample"
	if resp, body := cookie("PUT", path, `{"value":{"value":7}}`); resp.StatusCode != 403 || !strings.Contains(body, "agent runs bound to the plugin") {
		t.Fatalf("cookie write: %d %s", resp.StatusCode, body)
	}
	if resp, body := f.runRequest(t, "PUT", path, `{"value":{"value":7}}`); resp.StatusCode != 403 || !strings.Contains(body, "not bound to the plugin") {
		t.Fatalf("unbound run: %d %s", resp.StatusCode, body)
	}
	if resp, body := cookie("GET", path, ""); resp.StatusCode != 200 || strings.TrimSpace(body) != `{"value":null}` {
		t.Fatalf("unwritten key: %d %s", resp.StatusCode, body)
	}
	if resp, _ := f.bearer(t, f.pat, "PUT", path, `{"value":{"value":7}}`, f.ws.String()); resp.StatusCode != 204 {
		t.Fatalf("personal token write: %d", resp.StatusCode)
	}
	project := "8d3f2b9e-6a41-4c55-9b0e-2f7a1c3d4e5f"
	if resp, body := f.bearer(t, f.pat, "PUT", path+"?project_id="+project, `{"value":{"value":9}}`, f.ws.String()); resp.StatusCode != 400 ||
		!strings.Contains(body, `"field":"project_id"`) || !strings.Contains(body, "body") {
		t.Fatalf("write with a project query: %d %s", resp.StatusCode, body)
	}
	if resp, body := cookie("GET", path, ""); resp.StatusCode != 200 || strings.TrimSpace(body) != `{"value":{"value":7}}` {
		t.Fatalf("key after rejected write: %d %s", resp.StatusCode, body)
	}
	if resp, body := f.bearer(t, f.pat, "PUT", path, `{"value":{"value":8},"value":{"value":9}}`, f.ws.String()); resp.StatusCode != 400 ||
		!strings.Contains(body, `"field":"value"`) || !strings.Contains(body, "more than once") {
		t.Fatalf("write with a repeated field: %d %s", resp.StatusCode, body)
	}
	oversized := `{"value":"` + strings.Repeat("a", 128<<10) + `"}`
	if resp, body := f.bearer(t, f.pat, "PUT", path, oversized, f.ws.String()); resp.StatusCode != 400 || !strings.Contains(body, "128 KiB") {
		t.Fatalf("oversized write: %d %s", resp.StatusCode, body)
	}
	if resp, body := f.bearer(t, f.pat, "DELETE", path, `{"project_id":"`+project+`"}`, f.ws.String()); resp.StatusCode != 400 ||
		!strings.Contains(body, `"field":"project_id"`) || !strings.Contains(body, "query") {
		t.Fatalf("delete with a body: %d %s", resp.StatusCode, body)
	}
	if resp, body := cookie("GET", path, ""); resp.StatusCode != 200 || strings.TrimSpace(body) != `{"value":{"value":7}}` {
		t.Fatalf("key after rejected delete: %d %s", resp.StatusCode, body)
	}
	if resp, body := f.bearer(t, f.pat, "DELETE", path, "", f.ws.String()); resp.StatusCode != 204 || resp.Header.Get("X-Baton-Removed") != "1" {
		t.Fatalf("personal token delete: %d removed=%q %s", resp.StatusCode, resp.Header.Get("X-Baton-Removed"), body)
	}
	if resp, body := f.bearer(t, f.pat, "DELETE", path, "", f.ws.String()); resp.StatusCode != 204 || resp.Header.Get("X-Baton-Removed") != "0" {
		t.Fatalf("delete of a key that is gone: %d removed=%q %s", resp.StatusCode, resp.Header.Get("X-Baton-Removed"), body)
	}
	if resp, body := cookie("GET", path, ""); resp.StatusCode != 200 || strings.TrimSpace(body) != `{"value":null}` {
		t.Fatalf("deleted key: %d %s", resp.StatusCode, body)
	}
	if resp, body := cookie("POST", "/api/plugins/preview-ui", `{"content":"{\"version\":1,\"pages\":[}"}`); resp.StatusCode != 400 || !strings.Contains(body, "line 1, column 23") ||
		!strings.Contains(body, `"details":{"column":23,"line":1,"reason":"invalid_json"}`) {
		t.Fatalf("syntax error preview: %d %s", resp.StatusCode, body)
	}
}
