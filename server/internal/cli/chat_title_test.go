package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestChatSetTitleCLIAndMCP(t *testing.T) {
	wsID, chatID := uuid.NewString(), uuid.NewString()
	const title = "创建文案助手"
	const token = "bat_run_0123456789abcdef0123456789abcdef01234567"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Title string `json:"title"`
		}
		if r.Method != http.MethodPatch || r.URL.Path != "/api/chats/"+chatID+"/auto-title" ||
			r.Header.Get("Authorization") != "Bearer "+token || r.Header.Get("X-Workspace-ID") != wsID ||
			json.NewDecoder(r.Body).Decode(&in) != nil || in.Title != title {
			t.Error("incorrect automatic-title request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"updated":true}`))
	}))
	defer srv.Close()
	t.Setenv("BATON_HOME", t.TempDir())
	t.Setenv("BATON_API_URL", srv.URL)
	t.Setenv("BATON_WORKSPACE_ID", wsID)
	t.Setenv("BATON_RUN_TOKEN", token)
	t.Setenv("BATON_RUN_SCOPE", "chat")
	t.Setenv("BATON_CHAT_ID", chatID)
	t.Setenv("BATON_IS_CHIEF", "")

	t.Run("CLI", func(t *testing.T) {
		var out, stderr bytes.Buffer
		cmd := NewRootCmd(Deps{Out: &out, Err: &stderr})
		cmd.SetArgs([]string{"chat", "set-title", "--title", title, "--output", "json"})
		var result struct{ Updated bool }
		if err := cmd.Execute(); err != nil || json.Unmarshal(out.Bytes(), &result) != nil || !result.Updated {
			t.Fatalf("chat set-title: %s, %v (stderr: %s)", out.String(), err, stderr.String())
		}
	})
	t.Run("MCP", func(t *testing.T) {
		hasTitleTool := func() bool {
			return slices.ContainsFunc(availableMCPTools(), func(tool mcpToolDefinition) bool {
				return tool.Name == "baton_set_chat_title"
			})
		}
		if !hasTitleTool() {
			t.Fatal("MCP did not advertise the title tool in a chat run")
		}
		s := &mcpStdioServer{deps: Deps{}}
		resp := s.handleToolsCall(t.Context(), jsonRPCRequest{
			JSONRPC: "2.0",
			ID:      json.RawMessage("1"),
			Params:  json.RawMessage(`{"name":"baton_set_chat_title","arguments":{"title":"` + title + `"}}`),
		})
		result, ok := resp.Result.(mcpCallToolResult)
		if !ok || result.IsError || len(result.Content) != 1 || !strings.Contains(result.Content[0].Text, `"updated": true`) {
			t.Fatalf("baton_set_chat_title: %+v", resp)
		}
		t.Setenv("BATON_RUN_TOKEN", "")
		if hasTitleTool() {
			t.Fatal("MCP advertised the title tool without a run token")
		}
	})
}
