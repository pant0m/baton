package handler_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/pkg/protocol"
)

func TestPrivateChatHTTPRealtimeAndRunTokens(t *testing.T) {
	t.Parallel()
	f := runAuthFixture{issueFixture: newIssueFixture(t)}
	admin, _ := f.member(t, f.ws, "chat-admin@example.com", "admin")
	f.pat = createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	rt := registerTestDaemon(t, f.projectFixture, f.pat, testDaemonRegistration())
	agent := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Chat agent","runtime_id":%q}`, rt.ID))
	squad := collaborationFields(t, f.projectFixture, "POST", "/api/squads", squadRequestBody("Chat readers", agent), 201)
	squadID := fieldID(t, nestedFields(t, squad["squad"])["id"])
	project, workflowID := f.projectWithWorkflow(t, `{"name":"Chat read workflow","steps":[{"status_key":"todo"},{"status_key":"done"},{"status_key":"cancelled"}]}`)
	issue, _ := f.create(t, fmt.Sprintf(`{"title":"Readable issue","project_id":%q}`, project))
	issuePath := "/api/issues" + issue

	ownerSocket := openRealtime(t, f.projectFixture)
	adminSocket := openRealtime(t, admin)
	created := collaborationFields(t, f.projectFixture, "POST", "/api/chats", fmt.Sprintf(`{"agent_id":%q}`, agent), 201)
	chat := nestedFields(t, created["chat"])
	id := fieldID(t, chat["id"])
	path := "/api/chats/" + id
	expectPayload(t, ownerSocket, f.ws, service.EventChatChanged, fmt.Sprintf(`{"id":%q}`, id))
	issueField(t, chat, "pending_draft_recovery", "null")
	issueField(t, chat, "archived_at", "null")
	ownerList := collaborationFields(t, f.projectFixture, "GET", "/api/chats?limit=1", "", 200)
	issueField(t, ownerList, "next_cursor", "null")
	issueField(t, attachmentRows(t, ownerList["chats"])[0], "id", jsonString(id))
	issueField(t, collaborationFields(t, admin, "GET", "/api/chats?include_archived=true", "", 200), "chats", "[]")

	msg := `{"body":"Private turn","client_op_id":"chat-turn"}`
	message := collaborationFields(t, f.projectFixture, "POST", path+"/messages", msg, 201)
	assertWorkflowKeys(t, message, "message", "run", "run_input")
	issueField(t, message, "run_input", "null")
	run := nestedFields(t, message["run"])
	runID := fieldID(t, run["id"])
	issueField(t, run, "scope", `"chat"`)
	issueField(t, run, "issue_id", "null")
	issueField(t, run, "chat_id", jsonString(id))
	issueField(t, run, "squad_id", "null")
	issueField(t, run, "steerable", "false")
	issueField(t, run, "run_mode", `"rpc"`)
	msgID := fieldID(t, nestedFields(t, message["message"])["id"])
	events := expectRealtime(t, ownerSocket, f.ws, service.EventChatChanged, service.EventChatMessageChanged, service.EventRunChanged)
	sameRealtimeJSON(t, events[1].Payload, []byte(fmt.Sprintf(`{"id":%q,"chat_id":%q}`, msgID, id)))
	replay := collaborationFields(t, f.projectFixture, "POST", path+"/messages", msg, 200)
	sameRealtimeJSON(t, replay["message"], message["message"])
	resp, body := collaborationRequest(t, f.projectFixture, "POST", path+"/messages", `{"body":"Changed","client_op_id":"chat-turn"}`)
	assertStatusError(t, resp, body, 409, "client_op_conflict", "")
	resp, body = collaborationRequest(t, f.projectFixture, "GET", path+"?before_turn_seq=0", "")
	assertStatusError(t, resp, body, 400, "validation", "before_turn_seq")

	chatRun := path + "/runs/" + runID
	for _, op := range []struct{ method, path, input string }{
		{"GET", path, ""}, {"PATCH", path, `{"title":"Intrusion"}`}, {"DELETE", path, ""},
		{"POST", path + "/messages", msg}, {"GET", chatRun + "/events", ""},
		{"POST", chatRun + "/stop", ""}, {"POST", path + "/draft-recovery/ack", fmt.Sprintf(`{"run_id":%q}`, runID)},
		{"POST", path + "/archive", ""}, {"POST", path + "/restore", ""},
	} {
		resp, body := collaborationRequest(t, admin, op.method, op.path, op.input)
		assertStatusError(t, resp, body, 404, "not_found", "")
	}
	generic := "/api/runs/" + runID
	for _, user := range []projectFixture{admin, f.projectFixture} {
		list := collaborationFields(t, user, "GET", "/api/runs?agent_id="+agent, "", 200)
		issueField(t, list, "runs", "[]")
		for _, op := range []struct{ method, path string }{
			{"GET", generic}, {"GET", generic + "/events"}, {"GET", generic + "/inputs"}, {"GET", generic + "/usage"},
			{"POST", generic + "/cancel"}, {"POST", generic + "/inputs/" + uuid.NewString() + "/fallback"},
		} {
			resp, body := collaborationRequest(t, user, op.method, op.path, "")
			assertStatusError(t, resp, body, 404, "not_found", "")
		}
	}
	detail := collaborationFields(t, f.projectFixture, "GET", path, "", 200)
	assertWorkflowKeys(t, detail, "chat", "messages", "active_run", "queued_runs", "run_summaries", "pending_draft_recovery")
	issueField(t, detail, "active_run", "null")
	issueField(t, attachmentRows(t, detail["queued_runs"])[0], "id", jsonString(runID))
	issueField(t, attachmentRows(t, detail["run_summaries"])[0], "id", jsonString(runID))

	claim := protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation}
	resp, body = daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/claim", claim)
	if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &f.bundle) != nil || f.bundle.Run.ID.String() != runID || f.bundle.RunToken == "" {
		t.Fatalf("claim chat run = %d", resp.StatusCode)
	}
	expectRealtime(t, ownerSocket, f.ws, service.EventRunChanged)
	for _, url := range []string{
		"/api/members", "/api/agents", "/api/agents/" + agent, "/api/squads", "/api/squads/" + squadID,
		"/api/statuses", "/api/workflows", "/api/workflows/" + workflowID, "/api/projects", "/api/projects/" + project,
		"/api/issues", issuePath, issuePath + "/children", issuePath + "/comments", issuePath + "/activities", issuePath + "/attachments",
	} {
		resp, body := f.runRequest(t, "GET", url, "")
		projectFields(t, resp, body, 200)
	}
	for _, url := range []string{"/api/issues", issuePath + "/move", issuePath + "/comments", issuePath + "/dependencies"} {
		resp, body := f.runRequest(t, "POST", url, `{`)
		assertStatusError(t, resp, body, 403, "forbidden", "")
	}
	resp, body = f.runRequest(t, "DELETE", issuePath+"/dependencies/"+uuid.NewString(), "")
	assertStatusError(t, resp, body, 403, "forbidden", "")
	resp, body = f.runRequest(t, "GET", path, "")
	assertStatusError(t, resp, body, 403, "forbidden", "")
	daemonSocket := openDaemon(t, f.projectFixture, f.pat, rt)
	daemonRun := "/api/daemon/runs/" + runID
	resp, body = daemonRequest(t, f.projectFixture, f.pat, daemonRun+"/start", protocol.StartRunRequest{
		RuntimeID: rt.ID, Generation: rt.Generation, Steerable: true,
	})
	issueField(t, projectFields(t, resp, body, 200), "steerable", "true")
	expectRealtime(t, ownerSocket, f.ws, service.EventRunChanged)
	steered := collaborationFields(t, f.projectFixture, "POST", path+"/messages", fmt.Sprintf(`{"body":"Steer","busy_action":"steer","target_run_id":%q}`, runID), 201)
	input := nestedFields(t, steered["run_input"])
	issueField(t, input, "status", `"pending"`)
	inputID := fieldID(t, input["id"])
	steer := readDaemonMessage(t, daemonSocket, protocol.TypeSteerRun)
	sameRealtimeJSON(t, steer.Payload, []byte(fmt.Sprintf(`{"run_id":%q,"input_id":%q,"text":"Steer"}`, runID, inputID)))
	events = expectRealtime(t, ownerSocket, f.ws, service.EventChatChanged, service.EventChatMessageChanged, service.EventRunInputChanged)
	issueField(t, nestedFields(t, events[2].Payload), "chat_id", jsonString(id))
	issueField(t, nestedFields(t, events[2].Payload), "run_id", jsonString(runID))

	page := collaborationFields(t, f.projectFixture, "GET", chatRun+"/events", "", 200)
	issueField(t, page, "events", "[]")
	resp, body = daemonRequest(t, f.projectFixture, f.pat, daemonRun+"/events", protocol.EventsBatchRequest{
		RuntimeID: rt.ID, Generation: rt.Generation, Events: []protocol.RunEventItem{{Seq: 1, Kind: "message", Payload: json.RawMessage(`{"type":"delta","delta":"Private output"}`), CreatedAt: f.server.Clock.Now()}},
	})
	projectFields(t, resp, body, 200)
	expectRealtime(t, ownerSocket, f.ws, service.EventRunEventCreated)
	issueField(t, collaborationFields(t, f.projectFixture, "GET", chatRun+"/events", "", 200), "next_after_seq", "1")
	ack := protocol.AckRunInputRequest{RuntimeID: rt.ID, Generation: rt.Generation, Status: "delivered"}
	resp, body = daemonRequest(t, f.projectFixture, f.pat, daemonRun+"/inputs/"+inputID+"/ack", ack)
	issueField(t, projectFields(t, resp, body, 200), "status", `"delivered"`)
	expectRealtime(t, ownerSocket, f.ws, service.EventRunInputChanged)

	// A completed run stores the exact decoded text, even above the shared JSON limit.
	finalText := strings.Repeat("x\n\t\x01", 25*1024)
	resp, body = daemonRequest(t, f.projectFixture, f.pat, daemonRun+"/finish", protocol.FinishRunRequest{
		RuntimeID: rt.ID, Generation: rt.Generation, Outcome: "completed", FinalText: finalText,
	})
	issueField(t, projectFields(t, resp, body, 200), "status", `"completed"`)
	expectRealtime(t, ownerSocket, f.ws, service.EventRunChanged, service.EventChatMessageChanged)
	messages := attachmentRows(t, collaborationFields(t, f.projectFixture, "GET", path, "", 200)["messages"])
	var foundOutput bool
	for _, message := range messages {
		if string(message["role"]) == `"assistant"` {
			var output string
			if err := json.Unmarshal(message["body"], &output); err != nil || output != finalText {
				t.Fatalf("assistant returned %d bytes, want %d (%v)", len(output), len(finalText), err)
			}
			foundOutput = true
		}
	}
	if !foundOutput {
		t.Fatal("missing assistant message")
	}

	queued := collaborationFields(t, f.projectFixture, "POST", path+"/messages", `{"body":"Restore me"}`, 201)
	recoveryID := fieldID(t, nestedFields(t, queued["run"])["id"])
	stopPath := path + "/runs/" + recoveryID + "/stop"
	resp, body = collaborationRequest(t, f.projectFixture, "POST", stopPath, `{"queued_action":"unknown"}`)
	assertStatusError(t, resp, body, 400, "validation", "queued_action")
	resp, body = collaborationRequest(t, f.projectFixture, "POST", stopPath, `{"unknown":true}`)
	assertStatusError(t, resp, body, 400, "validation", "unknown")
	stopped := collaborationFields(t, f.projectFixture, "POST", stopPath, `{"queued_action":"edit"}`, 200)
	assertWorkflowKeys(t, stopped, "run", "restored_draft")
	issueField(t, stopped, "restored_draft", `"Restore me"`)
	recovery := collaborationFields(t, f.projectFixture, "GET", path, "", 200)
	issueField(t, nestedFields(t, recovery["pending_draft_recovery"]), "run_id", jsonString(recoveryID))
	sameRealtimeJSON(t, nestedFields(t, recovery["chat"])["pending_draft_recovery"], recovery["pending_draft_recovery"])
	realtimeRequest(t, f.projectFixture, "POST", path+"/draft-recovery/ack", fmt.Sprintf(`{"run_id":%q}`, recoveryID), 204)
	issueField(t, collaborationFields(t, f.projectFixture, "GET", path, "", 200), "pending_draft_recovery", "null")
	renamed := collaborationFields(t, f.projectFixture, "PATCH", path, `{"title":"Renamed"}`, 200)
	issueField(t, nestedFields(t, renamed["chat"]), "title", `"Renamed"`)
	collaborationFields(t, f.projectFixture, "POST", path+"/archive", "", 200)
	resp, body = collaborationRequest(t, f.projectFixture, "POST", path+"/messages", `{"body":"Archived"}`)
	assertStatusError(t, resp, body, 409, "chat_archived", "")
	collaborationFields(t, f.projectFixture, "POST", path+"/restore", "", 200)
	realtimeRequest(t, f.projectFixture, "DELETE", path, "", 204)
	expectRealtime(t, ownerSocket, f.ws, service.EventChatChanged, service.EventChatMessageChanged, service.EventRunChanged,
		service.EventRunChanged, service.EventChatChanged, service.EventChatChanged, service.EventChatChanged, service.EventChatChanged, service.EventChatChanged)
	expectPayload(t, ownerSocket, f.ws, service.EventChatDeleted, fmt.Sprintf(`{"id":%q}`, id))

	// A workspace-wide event confirms the admin socket was live without receiving any earlier chat frame.
	f.projectFixture.create(t, `{"name":"Realtime sentinel"}`)
	expectRealtime(t, adminSocket, f.ws, service.EventProjectCreated)
}

func TestChatGetRunSummaries(t *testing.T) {
	t.Parallel()
	f := runAuthFixture{issueFixture: newIssueFixture(t)}
	f.pat = createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	rt := registerTestDaemon(t, f.projectFixture, f.pat, testDaemonRegistration())
	agent := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Summary agent","runtime_id":%q}`, rt.ID))

	created := collaborationFields(t, f.projectFixture, "POST", "/api/chats", fmt.Sprintf(`{"agent_id":%q}`, agent), 201)
	chatID := fieldID(t, nestedFields(t, created["chat"])["id"])
	path := "/api/chats/" + chatID

	// No runs yet: run_summaries must encode as [] (never null).
	empty := collaborationFields(t, f.projectFixture, "GET", path, "", 200)
	assertWorkflowKeys(t, empty, "chat", "messages", "active_run", "queued_runs", "run_summaries", "pending_draft_recovery")
	issueField(t, empty, "run_summaries", "[]")

	// Turn 1: enqueue, claim, start, emit tool_start + non-tool events, report multi-model usage, advance clock, finish.
	msg1 := collaborationFields(t, f.projectFixture, "POST", path+"/messages", `{"body":"Run tools"}`, 201)
	run1ID := fieldID(t, nestedFields(t, msg1["run"])["id"])
	claim := protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation}
	resp, body := daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/claim", claim)
	if resp.StatusCode != 200 {
		t.Fatalf("claim = %d %s", resp.StatusCode, body)
	}
	f.server.Clock.Advance(time.Second)
	startedAt := f.server.Clock.Now().UTC()
	daemonRun1 := "/api/daemon/runs/" + run1ID
	resp, body = daemonRequest(t, f.projectFixture, f.pat, daemonRun1+"/start", protocol.StartRunRequest{
		RuntimeID: rt.ID, Generation: rt.Generation,
	})
	projectFields(t, resp, body, 200)
	resp, body = daemonRequest(t, f.projectFixture, f.pat, daemonRun1+"/events", protocol.EventsBatchRequest{
		RuntimeID: rt.ID, Generation: rt.Generation,
		Events: []protocol.RunEventItem{
			{Seq: 1, Kind: "tool_start", Payload: json.RawMessage(`{"callId":"t1","name":"read"}`), CreatedAt: f.server.Clock.Now()},
			{Seq: 2, Kind: "tool_end", Payload: json.RawMessage(`{"callId":"t1","name":"read"}`), CreatedAt: f.server.Clock.Now()},
			{Seq: 3, Kind: "tool_start", Payload: json.RawMessage(`{"callId":"t2","name":"bash"}`), CreatedAt: f.server.Clock.Now()},
			{Seq: 4, Kind: "tool_start", Payload: json.RawMessage(`{"callId":"t3","name":"edit"}`), CreatedAt: f.server.Clock.Now()},
			{Seq: 5, Kind: "message", Payload: json.RawMessage(`{"type":"delta","delta":"Finished"}`), CreatedAt: f.server.Clock.Now()},
		},
	})
	projectFields(t, resp, body, 200)
	c1, c2 := 0.012, 0.008
	resp, body = daemonRequest(t, f.projectFixture, f.pat, daemonRun1+"/usage", protocol.UsageReportRequest{
		RuntimeID: rt.ID, Generation: rt.Generation,
		Usage: []protocol.UsageSnapshot{
			{Provider: "openai", Model: "gpt-5", InputTokens: 500, OutputTokens: 150, TotalTokens: 650, CostUSD: &c1, ObservationSeq: 1},
			{Provider: "anthropic", Model: "claude", InputTokens: 200, OutputTokens: 50, TotalTokens: 250, CostUSD: &c2, ObservationSeq: 2},
		},
	})
	if resp.StatusCode != 200 && resp.StatusCode != 204 {
		t.Fatalf("usage report = %d %s", resp.StatusCode, body)
	}
	f.server.Clock.Advance(3500 * time.Millisecond)
	finishedAt := f.server.Clock.Now().UTC()
	resp, body = daemonRequest(t, f.projectFixture, f.pat, daemonRun1+"/finish", protocol.FinishRunRequest{
		RuntimeID: rt.ID, Generation: rt.Generation, Outcome: "completed", FinalText: "Finished",
	})
	projectFields(t, resp, body, 200)

	// Turn 2: queued run (no started_at, no finished_at, no usage, 0 tools).
	f.server.Clock.Advance(time.Second)
	msg2 := collaborationFields(t, f.projectFixture, "POST", path+"/messages", `{"body":"Next turn"}`, 201)
	run2ID := fieldID(t, nestedFields(t, msg2["run"])["id"])

	detail := collaborationFields(t, f.projectFixture, "GET", path, "", 200)
	var summaries []service.ChatRunSummary
	if err := json.Unmarshal(detail["run_summaries"], &summaries); err != nil {
		t.Fatalf("unmarshal run_summaries: %v (%s)", err, string(detail["run_summaries"]))
	}
	if len(summaries) != 2 {
		t.Fatalf("run_summaries len = %d, want 2: %+v", len(summaries), summaries)
	}
	rawSummaries := attachmentRows(t, detail["run_summaries"])
	assertWorkflowKeys(t, rawSummaries[0], "id", "status", "trigger_kind", "created_at", "started_at", "finished_at", "duration_ms", "total_tokens", "cost_usd", "tool_count", "transcript_purged_at")
	issueField(t, rawSummaries[0], "transcript_purged_at", "null")

	s1 := summaries[0]
	if s1.ID.String() != run1ID || s1.Status != "completed" || s1.TriggerKind != "chat" ||
		s1.StartedAt == nil || !s1.StartedAt.Equal(startedAt) ||
		s1.FinishedAt == nil || !s1.FinishedAt.Equal(finishedAt) ||
		s1.DurationMS == nil || *s1.DurationMS != 3500 ||
		s1.TotalTokens != 900 || s1.CostUSD == nil || *s1.CostUSD != 0.02 || s1.ToolCount != 3 {
		t.Fatalf("summary[0] = %+v", s1)
	}
	s2 := summaries[1]
	if s2.ID.String() != run2ID || s2.Status != "queued" || s2.TriggerKind != "chat" ||
		s2.StartedAt != nil || s2.FinishedAt != nil || s2.DurationMS != nil ||
		s2.TotalTokens != 0 || s2.CostUSD != nil || s2.ToolCount != 0 {
		t.Fatalf("summary[1] = %+v", s2)
	}
}
