package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestDocMoveRestoreFolderCLIAndMCPTools(t *testing.T) {
	cfgPath := testHome(t)
	const (
		docUUID     = "99999999-1111-2222-3333-444444444444"
		parentDocID = "88888888-1111-2222-3333-444444444444"
		folderA     = "77777777-1111-2222-3333-444444444444"
		folderB     = "66666666-1111-2222-3333-444444444444"
	)

	var (
		mu       sync.Mutex
		requests []string
		revision = 3
		folderID *string
		parentID *string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		data, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(data, &body)

		mu.Lock()
		defer mu.Unlock()
		requests = append(requests, r.Method+" "+r.URL.RequestURI())

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/docs":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"docs": []map[string]any{{
					"id":           docUUID,
					"workspace_id": workspaceID,
					"title":        "Architecture",
					"revision":     revision,
					"folder_id":    folderID,
					"parent_id":    parentID,
				}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/docs":
			if f, ok := body["folder_id"].(string); ok && f != "" {
				folderID = &f
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":           docUUID,
				"workspace_id": workspaceID,
				"title":        body["title"],
				"content":      body["content"],
				"revision":     1,
				"folder_id":    folderID,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/docs/"+docUUID:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":           docUUID,
				"workspace_id": workspaceID,
				"title":        "Architecture",
				"content":      "# Current",
				"revision":     revision,
				"folder_id":    folderID,
				"parent_id":    parentID,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/docs/"+docUUID+"/move":
			folderID = nil
			parentID = nil
			if f, ok := body["folder_id"].(string); ok && f != "" {
				folderID = &f
			}
			if p, ok := body["parent_id"].(string); ok && p != "" {
				parentID = &p
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":           docUUID,
				"workspace_id": workspaceID,
				"title":        "Architecture",
				"revision":     revision,
				"folder_id":    folderID,
				"parent_id":    parentID,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/docs/"+docUUID+"/rollback":
			if int(body["expected_revision"].(float64)) != revision {
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": "revision_conflict", "message": "conflict"}})
				return
			}
			revision++
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":           docUUID,
				"workspace_id": workspaceID,
				"title":        "Architecture",
				"content":      "# Restored",
				"revision":     revision,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/doc-folders":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"folders": []map[string]any{{
					"id":           folderA,
					"workspace_id": workspaceID,
					"name":         "Engineering",
					"parent_id":    nil,
					"position":     1000,
				}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/doc-folders":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":           folderA,
				"workspace_id": workspaceID,
				"name":         body["name"],
				"parent_id":    body["parent_id"],
				"position":     1000,
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/doc-folders/"+folderA:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":           folderA,
				"workspace_id": workspaceID,
				"name":         body["name"],
				"parent_id":    nil,
				"position":     200,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/doc-folders/"+folderA+"/move":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":           folderA,
				"workspace_id": workspaceID,
				"name":         "Platform",
				"parent_id":    body["parent_id"],
				"position":     300,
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

	// 1. CLI doc move validations & wire calls.
	if _, err := runCLI(t.Context(), Deps{}, "", "doc", "move", docUUID); err == nil {
		t.Fatal("expected doc move without target to fail")
	}
	if _, err := runCLI(t.Context(), Deps{}, "", "doc", "move", docUUID, "--folder", folderA, "--root"); err == nil {
		t.Fatal("expected doc move with conflicting flags to fail")
	}
	out, err := runCLI(t.Context(), Deps{}, "", "doc", "move", docUUID, "--folder", folderA)
	if err != nil || !strings.Contains(out, folderA) {
		t.Fatalf("doc move --folder = %q, %v", out, err)
	}
	out, err = runCLI(t.Context(), Deps{}, "", "doc", "move", docUUID, "--parent", parentDocID)
	if err != nil || !strings.Contains(out, parentDocID) {
		t.Fatalf("doc move --parent = %q, %v", out, err)
	}
	out, err = runCLI(t.Context(), Deps{}, "", "doc", "move", docUUID, "--root")
	if err != nil || !strings.Contains(out, docUUID) {
		t.Fatalf("doc move --root = %q, %v", out, err)
	}

	// 2. CLI doc restore + rollback alias.
	out, err = runCLI(t.Context(), Deps{}, "", "doc", "restore", docUUID, "--revision", "1")
	if err != nil || !strings.Contains(out, "4") {
		t.Fatalf("doc restore = %q, %v", out, err)
	}
	out, err = runCLI(t.Context(), Deps{}, "", "doc", "rollback", docUUID, "--revision", "2", "--expected-revision", "4")
	if err != nil || !strings.Contains(out, "5") {
		t.Fatalf("doc rollback alias = %q, %v", out, err)
	}

	// 3. CLI doc folder list|create|update|move.
	out, err = runCLI(t.Context(), Deps{}, "", "doc", "folder", "list")
	if err != nil || !strings.Contains(out, "Engineering") {
		t.Fatalf("doc folder list = %q, %v", out, err)
	}
	out, err = runCLI(t.Context(), Deps{}, "", "doc", "folder", "create", "--name", "Engineering")
	if err != nil || !strings.Contains(out, folderA) {
		t.Fatalf("doc folder create = %q, %v", out, err)
	}
	out, err = runCLI(t.Context(), Deps{}, "", "doc", "folder", "update", folderA, "--name", "Platform", "--position", "200")
	if err != nil || !strings.Contains(out, "Platform") {
		t.Fatalf("doc folder update = %q, %v", out, err)
	}
	out, err = runCLI(t.Context(), Deps{}, "", "doc", "folder", "move", folderA, "--parent", folderB)
	if err != nil || !strings.Contains(out, folderB) {
		t.Fatalf("doc folder move --parent = %q, %v", out, err)
	}
	out, err = runCLI(t.Context(), Deps{}, "", "doc", "folder", "move", folderA, "--root")
	if err != nil || !strings.Contains(out, folderA) {
		t.Fatalf("doc folder move --root = %q, %v", out, err)
	}

	// 4. MCP tools: all 8 new doc & folder tools.
	h := startMCPServeHarness(t, Deps{Version: "1.5.0"})
	call := func(id int, name string, args map[string]any) map[string]any {
		t.Helper()
		h.sendLineJSON(t, map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"method":  "tools/call",
			"params":  map[string]any{"name": name, "arguments": args},
		})
		_, payload := decodeToolTextJSON(t, h.readLineJSON(t), false)
		return payload
	}

	listRes := call(1, "baton_doc_list", map[string]any{"folder_id": folderA})
	if _, ok := listRes["docs"]; !ok {
		t.Fatalf("baton_doc_list = %v", listRes)
	}
	createRes := call(2, "baton_doc_create", map[string]any{"title": "MCP Doc", "content": "Hello", "folder_id": folderA})
	if createRes["title"] != "MCP Doc" || createRes["folder_id"] != folderA {
		t.Fatalf("baton_doc_create = %v", createRes)
	}
	moveRes := call(3, "baton_doc_move", map[string]any{"doc_id": docUUID, "root": true})
	if moveRes["folder_id"] != nil {
		t.Fatalf("baton_doc_move = %v", moveRes)
	}
	restoreRes := call(4, "baton_doc_restore", map[string]any{"doc_id": docUUID, "revision": 1})
	if int(restoreRes["revision"].(float64)) != 6 {
		t.Fatalf("baton_doc_restore = %v", restoreRes)
	}
	fListRes := call(5, "baton_doc_folder_list", map[string]any{})
	if _, ok := fListRes["folders"]; !ok {
		t.Fatalf("baton_doc_folder_list = %v", fListRes)
	}
	fCreateRes := call(6, "baton_doc_folder_create", map[string]any{"name": "Specs", "parent_id": folderB})
	if fCreateRes["name"] != "Specs" || fCreateRes["parent_id"] != folderB {
		t.Fatalf("baton_doc_folder_create = %v", fCreateRes)
	}
	fUpdateRes := call(7, "baton_doc_folder_update", map[string]any{"folder_id": folderA, "name": "Renamed"})
	if fUpdateRes["name"] != "Renamed" {
		t.Fatalf("baton_doc_folder_update = %v", fUpdateRes)
	}
	fMoveRes := call(8, "baton_doc_folder_move", map[string]any{"folder_id": folderA, "parent_id": folderB})
	if fMoveRes["parent_id"] != folderB {
		t.Fatalf("baton_doc_folder_move = %v", fMoveRes)
	}

	if err := h.closeAndWait(); err != nil {
		t.Fatal(err)
	}
}
