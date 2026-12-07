package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"baton/server/pkg/agent"
)

const (
	mcpTestAgentOnlineID  = "11111111-1111-4111-8111-111111111111"
	mcpTestAgentOfflineID = "22222222-2222-4222-8222-222222222222"
	mcpTestSquadID        = "33333333-3333-4333-8333-333333333333"
	mcpTestRuntimeOnline  = "44444444-4444-4444-8444-444444444444"
	mcpTestRuntimeOffline = "55555555-5555-4555-8555-555555555555"
	mcpTestProjectID      = "66666666-6666-4666-8666-666666666666"
	mcpTestIssueID        = "77777777-7777-4777-8777-777777777777"
	mcpTestCommentID      = "88888888-8888-4888-8888-888888888888"
	mcpTestUserID         = "99999999-9999-4999-8999-999999999999"
)

type recordedAPIRequest struct {
	Method      string
	Path        string
	RawQuery    string
	WorkspaceID string
	Body        map[string]any
}

type mockMCPBackend struct {
	mu       sync.Mutex
	requests []recordedAPIRequest
	server   *httptest.Server
}

func newMockMCPBackend(t *testing.T) *mockMCPBackend {
	t.Helper()
	b := &mockMCPBackend{}
	cliKind := agent.EngineKinds()[0]

	b.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testToken {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":{"code":"unauthorized","message":"unauthorized"}}`)
			return
		}

		var bodyMap map[string]any
		if r.Body != nil {
			raw, _ := io.ReadAll(r.Body)
			if len(bytes.TrimSpace(raw)) > 0 {
				_ = json.Unmarshal(raw, &bodyMap)
			}
		}

		b.mu.Lock()
		b.requests = append(b.requests, recordedAPIRequest{
			Method:      r.Method,
			Path:        r.URL.Path,
			RawQuery:    r.URL.RawQuery,
			WorkspaceID: r.Header.Get("X-Workspace-ID"),
			Body:        bodyMap,
		})
		b.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")

		if r.Method == http.MethodGet && r.URL.Path == "/api/me" {
			fmt.Fprintf(w, `{"user":{"id":%q,"name":"Ada","email":"ada@example.test"},"workspaces":[{"id":%q,"name":"Alpha Team","slug":"alpha","issue_prefix":"ALP","role":"owner"},{"id":%q,"name":"Beta Team","slug":"beta","issue_prefix":"BET","role":"member"}]}`,
				mcpTestUserID, workspaceID, otherWorkspaceID)
			return
		}

		wsHeader := r.Header.Get("X-Workspace-ID")
		if wsHeader != workspaceID && wsHeader != otherWorkspaceID {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":{"code":"workspace_required","message":"a valid X-Workspace-ID header is required"}}`)
			return
		}

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/issues":
			fmt.Fprintf(w, `{"issues":[{"id":%q,"identifier":"ALP-12","title":"Implement MCP bridge","status_key":"in_progress","priority":"high"}],"next_cursor":null}`, mcpTestIssueID)

		case r.Method == http.MethodGet && r.URL.Path == "/api/issues/ALP-12":
			fmt.Fprintf(w, `{"id":%q,"identifier":"ALP-12","title":"Implement MCP bridge","description":"Full issue body","status_key":"in_progress","priority":"high","attachments":[]}`, mcpTestIssueID)

		case r.Method == http.MethodGet && r.URL.Path == "/api/issues/ALP-404":
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprintf(w, `{"error":{"code":"not_found","message":"issue not found (secret %s)"}}`, testToken)

		case r.Method == http.MethodGet && r.URL.Path == "/api/issues/ALP-12/comments":
			fmt.Fprintf(w, `{"comments":[{"id":%q,"body":"Looks good so far","author":{"type":"member","id":%q}}]}`, mcpTestCommentID, mcpTestUserID)

		case r.Method == http.MethodGet && r.URL.Path == "/api/issues/ALP-12/dependencies":
			fmt.Fprint(w, testDependencies)

		case r.Method == http.MethodPost && r.URL.Path == "/api/issues":
			w.WriteHeader(http.StatusCreated)
			resp := map[string]any{
				"id":          mcpTestIssueID,
				"identifier":  "ALP-13",
				"title":       bodyMap["title"],
				"description": bodyMap["description"],
				"status_key":  bodyMap["status_key"],
				"priority":    bodyMap["priority"],
				"project_id":  bodyMap["project_id"],
				"assignee":    bodyMap["assignee"],
			}
			_ = json.NewEncoder(w).Encode(resp)

		case r.Method == http.MethodPost && r.URL.Path == "/api/issues/ALP-12/move":
			resp := map[string]any{
				"id":         mcpTestIssueID,
				"identifier": "ALP-12",
				"status_key": bodyMap["status_key"],
				"rebalanced": false,
			}
			_ = json.NewEncoder(w).Encode(resp)

		case r.Method == http.MethodPatch && r.URL.Path == "/api/issues/ALP-12":
			resp := map[string]any{
				"id":         mcpTestIssueID,
				"identifier": "ALP-12",
				"assignee":   bodyMap["assignee"],
			}
			_ = json.NewEncoder(w).Encode(resp)

		case r.Method == http.MethodPost && r.URL.Path == "/api/issues/ALP-12/comments":
			w.WriteHeader(http.StatusCreated)
			resp := map[string]any{
				"comment": map[string]any{
					"id":          mcpTestCommentID,
					"body":        bodyMap["body"],
					"reply_to_id": bodyMap["reply_to_id"],
				},
				"triggered_runs": []any{},
				"run_inputs":     []any{},
			}
			_ = json.NewEncoder(w).Encode(resp)

		case r.Method == http.MethodGet && r.URL.Path == "/api/agents":
			fmt.Fprintf(w, `{"agents":[{"id":%q,"name":"Builder","description":"Writes Go code","model":"sonnet","runtime_id":%q},{"id":%q,"name":"Reviewer","description":"Reviews diffs","model":"opus","runtime_id":%q}]}`,
				mcpTestAgentOnlineID, mcpTestRuntimeOnline, mcpTestAgentOfflineID, mcpTestRuntimeOffline)

		case r.Method == http.MethodGet && r.URL.Path == "/api/squads":
			fmt.Fprintf(w, `{"squads":[{"id":%q,"name":"Core Squad","description":"Backend engineering squad","mode":"leader","leader_agent_id":%q,"members":[{"member_type":"agent","member_id":%q,"role":"lead","position":0,"is_leader":true}]}]}`,
				mcpTestSquadID, mcpTestAgentOnlineID, mcpTestAgentOnlineID)

		case r.Method == http.MethodGet && r.URL.Path == "/api/runtimes":
			fmt.Fprintf(w, `{"runtimes":[{"id":%q,"machine_name":"dev-macbook","cli_kind":%q,"online":true,"cli_version":"1.2.3"},{"id":%q,"machine_name":"ci-box","cli_kind":%q,"online":false,"cli_version":"1.2.0"}]}`,
				mcpTestRuntimeOnline, cliKind, mcpTestRuntimeOffline, cliKind)

		default:
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprintf(w, `{"error":{"code":"not_found","message":"unexpected route %s %s"}}`, r.Method, r.URL.Path)
		}
	}))
	t.Cleanup(b.server.Close)
	return b
}

func (b *mockMCPBackend) lastRequest() recordedAPIRequest {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.requests) == 0 {
		return recordedAPIRequest{}
	}
	return b.requests[len(b.requests)-1]
}

type mcpPipeHarness struct {
	inWriter  *io.PipeWriter
	outReader *bufio.Reader
	errBuf    *bytes.Buffer
	waitOnce  sync.Once
	waitErr   error
	done      chan error
}

func (h *mcpPipeHarness) closeAndWait() error {
	_ = h.inWriter.Close()
	h.waitOnce.Do(func() {
		h.waitErr = <-h.done
	})
	return h.waitErr
}

func startMCPServeHarness(t *testing.T, deps Deps, extraArgs ...string) *mcpPipeHarness {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	var errBuf bytes.Buffer

	deps.Out = outW
	deps.Err = &errBuf
	if deps.Version == "" {
		deps.Version = "0.9.0-test"
	}

	root := NewRootCmd(deps)
	root.SetIn(inR)
	root.SetArgs(append([]string{"mcp", "serve"}, extraArgs...))

	done := make(chan error, 1)
	go func() {
		err := root.ExecuteContext(t.Context())
		_ = outW.Close()
		done <- err
	}()

	h := &mcpPipeHarness{
		inWriter:  inW,
		outReader: bufio.NewReader(outR),
		errBuf:    &errBuf,
		done:      done,
	}
	t.Cleanup(func() {
		_ = h.closeAndWait()
	})
	return h
}

func (h *mcpPipeHarness) sendLineJSON(t *testing.T, msg any) {
	t.Helper()
	encoded, err := json.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.inWriter.Write(append(encoded, '\n')); err != nil {
		t.Fatalf("write newline JSON-RPC message: %v", err)
	}
}

func (h *mcpPipeHarness) readLineJSON(t *testing.T) map[string]any {
	t.Helper()
	line, err := h.outReader.ReadBytes('\n')
	if err != nil {
		t.Fatalf("read newline JSON-RPC response: %v (stderr: %s)", err, h.errBuf.String())
	}
	var decoded map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(line), &decoded); err != nil {
		t.Fatalf("unmarshal newline JSON-RPC response %q: %v", string(line), err)
	}
	return decoded
}

func (h *mcpPipeHarness) sendContentLengthJSON(t *testing.T, extraHeader string, msg any) {
	t.Helper()
	encoded, err := json.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	var frame bytes.Buffer
	if extraHeader != "" {
		frame.WriteString(extraHeader)
		frame.WriteString("\r\n")
	}
	fmt.Fprintf(&frame, "Content-Length: %d\r\n\r\n", len(encoded))
	frame.Write(encoded)
	if _, err := h.inWriter.Write(frame.Bytes()); err != nil {
		t.Fatalf("write Content-Length JSON-RPC message: %v", err)
	}
}

func (h *mcpPipeHarness) readContentLengthJSON(t *testing.T) map[string]any {
	t.Helper()
	hdrLine, err := h.outReader.ReadString('\n')
	if err != nil {
		t.Fatalf("read Content-Length header: %v (stderr: %s)", err, h.errBuf.String())
	}
	if !strings.HasPrefix(hdrLine, "Content-Length: ") || !strings.HasSuffix(hdrLine, "\r\n") {
		t.Fatalf("expected Content-Length header with CRLF, got %q", hdrLine)
	}
	lengthStr := strings.TrimSpace(strings.TrimPrefix(hdrLine, "Content-Length:"))
	length, err := strconv.Atoi(lengthStr)
	if err != nil || length <= 0 {
		t.Fatalf("invalid Content-Length %q: %v", lengthStr, err)
	}
	sep, err := h.outReader.ReadString('\n')
	if err != nil || sep != "\r\n" {
		t.Fatalf("expected CRLF header separator, got %q (err=%v)", sep, err)
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(h.outReader, body); err != nil {
		t.Fatalf("read Content-Length body: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("unmarshal Content-Length JSON-RPC response %q: %v", string(body), err)
	}
	return decoded
}

func decodeToolTextJSON(t *testing.T, rpcResp map[string]any, wantError bool) (string, map[string]any) {
	t.Helper()
	if rpcErr, hasErr := rpcResp["error"]; hasErr && rpcErr != nil {
		t.Fatalf("unexpected JSON-RPC protocol error: %v", rpcErr)
	}
	result, ok := rpcResp["result"].(map[string]any)
	if !ok {
		t.Fatalf("missing result object in %v", rpcResp)
	}
	isErrVal, exists := result["isError"]
	if !exists {
		t.Fatalf("expected explicit isError boolean in CallToolResult, got %v", result)
	}
	isErr, ok := isErrVal.(bool)
	if !ok || isErr != wantError {
		t.Fatalf("isError = %v, want %v (result: %v)", isErrVal, wantError, result)
	}
	content, ok := result["content"].([]any)
	if !ok || len(content) != 1 {
		t.Fatalf("expected single content item, got %v", result["content"])
	}
	item, ok := content[0].(map[string]any)
	if !ok || item["type"] != "text" {
		t.Fatalf("expected text content item, got %v", content[0])
	}
	text, _ := item["text"].(string)
	if wantError {
		return text, nil
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		t.Fatalf("expected formatted JSON in tool text, got %q: %v", text, err)
	}
	return text, parsed
}

func TestMCPServeNewlineFramingAllTools(t *testing.T) {
	cfgPath := testHome(t)
	backend := newMockMCPBackend(t)
	writeTestConfig(t, cfgPath, Config{
		ServerURL:   backend.server.URL,
		Token:       testToken,
		WorkspaceID: workspaceID,
	})

	h := startMCPServeHarness(t, Deps{Version: "1.4.2"})

	// 1. initialize (echoes 2025-03-26 when requested)
	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": "2025-03-26",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "test-ide", "version": "1.0.0"},
		},
	})
	initResp := h.readLineJSON(t)
	initResult := initResp["result"].(map[string]any)
	if got := initResult["protocolVersion"]; got != "2025-03-26" {
		t.Fatalf("protocolVersion = %v, want 2025-03-26", got)
	}
	serverInfo := initResult["serverInfo"].(map[string]any)
	if serverInfo["name"] != "baton" || serverInfo["version"] != "1.4.2" {
		t.Fatalf("unexpected serverInfo: %v", serverInfo)
	}

	// 2. notifications/initialized produces no response; follow immediately with ping.
	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"method":  "notifications/initialized",
	})
	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "ping",
	})
	pingResp := h.readLineJSON(t)
	if int(pingResp["id"].(float64)) != 2 {
		t.Fatalf("expected ping response id=2 (confirming notification produced no output), got %v", pingResp)
	}

	// 3. resources/list & prompts/list return Baton resources and prompts.
	h.sendLineJSON(t, map[string]any{"jsonrpc": "2.0", "id": 3, "method": "resources/list"})
	resResp := h.readLineJSON(t)
	if resources := resResp["result"].(map[string]any)["resources"].([]any); len(resources) != 2 {
		t.Fatalf("expected 2 resources, got %v", resources)
	}

	h.sendLineJSON(t, map[string]any{"jsonrpc": "2.0", "id": 4, "method": "prompts/list"})
	promptsResp := h.readLineJSON(t)
	if prompts := promptsResp["result"].(map[string]any)["prompts"].([]any); len(prompts) != 2 {
		t.Fatalf("expected 2 prompts, got %v", prompts)
	}

	// 4. tools/list returns all Baton tools.
	h.sendLineJSON(t, map[string]any{"jsonrpc": "2.0", "id": 5, "method": "tools/list"})
	toolsResp := h.readLineJSON(t)
	rawTools := toolsResp["result"].(map[string]any)["tools"].([]any)
	var toolNames []string
	for _, item := range rawTools {
		tm := item.(map[string]any)
		toolNames = append(toolNames, tm["name"].(string))
		schema := tm["inputSchema"].(map[string]any)
		if schema["type"] != "object" {
			t.Fatalf("tool %s inputSchema.type = %v, want object", tm["name"], schema["type"])
		}
	}
	wantTools := []string{
		"baton_plugin_data_put", "baton_plugin_data_delete", "baton_issue_aggregate",
		"baton_list_workspaces",
		"baton_list_issues",
		"baton_get_issue",
		"baton_download_attachment",
		"baton_create_issue",
		"baton_issue_dependencies",
		"baton_add_issue_dependency",
		"baton_remove_issue_dependency",
		"baton_move_issue",
		"baton_assign_issue",
		"baton_add_comment",
		"baton_list_roster",
		"baton_doc_edit", "baton_doc_history", "baton_doc_search", "baton_doc_comment_list", "baton_doc_comment_add",
		"baton_doc_get",
		"baton_doc_update",
		"baton_wakeup_schedule",
		"baton_wakeup_list",
		"baton_wakeup_cancel",
		"baton_peer_ask",
		"baton_peer_reply",
		"baton_issue_checkpoint",
		"baton_issue_property_list",
		"baton_issue_property_set",
		"baton_update_issue",
		"baton_create_agent",
		"baton_list_runtimes",
		"baton_list_runtime_models",
		"baton_doc_list",
		"baton_doc_create",
		"baton_doc_move",
		"baton_doc_restore",
		"baton_doc_folder_list",
		"baton_doc_folder_create",
		"baton_doc_folder_update",
		"baton_doc_folder_move",
	}
	for _, t := range chiefOpsMCPTools() {
		wantTools = append(wantTools, t.Name)
	}
	if !slices.Equal(toolNames, wantTools) {
		t.Fatalf("tools/list = %v, want %v", toolNames, wantTools)
	}

	// 5. Tool 1: baton_list_workspaces
	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      10,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "baton_list_workspaces",
			"arguments": map[string]any{},
		},
	})
	_, wsPayload := decodeToolTextJSON(t, h.readLineJSON(t), false)
	if wsPayload["default_workspace_id"] != workspaceID {
		t.Fatalf("default_workspace_id = %v, want %s", wsPayload["default_workspace_id"], workspaceID)
	}
	if len(wsPayload["workspaces"].([]any)) != 2 {
		t.Fatalf("expected 2 workspaces, got %v", wsPayload["workspaces"])
	}

	// 6. Tool 2: baton_list_issues (with filters + workspace slug override "beta")
	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      11,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "baton_list_issues",
			"arguments": map[string]any{
				"workspace":   "beta",
				"status":      "in_progress",
				"project_id":  mcpTestProjectID,
				"assignee_id": "agent:" + mcpTestAgentOnlineID,
				"search":      "MCP",
				"limit":       25,
			},
		},
	})
	_, listPayload := decodeToolTextJSON(t, h.readLineJSON(t), false)
	if len(listPayload["issues"].([]any)) != 1 {
		t.Fatalf("expected 1 issue, got %v", listPayload)
	}
	lastReq := backend.lastRequest()
	if lastReq.WorkspaceID != otherWorkspaceID {
		t.Fatalf("expected workspace slug 'beta' to resolve to %s, got %s", otherWorkspaceID, lastReq.WorkspaceID)
	}
	for _, wantParam := range []string{
		"status_key=in_progress",
		"project_id=" + mcpTestProjectID,
		"assignee=agent%3A" + mcpTestAgentOnlineID,
		"q=MCP",
		"limit=25",
	} {
		if !strings.Contains(lastReq.RawQuery, wantParam) {
			t.Fatalf("list issues query %q missing %q", lastReq.RawQuery, wantParam)
		}
	}

	// 7. Tool 3: baton_get_issue (returns both issue and comments)
	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      12,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "baton_get_issue",
			"arguments": map[string]any{"issue": "ALP-12"},
		},
	})
	_, getPayload := decodeToolTextJSON(t, h.readLineJSON(t), false)
	issueObj := getPayload["issue"].(map[string]any)
	commentsArr := getPayload["comments"].([]any)
	if issueObj["identifier"] != "ALP-12" || len(commentsArr) != 1 {
		t.Fatalf("unexpected baton_get_issue payload: %v", getPayload)
	}

	// 8. Tool 4: baton_create_issue (with agent assignment)
	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      13,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "baton_create_issue",
			"arguments": map[string]any{
				"title":         "Wire MCP stdio transport",
				"description":   "Support newline and Content-Length framing",
				"status_key":    "todo",
				"priority":      "high",
				"project_id":    mcpTestProjectID,
				"assignee_type": "agent",
				"assignee_id":   mcpTestAgentOnlineID,
			},
		},
	})
	_, createdPayload := decodeToolTextJSON(t, h.readLineJSON(t), false)
	if createdPayload["identifier"] != "ALP-13" {
		t.Fatalf("unexpected created issue: %v", createdPayload)
	}
	createReq := backend.lastRequest()
	assigneeMap, ok := createReq.Body["assignee"].(map[string]any)
	if !ok || assigneeMap["type"] != "agent" || assigneeMap["id"] != mcpTestAgentOnlineID {
		t.Fatalf("expected polymorphic assignee object on POST /api/issues, got %v", createReq.Body["assignee"])
	}

	// 9. Tool 5: baton_move_issue
	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      14,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "baton_move_issue",
			"arguments": map[string]any{
				"issue":          "ALP-12",
				"status_key":     "in_review",
				"review_summary": "Ready for review",
			},
		},
	})
	_, movedPayload := decodeToolTextJSON(t, h.readLineJSON(t), false)
	if movedPayload["status_key"] != "in_review" {
		t.Fatalf("expected status_key in_review, got %v", movedPayload)
	}
	moveReq := backend.lastRequest()
	if moveReq.Method != http.MethodPost || moveReq.Path != "/api/issues/ALP-12/move" {
		t.Fatalf("unexpected move request: %+v", moveReq)
	}

	// 10. Tool 6: baton_assign_issue (assign to squad, then clear with none)
	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      15,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "baton_assign_issue",
			"arguments": map[string]any{
				"issue":         "ALP-12",
				"assignee_type": "squad",
				"assignee_id":   mcpTestSquadID,
			},
		},
	})
	_, assignedPayload := decodeToolTextJSON(t, h.readLineJSON(t), false)
	assignedActor := assignedPayload["assignee"].(map[string]any)
	if assignedActor["type"] != "squad" || assignedActor["id"] != mcpTestSquadID {
		t.Fatalf("unexpected assigned payload: %v", assignedPayload)
	}

	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      16,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "baton_assign_issue",
			"arguments": map[string]any{
				"issue":         "ALP-12",
				"assignee_type": "none",
			},
		},
	})
	_, unassignedPayload := decodeToolTextJSON(t, h.readLineJSON(t), false)
	if unassignedPayload["assignee"] != nil {
		t.Fatalf("expected nil assignee on unassign, got %v", unassignedPayload["assignee"])
	}

	// 11. Tool 7: baton_add_comment
	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      17,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "baton_add_comment",
			"arguments": map[string]any{
				"issue":       "ALP-12",
				"body":        "@Builder please include unit tests",
				"reply_to_id": mcpTestCommentID,
			},
		},
	})
	_, commentPayload := decodeToolTextJSON(t, h.readLineJSON(t), false)
	commentObj := commentPayload["comment"].(map[string]any)
	if commentObj["body"] != "@Builder please include unit tests" {
		t.Fatalf("unexpected comment response: %v", commentPayload)
	}

	// 12. Tool 8: baton_list_roster (agents + squads + runtime online enrichment)
	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      18,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "baton_list_roster",
			"arguments": map[string]any{},
		},
	})
	_, rosterPayload := decodeToolTextJSON(t, h.readLineJSON(t), false)
	agents := rosterPayload["agents"].([]any)
	if len(agents) != 2 {
		t.Fatalf("expected 2 agents in roster, got %v", agents)
	}
	firstAgent := agents[0].(map[string]any)
	secondAgent := agents[1].(map[string]any)
	if firstAgent["runtime_status"] != "online" || firstAgent["runtime_online"] != true ||
		firstAgent["runtime_machine"] != "dev-macbook" || firstAgent["runtime_cli_kind"] != agent.EngineKinds()[0] {
		t.Fatalf("expected first agent online on dev-macbook, got %v", firstAgent)
	}
	if secondAgent["runtime_status"] != "offline" || secondAgent["runtime_online"] != false {
		t.Fatalf("expected second agent offline, got %v", secondAgent)
	}
	squads := rosterPayload["squads"].([]any)
	if len(squads) != 1 {
		t.Fatalf("expected one squad, got %v", squads)
	}
	squad := squads[0].(map[string]any)
	if squad["leader_runtime_status"] != "online" || squad["leader_runtime_online"] != true {
		t.Fatalf("expected squad leader online, got %v", squad)
	}
	runtimes, ok := rosterPayload["runtimes"].([]any)
	if !ok || len(runtimes) != 2 || runtimes[0].(map[string]any)["id"] != mcpTestRuntimeOnline {
		t.Fatalf("expected runtime list, got %v", rosterPayload["runtimes"])
	}

	// Clean EOF shutdown.
	if err := h.closeAndWait(); err != nil {
		t.Fatalf("mcp serve exited with error: %v", err)
	}
}

func TestMCPServeIssueDependencies(t *testing.T) {
	const path = "/api/issues/ALP-12"
	for _, tc := range []struct {
		name     string
		args     map[string]any
		requests []expectedRequest
		check    func(*testing.T, map[string]any)
	}{
		{
			name:     "baton_issue_dependencies",
			args:     map[string]any{"issue": "ALP-12", "workspace": workspaceID},
			requests: []expectedRequest{{method: "GET", path: path + "/dependencies", response: testDependencies}},
			check: func(t *testing.T, payload map[string]any) {
				waiting, _ := payload["waiting_on"].([]any)
				blocking, _ := payload["blocking"].([]any)
				if len(waiting) != 3 || waiting[0].(map[string]any)["identifier"] != "ALP-9" ||
					len(blocking) != 1 || blocking[0].(map[string]any)["identifier"] != "ALP-13" {
					t.Fatalf("dependencies = %v", payload)
				}
			},
		},
		{
			name:     "baton_add_issue_dependency",
			args:     map[string]any{"issue": testIssueID, "blocker": "ALP-9", "workspace": workspaceID},
			requests: []expectedRequest{{method: "POST", path: "/api/issues/" + testIssueID + "/dependencies", body: `{"blocker":"ALP-9"}`, status: 204}},
		},
		{
			name: "baton_remove_issue_dependency",
			args: map[string]any{"issue": "ALP-12", "blocker": "ALP-9", "workspace": workspaceID},
			requests: []expectedRequest{
				{method: "GET", path: "/api/issues/ALP-9", response: `{"id":"` + testBlockerID + `"}`},
				{method: "DELETE", path: path + "/dependencies/" + testBlockerID, status: 204},
			},
		},
		{
			name: "baton_create_issue",
			args: map[string]any{"title": "Write tests", "depends_on": []string{"ALP-9", testBlockerID}},
			requests: []expectedRequest{{
				method: "POST", path: "/api/issues", body: `{"depends_on":["ALP-9","` + testBlockerID + `"],"title":"Write tests"}`,
				response: testIssue, status: 201,
			}},
		},
		{
			name: "baton_create_issue",
			args: map[string]any{"title": "Write tests", "done_checks": []map[string]any{{"name": "unit", "command": "make test", "timeout_seconds": 60}}},
			requests: []expectedRequest{{
				method: "POST", path: "/api/issues", body: `{"done_checks":[{"name":"unit","command":"make test","timeout_seconds":60}],"title":"Write tests"}`,
				response: testIssue, status: 201,
			}},
		},
		{
			name: "baton_get_issue",
			args: map[string]any{"issue": "ALP-12"},
			requests: []expectedRequest{
				{method: "GET", path: path, response: strings.TrimSuffix(testIssue, "}") + `,"waiting_count":2}`},
				{method: "GET", path: path + "/dependencies", response: testDependencies},
				{method: "GET", path: path + "/comments", response: `{"comments":[]}`},
			},
			check: func(t *testing.T, payload map[string]any) {
				issue, _ := payload["issue"].(map[string]any)
				waiting, _ := issue["waiting_on"].([]any)
				if issue["waiting_count"] != float64(2) || len(waiting) != 2 ||
					waiting[0].(map[string]any)["identifier"] != "ALP-9" || waiting[1].(map[string]any)["identifier"] != "ALP-8" ||
					waiting[1].(map[string]any)["state"] != "cancelled" {
					t.Fatalf("blocked issue = %v", payload)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			issueTestServer(t, tc.requests...)
			h := startMCPServeHarness(t, Deps{})
			h.sendLineJSON(t, map[string]any{
				"jsonrpc": "2.0", "id": 1, "method": "tools/call",
				"params": map[string]any{"name": tc.name, "arguments": tc.args},
			})
			_, payload := decodeToolTextJSON(t, h.readLineJSON(t), false)
			if tc.check != nil {
				tc.check(t, payload)
			}
			if err := h.closeAndWait(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestMCPListRosterRuntimeStatus(t *testing.T) {
	const runToken = "bat_run_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	for _, tc := range []struct {
		name         string
		token        string
		agents       string
		runtimeCode  int
		wantStatuses []string
		wantRuntimes bool
	}{
		{
			name:  "run token",
			token: runToken,
			agents: `{"agents":[{"id":"leader","runtime_status":"online"},` +
				`{"id":"offline","runtime_status":"offline"},{"id":"unbound","runtime_status":"unbound"},` +
				`{"id":"missing"},{"id":"unrecognized","runtime_status":"warming_up"}]}`,
			wantStatuses: []string{"online", "offline", "unbound", "unknown", "unknown"},
		},
		{
			name:         "run token with old server",
			token:        runToken,
			agents:       `{"agents":[{"id":"leader"}]}`,
			wantStatuses: []string{"unknown"},
		},
		{
			name:         "PAT with unauthorized runtime list",
			token:        testToken,
			runtimeCode:  http.StatusUnauthorized,
			wantStatuses: []string{"unknown", "unbound"},
		},
		{
			name:         "PAT with forbidden runtime list",
			token:        testToken,
			runtimeCode:  http.StatusForbidden,
			wantStatuses: []string{"unknown", "unbound"},
		},
		{
			name:         "PAT with missing runtime list endpoint",
			token:        testToken,
			runtimeCode:  http.StatusNotFound,
			wantStatuses: []string{"unknown", "unbound"},
		},
		{
			name:         "PAT with empty runtime list",
			token:        testToken,
			runtimeCode:  http.StatusOK,
			wantStatuses: []string{"offline", "unbound"},
			wantRuntimes: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfgPath := testHome(t)
			t.Setenv("BATON_RUN_ENV_FILE", "")
			var paths []string
			var pathsMu sync.Mutex
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				pathsMu.Lock()
				paths = append(paths, r.URL.Path)
				pathsMu.Unlock()
				if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer "+tc.token || r.Header.Get("X-Workspace-ID") != workspaceID {
					http.Error(w, `{"error":{"message":"unexpected request"}}`, http.StatusBadRequest)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/agents":
					agents := tc.agents
					if agents == "" {
						agents = `{"agents":[{"id":"leader","runtime_id":"runtime"},{"id":"unbound"}]}`
					}
					fmt.Fprint(w, agents)
				case "/api/squads":
					fmt.Fprint(w, `{"squads":[{"id":"squad","leader_agent_id":"leader"}]}`)
				case "/api/runtimes":
					if tc.runtimeCode == http.StatusOK {
						fmt.Fprint(w, `{"runtimes":[]}`)
						return
					}
					if tc.runtimeCode != 0 {
						w.WriteHeader(tc.runtimeCode)
						fmt.Fprint(w, `{"error":{"message":"runtimes unavailable"}}`)
						return
					}
					fallthrough
				default:
					http.Error(w, `{"error":{"message":"unexpected route"}}`, http.StatusNotFound)
				}
			}))
			t.Cleanup(backend.Close)
			if tc.token == runToken {
				t.Setenv("BATON_RUN_TOKEN", runToken)
				t.Setenv("BATON_API_URL", backend.URL)
				t.Setenv("BATON_WORKSPACE_ID", workspaceID)
			} else {
				t.Setenv("BATON_RUN_TOKEN", "")
				writeTestConfig(t, cfgPath, Config{ServerURL: backend.URL, Token: testToken, WorkspaceID: workspaceID})
			}

			h := startMCPServeHarness(t, Deps{})
			h.sendLineJSON(t, map[string]any{
				"jsonrpc": "2.0", "id": 1, "method": "tools/call",
				"params": map[string]any{"name": "baton_list_roster", "arguments": map[string]any{}},
			})
			response := h.readLineJSON(t)
			if err := h.closeAndWait(); err != nil {
				t.Fatal(err)
			}
			wantPaths := []string{"/api/agents", "/api/squads"}
			if tc.runtimeCode != 0 {
				wantPaths = append(wantPaths, "/api/runtimes")
			}
			pathsMu.Lock()
			gotPaths := slices.Clone(paths)
			pathsMu.Unlock()
			if !slices.Equal(gotPaths, wantPaths) {
				t.Errorf("request paths = %v, want %v", gotPaths, wantPaths)
			}

			_, roster := decodeToolTextJSON(t, response, false)
			checkStatus := func(entry map[string]any, prefix, want string) {
				t.Helper()
				if got := entry[prefix+"status"]; got != want {
					t.Errorf("%sstatus = %v, want %s (entry: %v)", prefix, got, want, entry)
				}
				got, present := entry[prefix+"online"]
				if want == "unknown" {
					if present {
						t.Errorf("%sonline = %v, want key omitted (entry: %v)", prefix, got, entry)
					}
				} else if got != (want == "online") {
					t.Errorf("%sonline = %v, want %t (entry: %v)", prefix, got, want == "online", entry)
				}
			}
			agents := roster["agents"].([]any)
			if len(agents) != len(tc.wantStatuses) {
				t.Fatalf("agents = %v, want %d agents", agents, len(tc.wantStatuses))
			}
			for i, want := range tc.wantStatuses {
				checkStatus(agents[i].(map[string]any), "runtime_", want)
			}
			squads := roster["squads"].([]any)
			if len(squads) != 1 {
				t.Fatalf("squads = %v, want one squad", squads)
			}
			checkStatus(squads[0].(map[string]any), "leader_runtime_", tc.wantStatuses[0])
			if got, exists := roster["runtimes"]; tc.wantRuntimes {
				if list, ok := got.([]any); !ok || len(list) != 0 {
					t.Errorf("runtimes = %v, want an empty array", got)
				}
			} else if exists {
				t.Errorf("runtimes = %v, want key omitted", got)
			}
		})
	}
}

func TestMCPServeContentLengthFramingAndPrecedence(t *testing.T) {
	cfgPath := testHome(t)
	backend := newMockMCPBackend(t)
	writeTestConfig(t, cfgPath, Config{
		ServerURL:   backend.server.URL,
		Token:       testToken,
		WorkspaceID: workspaceID,
	})

	// Pin --workspace beta on CLI; verify CLI --workspace beats tool workspace="alpha" and default workspaceID!
	h := startMCPServeHarness(t, Deps{Version: "2.0.0"}, "--workspace", "beta")

	// 1. initialize with Content-Length + Content-Type headers and unknown protocol version (falls back to 2024-11-05)
	h.sendContentLengthJSON(t, "Content-Type: application/vscode-jsonrpc; charset=utf-8", map[string]any{
		"jsonrpc": "2.0",
		"id":      "init-1",
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": "2024-10-07",
		},
	})
	initResp := h.readContentLengthJSON(t)
	if initResp["id"] != "init-1" {
		t.Fatalf("id = %v, want init-1", initResp["id"])
	}
	initResult := initResp["result"].(map[string]any)
	if initResult["protocolVersion"] != "2024-11-05" {
		t.Fatalf("protocolVersion = %v, want fallback 2024-11-05", initResult["protocolVersion"])
	}

	// 2. Notification in Content-Length mode emits nothing.
	h.sendContentLengthJSON(t, "", map[string]any{
		"jsonrpc": "2.0",
		"method":  "notifications/initialized",
	})

	// 3. tools/call in Content-Length mode: pass workspace="alpha", but CLI --workspace="beta" wins!
	h.sendContentLengthJSON(t, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      "call-1",
		"method":  "tools/call",
		"params": map[string]any{
			"name": "baton_list_issues",
			"arguments": map[string]any{
				"workspace": "alpha",
				"limit":     10,
			},
		},
	})
	callResp := h.readContentLengthJSON(t)
	_, _ = decodeToolTextJSON(t, callResp, false)
	if gotWS := backend.lastRequest().WorkspaceID; gotWS != otherWorkspaceID {
		t.Fatalf("--workspace flag did not take precedence: X-Workspace-ID = %s, want %s", gotWS, otherWorkspaceID)
	}

	// 4. Domain 404 error returns isError=true AND redacts leaked tokens while keeping exact Content-Length framing!
	h.sendContentLengthJSON(t, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      "call-404",
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "baton_get_issue",
			"arguments": map[string]any{"issue": "ALP-404"},
		},
	})
	errToolResp := h.readContentLengthJSON(t)
	errText, _ := decodeToolTextJSON(t, errToolResp, true)
	if !strings.Contains(errText, "404") {
		t.Fatalf("expected 404 details in tool error text, got %q", errText)
	}
	if strings.Contains(errText, testToken) {
		t.Fatalf("tool error leaked Baton token: %q", errText)
	}

	// 5. Unknown method and unknown tool return standard JSON-RPC errors.
	h.sendContentLengthJSON(t, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      "bad-method",
		"method":  "unknown/method",
	})
	badMethodResp := h.readContentLengthJSON(t)
	if code := int(badMethodResp["error"].(map[string]any)["code"].(float64)); code != jsonRPCMethodNotFound {
		t.Fatalf("unknown method error code = %d, want %d", code, jsonRPCMethodNotFound)
	}

	h.sendContentLengthJSON(t, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      "bad-tool",
		"method":  "tools/call",
		"params":  map[string]any{"name": "nonexistent_tool", "arguments": map[string]any{}},
	})
	badToolResp := h.readContentLengthJSON(t)
	if code := int(badToolResp["error"].(map[string]any)["code"].(float64)); code != jsonRPCInvalidParams {
		t.Fatalf("unknown tool error code = %d, want %d", code, jsonRPCInvalidParams)
	}

	// 6. Auto-detect switching back to newline-delimited framing on the same stream!
	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      "line-ping",
		"method":  "ping",
	})
	linePing := h.readLineJSON(t)
	if linePing["id"] != "line-ping" {
		t.Fatalf("expected newline-framed ping response, got %v", linePing)
	}

	if err := h.closeAndWait(); err != nil {
		t.Fatalf("mcp serve exited with error: %v", err)
	}
}

func TestMCPConnectAllTargetsAndNonDestructiveMerge(t *testing.T) {
	cfgPath := testHome(t)
	fakeHome := t.TempDir()
	workDir := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("USERPROFILE", fakeHome)
	t.Setenv("APPDATA", filepath.Join(fakeHome, "AppData", "Roaming"))

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(workDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	writeTestConfig(t, cfgPath, Config{
		ServerURL:   "https://baton.example.test",
		Token:       testToken,
		WorkspaceID: workspaceID,
	})

	fakeExe := "/opt/baton/bin/baton"
	makeDeps := func(goos string) Deps {
		return Deps{
			goos: goos,
			Executable: func() (string, error) {
				return fakeExe, nil
			},
		}
	}

	cases := []struct {
		name     string
		target   string
		goos     string
		wantPath string
		topKey   string
		wantType string
	}{
		{
			name:     "cursor",
			target:   "cursor",
			goos:     "darwin",
			wantPath: filepath.Join(fakeHome, ".cursor", "mcp.json"),
			topKey:   "mcpServers",
		},
		{
			name:     "claude-desktop darwin",
			target:   "claude-desktop",
			goos:     "darwin",
			wantPath: filepath.Join(fakeHome, "Library", "Application Support", "Claude", "claude_desktop_config.json"),
			topKey:   "mcpServers",
		},
		{
			name:     "claude-desktop windows",
			target:   "claude-desktop",
			goos:     "windows",
			wantPath: filepath.Join(fakeHome, "AppData", "Roaming", "Claude", "claude_desktop_config.json"),
			topKey:   "mcpServers",
		},
		{
			name:     "claude-desktop linux",
			target:   "claude-desktop",
			goos:     "linux",
			wantPath: filepath.Join(fakeHome, ".config", "Claude", "claude_desktop_config.json"),
			topKey:   "mcpServers",
		},
		{
			name:     "claude-code",
			target:   "claude-code",
			goos:     "darwin",
			wantPath: filepath.Join(fakeHome, ".claude.json"),
			topKey:   "mcpServers",
		},
		{
			name:     "vscode",
			target:   "vscode",
			goos:     "darwin",
			wantPath: filepath.Join(".vscode", "mcp.json"),
			topKey:   "servers",
			wantType: "stdio",
		},
		{
			name:     "windsurf",
			target:   "windsurf",
			goos:     "darwin",
			wantPath: filepath.Join(fakeHome, ".codeium", "windsurf", "mcp_config.json"),
			topKey:   "mcpServers",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Seed existing config with unrelated top-level keys and another MCP server to verify non-destructive merge!
			if err := os.MkdirAll(filepath.Dir(tc.wantPath), 0o755); err != nil {
				t.Fatal(err)
			}
			seed := map[string]any{
				"theme":         "dark",
				"schemaVersion": 42,
				tc.topKey: map[string]any{
					"existing-tool": map[string]any{
						"command": "npx",
						"args":    []string{"-y", "@example/mcp"},
					},
				},
			}
			seedBytes, _ := json.MarshalIndent(seed, "", "  ")
			if err := os.WriteFile(tc.wantPath, seedBytes, 0o600); err != nil {
				t.Fatal(err)
			}

			out, err := runCLI(t.Context(), makeDeps(tc.goos), "", "mcp", "connect", tc.target, "--server", "https://custom.baton.test")
			if err != nil {
				t.Fatalf("mcp connect %s failed: %v (output: %q)", tc.target, err, out)
			}
			if !strings.Contains(out, tc.wantPath) {
				t.Fatalf("expected output %q to mention updated path %q", out, tc.wantPath)
			}

			written, err := os.ReadFile(tc.wantPath)
			if err != nil {
				t.Fatalf("read %s: %v", tc.wantPath, err)
			}
			var parsed map[string]any
			dec := json.NewDecoder(bytes.NewReader(written))
			dec.UseNumber()
			if err := dec.Decode(&parsed); err != nil {
				t.Fatalf("decode %s: %v", tc.wantPath, err)
			}

			if parsed["theme"] != "dark" || parsed["schemaVersion"].(json.Number).String() != "42" {
				t.Fatalf("existing top-level keys were not preserved: %v", parsed)
			}
			servers := parsed[tc.topKey].(map[string]any)
			if _, ok := servers["existing-tool"]; !ok {
				t.Fatalf("existing MCP server entry was lost: %v", servers)
			}
			batonEntry, ok := servers["baton"].(map[string]any)
			if !ok {
				t.Fatalf("missing baton entry in %v", servers)
			}
			if batonEntry["command"] != fakeExe {
				t.Fatalf("command = %v, want %q", batonEntry["command"], fakeExe)
			}
			if tc.wantType != "" && batonEntry["type"] != tc.wantType {
				t.Fatalf("type = %v, want %q", batonEntry["type"], tc.wantType)
			}
			if tc.wantType == "" && batonEntry["type"] != nil {
				t.Fatalf("unexpected type field on non-vscode target: %v", batonEntry)
			}

			gotArgs := make([]string, 0)
			for _, item := range batonEntry["args"].([]any) {
				gotArgs = append(gotArgs, item.(string))
			}
			wantArgs := []string{"mcp", "serve", "--workspace", workspaceID, "--server", "https://custom.baton.test"}
			if !slices.Equal(gotArgs, wantArgs) {
				t.Fatalf("args = %v, want %v", gotArgs, wantArgs)
			}
		})
	}
}

func TestMCPConnectPrintJSONAndErrorCodes(t *testing.T) {
	testHome(t)
	tempDir := t.TempDir()
	nonExistentCfg := filepath.Join(tempDir, "nested", "mcp.json")

	deps := Deps{
		Executable: func() (string, error) { return "/usr/local/bin/baton", nil },
	}

	// 1. --print outputs snippet without touching disk.
	printOut, err := runCLI(t.Context(), deps, "",
		"mcp", "connect", "vscode",
		"--workspace", "alpha",
		"--server-name", "baton-local",
		"--config-path", nonExistentCfg,
		"--print",
	)
	if err != nil {
		t.Fatalf("mcp connect --print failed: %v", err)
	}
	if _, statErr := os.Stat(nonExistentCfg); !os.IsNotExist(statErr) {
		t.Fatalf("--print must not create %s", nonExistentCfg)
	}
	var snippet map[string]any
	if err := json.Unmarshal([]byte(printOut), &snippet); err != nil {
		t.Fatalf("unmarshal --print output %q: %v", printOut, err)
	}
	vscodeEntry := snippet["servers"].(map[string]any)["baton-local"].(map[string]any)
	if vscodeEntry["type"] != "stdio" || vscodeEntry["command"] != "/usr/local/bin/baton" {
		t.Fatalf("unexpected --print vscode entry: %v", vscodeEntry)
	}

	// 2. --json mode writes file and prints structured JSON summary.
	jsonOut, err := runCLI(t.Context(), deps, "",
		"mcp", "connect", "cursor",
		"--workspace", "alpha",
		"--server-name", "baton-local",
		"--config-path", nonExistentCfg,
		"--json",
	)
	if err != nil {
		t.Fatalf("mcp connect --json failed: %v", err)
	}
	var summary map[string]any
	if err := json.Unmarshal([]byte(jsonOut), &summary); err != nil {
		t.Fatalf("unmarshal --json output %q: %v", jsonOut, err)
	}
	if summary["target"] != "cursor" || summary["server_name"] != "baton-local" || summary["config_path"] != nonExistentCfg {
		t.Fatalf("unexpected --json summary: %v", summary)
	}
	if _, statErr := os.Stat(nonExistentCfg); statErr != nil {
		t.Fatalf("expected %s to be created: %v", nonExistentCfg, statErr)
	}

	// 3. Invalid target, missing target, invalid --server URL, and corrupt JSON config all exit with ExitUsage (2).
	for _, tc := range []struct {
		name string
		args []string
		prep func()
	}{
		{
			name: "unknown target",
			args: []string{"mcp", "connect", "emacs"},
		},
		{
			name: "missing target",
			args: []string{"mcp", "connect"},
		},
		{
			name: "empty server name",
			args: []string{"mcp", "connect", "cursor", "--server-name", "   "},
		},
		{
			name: "invalid server URL on connect",
			args: []string{"mcp", "connect", "cursor", "--server", "ftp://bad.example"},
		},
		{
			name: "invalid server URL on serve",
			args: []string{"mcp", "serve", "--server", "not-a-url"},
		},
		{
			name: "corrupt target JSON file",
			args: []string{"mcp", "connect", "cursor", "--config-path", filepath.Join(tempDir, "corrupt.json")},
			prep: func() {
				_ = os.WriteFile(filepath.Join(tempDir, "corrupt.json"), []byte("{not json"), 0o600)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.prep != nil {
				tc.prep()
			}
			_, cmdErr := runCLI(t.Context(), deps, "", tc.args...)
			if got := ExitCode(cmdErr); got != ExitUsage {
				t.Fatalf("%s: ExitCode(%v) = %d, want %d (ExitUsage)", tc.name, cmdErr, got, ExitUsage)
			}
		})
	}
}

func TestMCPServeResourcesAndPrompts(t *testing.T) {
	cfgPath := testHome(t)
	backend := newMockMCPBackend(t)
	writeTestConfig(t, cfgPath, Config{
		ServerURL:   backend.server.URL,
		Token:       testToken,
		WorkspaceID: workspaceID,
	})

	h := startMCPServeHarness(t, Deps{Version: "1.5.0"})

	// Initialize advertises tools, resources, and prompts capabilities.
	h.sendLineJSON(t, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"})
	initResp := h.readLineJSON(t)
	caps := initResp["result"].(map[string]any)["capabilities"].(map[string]any)
	for _, key := range []string{"tools", "resources", "prompts"} {
		if _, ok := caps[key]; !ok {
			t.Fatalf("initialize capabilities missing %q: %v", key, caps)
		}
	}

	// resources/read baton://workspace/roster
	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "resources/read",
		"params":  map[string]any{"uri": "baton://workspace/roster"},
	})
	rosterResp := h.readLineJSON(t)
	rosterContents := rosterResp["result"].(map[string]any)["contents"].([]any)
	if len(rosterContents) != 1 {
		t.Fatalf("roster contents = %v", rosterContents)
	}
	rosterEntry := rosterContents[0].(map[string]any)
	if rosterEntry["uri"] != "baton://workspace/roster" || rosterEntry["mimeType"] != "application/json" {
		t.Fatalf("unexpected roster resource metadata: %v", rosterEntry)
	}
	var rosterData map[string]any
	if err := json.Unmarshal([]byte(rosterEntry["text"].(string)), &rosterData); err != nil {
		t.Fatalf("invalid roster JSON: %v", err)
	}
	if len(rosterData["agents"].([]any)) != 2 || len(rosterData["squads"].([]any)) != 1 {
		t.Fatalf("unexpected roster resource payload: %v", rosterData)
	}

	// resources/read baton://issues/open
	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "resources/read",
		"params":  map[string]any{"uri": "baton://issues/open"},
	})
	issuesResp := h.readLineJSON(t)
	issuesContents := issuesResp["result"].(map[string]any)["contents"].([]any)
	var issuesData map[string]any
	if err := json.Unmarshal([]byte(issuesContents[0].(map[string]any)["text"].(string)), &issuesData); err != nil {
		t.Fatalf("invalid issues JSON: %v", err)
	}
	if len(issuesData["issues"].([]any)) != 1 {
		t.Fatalf("unexpected open issues resource: %v", issuesData)
	}

	// Unknown resource returns InvalidParams.
	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      4,
		"method":  "resources/read",
		"params":  map[string]any{"uri": "baton://unknown"},
	})
	badRes := h.readLineJSON(t)
	if int(badRes["error"].(map[string]any)["code"].(float64)) != jsonRPCInvalidParams {
		t.Fatalf("expected invalid params for unknown resource, got %v", badRes)
	}

	// prompts/get baton_deliver_issue
	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      5,
		"method":  "prompts/get",
		"params": map[string]any{
			"name":      "baton_deliver_issue",
			"arguments": map[string]any{"issue": "ALP-12"},
		},
	})
	deliverResp := h.readLineJSON(t)
	deliverMsgs := deliverResp["result"].(map[string]any)["messages"].([]any)
	deliverText := deliverMsgs[0].(map[string]any)["content"].(map[string]any)["text"].(string)
	if !strings.Contains(deliverText, "ALP-12") || !strings.Contains(deliverText, "baton_get_issue") {
		t.Fatalf("unexpected baton_deliver_issue prompt: %q", deliverText)
	}

	// prompts/get baton_deliver_issue without required issue arg returns InvalidParams.
	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      6,
		"method":  "prompts/get",
		"params":  map[string]any{"name": "baton_deliver_issue"},
	})
	missingArgResp := h.readLineJSON(t)
	if int(missingArgResp["error"].(map[string]any)["code"].(float64)) != jsonRPCInvalidParams {
		t.Fatalf("expected invalid params for missing issue arg, got %v", missingArgResp)
	}

	// prompts/get baton_review_pr
	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      7,
		"method":  "prompts/get",
		"params": map[string]any{
			"name":      "baton_review_pr",
			"arguments": map[string]any{"issue": "ALP-12"},
		},
	})
	reviewResp := h.readLineJSON(t)
	reviewMsgs := reviewResp["result"].(map[string]any)["messages"].([]any)
	reviewText := reviewMsgs[0].(map[string]any)["content"].(map[string]any)["text"].(string)
	if !strings.Contains(reviewText, "ALP-12") || !strings.Contains(reviewText, "Security") {
		t.Fatalf("unexpected baton_review_pr prompt: %q", reviewText)
	}

	if err := h.closeAndWait(); err != nil {
		t.Fatalf("mcp serve exited with error: %v", err)
	}
}

func TestMCPServeChatScopeEnforcement(t *testing.T) {
	cfgPath := testHome(t)
	backend := newMockMCPBackend(t)
	writeTestConfig(t, cfgPath, Config{
		ServerURL:   backend.server.URL,
		Token:       testToken,
		WorkspaceID: workspaceID,
	})

	// Regular agent in chat scope: restricted to read-only tools.
	t.Setenv("BATON_RUN_SCOPE", "chat")
	t.Setenv("BATON_IS_CHIEF", "")
	h := startMCPServeHarness(t, Deps{Version: "1.5.0"})

	h.sendLineJSON(t, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	toolsResp := h.readLineJSON(t)
	rawTools := toolsResp["result"].(map[string]any)["tools"].([]any)
	var names []string
	for _, item := range rawTools {
		names = append(names, item.(map[string]any)["name"].(string))
	}
	wantReadOnly := []string{
		"baton_plugin_data_put", "baton_plugin_data_delete", "baton_issue_aggregate",
		"baton_list_workspaces", "baton_list_issues", "baton_get_issue", "baton_download_attachment", "baton_issue_dependencies", "baton_list_roster",
		"baton_doc_edit", "baton_doc_history", "baton_doc_search", "baton_doc_comment_list", "baton_doc_comment_add",
		"baton_doc_get", "baton_doc_update",
		"baton_wakeup_schedule", "baton_wakeup_list", "baton_wakeup_cancel", "baton_issue_property_list",
		"baton_doc_list", "baton_doc_create", "baton_doc_move", "baton_doc_restore",
		"baton_doc_folder_list", "baton_doc_folder_create", "baton_doc_folder_update", "baton_doc_folder_move",
	}
	for _, t := range chiefOpsMCPTools() {
		if isChiefOpsReadOnlyMCPTool(t.Name) {
			wantReadOnly = append(wantReadOnly, t.Name)
		}
	}
	if !slices.Equal(names, wantReadOnly) {
		t.Fatalf("chat scope tools/list = %v, want %v", names, wantReadOnly)
	}

	// Write tool calls are rejected locally without touching the backend API.
	for i, writeTool := range []string{
		"baton_create_issue", "baton_move_issue", "baton_assign_issue", "baton_add_comment",
		"baton_add_issue_dependency", "baton_remove_issue_dependency",
		"baton_update_issue", "baton_create_agent", "baton_list_runtimes", "baton_list_runtime_models", "baton_issue_property_set",
	} {
		h.sendLineJSON(t, map[string]any{
			"jsonrpc": "2.0",
			"id":      10 + i,
			"method":  "tools/call",
			"params":  map[string]any{"name": writeTool, "arguments": map[string]any{}},
		})
		errText, _ := decodeToolTextJSON(t, h.readLineJSON(t), true)
		if !strings.Contains(errText, "read-only chat scope") {
			t.Fatalf("%s errText = %q, want read-only chat scope message", writeTool, errText)
		}
	}
	if reqCount := len(backend.requests); reqCount != 0 {
		t.Fatalf("blocked chat write tools made %d backend requests", reqCount)
	}

	// Read-only tool still works in chat scope.
	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      20,
		"method":  "tools/call",
		"params":  map[string]any{"name": "baton_list_issues", "arguments": map[string]any{}},
	})
	_, listPayload := decodeToolTextJSON(t, h.readLineJSON(t), false)
	if len(listPayload["issues"].([]any)) != 1 {
		t.Fatalf("expected read-only baton_list_issues to succeed, got %v", listPayload)
	}
	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      21,
		"method":  "tools/call",
		"params":  map[string]any{"name": "baton_issue_dependencies", "arguments": map[string]any{"issue": "ALP-12"}},
	})
	_, deps := decodeToolTextJSON(t, h.readLineJSON(t), false)
	if len(deps["waiting_on"].([]any)) != 3 {
		t.Fatalf("expected read-only baton_issue_dependencies to succeed, got %v", deps)
	}
	if err := h.closeAndWait(); err != nil {
		t.Fatal(err)
	}

	// Chief of Staff in chat scope retains full tool access.
	t.Setenv("BATON_RUN_SCOPE", "chat")
	t.Setenv("BATON_IS_CHIEF", "1")
	chief := startMCPServeHarness(t, Deps{Version: "1.5.0"})
	chief.sendLineJSON(t, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	chiefTools := chief.readLineJSON(t)["result"].(map[string]any)["tools"].([]any)
	if len(chiefTools) != len(batonMCPTools()) {
		t.Fatalf("chief chat scope tools/list count = %d, want %d", len(chiefTools), len(batonMCPTools()))
	}
	chief.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "baton_create_issue",
			"arguments": map[string]any{"title": "Chief issue"},
		},
	})
	_, created := decodeToolTextJSON(t, chief.readLineJSON(t), false)
	if created["identifier"] != "ALP-13" {
		t.Fatalf("chief create issue = %v", created)
	}
	if err := chief.closeAndWait(); err != nil {
		t.Fatal(err)
	}
}

func TestPeerToolDescriptionsNameTheRoutingSyntax(t *testing.T) {
	required := map[string]string{"baton_add_comment": "[Name](mention://agent/<uuid>)", "baton_peer_ask": "end this turn"}
	for _, tool := range batonMCPTools() {
		if phrase, ok := required[tool.Name]; ok && strings.Contains(tool.Description, phrase) {
			delete(required, tool.Name)
		}
	}
	if len(required) != 0 {
		t.Fatalf("missing tool instructions: %v", required)
	}
}

// A squad leader run may reassign the sub-issues of its own issue; the server decides target scope, while ordinary runs have baton_assign_issue withheld.
func TestMCPAssignIssueFromRun(t *testing.T) {
	testHome(t)
	runToken := "bat_run_" + strings.Repeat("a", 40)
	var got recordedAPIRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+runToken || r.Method != http.MethodPatch || r.URL.Path != "/api/issues/ALP-12" {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprintf(w, `{"error":{"code":"not_found","message":"unexpected %s %s"}}`, r.Method, r.URL.Path)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		got = recordedAPIRequest{Method: r.Method, Path: r.URL.Path, Body: body}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": mcpTestIssueID, "identifier": "ALP-12", "assignee": body["assignee"]})
	}))
	t.Cleanup(server.Close)
	t.Setenv("BATON_RUN_TOKEN", runToken)
	t.Setenv("BATON_API_URL", server.URL)
	t.Setenv("BATON_WORKSPACE_ID", workspaceID)
	t.Setenv("BATON_RUN_SCOPE", "issue")
	t.Setenv("BATON_IS_SQUAD_LEADER", "1")
	h := startMCPServeHarness(t, Deps{Version: "1.5.0"})
	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "baton_assign_issue",
			"arguments": map[string]any{"issue": "ALP-12", "assignee_type": "agent", "assignee_id": mcpTestAgentOnlineID},
		},
	})
	_, assigned := decodeToolTextJSON(t, h.readLineJSON(t), false)
	if actor, _ := assigned["assignee"].(map[string]any); actor["id"] != mcpTestAgentOnlineID {
		t.Fatalf("assign from run = %v", assigned)
	}
	if actor, _ := got.Body["assignee"].(map[string]any); got.Method != http.MethodPatch || actor["type"] != "agent" {
		t.Fatalf("unexpected assign request: %+v", got)
	}
	if err := h.closeAndWait(); err != nil {
		t.Fatal(err)
	}
}
