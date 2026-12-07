package handler_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/cli"
	"baton/server/pkg/protocol"
)

type recordedStatus struct {
	method string
	path   string
	status int
}

type statusRecordingTransport struct {
	base http.RoundTripper
	mu   sync.Mutex
	seen []recordedStatus
}

func (t *statusRecordingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	resp, err := base.RoundTrip(req)
	if err == nil && resp != nil {
		t.mu.Lock()
		t.seen = append(t.seen, recordedStatus{
			method: req.Method,
			path:   req.URL.Path,
			status: resp.StatusCode,
		})
		t.mu.Unlock()
	}
	return resp, err
}

func (t *statusRecordingTransport) take() []recordedStatus {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := slices.Clone(t.seen)
	t.seen = nil
	return out
}

type mcpRoleTestSession struct {
	inW      *io.PipeWriter
	outR     *bufio.Reader
	errBuf   *bytes.Buffer
	done     chan error
	waitOnce sync.Once
	waitErr  error
	nextID   int
}

func startMCPRoleSession(t *testing.T, httpClient *http.Client) *mcpRoleTestSession {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	var errBuf bytes.Buffer

	root := cli.NewRootCmd(cli.Deps{
		Out:        outW,
		Err:        &errBuf,
		Version:    "1.5.0-test",
		HTTPClient: httpClient,
	})
	root.SetIn(inR)
	root.SetArgs([]string{"mcp", "serve"})

	done := make(chan error, 1)
	go func() {
		err := root.ExecuteContext(t.Context())
		_ = outW.Close()
		done <- err
	}()

	s := &mcpRoleTestSession{
		inW:    inW,
		outR:   bufio.NewReader(outR),
		errBuf: &errBuf,
		done:   done,
	}
	t.Cleanup(func() {
		_ = s.close()
	})
	return s
}

func (s *mcpRoleTestSession) close() error {
	_ = s.inW.Close()
	s.waitOnce.Do(func() {
		s.waitErr = <-s.done
	})
	return s.waitErr
}

func (s *mcpRoleTestSession) call(t *testing.T, method string, params any) map[string]any {
	t.Helper()
	s.nextID++
	req := map[string]any{
		"jsonrpc": "2.0",
		"id":      s.nextID,
		"method":  method,
	}
	if params != nil {
		req["params"] = params
	}
	encoded, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.inW.Write(append(encoded, '\n')); err != nil {
		t.Fatalf("write MCP request: %v", err)
	}
	line, err := s.outR.ReadBytes('\n')
	if err != nil {
		t.Fatalf("read MCP response: %v (stderr: %s)", err, s.errBuf.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(line), &resp); err != nil {
		t.Fatalf("decode MCP response %q: %v", string(line), err)
	}
	return resp
}

func (s *mcpRoleTestSession) listTools(t *testing.T) []map[string]any {
	t.Helper()
	resp := s.call(t, "tools/list", nil)
	res, ok := resp["result"].(map[string]any)
	if !ok {
		t.Fatalf("tools/list missing result: %v", resp)
	}
	rawTools, _ := res["tools"].([]any)
	tools := make([]map[string]any, 0, len(rawTools))
	for _, item := range rawTools {
		m, _ := item.(map[string]any)
		tools = append(tools, m)
	}
	return tools
}

func (s *mcpRoleTestSession) listToolNames(t *testing.T) []string {
	t.Helper()
	tools := s.listTools(t)
	names := make([]string, 0, len(tools))
	for _, m := range tools {
		name, _ := m["name"].(string)
		names = append(names, name)
	}
	return names
}

// missingParameterDescriptions walks a tool's input schema and returns the path
// of every property, at any depth, that has no description.
func missingParameterDescriptions(path string, schema map[string]any) []string {
	var missing []string
	props, _ := schema["properties"].(map[string]any)
	for name, raw := range props {
		prop, _ := raw.(map[string]any)
		here := path + "." + name
		if desc, _ := prop["description"].(string); strings.TrimSpace(desc) == "" {
			missing = append(missing, here)
		}
		missing = append(missing, missingParameterDescriptions(here, prop)...)
		if items, ok := prop["items"].(map[string]any); ok {
			missing = append(missing, missingParameterDescriptions(here+"[]", items)...)
		}
	}
	return missing
}

// enumValues returns the values a property declares, whether the property is a
// string or an array of strings.
func enumValues(prop map[string]any) []string {
	raw, ok := prop["enum"].([]any)
	if !ok {
		if items, isArray := prop["items"].(map[string]any); isArray {
			return enumValues(items)
		}
		return nil
	}
	values := make([]string, 0, len(raw))
	for _, v := range raw {
		if text, ok := v.(string); ok {
			values = append(values, text)
		}
	}
	return values
}

func TestMCPRoleToolListMatchesServerAuthorization(t *testing.T) {
	f := newRunAuthFixture(t)
	rtID, rtGen := f.bundle.Run.RuntimeID, f.bundle.Run.Generation
	if _, err := f.server.Pool.Exec(t.Context(), "UPDATE runtimes SET max_concurrency = 10 WHERE workspace_id = $1 AND id = $2", f.ws, rtID); err != nil {
		t.Fatal(err)
	}

	ownIssueID := f.bundle.Run.IssueID.String()
	ownAgentID := f.bundle.Run.AgentID.String()
	ownRunID := f.bundle.Run.ID.String()
	projectID := strings.TrimPrefix(f.projectPath, "/api/projects/")
	workflowID := strings.TrimPrefix(f.workflowPath, "/api/workflows/")

	// Give the ordinary run's bound issue initial description text for surgical edits.
	f.write(t, http.MethodPatch, "/"+ownIssueID, `{"description":"Initial body"}`, http.StatusOK)

	// Create a second issue (unassigned) for dependency/duplicate targets.
	otherIssuePath, _ := f.create(t, `{"title":"Prerequisite issue"}`)
	otherIssueID := strings.TrimPrefix(otherIssuePath, "/")

	// Create a custom text issue property as workspace owner so baton_issue_property_set hits PUT /properties/{id}.
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/issue-properties", `{"name":"Stage","kind":"text"}`)
	propID := fieldID(t, projectFields(t, resp, body, http.StatusCreated)["id"])

	// Create a squad + squad-assigned parent issue + direct sub-issue, and claim the squad leader run.
	leaderAgentID := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"SquadLeader","runtime_id":%q}`, rtID))
	workerAID := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"WorkerA","runtime_id":%q}`, rtID))
	workerBID := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"WorkerB","runtime_id":%q}`, rtID))

	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/squads", fmt.Sprintf(
		`{"name":"CoreSquad","mode":"leader_dispatch","leader_agent_id":%q,"members":[{"member_type":"agent","member_id":%q},{"member_type":"agent","member_id":%q}]}`,
		leaderAgentID, workerAID, workerBID,
	))
	var squadEnvelope struct {
		Squad struct {
			ID string `json:"id"`
		} `json:"squad"`
	}
	if resp.StatusCode != http.StatusCreated || json.Unmarshal([]byte(body), &squadEnvelope) != nil {
		t.Fatalf("create squad = %d %s", resp.StatusCode, body)
	}
	squadID := squadEnvelope.Squad.ID

	_, parentFields := f.create(t, fmt.Sprintf(`{"title":"Squad parent","description":"Initial body","project_id":%q,"assignee":{"type":"squad","id":%q}}`, projectID, squadID))
	parentIssueID := fieldID(t, parentFields["id"])

	claimNext := func() protocol.RunExecutionBundle {
		t.Helper()
		claimBody, _ := json.Marshal(protocol.ClaimRequest{RuntimeID: rtID, Generation: rtGen})
		cResp, cBody := f.bearer(t, f.pat, http.MethodPost, "/api/daemon/runs/claim", string(claimBody), f.ws.String())
		var b protocol.RunExecutionBundle
		if cResp.StatusCode != http.StatusOK || json.Unmarshal([]byte(cBody), &b) != nil || b.RunToken == "" {
			t.Fatalf("claim run = %d %s", cResp.StatusCode, cBody)
		}
		return b
	}
	leaderBundle := claimNext()
	if leaderBundle.Run.AgentID.String() != leaderAgentID || leaderBundle.Run.IssueID.String() != parentIssueID {
		t.Fatalf("claimed unexpected run %+v, want squad leader on %s", leaderBundle.Run, parentIssueID)
	}

	cResp, cBody := f.bearer(t, leaderBundle.RunToken, http.MethodPost, "/api/issues", fmt.Sprintf(
		`{"title":"Direct child","parent_id":%q,"assignee":{"type":"agent","id":%q}}`, parentIssueID, workerAID,
	))
	subIssueID := fieldID(t, projectFields(t, cResp, cBody, http.StatusCreated)["id"])

	recorder := &statusRecordingTransport{base: f.client.Transport}
	httpClient := &http.Client{Transport: recorder}

	setBaseEnv := func(token, boundIssue, isChief, isSquadLeader string) {
		t.Setenv("BATON_HOME", t.TempDir())
		t.Setenv("BATON_RUN_ENV_FILE", "")
		t.Setenv("BATON_RUN_TOKEN", token)
		t.Setenv("BATON_API_URL", f.server.URL)
		t.Setenv("BATON_WORKSPACE_ID", f.ws.String())
		t.Setenv("BATON_ISSUE_ID", boundIssue)
		t.Setenv("BATON_CHAT_ID", "")
		t.Setenv("BATON_WAKEUP_ID", "")
		t.Setenv("BATON_RUN_SCOPE", "issue")
		t.Setenv("BATON_IS_CHIEF", isChief)
		t.Setenv("BATON_IS_SQUAD_LEADER", isSquadLeader)
		t.Setenv("BATON_ATTACHMENT_DIR", t.TempDir())
	}

	// Obtain the full catalog of MCP tools from the Chief of Staff view.
	setBaseEnv(f.bundle.RunToken, ownIssueID, "1", "")
	fullSession := startMCPRoleSession(t, httpClient)
	fullTools := fullSession.listToolNames(t)
	_ = fullSession.close()
	if len(fullTools) != 129 {
		t.Fatalf("full tool catalog count = %d, want 129", len(fullTools))
	}

	newDocAndFolder := func() (string, string) {
		t.Helper()
		dResp, dBody := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/docs", `{"title":"Role Doc","content":"alpha passage"}`)
		docID := fieldID(t, projectFields(t, dResp, dBody, http.StatusCreated)["id"])
		fResp, fBody := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/doc-folders", `{"name":"Role Folder `+uuid.NewString()[:8]+`"}`)
		folderID := fieldID(t, projectFields(t, fResp, fBody, http.StatusCreated)["id"])
		return docID, folderID
	}

	buildArgsTable := func(boundIssueID, activeRunID, activeAgentID, docID, folderID string) map[string]map[string]any {
		missingUUID := uuid.NewString()
		return map[string]map[string]any{
			// Core & plugin tools
			"baton_plugin_data_put":         {"plugin_id": missingUUID, "key": "daily-report", "value": map[string]any{"count": 1}},
			"baton_plugin_data_delete":      {"plugin_id": missingUUID, "key": "daily-report"},
			"baton_issue_aggregate":         {},
			"baton_list_workspaces":         {},
			"baton_list_issues":             {"limit": 5},
			"baton_get_issue":               {"issue": boundIssueID},
			"baton_download_attachment":     {"attachment_id": missingUUID},
			"baton_create_issue":            {"title": "Agent follow-up issue"},
			"baton_issue_dependencies":      {"issue": boundIssueID},
			"baton_add_issue_dependency":    {"issue": boundIssueID, "blocker": otherIssueID},
			"baton_remove_issue_dependency": {"issue": boundIssueID, "blocker": otherIssueID},
			"baton_move_issue":              {"issue": boundIssueID, "status_key": "in_progress"},
			"baton_assign_issue":            {"issue": subIssueID, "assignee_type": "agent", "assignee_id": workerBID},
			"baton_add_comment":             {"issue": boundIssueID, "body": "Contract test comment"},
			"baton_list_roster":             {},
			"baton_doc_edit":                {"doc_id": docID, "old": "alpha passage", "new": "beta passage"},
			"baton_doc_history":             {"doc_id": docID},
			"baton_doc_search":              {"query": "passage"},
			"baton_doc_comment_list":        {"doc_id": docID},
			"baton_doc_comment_add":         {"doc_id": docID, "body": "Doc comment"},
			"baton_doc_get":                 {"doc_id": docID},
			"baton_doc_update":              {"doc_id": docID, "expected_revision": 2, "content": "gamma passage"},
			"baton_wakeup_schedule":         {"issue": boundIssueID, "prompt": "Re-check status", "delay_minutes": 15},
			"baton_wakeup_list":             {"issue": boundIssueID},
			"baton_wakeup_cancel":           {"id": missingUUID},
			"baton_peer_ask":                {"issue": boundIssueID, "target_agent_id": workerAID, "body": "Please confirm contract"},
			"baton_peer_reply":              {"issue": boundIssueID, "ask_id": missingUUID, "body": "Confirmed"},
			"baton_issue_checkpoint":        {"issue": boundIssueID, "body": "Checkpoint summary", "continue": false},

			// Issue properties
			"baton_issue_property_list": {"issue": boundIssueID},
			"baton_issue_property_set":  {"issue": boundIssueID, "property": propID, "value": "ready"},

			// Chief workflow tools
			"baton_update_issue":        {"issue": boundIssueID, "title": "Updated issue title"},
			"baton_create_agent":        {"name": "UnauthorizedAgent"},
			"baton_list_runtimes":       {},
			"baton_list_runtime_models": {"runtime_id": rtID.String()},

			// Doc & folder extra tools
			"baton_doc_list":          {},
			"baton_doc_create":        {"title": "Created by run"},
			"baton_doc_move":          {"doc_id": docID, "root": true},
			"baton_doc_restore":       {"doc_id": docID, "revision": 1},
			"baton_doc_folder_list":   {},
			"baton_doc_folder_create": {"name": "Run Subfolder " + missingUUID[:8]},
			"baton_doc_folder_update": {"folder_id": folderID, "name": "Renamed Folder " + missingUUID[:8]},
			"baton_doc_folder_move":   {"folder_id": folderID, "root": true},

			// Chief ops tools (87)
			"baton_chat_history":             {"chat_id": missingUUID},
			"baton_wakeup_checkin":           {},
			"baton_edit_issue_description":   {"issue": boundIssueID, "old_text": "Initial body", "new_text": "Updated body"},
			"baton_delete_issue":             {"issue": missingUUID},
			"baton_mark_duplicate":           {"issue": boundIssueID, "duplicate_of": otherIssueID},
			"baton_resolve_comment":          {"issue": boundIssueID, "comment_id": missingUUID},
			"baton_list_issue_runs":          {"issue": boundIssueID},
			"baton_get_issue_usage":          {"issue": boundIssueID},
			"baton_react_issue":              {"issue": boundIssueID, "emoji": "👍"},
			"baton_manage_issue_subscriber":  {"issue": boundIssueID, "user_id": missingUUID, "subscribed": true},
			"baton_cancel_run":               {"run_id": activeRunID},
			"baton_get_run":                  {"run_id": activeRunID},
			"baton_rerun_run":                {"run_id": activeRunID},
			"baton_get_agent":                {"agent_id": activeAgentID},
			"baton_update_agent":             {"agent_id": activeAgentID, "description": "changed"},
			"baton_archive_agent":            {"agent_id": activeAgentID},
			"baton_restore_agent":            {"agent_id": activeAgentID},
			"baton_agent_skills_list":        {"agent_id": activeAgentID},
			"baton_agent_skills_set":         {"agent_id": activeAgentID, "skill_ids": []string{}},
			"baton_app_list":                 {},
			"baton_app_grant":                {"agent_id": activeAgentID, "app_id": missingUUID, "account_scope": "team"},
			"baton_skill_list":               {},
			"baton_skill_get":                {"skill_id": missingUUID},
			"baton_skill_create":             {"name": "skill-a", "content": "# Skill"},
			"baton_skill_update":             {"skill_id": missingUUID, "description": "updated"},
			"baton_skill_search":             {"query": "skill"},
			"baton_squad_create":             {"name": "NewSquad", "leader_agent_id": activeAgentID, "members": []map[string]any{{"member_type": "agent", "member_id": activeAgentID}}},
			"baton_squad_update":             {"squad_id": squadID, "name": "RenamedSquad"},
			"baton_squad_archive":            {"squad_id": squadID},
			"baton_squad_member_add":         {"squad_id": squadID, "member_type": "agent", "member_id": ownAgentID},
			"baton_squad_member_remove":      {"squad_id": squadID, "member_type": "agent", "member_id": workerAID},
			"baton_project_list":             {},
			"baton_project_get":              {"project_id": projectID},
			"baton_project_create":           {"name": "NewProject"},
			"baton_project_update":           {"project_id": projectID, "name": "UpdatedProject"},
			"baton_project_progress":         {"project_id": projectID},
			"baton_project_folder_list":      {},
			"baton_project_folder_create":    {"name": "ProjFolder"},
			"baton_project_folder_update":    {"folder_id": missingUUID, "name": "ProjFolder2"},
			"baton_project_folder_delete":    {"folder_id": missingUUID},
			"baton_quick_action_list":        {},
			"baton_quick_action_create":      {"name": "QA", "prompt": "Run checks"},
			"baton_quick_action_update":      {"quick_action_id": missingUUID, "name": "QA2"},
			"baton_quick_action_delete":      {"quick_action_id": missingUUID},
			"baton_quick_action_run":         {"quick_action_id": missingUUID, "issue": boundIssueID},
			"baton_project_archive":          {"project_id": projectID},
			"baton_project_restore":          {"project_id": projectID},
			"baton_label_list":               {},
			"baton_label_create":             {"name": "bug", "color": "#22c55e"},
			"baton_label_update":             {"label_id": missingUUID, "name": "bug2"},
			"baton_workflow_list":            {},
			"baton_workflow_get":             {"workflow_id": workflowID},
			"baton_view_list":                {},
			"baton_view_get":                 {"view_id": missingUUID},
			"baton_view_issues":              {"view_id": missingUUID},
			"baton_view_create":              {"name": "SavedView"},
			"baton_view_update":              {"view_id": missingUUID, "name": "SavedView2"},
			"baton_inbox_list":               {},
			"baton_inbox_count":              {},
			"baton_inbox_read":               {"item_id": missingUUID},
			"baton_inbox_unread":             {"item_id": missingUUID},
			"baton_inbox_archive":            {"item_id": missingUUID},
			"baton_inbox_unarchive":          {"item_id": missingUUID},
			"baton_inbox_snooze":             {"item_id": missingUUID, "until": "1h"},
			"baton_inbox_unsnooze":           {"item_id": missingUUID},
			"baton_autopilot_list":           {},
			"baton_autopilot_get":            {"autopilot_id": missingUUID},
			"baton_autopilot_create":         {"name": "Nightly", "trigger_kind": "webhook"},
			"baton_autopilot_update":         {"autopilot_id": missingUUID, "name": "Nightly2"},
			"baton_autopilot_trigger":        {"autopilot_id": missingUUID},
			"baton_autopilot_runs":           {"autopilot_id": missingUUID},
			"baton_autopilot_cron_preview":   {"expr": "0 9 * * *"},
			"baton_get_workspace":            {},
			"baton_list_members":             {},
			"baton_search":                   {"query": "Assigned"},
			"baton_list_issue_children":      {"issue": boundIssueID},
			"baton_list_issue_pull_requests": {"issue": boundIssueID},
			"baton_batch_update_issues":      {"issues": []string{boundIssueID}, "priority": "low"},
			"baton_copy_agent":               {"source_agent_id": activeAgentID, "name": "AgentCopy"},
			"baton_project_activities":       {"project_id": projectID},
			"baton_project_resource_list":    {"project_id": projectID},
			"baton_project_resource_add":     {"project_id": projectID, "kind": "repository", "ref": map[string]any{"url": "https://example.com/repo.git"}},
			"baton_project_resource_update":  {"project_id": projectID, "resource_id": missingUUID, "label": "Main"},
			"baton_project_resource_remove":  {"project_id": projectID, "resource_id": missingUUID},
			"baton_project_workflow_preview": {"project_id": projectID},
			"baton_project_workflow_set":     {"project_id": projectID},
			"baton_wakeup_update":            {"wakeup_id": missingUUID, "delay_minutes": 30},
		}
	}

	verifyRole := func(t *testing.T, roleName, token, boundIssueID, activeRunID, activeAgentID, isSquadLeader string) {
		t.Helper()
		docID, folderID := newDocAndFolder()
		argsTable := buildArgsTable(boundIssueID, activeRunID, activeAgentID, docID, folderID)
		for _, toolName := range fullTools {
			if _, ok := argsTable[toolName]; !ok {
				t.Fatalf("missing minimal test arguments for tool %q", toolName)
			}
		}

		// 1. Offered tools must be accepted by the server for this role (no 401/403).
		setBaseEnv(token, boundIssueID, "", isSquadLeader)
		session := startMCPRoleSession(t, httpClient)
		offeredTools := session.listTools(t)
		offered := make([]string, 0, len(offeredTools))
		for _, tool := range offeredTools {
			name, _ := tool["name"].(string)
			offered = append(offered, name)
		}
		offeredSet := make(map[string]bool, len(offered))
		for _, name := range offered {
			offeredSet[name] = true
		}

		// 0. Every parameter an agent is offered says what to pass, and no enum is empty or repeats a value.
		for _, tool := range offeredTools {
			name, _ := tool["name"].(string)
			schema, _ := tool["inputSchema"].(map[string]any)
			for _, path := range missingParameterDescriptions(name, schema) {
				t.Errorf("[%s] %s has no description", roleName, path)
			}
		}
		toolProp := func(tool, param string) map[string]any {
			for _, def := range offeredTools {
				if def["name"] == tool {
					schema, _ := def["inputSchema"].(map[string]any)
					props, _ := schema["properties"].(map[string]any)
					prop, _ := props[param].(map[string]any)
					return prop
				}
			}
			return nil
		}
		// Each declared enum value is accepted by the server: a read call per value never answers 400.
		for _, tc := range []struct {
			tool, param string
			args        map[string]any
		}{
			{"baton_list_issues", "assignee_type", map[string]any{"assignee_id": activeAgentID}},
			{"baton_list_issue_runs", "status", map[string]any{"issue": boundIssueID}},
			{"baton_search", "category", map[string]any{"query": "Assigned"}},
			{"baton_create_issue", "priority", map[string]any{"title": "Enum probe"}},
		} {
			values := enumValues(toolProp(tc.tool, tc.param))
			if len(values) == 0 {
				t.Errorf("[%s] %s.%s declares no enum", roleName, tc.tool, tc.param)
				continue
			}
			if len(slices.Compact(slices.Sorted(slices.Values(values)))) != len(values) {
				t.Errorf("[%s] %s.%s repeats an enum value: %v", roleName, tc.tool, tc.param, values)
			}
			for _, value := range values {
				args := maps.Clone(tc.args)
				args[tc.param] = value
				_ = recorder.take()
				resp := session.call(t, "tools/call", map[string]any{"name": tc.tool, "arguments": args})
				for _, rec := range recorder.take() {
					if rec.status == http.StatusBadRequest {
						t.Errorf("[%s] %s.%s value %q was refused by the server (%s %s -> 400): %v", roleName, tc.tool, tc.param, value, rec.method, rec.path, resp["result"])
					}
				}
			}
		}

		var createdIssueID, scheduledWakeupID string
		for _, toolName := range offered {
			args := argsTable[toolName]
			if toolName == "baton_delete_issue" && createdIssueID != "" {
				args = map[string]any{"issue": createdIssueID}
			}
			if (toolName == "baton_wakeup_update" || toolName == "baton_wakeup_cancel") && scheduledWakeupID != "" {
				if toolName == "baton_wakeup_update" {
					args = map[string]any{"wakeup_id": scheduledWakeupID, "delay_minutes": 30}
				} else {
					args = map[string]any{"id": scheduledWakeupID}
				}
			}

			_ = recorder.take()
			resp := session.call(t, "tools/call", map[string]any{
				"name":      toolName,
				"arguments": args,
			})
			seen := recorder.take()
			if rpcErr := resp["error"]; rpcErr != nil {
				t.Fatalf("[%s] offered tool %s returned JSON-RPC error: %v", roleName, toolName, rpcErr)
			}
			res, _ := resp["result"].(map[string]any)
			isErr, _ := res["isError"].(bool)
			content, _ := res["content"].([]any)
			var text string
			if len(content) > 0 {
				item, _ := content[0].(map[string]any)
				text, _ = item["text"].(string)
			}

			for _, rec := range seen {
				if rec.status == http.StatusUnauthorized || rec.status == http.StatusForbidden {
					t.Errorf("[%s] offered tool %s was refused by server (%s %s -> %d): %s",
						roleName, toolName, rec.method, rec.path, rec.status, text)
				}
			}
			if isErr {
				if toolName == "baton_list_workspaces" || len(seen) == 0 {
					t.Errorf("[%s] offered tool %s failed locally before reaching server: %s", roleName, toolName, text)
				}
				if strings.Contains(strings.ToLower(text), "forbidden") || strings.Contains(strings.ToLower(text), "not available") {
					t.Errorf("[%s] offered tool %s returned role refusal text: %s", roleName, toolName, text)
				}
			} else {
				var parsed map[string]any
				if json.Unmarshal([]byte(text), &parsed) == nil {
					if toolName == "baton_create_issue" {
						createdIssueID, _ = parsed["id"].(string)
					}
					if toolName == "baton_wakeup_schedule" {
						scheduledWakeupID, _ = parsed["id"].(string)
					}
				}
			}
		}

		// 2. Calling withheld tools under the role's real env returns a local MCP role error, never Unknown tool.
		for _, toolName := range fullTools {
			if offeredSet[toolName] {
				continue
			}
			_ = recorder.take()
			resp := session.call(t, "tools/call", map[string]any{
				"name":      toolName,
				"arguments": argsTable[toolName],
			})
			if seen := recorder.take(); len(seen) != 0 {
				t.Errorf("[%s] withheld tool %s contacted server (%+v) instead of failing locally", roleName, toolName, seen)
			}
			if rpcErr := resp["error"]; rpcErr != nil {
				t.Errorf("[%s] withheld tool %s returned JSON-RPC error %v instead of tool error", roleName, toolName, rpcErr)
				continue
			}
			res, _ := resp["result"].(map[string]any)
			if isErr, _ := res["isError"].(bool); !isErr {
				t.Errorf("[%s] withheld tool %s succeeded locally", roleName, toolName)
			}
		}
		_ = session.close()

		// 3. Bypass the client-side MCP filter (setting BATON_IS_CHIEF=1 locally while still sending
		// this role's real run token) to verify the server itself refuses every withheld tool with 403.
		setBaseEnv(token, boundIssueID, "1", isSquadLeader)
		serverCheck := startMCPRoleSession(t, httpClient)
		for _, toolName := range fullTools {
			if offeredSet[toolName] {
				continue
			}
			_ = recorder.take()
			resp := serverCheck.call(t, "tools/call", map[string]any{
				"name":      toolName,
				"arguments": argsTable[toolName],
			})
			seen := recorder.take()
			res, _ := resp["result"].(map[string]any)
			isErr, _ := res["isError"].(bool)
			content, _ := res["content"].([]any)
			var text string
			if len(content) > 0 {
				item, _ := content[0].(map[string]any)
				text, _ = item["text"].(string)
			}
			if !isErr {
				t.Errorf("[%s] withheld tool %s was ACCEPTED by the server under %s token (statuses=%+v): %s",
					roleName, toolName, roleName, seen, text)
				continue
			}
			if len(seen) == 0 {
				t.Errorf("[%s] withheld tool %s failed client-side before hitting server: %s", roleName, toolName, text)
				continue
			}
			last := seen[len(seen)-1]
			if last.status != http.StatusForbidden {
				t.Errorf("[%s] withheld tool %s got HTTP %d (%s %s) instead of 403 Forbidden: %s",
					roleName, toolName, last.status, last.method, last.path, text)
			}
		}
		_ = serverCheck.close()
	}

	t.Run("ordinary_issue_run", func(t *testing.T) {
		verifyRole(t, "ordinary_issue_run", f.bundle.RunToken, ownIssueID, ownRunID, ownAgentID, "")
	})

	t.Run("squad_leader_issue_run", func(t *testing.T) {
		verifyRole(t, "squad_leader_issue_run", leaderBundle.RunToken, parentIssueID, leaderBundle.Run.ID.String(), leaderAgentID, "1")
	})
}
