package cli

import (
	"bytes"
	"encoding/json"
	"github.com/google/uuid"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPluginDataCommandAndMCP(t *testing.T) {
	id := uuid.NewString()
	project := uuid.NewString()
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ProjectID string `json:"project_id"`
			Value     struct{ Value int }
		}
		if r.Method != "PUT" || r.URL.Path != "/api/plugins/"+id+"/data/report" || json.NewDecoder(r.Body).Decode(&body) != nil || body.ProjectID != project || body.Value.Value != 8 {
			t.Errorf("unexpected write: %s %s %+v", r.Method, r.URL.Path, body)
		}
		calls++
		w.WriteHeader(204)
	}))
	defer srv.Close()
	t.Setenv("BATON_API_URL", srv.URL)
	t.Setenv("BATON_RUN_TOKEN", "bat_run_0123456789abcdef0123456789abcdef01234567")
	t.Setenv("BATON_WORKSPACE_ID", uuid.NewString())
	var out bytes.Buffer
	cmd := NewRootCmd(Deps{Out: &out, Err: &out})
	cmd.SetArgs([]string{"plugin", "data", "put", id, "report", "--project", project, "--value", `{"value":8}`})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	s := mcpStdioServer{deps: Deps{Out: &out, Err: &out}}
	raw, _ := json.Marshal(map[string]any{"plugin_id": id, "key": "report", "project_id": project, "value": map[string]int{"value": 8}})
	if result := s.callPluginDataPut(t.Context(), raw); result.IsError || calls != 2 {
		t.Fatalf("MCP write: %+v, calls=%d", result, calls)
	}
}

func TestPluginDataDeleteCommandAndMCP(t *testing.T) {
	id := uuid.NewString()
	project := uuid.NewString()
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "DELETE" || r.URL.Path != "/api/plugins/"+id+"/data/report" || r.URL.Query().Get("project_id") != project || r.ContentLength != 0 {
			t.Errorf("unexpected delete: %s %s with %d body bytes", r.Method, r.URL, r.ContentLength)
		}
		calls++
		// The second delete finds nothing left to remove.
		w.Header().Set("X-Baton-Removed", map[int]string{1: "1", 2: "0"}[calls])
		w.WriteHeader(204)
	}))
	defer srv.Close()
	t.Setenv("BATON_API_URL", srv.URL)
	t.Setenv("BATON_RUN_TOKEN", "bat_run_0123456789abcdef0123456789abcdef01234567")
	t.Setenv("BATON_WORKSPACE_ID", uuid.NewString())
	var out bytes.Buffer
	cmd := NewRootCmd(Deps{Out: &out, Err: &out})
	cmd.SetArgs([]string{"plugin", "data", "delete", id, "report", "--project", project})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	s := mcpStdioServer{deps: Deps{Out: &out, Err: &out}}
	raw, _ := json.Marshal(map[string]any{"plugin_id": id, "key": "report", "project_id": project})
	result := s.callPluginDataDelete(t.Context(), raw)
	var reported map[string]any
	if result.IsError || calls != 2 || json.Unmarshal([]byte(result.Content[0].Text), &reported) != nil || reported["deleted"] != false {
		t.Fatalf("MCP delete of a key that is gone: %+v, calls=%d", result, calls)
	}
	if !isReadOnlyMCPTool("baton_plugin_data_delete") {
		t.Fatal("plugin data deletion is missing from run-scoped tools")
	}
}
