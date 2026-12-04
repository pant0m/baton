package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestV100Phase2DocCLIAndMCPTools(t *testing.T) {
	cfgPath := testHome(t)
	const docUUID = "99999999-1111-2222-3333-444444444444"

	var (
		mu       sync.Mutex
		revision = 1
		title    = "Initial Title"
		content  = "Initial content"
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		defer mu.Unlock()

		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/docs":
			var body map[string]any
			data, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(data, &body)
			title, _ = body["title"].(string)
			content, _ = body["content"].(string)
			revision = 1
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":           docUUID,
				"workspace_id": workspaceID,
				"title":        title,
				"content":      content,
				"icon":         "doc",
				"revision":     revision,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/docs":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"docs": []map[string]any{{
					"id":           docUUID,
					"workspace_id": workspaceID,
					"title":        title,
					"icon":         "doc",
					"revision":     revision,
				}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/docs/"+docUUID:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":           docUUID,
				"workspace_id": workspaceID,
				"title":        title,
				"content":      content,
				"icon":         "doc",
				"revision":     revision,
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/docs/"+docUUID:
			var body map[string]any
			data, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(data, &body)
			expFloat, _ := body["expected_revision"].(float64)
			if int(expFloat) != revision {
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error": map[string]any{
						"code":    "revision_conflict",
						"message": "document has been updated by another actor",
					},
					"current_doc": map[string]any{
						"id":       docUUID,
						"title":    title,
						"content":  content,
						"revision": revision,
					},
				})
				return
			}
			if newTitle, ok := body["title"].(string); ok {
				title = newTitle
			}
			if newContent, ok := body["content"].(string); ok {
				content = newContent
			}
			revision++
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":           docUUID,
				"workspace_id": workspaceID,
				"title":        title,
				"content":      content,
				"icon":         "doc",
				"revision":     revision,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	writeTestConfig(t, cfgPath, Config{
		ServerURL:   srv.URL,
		Token:       testToken,
		WorkspaceID: workspaceID,
	})

	mdPath := filepath.Join(t.TempDir(), "spec.md")
	if err := os.WriteFile(mdPath, []byte("# Spec v1\nFrom file."), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. CLI create, list, get, update.
	out, err := runCLI(t.Context(), Deps{}, "", "doc", "create", "--title", "CLI Spec", "--content-file", mdPath)
	if err != nil || !strings.Contains(out, docUUID) || !strings.Contains(out, "CLI Spec") {
		t.Fatalf("doc create = %q, %v", out, err)
	}

	out, err = runCLI(t.Context(), Deps{}, "", "doc", "list")
	if err != nil || !strings.Contains(out, "CLI Spec") {
		t.Fatalf("doc list = %q, %v", out, err)
	}

	out, err = runCLI(t.Context(), Deps{}, "", "doc", "get", docUUID)
	if err != nil || !strings.Contains(out, "# Spec v1") {
		t.Fatalf("doc get = %q, %v", out, err)
	}

	out, err = runCLI(t.Context(), Deps{}, "", "doc", "update", docUUID, "--expected-revision", "1", "--content", "# Spec v2\nUpdated via CLI.", "--summary", "CLI edit")
	if err != nil || !strings.Contains(out, "2") {
		t.Fatalf("doc update = %q, %v", out, err)
	}

	// 2. MCP baton_doc_get and baton_doc_update in chat run scope (simulating @Agent doc comment wakeup!).
	t.Setenv("BATON_RUN_SCOPE", "chat")
	t.Setenv("BATON_IS_CHIEF", "")
	h := startMCPServeHarness(t, Deps{Version: "1.5.0"})

	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "baton_doc_get",
			"arguments": map[string]any{"doc_id": docUUID},
		},
	})
	_, gotDoc := decodeToolTextJSON(t, h.readLineJSON(t), false)
	if gotDoc["content"] != "# Spec v2\nUpdated via CLI." || int(gotDoc["revision"].(float64)) != 2 {
		t.Fatalf("MCP baton_doc_get = %v", gotDoc)
	}

	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "baton_doc_update",
			"arguments": map[string]any{
				"doc_id":            docUUID,
				"expected_revision": 2,
				"content":           "# Spec v3\nUpdated via MCP in chat scope!",
				"summary":           "MCP revision",
			},
		},
	})
	_, updatedDoc := decodeToolTextJSON(t, h.readLineJSON(t), false)
	if updatedDoc["content"] != "# Spec v3\nUpdated via MCP in chat scope!" || int(updatedDoc["revision"].(float64)) != 3 {
		t.Fatalf("MCP baton_doc_update = %v", updatedDoc)
	}

	if err := h.closeAndWait(); err != nil {
		t.Fatal(err)
	}
}

func TestCollaborativeDocCommandsAndTools(t *testing.T) {
	for _, name := range []string{"edit", "history", "comment list", "comment add", "search"} {
		cmd, rest, err := docCommand(Deps{}).Find(strings.Fields(name))
		if err != nil || len(rest) != 0 || cmd.Name() != strings.Fields(name)[len(strings.Fields(name))-1] {
			t.Errorf("missing doc %s", name)
		}
		found := false
		for _, tool := range batonMCPTools() {
			if tool.Name == "baton_doc_"+strings.ReplaceAll(name, " ", "_") {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("missing tool %s", name)
		}
	}
}

func TestDocEditCLIWireAndOldServer(t *testing.T) {
	cfg := testHome(t)
	const id = "99999999-1111-2222-3333-444444444444"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/docs/"+id+"/edit" {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if r.Method != http.MethodPost || body["old"] != "quote" || body["new"] != "" || body["replace_all"] != true || body["summary"] != "cleanup" {
			t.Errorf("request: %s %+v", r.Method, body)
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"revision":3}`)
	}))
	defer srv.Close()
	writeTestConfig(t, cfg, Config{ServerURL: srv.URL, Token: testToken, WorkspaceID: workspaceID})
	file := filepath.Join(t.TempDir(), "quote")
	if err := os.WriteFile(file, []byte("quote"), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := runCLI(t.Context(), Deps{}, "", "doc", "edit", id, "--old-file", file, "--new", "", "--replace-all", "--summary", "cleanup")
	if err != nil || !strings.Contains(out, "revision") {
		t.Fatal(out, err)
	}
	_, err = runCLI(t.Context(), Deps{}, "", "doc", "history", id, "--revision", "1")
	if err == nil || !strings.Contains(err.Error(), "upgrade the Baton server") {
		t.Fatal(err)
	}
}

func TestAgentDocumentWritesRequireActualLineBreaksInInlineFlags(t *testing.T) {
	testHome(t)
	const id = "99999999-1111-2222-3333-444444444444"
	const markdown = "Opening day\n\n1. Prepare\n2. Open\n\nExample: `\\n`"
	var written []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ New, Content string }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		written = append(written, body.New+body.Content)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"revision":3}`)
	}))
	defer srv.Close()
	t.Setenv("BATON_RUN_TOKEN", "bat_run_"+strings.Repeat("1", 40))
	t.Setenv("BATON_API_URL", srv.URL)
	t.Setenv("BATON_WORKSPACE_ID", workspaceID)
	file := filepath.Join(t.TempDir(), "plan.md")
	if err := os.WriteFile(file, []byte(markdown), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args  []string
		field string
	}{
		{[]string{"doc", "edit", id, "--old", "quote"}, "new"},
		{[]string{"doc", "update", id, "--expected-revision", "2"}, "content"},
	} {
		_, err := runCLI(t.Context(), Deps{}, "", append(tc.args, "--"+tc.field, `Opening day\n\n1. Prepare\n2. Open`)...)
		if err == nil || !strings.Contains(err.Error(), "--"+tc.field+"-file") {
			t.Fatalf("--%s accepted escaped line breaks: %v", tc.field, err)
		}
		if _, err = runCLI(t.Context(), Deps{}, "", append(tc.args, "--"+tc.field+"-file", file)...); err != nil {
			t.Fatal(err)
		}
	}
	if len(written) != 2 || written[0] != markdown || written[1] != markdown {
		t.Fatalf("expected two byte-preserving file writes: %q", written)
	}
}
