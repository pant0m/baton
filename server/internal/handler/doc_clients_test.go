package handler_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"baton/server/internal/cli"
)

func TestDocumentRunTokenAcrossCLIAndMCP(t *testing.T) {
	f := newRunAuthFixture(t)
	creator, _ := f.member(t, f.ws, "private-doc-author@example.test", "member")
	project, _ := creator.create(t, `{"name":"Private","visibility":"private"}`)
	doc := collaborationFields(t, creator, "POST", "/api/docs", fmt.Sprintf(`{"title":"Restricted chapter","content":"hidden text","project_id":%q}`, project[1:]), 201)
	hidden := fieldID(t, doc["id"])
	public := collaborationFields(t, creator, "POST", "/api/docs", `{"title":"Public chapter","content":"public text"}`, 201)
	visible := fieldID(t, public["id"])
	t.Setenv("BATON_RUN_TOKEN", f.bundle.RunToken)
	t.Setenv("BATON_WORKSPACE_ID", f.ws.String())
	t.Setenv("BATON_API_URL", f.server.URL)
	t.Setenv("BATON_RUN_ENV_FILE", "")
	run := func(input string, args ...string) (string, error) {
		var buf bytes.Buffer
		cmd := cli.NewRootCmd(cli.Deps{Out: &buf, Err: &buf})
		cmd.SetArgs(args)
		cmd.SetIn(strings.NewReader(input))
		err := cmd.ExecuteContext(t.Context())
		return buf.String(), err
	}
	for _, args := range [][]string{{"doc", "get", hidden}, {"doc", "edit", hidden, "--old", "hidden", "--new", "changed"}, {"doc", "history", hidden}, {"doc", "comment", "list", hidden}} {
		out, err := run("", args...)
		if err == nil || strings.Contains(out, "hidden text") {
			t.Fatalf("%s disclosed restricted document, error %v", args[1], err)
		}
	}
	out, err := run("", "doc", "search", "chapter")
	if err != nil || strings.Contains(out, hidden) || !strings.Contains(out, visible) {
		t.Fatalf("search returned wrong document set: %s, %v", out, err)
	}
	for _, test := range []struct {
		name, id string
		denied   bool
	}{{"baton_doc_get", hidden, true}, {"baton_doc_edit", hidden, true}, {"baton_doc_get", visible, false}} {
		args := map[string]any{"doc_id": test.id}
		if test.name == "baton_doc_edit" {
			args["old"] = "hidden"
			args["new"] = "changed"
		}
		msg, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": test.name, "arguments": args}})
		if err != nil {
			t.Fatal(err)
		}
		out, err = run(string(msg)+"\n", "mcp", "serve")
		var reply struct {
			Result struct {
				IsError bool                    `json:"isError"`
				Content []struct{ Text string } `json:"content"`
			}
		}
		if err != nil || json.Unmarshal([]byte(out), &reply) != nil || len(reply.Result.Content) == 0 || reply.Result.IsError != test.denied || strings.Contains(out, "hidden text") || !test.denied && !strings.Contains(out, "public text") {
			t.Fatalf("%s denied=%t: %s, %v", test.name, test.denied, out, err)
		}
	}
}
