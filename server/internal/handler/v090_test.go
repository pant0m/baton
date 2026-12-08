package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
)

func TestV090IssueTypeAndOwnerWireContract(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	member, memberID := f.member(t, f.ws, "v090-member@example.com", "member")
	ownerID := f.userID(t)
	typesPath := "/api/issue-types"
	list := collaborationFields(t, member, "GET", typesPath, "", 200)
	rows := attachmentRows(t, list["issue_types"])
	if len(rows) != 3 {
		t.Fatalf("built-ins = %s", list["issue_types"])
	}
	for i, key := range []string{"task", "bug", "research"} {
		assertWorkflowKeys(t, rows[i], "id", "key", "name", "color", "icon", "description", "default_assignee", "workflow_id",
			"acceptance_template", "fields", "is_builtin", "position", "created_at", "updated_at")
		issueField(t, rows[i], "key", jsonString(key))
		issueField(t, rows[i], "position", fmt.Sprint(i))
		issueField(t, rows[i], "default_assignee", "null")
		issueField(t, rows[i], "workflow_id", "null")
		issueField(t, rows[i], "is_builtin", "true")
	}
	issueField(t, rows[0], "fields", "[]")
	bugFields := attachmentRows(t, rows[1]["fields"])
	if len(bugFields) != 2 {
		t.Fatalf("bug fields = %s", rows[1]["fields"])
	}
	assertWorkflowKeys(t, bugFields[0], "key", "name", "kind", "required", "placeholder", "options")
	issueField(t, bugFields[0], "key", `"repro_env"`)
	issueField(t, bugFields[0], "options", "[]")
	issueField(t, bugFields[1], "placeholder", jsonString("1. 打开页面...\n2. 执行操作..."))

	workflow := collaborationFields(t, f.projectFixture, "POST", "/api/workflows",
		`{"name":"Custom dispatch","steps":[{"status_key":"todo","handler":{"type":"none"}},{"status_key":"done","handler":{"type":"none"}},{"status_key":"cancelled","handler":{"type":"none"}}]}`, 201)
	workflowID := fieldID(t, workflow["id"])
	createPayload := fmt.Sprintf(`{"name":"QA Check","workflow_id":%q,"default_assignee":{"type":"member","id":%q},
		"acceptance_template":"Review","fields":[{"key":"level","name":"Level","kind":"select","required":true,"options":["low","high"]},{"key":"legacy","name":"Legacy","kind":"text","required":false}]}`,
		workflowID, memberID)
	resp, body := collaborationRequest(t, member, "POST", typesPath, createPayload)
	assertStatusError(t, resp, body, 403, "forbidden", "")
	typ := collaborationFields(t, f.projectFixture, "POST", typesPath, createPayload, 201)
	typePath := typesPath + "/" + fieldID(t, typ["id"])
	issueField(t, typ, "key", `"qa_check"`)
	issueField(t, typ, "workflow_id", jsonString(workflowID))
	issueField(t, typ, "default_assignee", fmt.Sprintf(`{"type":"member","id":%q}`, memberID))
	issueField(t, typ, "is_builtin", "false")

	// Workflow bound by issue_types.workflow_id cannot be deleted.
	resp, body = collaborationRequest(t, f.projectFixture, "DELETE", "/api/workflows/"+workflowID, "")
	assertStatusError(t, resp, body, 409, "workflow_in_use", "")

	for _, tc := range []struct{ verb, path, payload, field string }{
		{"PATCH", typesPath + "/" + fieldID(t, rows[1]["id"]), `{"key":"defect"}`, "key"},
		{"DELETE", typesPath + "/" + fieldID(t, rows[0]["id"]), "", "key"},
		{"POST", typesPath, `{"name":"   "}`, "name"},
		{"POST", typesPath, `{"name":"Bad field","fields":[{"key":"Bad","name":"Bad","kind":"text"}]}`, "fields"},
		{"POST", typesPath, fmt.Sprintf(`{"name":"Another workflow","workflow_id":%q}`, uuid.New()), "workflow_id"},
		{"POST", "/api/issues", `{"title":"Invalid type","issue_type_key":"missing"}`, "issue_type_key"},
		{"POST", "/api/issues", `{"title":"Invalid fields","issue_type_key":"qa_check"}`, "custom_fields.level"},
		{"POST", "/api/issues", `{"title":"Invalid select","issue_type_key":"qa_check","custom_fields":{"level":"invalid"}}`, "custom_fields.level"},
		{"POST", "/api/issues", fmt.Sprintf(`{"title":"Invalid owner","owner_id":%q}`, uuid.New()), "owner_id"},
	} {
		resp, body := collaborationRequest(t, f.projectFixture, tc.verb, tc.path, tc.payload)
		assertStatusError(t, resp, body, 400, "validation", tc.field)
	}
	bug := collaborationFields(t, f.projectFixture, "PATCH", typesPath+"/"+fieldID(t, rows[1]["id"]), `{"name":"缺陷排查","position":5}`, 200)
	issueField(t, bug, "key", `"bug"`)
	issueField(t, bug, "name", `"缺陷排查"`)
	issueField(t, bug, "position", "5")

	_, plain := f.create(t, `{"title":"Plain"}`)
	for _, field := range []string{"issue_type_key", "custom_fields", "owner_id"} {
		issueField(t, plain, field, "")
	}
	path, issue := f.create(t, fmt.Sprintf(`{"title":"Typed","issue_type_key":"qa_check","custom_fields":{"level":"high","legacy":"old"},"owner_id":%q}`, memberID))
	issueField(t, issue, "issue_type_key", `"qa_check"`)
	issueField(t, issue, "custom_fields", `{"legacy":"old","level":"high"}`)
	issueField(t, issue, "owner_id", jsonString(memberID.String()))
	resp, body = f.request(t, "PATCH", path, `{"status_key":"in_progress"}`)
	assertStatusError(t, resp, body, 409, "status_not_in_workflow", "")
	updated := f.write(t, "PATCH", path, fmt.Sprintf(`{"owner_id":%q,"custom_fields":{"level":"low","legacy":"kept"}}`, ownerID), 200)
	issueField(t, updated, "owner_id", jsonString(ownerID.String()))
	issueField(t, updated, "custom_fields", `{"legacy":"kept","level":"low"}`)
	updated = f.write(t, "PATCH", path, `{"owner_id":null}`, 200)
	issueField(t, updated, "owner_id", "")
	issueField(t, updated, "custom_fields", `{"legacy":"kept","level":"low"}`)
	for _, invalidPatch := range []string{`{"custom_fields":{"level":null}}`, `{"custom_fields":{"level":""}}`, `{"custom_fields":{}}`} {
		resp, body = f.request(t, "PATCH", path, invalidPatch)
		assertStatusError(t, resp, body, 400, "validation", "custom_fields.level")
	}

	// Retiring "legacy" from qa_check strips it from existing issues and unblocks subsequent edits.
	collaborationFields(t, f.projectFixture, "PATCH", typePath,
		`{"fields":[{"key":"level","name":"Level","kind":"select","required":true,"options":["low","high"]}]}`, 200)
	afterRetire := f.write(t, "GET", path, "", 200)
	issueField(t, afterRetire, "custom_fields", `{"level":"low"}`)
	afterRetire = f.write(t, "PATCH", path, `{"custom_fields":{"level":"high"}}`, 200)
	issueField(t, afterRetire, "custom_fields", `{"level":"high"}`)

	// Member removal clears issues.owner_id and issue_types.default_assignee.
	_, removableID := f.member(t, f.ws, "v090-remove-wire@example.com", "member")
	f.write(t, "PATCH", path, fmt.Sprintf(`{"owner_id":%q}`, removableID), 200)
	collaborationFields(t, f.projectFixture, "PATCH", typePath, fmt.Sprintf(`{"default_assignee":{"type":"member","id":%q}}`, removableID), 200)
	resp, body = collaborationRequest(t, f.projectFixture, "DELETE", "/api/members/"+removableID.String(), "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("remove member = %d %s", resp.StatusCode, body)
	}
	issueField(t, f.write(t, "GET", path, "", 200), "owner_id", "")
	for _, item := range attachmentRows(t, collaborationFields(t, f.projectFixture, "GET", typesPath, "", 200)["issue_types"]) {
		if string(item["id"]) == string(typ["id"]) {
			issueField(t, item, "default_assignee", "null")
		}
	}

	// Active actor invariants: archiving agent/squad clears default_assignee and archived actors are rejected.
	activeAgent := createAgent(t, f.projectFixture, `{"name":"Type assignee agent"}`)
	collaborationFields(t, f.projectFixture, "PATCH", typePath, fmt.Sprintf(`{"default_assignee":{"type":"agent","id":%q}}`, activeAgent), 200)
	collaborationFields(t, f.projectFixture, "POST", "/api/agents/"+activeAgent+"/archive", "", 200)
	for _, item := range attachmentRows(t, collaborationFields(t, f.projectFixture, "GET", typesPath, "", 200)["issue_types"]) {
		if string(item["id"]) == string(typ["id"]) {
			issueField(t, item, "default_assignee", "null")
		}
	}
	resp, body = collaborationRequest(t, f.projectFixture, "PATCH", typePath, fmt.Sprintf(`{"default_assignee":{"type":"agent","id":%q}}`, activeAgent))
	assertStatusError(t, resp, body, 400, "validation", "default_assignee")

	squadLeader := createAgent(t, f.projectFixture, `{"name":"Type squad leader"}`)
	squad := collaborationFields(t, f.projectFixture, "POST", "/api/squads", squadRequestBody("Type squad", squadLeader), 201)
	squadID := fieldID(t, nestedFields(t, squad["squad"])["id"])
	collaborationFields(t, f.projectFixture, "PATCH", typePath, fmt.Sprintf(`{"default_assignee":{"type":"squad","id":%q}}`, squadID), 200)
	collaborationFields(t, f.projectFixture, "POST", "/api/squads/"+squadID+"/archive", "", 200)
	for _, item := range attachmentRows(t, collaborationFields(t, f.projectFixture, "GET", typesPath, "", 200)["issue_types"]) {
		if string(item["id"]) == string(typ["id"]) {
			issueField(t, item, "default_assignee", "null")
		}
	}
	resp, body = collaborationRequest(t, f.projectFixture, "PATCH", typePath, fmt.Sprintf(`{"default_assignee":{"type":"squad","id":%q}}`, squadID))
	assertStatusError(t, resp, body, 400, "validation", "default_assignee")

	found, _ := f.list(t, "?type_key=qa_check")
	if len(found) != 1 {
		t.Fatalf("type search = %+v", found)
	}
	issueField(t, found[0], "id", string(issue["id"]))
	viewID, view := f.createView(t, `{"name":"Typed","layout":"list","filters":{"type_key":"qa_check"}}`)
	issueField(t, viewFilters(t, view), "type_key", `"qa_check"`)
	resp, body = f.viewRequest(t, "POST", "", `{"name":"Missing","layout":"list","filters":{"type_key":"missing"}}`)
	assertStatusError(t, resp, body, 400, "validation", "filters.type_key")

	typ = collaborationFields(t, f.projectFixture, "PATCH", typePath, `{"default_assignee":null,"workflow_id":null,"description":"updated"}`, 200)
	issueField(t, typ, "default_assignee", "null")
	issueField(t, typ, "workflow_id", "null")
	patch := f.write(t, "PATCH", path, `{"status_key":"in_progress"}`, 200)
	issueField(t, patch, "status_key", `"in_progress"`)
	resp, body = collaborationRequest(t, f.projectFixture, "DELETE", typePath, "")
	if resp.StatusCode != http.StatusNoContent || body != "" {
		t.Fatalf("delete type = %d %s", resp.StatusCode, body)
	}
	fallback := f.write(t, "GET", path, "", 200)
	issueField(t, fallback, "issue_type_key", "")
	taskIssues, _ := f.list(t, "?type_key=task")
	if len(taskIssues) != 2 {
		t.Fatalf("task fallback filter = %+v", taskIssues)
	}
	resp, body = f.viewRequest(t, "GET", "/"+viewID, "")
	issueField(t, viewFilters(t, projectFields(t, resp, body, 200)), "type_key", "")
}

func TestV090SummonWireContract(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	member, memberID := f.member(t, f.ws, "v090-summoner@example.com", "member")
	agentID := createAgent(t, f.projectFixture, `{"name":"Agent responder"}`)
	squad := collaborationFields(t, f.projectFixture, "POST", "/api/squads", squadRequestBody("Squad responder", agentID), 201)
	squadID := fieldID(t, nestedFields(t, squad["squad"])["id"])
	path, before := f.create(t, fmt.Sprintf(`{"title":"Collaboration","status_key":"in_progress","assignee":{"type":"member","id":%q}}`, f.userID(t)))
	issueID := fieldID(t, before["id"])
	var identifier string
	if err := json.Unmarshal(before["identifier"], &identifier); err != nil {
		t.Fatal(err)
	}
	refPath := "/api/issues/" + identifier
	socket := openRealtime(t, f.projectFixture)
	for _, target := range []struct{ kind, id, name string }{
		{"agent", agentID, "Agent responder"},
		{"squad", squadID, "Squad responder"},
	} {
		targetJSON := fmt.Sprintf(`{"type":%q,"id":%q}`, target.kind, target.id)
		payload := fmt.Sprintf(`{"target":%s,"prompt":"  Please help.  "}`, targetJSON)
		got := collaborationFields(t, member, "POST", refPath+"/summon", payload, 201)
		assertWorkflowKeys(t, got, "id", "issue_id", "chat_id", "chat_title", "target", "summoned_by", "prompt_preview",
			"initial_run_id", "latest_run_id", "latest_run_status", "created_at")
		issueField(t, got, "target", targetJSON)
		issueField(t, got, "issue_id", jsonString(issueID))
		issueField(t, got, "chat_title", jsonString("["+identifier+"] 协助："+target.name))
		issueField(t, got, "summoned_by", jsonString(memberID.String()))
		issueField(t, got, "prompt_preview", `"Please help."`)
		issueField(t, got, "latest_run_id", string(got["initial_run_id"]))
		issueField(t, got, "latest_run_status", `"queued"`)
		events := expectRealtime(t, socket, f.ws, service.EventChatChanged, service.EventChatMessageChanged, service.EventRunChanged, service.EventActivityCreated)
		sameRealtimeJSON(t, events[3].Payload, []byte(fmt.Sprintf(`{"issue_id":%q}`, issueID)))

		chatID, runID := fieldID(t, got["chat_id"]), fieldID(t, got["initial_run_id"])
		chat := collaborationFields(t, f.projectFixture, "GET", "/api/chats/"+chatID, "", 200)
		issueField(t, nestedFields(t, chat["chat"]), "visibility", `"workspace"`)
		var runAgent, chatScope, message string
		err := f.server.Pool.QueryRow(t.Context(), `SELECT r.agent_id::text, r.chat_id::text, m.body FROM runs r
			JOIN chat_messages m ON m.run_id=r.id WHERE r.id=$1 AND r.issue_id IS NULL`, uuid.MustParse(runID)).Scan(&runAgent, &chatScope, &message)
		if err != nil || runAgent != agentID || chatScope != chatID || message != "关联任务 "+identifier+"（Collaboration）\n\nPlease help." {
			t.Fatalf("summon run agent=%s chat=%s message=%q, %v", runAgent, chatScope, message, err)
		}
		if target.kind == "agent" {
			latest := testutil.InsertRun(t, f.server.Pool, testutil.SeedRun{
				WorkspaceID: f.ws, ChatID: uuid.MustParse(chatID), AgentID: uuid.MustParse(agentID),
				Status: "completed", CreatedAt: f.server.Clock.Now().Add(time.Second),
			})
			list := collaborationFields(t, f.projectFixture, "GET", refPath+"/summons", "", 200)
			rows := attachmentRows(t, list["summons"])
			if len(rows) != 1 {
				t.Fatalf("summon list = %s", list["summons"])
			}
			issueField(t, rows[0], "latest_run_id", jsonString(latest.String()))
			issueField(t, rows[0], "latest_run_status", `"completed"`)
		}
	}
	after := f.write(t, "GET", path, "", 200)
	issueField(t, after, "assignee", string(before["assignee"]))
	issueField(t, after, "status_key", string(before["status_key"]))
	activities := f.write(t, "GET", path+"/activities", "", 200)
	rows := attachmentRows(t, activities["activities"])
	if len(rows) != 3 {
		t.Fatalf("activities = %s", activities["activities"])
	}
	issueField(t, rows[2], "action", `"issue_summoned"`)
	lastDetails := nestedFields(t, rows[2]["details"])
	assertWorkflowKeys(t, lastDetails, "summon_id", "chat_id", "run_id", "target_type", "target_id")
	lastChatID := fieldID(t, lastDetails["chat_id"])

	// Making the summon chat private keeps chat_id/run_id for its owner (member) and omits them for other viewers.
	collaborationFields(t, member, "PATCH", "/api/chats/"+lastChatID, `{"visibility":"private"}`, 200)
	memberActs := collaborationFields(t, member, "GET", refPath+"/activities", "", 200)
	assertWorkflowKeys(t, nestedFields(t, attachmentRows(t, memberActs["activities"])[2]["details"]),
		"summon_id", "chat_id", "run_id", "target_type", "target_id")
	peerActs := f.write(t, "GET", path+"/activities", "", 200)
	assertWorkflowKeys(t, nestedFields(t, attachmentRows(t, peerActs["activities"])[2]["details"]),
		"summon_id", "target_type", "target_id")

	// Deleting the summon chat omits chat_id and run_id even for its owner.
	delResp, delBody := collaborationRequest(t, member, "DELETE", "/api/chats/"+lastChatID, "")
	if delResp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete summon chat = %d %s", delResp.StatusCode, delBody)
	}
	memberActs = collaborationFields(t, member, "GET", refPath+"/activities", "", 200)
	assertWorkflowKeys(t, nestedFields(t, attachmentRows(t, memberActs["activities"])[2]["details"]),
		"summon_id", "target_type", "target_id")

	for _, tc := range []struct{ body, field string }{
		{`{"target":{"type":"member"},"prompt":"work"}`, "target"},
		{fmt.Sprintf(`{"target":{"type":"agent","id":%q},"prompt":"  "}`, agentID), "prompt"},
		{fmt.Sprintf(`{"target":{"type":"squad","id":%q},"prompt":"work"}`, uuid.New()), "target"},
	} {
		resp, body := collaborationRequest(t, member, "POST", refPath+"/summon", tc.body)
		assertStatusError(t, resp, body, 400, "validation", tc.field)
	}
	archived := testutil.InsertAgent(t, f.server.Pool, f.ws, f.userID(t), uuid.Nil, "Archived responder", true)
	resp, body := collaborationRequest(t, member, "POST", refPath+"/summon", fmt.Sprintf(`{"target":{"type":"agent","id":%q},"prompt":"work"}`, archived))
	assertStatusError(t, resp, body, 400, "validation", "target")

	resp, body = f.request(t, "DELETE", path, "")
	if resp.StatusCode != 204 {
		t.Fatalf("delete issue = %d %s", resp.StatusCode, body)
	}
	var count int
	if err := f.server.Pool.QueryRow(t.Context(), "SELECT count(*) FROM issue_summons WHERE issue_id=$1", uuid.MustParse(issueID)).Scan(&count); err != nil || count != 0 {
		t.Fatalf("deleted issue summons = %d, %v", count, err)
	}
}

func TestV090SmokeProbeAndWorkloadPrivacy(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	member, memberID := f.member(t, f.ws, "v090-probe@example.com", "member")
	rt := testutil.InsertRuntime(t, f.server.Pool, f.ws, f.userID(t), f.server.Clock.Now())
	agentID := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Probe agent","runtime_id":%q,"model":"probe-model"}`, rt))
	idleID := createAgent(t, f.projectFixture, `{"name":"Idle probe agent"}`)
	workload := func(user projectFixture, id string) map[string]json.RawMessage {
		t.Helper()
		resp, body := collaborationRequest(t, user, "GET", "/api/agents/workload", "")
		if resp.Header.Get("Cache-Control") != "private, no-store" {
			t.Fatalf("workload cache policy = %q", resp.Header.Get("Cache-Control"))
		}
		for _, row := range attachmentRows(t, projectFields(t, resp, body, 200)["agents"]) {
			if string(row["agent_id"]) == jsonString(id) {
				return row
			}
		}
		t.Fatalf("agent %s missing from %s", id, body)
		return nil
	}
	idle := workload(member, idleID)
	assertWorkflowKeys(t, idle, "agent_id", "online", "queued", "running", "run_count", "last_active_at", "machine_name",
		"cli_kind", "configured_model", "last_run_id", "last_run_chat_id", "last_run_status", "last_run_failure_kind", "last_run_failure_message", "last_run_finished_at")
	for field, want := range map[string]string{
		"machine_name": `""`, "cli_kind": `""`, "last_run_id": "null", "last_run_chat_id": "null", "last_run_status": `""`, "last_run_finished_at": "null",
	} {
		issueField(t, idle, field, want)
	}

	result := collaborationFields(t, member, "POST", "/api/agents/"+agentID+"/smoke-test", "", 201)
	assertWorkflowKeys(t, result, "chat_id", "run_id")
	chatID, runID := fieldID(t, result["chat_id"]), fieldID(t, result["run_id"])
	chat := collaborationFields(t, member, "GET", "/api/chats/"+chatID, "", 200)
	issueField(t, nestedFields(t, chat["chat"]), "title", `"执行自检 · Probe agent"`)
	issueField(t, nestedFields(t, chat["chat"]), "visibility", `"private"`)
	issueField(t, nestedFields(t, chat["chat"]), "owner_user_id", jsonString(memberID.String()))
	msg := attachmentRows(t, chat["messages"])
	if len(msg) != 1 {
		t.Fatalf("probe messages = %s", chat["messages"])
	}
	issueField(t, msg[0], "body", `"请仅回复 BATON-PROBE-OK，用于验证本机执行环境、模型与登录凭据是否正常。"`)
	resp, body := collaborationRequest(t, f.projectFixture, "GET", "/api/chats/"+chatID, "")
	assertStatusError(t, resp, body, 404, "not_found", "")

	own := workload(member, agentID)
	for field, want := range map[string]string{
		"online": "true", "queued": "1", "run_count": "1", "machine_name": `"Seeded machine"`, "cli_kind": `"test-cli"`,
		"configured_model": `"probe-model"`, "last_run_id": jsonString(runID), "last_run_chat_id": jsonString(chatID), "last_run_status": `"queued"`,
	} {
		issueField(t, own, field, want)
	}
	finished := f.server.Clock.Now().Add(time.Second)
	if _, err := f.server.Pool.Exec(t.Context(), `UPDATE runs SET status='failed', failure_kind='transient',
		failure_message='run failed (transient error)', finished_at=$2 WHERE id=$1`, uuid.MustParse(runID), finished); err != nil {
		t.Fatal(err)
	}
	own = workload(member, agentID)
	issueField(t, own, "last_run_status", `"failed"`)
	issueField(t, own, "last_run_failure_kind", `"transient"`)
	issueField(t, own, "last_run_failure_message", `"run failed (transient error)"`)
	var actual time.Time
	if err := json.Unmarshal(own["last_run_finished_at"], &actual); err != nil || !actual.Equal(finished) {
		t.Fatalf("last finished at = %s, %v", own["last_run_finished_at"], err)
	}
	peer := workload(f.projectFixture, agentID)
	for field, want := range map[string]string{
		"run_count": "0", "last_run_id": "null", "last_run_chat_id": "null", "last_run_finished_at": "null",
		"last_run_status": `""`, "last_run_failure_kind": `""`, "last_run_failure_message": `""`,
	} {
		issueField(t, peer, field, want)
	}

	// An issue run sets last_run_id while keeping last_run_chat_id null.
	_, issueBody := f.create(t, `{"title":"Workload issue run"}`)
	issueRunID := testutil.InsertRun(t, f.server.Pool, testutil.SeedRun{
		WorkspaceID: f.ws, IssueID: uuid.MustParse(fieldID(t, issueBody["id"])), AgentID: uuid.MustParse(idleID),
		Status: "completed", CreatedAt: f.server.Clock.Now().Add(2 * time.Second),
	})
	idleWithIssueRun := workload(member, idleID)
	issueField(t, idleWithIssueRun, "last_run_id", jsonString(issueRunID.String()))
	issueField(t, idleWithIssueRun, "last_run_chat_id", "null")
	archived := testutil.InsertAgent(t, f.server.Pool, f.ws, f.userID(t), uuid.Nil, "Archived probe agent", true)
	resp, body = collaborationRequest(t, member, "POST", "/api/agents/"+archived.String()+"/smoke-test", "")
	assertStatusError(t, resp, body, 409, "agent_already_archived", "")
}

func TestV090RunPrincipalCanReadAndCreateTypedIssues(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	for _, path := range []string{"/api/issue-types", f.issuePath + "/summons"} {
		resp, body := f.runRequest(t, "GET", path, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("run GET %s = %d %s", path, resp.StatusCode, body)
		}
	}
	resp, body := f.runRequest(t, "POST", "/api/issues", `{"title":"Reported defect","issue_type_key":"bug","custom_fields":{"repro_env":"Test"}}`)
	issueField(t, projectFields(t, resp, body, 201), "issue_type_key", `"bug"`)
	for _, path := range []string{
		"/api/issue-types", f.issuePath + "/summon", "/api/agents/" + f.bundle.Run.AgentID.String() + "/smoke-test",
	} {
		resp, body := f.runRequest(t, "POST", path, `{}`)
		assertStatusError(t, resp, body, 403, "forbidden", "")
	}
	resp, body = f.runRequest(t, "POST", "/api/issues", fmt.Sprintf(`{"title":"Set owner","owner_id":%q}`, f.userID(t)))
	assertStatusError(t, resp, body, 403, "forbidden", "")
	if strings.Contains(body, f.bundle.RunToken) {
		t.Fatal("error exposed run token")
	}
}

func TestV090TypeWorkflowReviewAndBundleWireContract(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	reviewer, reviewerID := f.member(t, f.ws, "v090-wire-reviewer@example.com", "member")
	ownerID := f.userID(t)

	gatedWf := collaborationFields(t, f.projectFixture, "POST", "/api/workflows", fmt.Sprintf(`{
		"name":"Gated type workflow",
		"steps":[
			{"status_key":"todo","handler":{"type":"none"}},
			{"status_key":"in_progress","handler":{"type":"none"}},
			{"status_key":"in_review","requires_review":true,"handler":{"type":"member","id":%q},"back_status_key":"in_progress"},
			{"status_key":"done","handler":{"type":"none"}},
			{"status_key":"cancelled","handler":{"type":"none"}}
		]
	}`, reviewerID), 201)
	gatedWfID := fieldID(t, gatedWf["id"])

	narrowWf := collaborationFields(t, f.projectFixture, "POST", "/api/workflows", `{
		"name":"Narrow workflow",
		"steps":[
			{"status_key":"todo","handler":{"type":"none"}},
			{"status_key":"done","handler":{"type":"none"}},
			{"status_key":"cancelled","handler":{"type":"none"}}
		]
	}`, 201)
	narrowWfID := fieldID(t, narrowWf["id"])

	projectPath, _ := f.projectFixture.create(t, fmt.Sprintf(`{"name":"Gated project","workflow_id":%q}`, gatedWfID))
	projectID := projectPath[1:]

	typeA := collaborationFields(t, f.projectFixture, "POST", "/api/issue-types",
		fmt.Sprintf(`{"name":"Reviewed A","workflow_id":%q}`, gatedWfID), 201)
	typeAPath := "/api/issue-types/" + fieldID(t, typeA["id"])
	typeB := collaborationFields(t, f.projectFixture, "POST", "/api/issue-types",
		fmt.Sprintf(`{"name":"Reviewed B","workflow_id":%q}`, gatedWfID), 201)
	typeBPath := "/api/issue-types/" + fieldID(t, typeB["id"])

	issuePath, _ := f.create(t, fmt.Sprintf(`{"title":"Needs review","project_id":%q,"issue_type_key":"reviewed_a","status_key":"in_progress"}`, projectID))
	f.write(t, "POST", issuePath+"/move", `{"status_key":"in_review","review_summary":"Ready"}`, 200)

	// #1: Changing issue_type_key + assignee together during pending review -> 409 review_required.
	resp, body := f.request(t, "PATCH", issuePath, fmt.Sprintf(`{"issue_type_key":"reviewed_b","assignee":{"type":"member","id":%q}}`, ownerID))
	assertStatusError(t, resp, body, 409, "review_required", "")
	resp, body = f.request(t, "PATCH", issuePath, `{"issue_type_key":"reviewed_b","assignee":null}`)
	assertStatusError(t, resp, body, 409, "review_required", "")
	// Changing issue_type_key alone (same effective workflow) succeeds.
	f.write(t, "PATCH", issuePath, `{"issue_type_key":"reviewed_b"}`, 200)

	// #2: Project workflow preview & switch skip typed-override issues while migrating non-overridden issues.
	plainPath, _ := f.create(t, fmt.Sprintf(`{"title":"Plain in project","project_id":%q,"status_key":"in_progress"}`, projectID))
	previewResp, previewBody := f.projectFixture.request(t, "GET", projectPath+"/workflow-preview?workflow_id="+narrowWfID, "")
	preview := projectFields(t, previewResp, previewBody, 200)
	if string(preview["missing"]) != `[{"status_key":"in_progress","issue_count":1}]` {
		t.Fatalf("project preview = %s", preview["missing"])
	}
	switchResp, switchBody := f.projectFixture.request(t, "PUT", projectPath+"/workflow",
		fmt.Sprintf(`{"workflow_id":%q,"remap":{"in_progress":"todo"}}`, narrowWfID))
	projectFields(t, switchResp, switchBody, 200)
	issueField(t, f.write(t, "GET", plainPath, "", 200), "status_key", `"todo"`)
	issueField(t, f.write(t, "GET", issuePath, "", 200), "status_key", `"in_review"`)

	// Unmapped status on PATCH/DELETE /api/issue-types/{id} -> 409 workflow_steps_in_use.
	for _, tc := range []struct{ verb, path, payload string }{
		{"PATCH", typeBPath, fmt.Sprintf(`{"workflow_id":%q}`, narrowWfID)},
		{"DELETE", typeBPath, ""},
	} {
		resp, body = collaborationRequest(t, f.projectFixture, tc.verb, tc.path, tc.payload)
		assertStatusError(t, resp, body, 409, "workflow_steps_in_use", "")
		if !strings.Contains(body, `"status_key":"in_review"`) {
			t.Fatalf("%s %s body = %s", tc.verb, tc.path, body)
		}
	}
	// With remap, abandoning the pending review -> 409 review_required.
	for _, tc := range []struct{ verb, path, payload string }{
		{"PATCH", typeBPath, fmt.Sprintf(`{"workflow_id":%q,"remap":{"in_review":"todo"}}`, narrowWfID)},
		{"DELETE", typeBPath, `{"remap":{"in_review":"todo"}}`},
	} {
		resp, body = collaborationRequest(t, f.projectFixture, tc.verb, tc.path, tc.payload)
		assertStatusError(t, resp, body, 409, "review_required", "")
	}

	// Reviewer approves the round -> issue advances to "done". Rebinding typeB's workflow invalidates the approval.
	reviews := attachmentRows(t, f.write(t, "GET", issuePath+"/reviews", "", 200)["reviews"])
	reviewID := fieldID(t, reviews[0]["id"])
	collaborationFields(t, reviewer, "POST", "/api/issues"+issuePath+"/reviews/"+reviewID+"/decision", `{"state":"approved"}`, 200)
	collaborationFields(t, f.projectFixture, "PATCH", typeBPath, `{"workflow_id":null}`, 200)
	reviewsAfter := attachmentRows(t, f.write(t, "GET", issuePath+"/reviews", "", 200)["reviews"])
	if string(reviewsAfter[0]["invalidated_at"]) == "null" || string(reviewsAfter[0]["invalidated_at"]) == "" {
		t.Fatalf("expected invalidated_at to be set after workflow rebind, got %s", reviewsAfter[0]["invalidated_at"])
	}

	// Create an in_progress issue on typeA (project has narrowWf without in_progress), then DELETE typeA with remap.
	typeAIssuePath, _ := f.create(t, fmt.Sprintf(`{"title":"Type A in progress","project_id":%q,"issue_type_key":"reviewed_a","status_key":"in_progress"}`, projectID))
	resp, body = collaborationRequest(t, f.projectFixture, "DELETE", typeAPath, "")
	assertStatusError(t, resp, body, 409, "workflow_steps_in_use", "")
	resp, body = collaborationRequest(t, f.projectFixture, "DELETE", typeAPath, `{"remap":{"in_progress":"todo"}}`)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete typeA with remap = %d %s", resp.StatusCode, body)
	}
	remappedIssue := f.write(t, "GET", typeAIssuePath, "", 200)
	issueField(t, remappedIssue, "status_key", `"todo"`)
	issueField(t, remappedIssue, "issue_type_key", "")

	// #6: PublishIssueBundle supports issue_type_key and custom_fields on HTTP wire.
	bundleType := collaborationFields(t, f.projectFixture, "POST", "/api/issue-types", `{
		"name":"Release Bundle",
		"fields":[{"key":"release_tag","name":"Release Tag","kind":"text","required":true}]
	}`, 201)
	issueField(t, bundleType, "key", `"release_bundle"`)
	agentID := createAgent(t, f.projectFixture, `{"name":"Bundle agent"}`)
	chat := collaborationFields(t, f.projectFixture, "POST", "/api/chats", fmt.Sprintf(`{"agent_id":%q}`, agentID), 201)
	chatID := fieldID(t, nestedFields(t, chat["chat"])["id"])
	msg := collaborationFields(t, f.projectFixture, "POST", "/api/chats/"+chatID+"/messages", `{"body":"Ship v0.9.0"}`, 201)
	msgID := fieldID(t, nestedFields(t, msg["message"])["id"])

	resp, body = collaborationRequest(t, f.projectFixture, "POST", "/api/chats/"+chatID+"/publish-issue-bundle",
		fmt.Sprintf(`{"source_message_id":%q,"title":"Bundle missing field","issue_type_key":"release_bundle"}`, msgID))
	assertStatusError(t, resp, body, 400, "validation", "custom_fields.release_tag")

	bundle := collaborationFields(t, f.projectFixture, "POST", "/api/chats/"+chatID+"/publish-issue-bundle", fmt.Sprintf(`{
		"source_message_id":%q,
		"title":"Release v0.9.0",
		"issue_type_key":"release_bundle",
		"custom_fields":{"release_tag":"v0.9.0"},
		"subtasks":[{"title":"Tag repository"}]
	}`, msgID), 201)
	parent := nestedFields(t, bundle["parent"])
	issueField(t, parent, "issue_type_key", `"release_bundle"`)
	issueField(t, parent, "custom_fields", `{"release_tag":"v0.9.0"}`)
	subs := attachmentRows(t, bundle["subtasks"])
	if len(subs) != 1 {
		t.Fatalf("bundle subtasks = %s", bundle["subtasks"])
	}
	issueField(t, subs[0], "issue_type_key", "")
	issueField(t, subs[0], "custom_fields", "")
}
