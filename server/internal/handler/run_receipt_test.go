package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/pkg/protocol"
)

func receiptRunDetail(t *testing.T, f projectFixture, runID uuid.UUID) (map[string]json.RawMessage, *protocol.RunContextReceipt, string) {
	t.Helper()
	resp, body := collaborationRequest(t, f, http.MethodGet, "/api/runs/"+runID.String(), "")
	fields := projectFields(t, resp, body, http.StatusOK)
	raw, ok := fields["context_receipt"]
	if !ok {
		t.Fatalf("run detail omitted context_receipt: %s", body)
	}
	if string(raw) == "null" {
		return fields, nil, string(raw)
	}
	var receipt protocol.RunContextReceipt
	if err := json.Unmarshal(raw, &receipt); err != nil {
		t.Fatalf("decode context receipt: %v", err)
	}
	return fields, &receipt, string(raw)
}

func TestRunContextReceiptIsSecretFreeAndAcknowledged(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	pat := createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	rt := registerTestDaemon(t, f.projectFixture, pat, testDaemonRegistration())
	const (
		envSecret    = "super-secret-val-123"
		argSecret    = "arg-secret-456"
		headerSecret = "mcp-secret-789"
		mcpEnvSecret = "mcp-env-secret-246"
		mcpCmdSecret = "/opt/secret-mcp-command"
		mcpArgSecret = "mcp-arg-secret-135"
		mcpURLSecret = "https://mcp-user:mcp-url-pass-579@mcp.example.test/private"
		repoSecret   = "https://repo-token-864@example.com/Org/Private.git"
		localPath    = "/Users/secret-home/private-checkout"
	)
	agent := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Receipt runner","runtime_id":%q,"instructions":"Follow the plan",
		"env_vars":{"SECRET_API_KEY":%q,"ANOTHER_KEY":"another-secret-value-97"},"custom_args":["--token=%s","--verbose"]}`, rt.ID, envSecret, argSecret))

	skill := collaborationFields(t, f.projectFixture, "POST", "/api/skills",
		`{"name":"receipt-review","description":"Review","content":"# Review","files":[{"rel_path":"docs/a.md","content":"a"},{"rel_path":"docs/b.md","content":"b"}]}`, 201)
	skillID := fieldID(t, skill["id"])
	resp, body := collaborationRequest(t, f.projectFixture, "PUT", "/api/agents/"+agent+"/skills/"+skillID, `{"enabled":true}`)
	if resp.StatusCode != 200 {
		t.Fatalf("bind skill = %d %s", resp.StatusCode, body)
	}
	shared := collaborationFields(t, f.projectFixture, "POST", "/api/mcp-servers", fmt.Sprintf(
		`{"name":"shared-tools","transport":"stdio","command":%q,"args":[%q],"env":{"ZETA_TOKEN":%q,"ALPHA_TOKEN":%q}}`,
		mcpCmdSecret, mcpArgSecret, mcpEnvSecret, mcpEnvSecret), 201)
	sharedID := fieldID(t, shared["id"])
	resp, body = collaborationRequest(t, f.projectFixture, "PUT", "/api/agents/"+agent+"/mcp-servers/"+sharedID, `{"enabled":true}`)
	if resp.StatusCode != 200 {
		t.Fatalf("assign MCP server = %d %s", resp.StatusCode, body)
	}
	private := collaborationFields(t, f.projectFixture, "POST", "/api/agents/"+agent+"/private-mcp-servers",
		fmt.Sprintf(`{"name":"private-tools","transport":"http","url":"https://mcp.example.test/private","headers":{"Authorization":"Bearer %s","X-Api-Key":%q}}`, headerSecret, headerSecret), 201)
	if _, err := f.server.Pool.Exec(t.Context(), "UPDATE agent_private_mcp_servers SET url = $3 WHERE workspace_id = $1 AND id = $2",
		f.ws, fieldID(t, private["id"]), mcpURLSecret); err != nil {
		t.Fatal(err)
	}

	projectPath, project := f.projectFixture.create(t, `{"name":"Receipt project"}`)
	projectID := fieldID(t, project["id"])
	repoRes := f.addResource(t, projectPath, `{"kind":"repository","ref":{"url":"https://example.com/Org/Private.git"},"label":"Source"}`)
	if _, err := f.server.Pool.Exec(t.Context(), `UPDATE project_resources SET ref = jsonb_set(ref, '{url}', to_jsonb($3::text)) WHERE workspace_id = $1 AND id = $2`,
		f.ws, strings.TrimPrefix(repoRes, "/"), repoSecret); err != nil {
		t.Fatal(err)
	}
	localRes := f.addResource(t, projectPath, resourceInput("local_directory", map[string]string{"machine_id": "machine-1", "path": localPath}))
	squad := collaborationFields(t, f.projectFixture, "POST", "/api/squads", squadRequestBody("Receipt squad", agent), 201)
	squadID := fieldID(t, nestedFields(t, squad["squad"])["id"])

	issuePath, issue := f.create(t, fmt.Sprintf(`{"title":"Receipt issue","priority":"high","project_id":%q,"assignee":{"type":"agent","id":%q}}`, projectID, agent))
	issueID := fieldID(t, issue["id"])
	workflowContext := fmt.Sprintf(`{"workflow_id":%q,"step_status_key":"todo","step_instructions":"Do the step","next_status_key":"done","back_status_key":null}`, uuid.NewString())
	tag, err := f.server.Pool.Exec(t.Context(), `UPDATE runs SET squad_id = $3, workflow_step = 'todo', trigger_context = $4::jsonb
		WHERE workspace_id = $1 AND issue_id = $2 AND status = 'queued'`, f.ws, issueID, squadID, workflowContext)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("seed run collaboration context: %v (%d rows)", err, tag.RowsAffected())
	}

	claim := protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation}
	resp, body = daemonRequest(t, f.projectFixture, pat, "/api/daemon/runs/claim", claim)
	var bundle protocol.RunExecutionBundle
	if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &bundle) != nil || bundle.RunToken == "" {
		t.Fatalf("claim = %d %s", resp.StatusCode, body)
	}
	if bundle.Agent.EnvVars["SECRET_API_KEY"] != envSecret || bundle.Project == nil || len(bundle.Project.Resources) != 2 ||
		len(bundle.AgentPrivateMCPServers) != 1 || bundle.AgentPrivateMCPServers[0].URL != mcpURLSecret || bundle.Squad == nil || bundle.WorkflowStep == nil {
		t.Fatal("claim bundle did not carry the seeded execution context")
	}
	runID := bundle.Run.ID

	run, receipt, raw := receiptRunDetail(t, f.projectFixture, runID)
	if receipt == nil {
		t.Fatal("issue run detail has no context receipt after claim")
	}
	secrets := []string{bundle.RunToken, envSecret, "another-secret-value-97", argSecret, headerSecret, mcpEnvSecret, mcpCmdSecret,
		mcpArgSecret, mcpURLSecret, "mcp-url-pass-579", repoSecret, "repo-token-864", localPath, "machine-1", "Follow the plan", "Do the step"}
	assertNoSecret := func(where, text string) {
		t.Helper()
		for _, secret := range secrets {
			if strings.Contains(text, secret) {
				t.Fatalf("%s exposed secret material %q", where, secret)
			}
		}
	}
	assertNoSecret("context receipt", raw)
	var stored string
	if err := f.server.Pool.QueryRow(t.Context(), "SELECT context_receipt::text FROM runs WHERE workspace_id = $1 AND id = $2", f.ws, runID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	assertNoSecret("stored context receipt", stored)

	var claimedAt time.Time
	if err := json.Unmarshal(run["claimed_at"], &claimedAt); err != nil {
		t.Fatal(err)
	}
	exec := receipt.Execution
	if exec.RunMode != bundle.Run.RunMode || !exec.HasInstructions || exec.SessionRequested || exec.CustomArgsCount != 2 ||
		strings.Join(exec.EnvVarKeys, ",") != "ANOTHER_KEY,SECRET_API_KEY" || exec.ThinkingLevel != bundle.Agent.ThinkingLevel || exec.Model != bundle.Agent.Model {
		t.Fatalf("execution receipt = %+v", exec)
	}
	if receipt.RecordedAt.IsZero() || !receipt.RecordedAt.Equal(claimedAt) || receipt.RecordedAt.Location() != time.UTC {
		t.Fatalf("receipt recorded_at = %v, claimed_at = %v", receipt.RecordedAt, claimedAt)
	}
	if receipt.Issue == nil || receipt.Issue.Identifier != bundle.Issue.Identifier || receipt.Issue.Title != "Receipt issue" ||
		receipt.Issue.Priority != "high" || receipt.Issue.StatusKey != bundle.Issue.StatusKey {
		t.Fatalf("issue receipt = %+v", receipt.Issue)
	}
	if receipt.Project == nil || receipt.Project.ID.String() != projectID || receipt.Project.Name != "Receipt project" || len(receipt.Project.Resources) != 2 {
		t.Fatalf("project receipt = %+v", receipt.Project)
	}
	kinds := map[string]protocol.RunContextProjectResource{}
	for _, res := range receipt.Project.Resources {
		kinds[res.Kind] = res
	}
	if kinds["repository"].ID.String() != strings.TrimPrefix(repoRes, "/") || kinds["repository"].Label != "Source" ||
		kinds["local_directory"].ID.String() != strings.TrimPrefix(localRes, "/") {
		t.Fatalf("project resources = %+v", receipt.Project.Resources)
	}
	if step := receipt.WorkflowStep; step == nil || step.StatusKey != "todo" || !step.HasInstructions || step.NextStatusKey != "done" || step.BackStatusKey != "" {
		t.Fatalf("workflow step receipt = %+v", receipt.WorkflowStep)
	}
	if sq := receipt.Squad; sq == nil || sq.ID.String() != squadID || sq.Name != "Receipt squad" || sq.Mode != "leader_dispatch" ||
		sq.Role != "leader" || sq.IsGuest || sq.MemberCount != len(bundle.Squad.Members) || sq.MemberCount == 0 {
		t.Fatalf("squad receipt = %+v", receipt.Squad)
	}
	if len(receipt.Skills) != 1 || receipt.Skills[0].ID.String() != skillID || receipt.Skills[0].Name != "receipt-review" || receipt.Skills[0].FileCount != 2 {
		t.Fatalf("skills receipt = %+v", receipt.Skills)
	}
	if len(receipt.MCPServers) != 2 {
		t.Fatalf("MCP receipt = %+v", receipt.MCPServers)
	}
	ws, priv := receipt.MCPServers[0], receipt.MCPServers[1]
	if ws.Name != "shared-tools" || ws.Scope != "workspace" || ws.Transport != "stdio" ||
		strings.Join(ws.EnvKeys, ",") != "ALPHA_TOKEN,ZETA_TOKEN" || len(ws.HeaderKeys) != 0 || ws.HeaderKeys == nil {
		t.Fatalf("workspace MCP receipt = %+v", ws)
	}
	if priv.Name != "private-tools" || priv.Scope != "agent_private" || priv.Transport != "http" ||
		strings.Join(priv.HeaderKeys, ",") != "Authorization,X-Api-Key" || len(priv.EnvKeys) != 0 || priv.EnvKeys == nil {
		t.Fatalf("private MCP receipt = %+v", priv)
	}
	wantInputs := 0
	for _, input := range bundle.Inputs {
		if input.ID != uuid.Nil {
			wantInputs++
		}
	}
	if receipt.BundledInputsCount != wantInputs || receipt.InputsTruncated || receipt.DaemonAck != nil || !strings.Contains(raw, `"daemon_ack":null`) {
		t.Fatalf("receipt inputs/ack = %d %t %v", receipt.BundledInputsCount, receipt.InputsTruncated, receipt.DaemonAck)
	}

	list := collaborationFields(t, f.projectFixture, "GET", "/api/runs?agent_id="+agent, "", 200)
	issueList := collaborationFields(t, f.projectFixture, "GET", "/api/issues"+issuePath+"/runs", "", 200)
	for _, page := range []map[string]json.RawMessage{list, issueList} {
		rows := attachmentRows(t, page["runs"])
		if len(rows) != 1 {
			t.Fatalf("run list rows = %d", len(rows))
		}
		if _, ok := rows[0]["context_receipt"]; ok {
			t.Fatal("run list included the context receipt")
		}
	}

	startPath := "/api/daemon/runs/" + runID.String() + "/start"
	start := func(ack *protocol.RunContextAck, steerable bool) (*http.Response, string) {
		t.Helper()
		return daemonRequest(t, f.projectFixture, pat, startPath, protocol.StartRunRequest{
			RuntimeID: rt.ID, Generation: rt.Generation, Steerable: steerable, ContextAck: ack,
		})
	}
	for _, tc := range []struct {
		field string
		ack   protocol.RunContextAck
	}{
		{"context_ack.workspace_strategy", protocol.RunContextAck{WorkspaceStrategy: "elsewhere"}},
		{"context_ack.staged_skill_count", protocol.RunContextAck{WorkspaceStrategy: "scratch", StagedSkillCount: -1}},
		{"context_ack.staged_skill_count", protocol.RunContextAck{WorkspaceStrategy: "scratch", StagedSkillCount: 1001}},
		{"context_ack.worktree_branch", protocol.RunContextAck{WorkspaceStrategy: "local_worktree", WorktreeBranch: "bad\nbranch"}},
		{"context_ack.worktree_branch", protocol.RunContextAck{WorkspaceStrategy: "local_worktree", WorktreeBranch: strings.Repeat("b", 257)}},
	} {
		resp, body := start(&tc.ack, false)
		assertStatusError(t, resp, body, 400, "validation", tc.field)
	}
	run, receipt, _ = receiptRunDetail(t, f.projectFixture, runID)
	issueField(t, run, "status", `"claimed"`)
	if receipt == nil || receipt.DaemonAck != nil {
		t.Fatal("rejected acknowledgement mutated the receipt")
	}

	resp, body = start(&protocol.RunContextAck{WorkspaceStrategy: "local_worktree", WorktreeBranch: "baton/receipt-1", StagedSkillCount: 3, SessionResumed: true}, false)
	issueField(t, projectFields(t, resp, body, 200), "status", `"running"`)
	_, receipt, raw = receiptRunDetail(t, f.projectFixture, runID)
	first := receipt.DaemonAck
	if first == nil || first.ReceivedAt.IsZero() || first.WorkspaceStrategy != "local_worktree" || first.WorktreeBranch != "baton/receipt-1" ||
		first.StagedSkillCount != 3 || !first.SessionResumed {
		t.Fatalf("daemon ack = %+v", first)
	}
	assertNoSecret("acknowledged context receipt", raw)

	resp, body = start(nil, true)
	issueField(t, projectFields(t, resp, body, 200), "steerable", "true")
	resp, body = start(&protocol.RunContextAck{WorkspaceStrategy: "scratch", StagedSkillCount: 9}, true)
	projectFields(t, resp, body, 200)
	_, receipt, _ = receiptRunDetail(t, f.projectFixture, runID)
	if receipt.DaemonAck == nil || *receipt.DaemonAck != *first {
		t.Fatalf("repeated start changed the daemon ack: %+v", receipt.DaemonAck)
	}

	resp, body = collaborationRequest(t, f.projectFixture, "POST", "/api/runs/"+runID.String()+"/cancel", "")
	cancelled := projectFields(t, resp, body, 200)
	issueField(t, cancelled, "status", `"cancelled"`)
	if got, ok := cancelled["context_receipt"]; !ok || string(got) == "null" {
		t.Fatal("cancel response omitted the context receipt")
	}
	assertNoSecret("cancel response", body)

	for _, damaged := range []string{`"not a receipt"`, `[]`} {
		if _, err := f.server.Pool.Exec(t.Context(), "UPDATE runs SET context_receipt = $3::jsonb WHERE workspace_id = $1 AND id = $2", f.ws, runID, damaged); err != nil {
			t.Fatal(err)
		}
		if _, receipt, _ := receiptRunDetail(t, f.projectFixture, runID); receipt != nil {
			t.Fatalf("damaged receipt %s was not degraded to null", damaged)
		}
	}
}

func TestRunContextReceiptMinimalAndLegacyRuns(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	pat := createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	rt := registerTestDaemon(t, f.projectFixture, pat, testDaemonRegistration())
	agent := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Legacy runner","runtime_id":%q}`, rt.ID))
	_, issue := f.create(t, fmt.Sprintf(`{"title":"Legacy","assignee":{"type":"agent","id":%q}}`, agent))
	var runID uuid.UUID
	if err := f.server.Pool.QueryRow(t.Context(), "SELECT id FROM runs WHERE workspace_id = $1 AND issue_id = $2", f.ws, fieldID(t, issue["id"])).Scan(&runID); err != nil {
		t.Fatal(err)
	}
	if _, receipt, _ := receiptRunDetail(t, f.projectFixture, runID); receipt != nil {
		t.Fatal("queued run has a context receipt")
	}
	resp, body := daemonRequest(t, f.projectFixture, pat, "/api/daemon/runs/claim", protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation})
	if resp.StatusCode != 200 {
		t.Fatalf("claim = %d %s", resp.StatusCode, body)
	}
	if _, receipt, _ := receiptRunDetail(t, f.projectFixture, runID); receipt == nil || receipt.Execution.EnvVarKeys == nil ||
		receipt.Skills == nil || receipt.MCPServers == nil || receipt.Project != nil || receipt.Squad != nil || receipt.WorkflowStep != nil {
		t.Fatalf("minimal receipt = %+v", receipt)
	}
	// A legacy claimed run with no receipt starts normally and keeps a null receipt.
	if _, err := f.server.Pool.Exec(t.Context(), "UPDATE runs SET context_receipt = NULL WHERE workspace_id = $1 AND id = $2", f.ws, runID); err != nil {
		t.Fatal(err)
	}
	resp, body = daemonRequest(t, f.projectFixture, pat, "/api/daemon/runs/"+runID.String()+"/start", protocol.StartRunRequest{
		RuntimeID: rt.ID, Generation: rt.Generation, ContextAck: &protocol.RunContextAck{WorkspaceStrategy: "scratch"},
	})
	issueField(t, projectFields(t, resp, body, 200), "status", `"running"`)
	if _, receipt, _ := receiptRunDetail(t, f.projectFixture, runID); receipt != nil {
		t.Fatal("acknowledgement invented a receipt for a legacy run")
	}
}

func TestPrivateChatRunKeepsNullContextReceipt(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	pat := createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	rt := registerTestDaemon(t, f.projectFixture, pat, testDaemonRegistration())
	agent := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Chat runner","runtime_id":%q,"env_vars":{"CHAT_SECRET":"chat-secret-value"}}`, rt.ID))
	created := collaborationFields(t, f.projectFixture, "POST", "/api/chats", fmt.Sprintf(`{"agent_id":%q}`, agent), 201)
	path := "/api/chats/" + fieldID(t, nestedFields(t, created["chat"])["id"])
	message := collaborationFields(t, f.projectFixture, "POST", path+"/messages", `{"body":"Private turn","client_op_id":"receipt-chat"}`, 201)
	runID := fieldID(t, nestedFields(t, message["run"])["id"])

	resp, body := daemonRequest(t, f.projectFixture, pat, "/api/daemon/runs/claim", protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation})
	var bundle protocol.RunExecutionBundle
	if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &bundle) != nil || bundle.Run.ID.String() != runID {
		t.Fatalf("claim chat run = %d", resp.StatusCode)
	}
	assertNullReceipt := func() {
		t.Helper()
		var isNull bool
		if err := f.server.Pool.QueryRow(t.Context(), "SELECT context_receipt IS NULL FROM runs WHERE workspace_id = $1 AND id = $2", f.ws, runID).Scan(&isNull); err != nil || !isNull {
			t.Fatalf("chat run stored a context receipt: %v", err)
		}
	}
	assertNullReceipt()
	resp, body = daemonRequest(t, f.projectFixture, pat, "/api/daemon/runs/"+runID+"/start", protocol.StartRunRequest{
		RuntimeID: rt.ID, Generation: rt.Generation, ContextAck: &protocol.RunContextAck{WorkspaceStrategy: "chat", StagedSkillCount: 0},
	})
	issueField(t, projectFields(t, resp, body, 200), "status", `"running"`)
	assertNullReceipt()
	resp, body = collaborationRequest(t, f.projectFixture, "GET", "/api/runs/"+runID, "")
	assertStatusError(t, resp, body, 404, "not_found", "")
	if strings.Contains(body, "chat-secret-value") || strings.Contains(body, "context_receipt") {
		t.Fatal("chat run lookup leaked run context")
	}
}
