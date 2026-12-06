package handler_test

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestPluginDataWriteCredentials(t *testing.T) {
	f := newRunAuthFixture(t)
	cookie := func(method, path, body string) (*http.Response, string) {
		return workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, method, path, body)
	}
	resp, body := cookie("POST", "/api/plugins/install-template", `{"template_key":"issue-insights"}`)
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
