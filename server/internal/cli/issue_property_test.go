package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestIssuePropertyCLIAndMCP(t *testing.T) {
	wsID, meID, agentID := uuid.NewString(), uuid.NewString(), uuid.NewString()
	severity, tags, reviewer, estimate, retired := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	definitions := `{"issue_properties":[
		{"id":"` + severity + `","name":"Severity","kind":"select","options":["Low","High"],"archived_at":null},
		{"id":"` + tags + `","name":"Tags","kind":"multi_select","options":["api","ui"],"archived_at":null},
		{"id":"` + reviewer + `","name":"Reviewer","kind":"actor","options":[],"archived_at":null},
		{"id":"` + estimate + `","name":"Estimate","kind":"number","options":[],"archived_at":null},
		{"id":"` + retired + `","name":"severity","kind":"text","options":[],"archived_at":"2026-12-01T00:00:00Z"}]}`
	values := map[string]json.RawMessage{
		severity: json.RawMessage(`"Low"`),
		reviewer: json.RawMessage(`{"type":"agent","id":"` + agentID + `"}`),
		retired:  json.RawMessage(`"legacy note"`),
	}
	var puts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		issue := func() {
			encoded, _ := json.Marshal(map[string]any{"id": "i1", "identifier": "BAT-1", "title": "Root", "property_values": values})
			_, _ = w.Write(encoded)
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/me":
			_, _ = w.Write([]byte(`{"user":{"id":"` + meID + `","name":"Alice"},"workspaces":[{"id":"` + wsID + `","slug":"acme","name":"Acme","role":"owner"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/agents":
			_, _ = w.Write([]byte(`{"agents":[{"id":"` + agentID + `","name":"Builder"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/issue-properties":
			_, _ = w.Write([]byte(definitions))
		case r.Method == http.MethodGet && r.URL.Path == "/api/issues/BAT-1":
			issue()
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/api/issues/BAT-1/properties/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/issues/BAT-1/properties/")
			puts = append(puts, id+" "+string(body))
			var in struct{ Value json.RawMessage }
			_ = json.Unmarshal(body, &in)
			if string(in.Value) == `"Urgent"` {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"code":"validation","message":"\"Severity\" expects one of its options: \"Low\", \"High\"","field":"value"}}`))
				return
			}
			if string(in.Value) == "null" {
				delete(values, id)
			} else {
				values[id] = in.Value
			}
			issue()
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":"not_found","message":"unexpected route ` + r.Method + " " + r.URL.Path + `"}}`))
		}
	}))
	defer srv.Close()

	t.Setenv("BATON_HOME", t.TempDir())
	t.Setenv("BATON_API_URL", srv.URL)
	t.Setenv("BATON_RUN_TOKEN", "bat_run_0123456789abcdef0123456789abcdef01234567")
	t.Setenv("BATON_WORKSPACE_ID", wsID)
	run := func(args ...string) (string, string, error) {
		t.Helper()
		var out, errBuf bytes.Buffer
		cmd := NewRootCmd(Deps{Out: &out, Err: &errBuf})
		cmd.SetArgs(args)
		err := cmd.Execute()
		return out.String(), errBuf.String(), err
	}
	ok := func(args ...string) string {
		t.Helper()
		out, stderr, err := run(args...)
		if err != nil {
			t.Fatalf("baton %s failed: %v (stderr=%s)", strings.Join(args, " "), err, stderr)
		}
		return out
	}

	out := ok("issue", "property", "list")
	for _, want := range []string{"Severity", "select", "Low, High", "Tags", "archived", retired} {
		if !strings.Contains(out, want) {
			t.Errorf("property list = %q, want %q", out, want)
		}
	}
	out = ok("issue", "property", "list", "BAT-1")
	for _, want := range []string{"Severity", "Low", "Builder", "severity (archived)", "legacy note", "Estimate"} {
		if !strings.Contains(out, want) {
			t.Errorf("issue property values = %q, want %q", out, want)
		}
	}
	out = ok("issue", "property", "list", "BAT-1", "--output", "json")
	var listing issuePropertyListing
	if err := json.Unmarshal([]byte(out), &listing); err != nil || listing.Issue != "BAT-1" || len(listing.Properties) != 5 || string(listing.Properties[3].Value) != "null" {
		t.Fatalf("issue property values JSON = %s (%v)", out, err)
	}

	puts = nil
	if out = ok("issue", "property", "set", "BAT-1", "severity", "High"); !strings.Contains(out, "Set Severity on BAT-1: High") {
		t.Errorf("set output = %q", out)
	}
	ok("issue", "property", "set", "BAT-1", "Tags", "ui", "api")
	ok("issue", "property", "set", "BAT-1", estimate, "3.5")
	ok("issue", "property", "set", "BAT-1", "Reviewer", "agent:"+agentID)
	if out = ok("issue", "property", "set", "BAT-1", "Severity", "--clear"); !strings.Contains(out, "Cleared Severity on BAT-1") {
		t.Errorf("clear output = %q", out)
	}
	want := []string{
		severity + ` {"value":"High"}`,
		tags + ` {"value":["ui","api"]}`,
		estimate + ` {"value":3.5}`,
		reviewer + ` {"value":{"type":"agent","id":"` + agentID + `"}}`,
		severity + ` {"value":null}`,
	}
	if strings.Join(puts, "\n") != strings.Join(want, "\n") {
		t.Fatalf("PUT requests =\n%s\nwant\n%s", strings.Join(puts, "\n"), strings.Join(want, "\n"))
	}

	for _, tc := range []struct {
		args []string
		code int
		text string
	}{
		{[]string{"issue", "property", "set", "BAT-1", "Severity"}, ExitUsage, "--clear"},
		{[]string{"issue", "property", "set", "BAT-1", "Severity", "High", "--clear"}, ExitUsage, "--clear"},
		{[]string{"issue", "property", "set", "BAT-1", "Severity", "Low", "High"}, ExitUsage, "exactly one value"},
		{[]string{"issue", "property", "set", "BAT-1", "Reviewer", "squad:" + agentID}, ExitUsage, "member:<uuid>"},
		{[]string{"issue", "property", "set", "BAT-1", "Priority", "High"}, ExitNotFound, "baton issue property list"},
		{[]string{"issue", "property", "set", "BAT-1", "Severity", "Urgent"}, ExitUsage, `"Low", "High"`},
	} {
		_, stderr, err := run(tc.args...)
		if ExitCode(err) != tc.code || !strings.Contains(err.Error()+stderr, tc.text) {
			t.Errorf("baton %s = exit %d %v %q, want exit %d mentioning %q", strings.Join(tc.args, " "), ExitCode(err), err, stderr, tc.code, tc.text)
		}
	}

	s := &mcpStdioServer{deps: Deps{}}
	callMCP := func(name string, args map[string]any) mcpCallToolResult {
		t.Helper()
		params, _ := json.Marshal(map[string]any{"name": name, "arguments": args})
		resp := s.handleToolsCall(t.Context(), jsonRPCRequest{JSONRPC: "2.0", ID: json.RawMessage("1"), Params: params})
		res, _ := resp.Result.(mcpCallToolResult)
		return res
	}
	if res := callMCP("baton_issue_property_list", map[string]any{}); res.IsError || !strings.Contains(res.Content[0].Text, "multi_select") {
		t.Fatalf("baton_issue_property_list = %+v", res)
	}
	if res := callMCP("baton_issue_property_list", map[string]any{"issue": "BAT-1"}); res.IsError || !strings.Contains(res.Content[0].Text, `"issue": "BAT-1"`) {
		t.Fatalf("baton_issue_property_list with issue = %+v", res)
	}
	puts = nil
	res := callMCP("baton_issue_property_set", map[string]any{"issue": "BAT-1", "property": "tags", "value": []string{"api"}})
	if res.IsError || !strings.Contains(res.Content[0].Text, `"property": "Tags"`) {
		t.Fatalf("baton_issue_property_set = %+v", res)
	}
	if res := callMCP("baton_issue_property_set", map[string]any{"issue": "BAT-1", "property": "Tags", "clear": true}); res.IsError {
		t.Fatalf("baton_issue_property_set clear = %+v", res)
	}
	if res := callMCP("baton_issue_property_set", map[string]any{"issue": "BAT-1", "property": "Severity", "value": "Urgent"}); !res.IsError || !strings.Contains(res.Content[0].Text, `"Low", "High"`) {
		t.Fatalf("baton_issue_property_set with a wrong option = %+v", res)
	}
	for _, args := range []map[string]any{
		{"issue": "BAT-1", "property": "Tags"},
		{"issue": "BAT-1", "property": "Tags", "value": "api", "clear": true},
		{"issue": "BAT-1"},
	} {
		if res := callMCP("baton_issue_property_set", args); !res.IsError {
			t.Errorf("baton_issue_property_set %v succeeded", args)
		}
	}
	if strings.Join(puts, "\n") != tags+` {"value":["api"]}`+"\n"+tags+` {"value":null}`+"\n"+severity+` {"value":"Urgent"}` {
		t.Fatalf("MCP PUT requests = %v", puts)
	}

	t.Setenv("BATON_RUN_SCOPE", "chat")
	if res := callMCP("baton_issue_property_set", map[string]any{"issue": "BAT-1", "property": "Tags", "value": []string{"api"}}); !res.IsError || !strings.Contains(res.Content[0].Text, "read-only chat scope") {
		t.Fatalf("baton_issue_property_set in chat scope = %+v", res)
	}
	if res := callMCP("baton_issue_property_list", map[string]any{"issue": "BAT-1"}); res.IsError {
		t.Fatalf("baton_issue_property_list in chat scope = %+v", res)
	}
}
