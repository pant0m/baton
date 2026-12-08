package handler_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/pkg/protocol"
)

func TestCommentRoutingConflictsAndRunInputFallback(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	runID := f.bundle.Run.ID.String()
	agentID := f.bundle.Run.AgentID.String()
	run := f.bundle.Run
	daemon := "/api/daemon/runs/" + runID
	path := f.issuePath + "/comments"
	user := f.projectFixture

	for _, invalid := range []struct{ input, field string }{
		{`{"body":"Bad choice","busy_actions":[]}`, "busy_actions"},
		{`{"body":"Bad choice","busy_actions":null}`, "busy_actions"},
		{`{"body":"Bad choice","busy_actions":{"invalid":{"action":"steer"}}}`, "busy_actions"},
		{fmt.Sprintf(`{"body":"Bad choice","busy_actions":{%q:{"action":"other"}}}`, agentID), "busy_actions"},
	} {
		resp, body := collaborationRequest(t, user, "POST", path, invalid.input)
		assertStatusError(t, resp, body, 400, "validation", invalid.field)
	}

	ignored := collaborationFields(t, user, "POST", path, fmt.Sprintf(`{"body":"[@Missing](mention://squad/%s)"}`, uuid.New()), 201)
	issueField(t, ignored, "triggered_runs", "[]")
	issueField(t, ignored, "run_inputs", "[]")

	choice := func(id string) string {
		return fmt.Sprintf(`{"body":"Live input","client_op_id":"operation","busy_actions":{%q:{"action":"steer","target_run_id":%q}}}`, agentID, id)
	}
	for _, conflict := range []struct{ input, code string }{
		{`{"body":"Live input","client_op_id":"operation"}`, "busy_runs_require_action"},
		{choice(uuid.NewString()), "busy_run_state_changed"},
		{choice(runID), "run_not_steerable"},
	} {
		resp, body := collaborationRequest(t, user, "POST", path, conflict.input)
		assertStatusError(t, resp, body, 409, conflict.code, "")
		var failure struct {
			Error struct {
				Details struct {
					BusyRecipients []service.BusyRecipient `json:"busy_recipients"`
				} `json:"details"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(body), &failure); err != nil {
			t.Fatal(err)
		}
		recipients := failure.Error.Details.BusyRecipients
		if len(recipients) != 1 || recipients[0].AgentID.String() != agentID ||
			recipients[0].RunID.String() != runID || recipients[0].AgentName != "Runner" ||
			recipients[0].Status != "claimed" || recipients[0].Steerable {
			t.Fatalf("busy recipients = %s", body)
		}
	}

	resp, body := daemonRequest(t, user, f.pat, daemon+"/start", protocol.StartRunRequest{
		RuntimeID: run.RuntimeID, Generation: run.Generation, Steerable: true,
	})
	issueField(t, projectFields(t, resp, body, 200), "steerable", "true")
	socket := openRealtime(t, user)
	created := collaborationFields(t, user, "POST", path, choice(runID), 201)
	comment := commentFromEnvelope(t, created)
	inputs := attachmentRows(t, created["run_inputs"])
	if len(inputs) != 1 {
		t.Fatalf("run inputs = %s", created["run_inputs"])
	}
	inputID := fieldID(t, inputs[0]["id"])
	issueField(t, inputs[0], "kind", `"steer_comment"`)
	issueField(t, inputs[0], "source_comment_id", string(comment["id"]))
	issueField(t, inputs[0], "source_chat_message_id", "null")
	issueField(t, inputs[0], "status", `"pending"`)
	events := expectRealtime(t, socket, f.ws, service.EventCommentCreated, service.EventRunInputChanged)
	realtimeInput := nestedFields(t, events[1].Payload)
	issueField(t, realtimeInput, "issue_id", string(comment["issue_id"]))
	issueField(t, realtimeInput, "chat_id", "null")
	issueField(t, realtimeInput, "id", jsonString(inputID))
	replay := collaborationFields(t, user, "POST", path, choice(runID), 200)
	sameRealtimeJSON(t, created["comment"], replay["comment"])
	sameRealtimeJSON(t, created["run_inputs"], replay["run_inputs"])
	resp, body = collaborationRequest(t, user, "POST", path, `{"body":"Changed","client_op_id":"operation"}`)
	assertStatusError(t, resp, body, 409, "client_op_conflict", "")
	resp, body = daemonRequest(t, user, f.pat, daemon+"/heartbeat", protocol.RunHeartbeatRequest{RuntimeID: run.RuntimeID, Generation: run.Generation})
	pending := attachmentRows(t, projectFields(t, resp, body, 200)["pending_inputs"])
	issueField(t, pending[0], "id", jsonString(inputID))
	issueField(t, pending[0], "text", `"Live input"`)

	path = "/api/runs/" + runID + "/inputs"
	list := collaborationFields(t, user, "GET", path, "", 200)
	sameRealtimeJSON(t, list["inputs"], created["run_inputs"])
	fallback := path + "/" + inputID + "/fallback"
	resp, body = collaborationRequest(t, user, "POST", fallback, "")
	assertStatusError(t, resp, body, 409, "run_input_not_recoverable", "")
	resp, body = collaborationRequest(t, user, "POST", path+"/"+uuid.NewString()+"/fallback", "")
	assertStatusError(t, resp, body, 404, "not_found", "")

	ackPath := daemon + "/inputs/" + inputID + "/ack"
	resp, body = collaborationRequest(t, user, "POST", ackPath, `{}`)
	assertStatusError(t, resp, body, 403, "forbidden", "")
	resp, body = daemonRequest(t, user, f.pat, ackPath, protocol.AckRunInputRequest{
		RuntimeID: run.RuntimeID, Generation: run.Generation, Status: "failed", FailureReason: "definitely unsent",
	})
	issueField(t, projectFields(t, resp, body, 200), "status", `"failed"`)
	recovered := collaborationFields(t, user, "POST", fallback, "", 200)
	queued := nestedFields(t, recovered["run"])
	input := nestedFields(t, recovered["input"])
	issueField(t, queued, "scope", `"issue"`)
	issueField(t, queued, "status", `"queued"`)
	issueField(t, input, "status", `"fallback_queued"`)
	issueField(t, input, "fallback_run_id", string(queued["id"]))
	sameRealtimeJSON(t, recovered["run"], collaborationFields(t, user, "POST", fallback, "", 200)["run"])
}

func TestRunCommentSteersAddressedAgentOrQueues(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	run := f.bundle.Run
	target := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Copywriter","runtime_id":%q}`, run.RuntimeID))
	other := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Copywriter Support","runtime_id":%q}`, run.RuntimeID))
	privateOwner, _ := f.member(t, f.ws, "steer-private-owner@example.com", "admin")
	hidden := createAgent(t, privateOwner, `{"name":"Copywriter Internal","visibility":"private"}`)
	path := f.issuePath + "/comments"
	commentInput := func(recipient, operation, text string) string {
		return fmt.Sprintf(`{"body":%q,"steer_agent_id":%q,"client_op_id":%q}`, text, recipient, operation)
	}
	resp, body := f.runRequest(t, "POST", path, commentInput("Copy", "ambiguous", "Ambiguous recipient"))
	assertStatusError(t, resp, body, 400, "validation", "steer_agent_id")
	if !strings.Contains(body, target) || !strings.Contains(body, other) || strings.Contains(body, hidden) || strings.Contains(body, "Internal") {
		t.Fatalf("ambiguity did not list only visible candidates: %s", body)
	}
	for _, recipient := range []string{hidden, "Copywriter Internal", uuid.NewString()} {
		resp, body = f.runRequest(t, "POST", path, commentInput(recipient, "unavailable", "Unavailable recipient"))
		assertStatusError(t, resp, body, 400, "validation", "steer_agent_id")
	}
	unrelated, _ := f.create(t, `{"title":"Unrelated issue"}`)
	resp, body = f.runRequest(t, "POST", "/api/issues"+unrelated+"/comments", commentInput("Copywriter", "unrelated", "Wrong issue"))
	assertStatusError(t, resp, body, 403, "forbidden", "")

	mention := "[@Copywriter](mention://agent/" + target + ")"
	resp, body = f.runRequest(t, "POST", path, commentInput("copywriter", "queue", "Initial request"))
	queued := projectFields(t, resp, body, 201)
	issueField(t, queued, "delivery", `"queued"`)
	issueField(t, nestedFields(t, queued["comment"]), "body", jsonString(mention+"\n\nInitial request"))
	issueField(t, attachmentRows(t, queued["run_inputs"])[0], "kind", `"initial_comment"`)

	resp, body = daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/claim", protocol.ClaimRequest{RuntimeID: run.RuntimeID, Generation: run.Generation})
	var worker protocol.RunExecutionBundle
	if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &worker) != nil || worker.Run.AgentID.String() != target {
		t.Fatalf("claim target = %d %s", resp.StatusCode, body)
	}
	resp, body = f.runRequest(t, "POST", path, commentInput(target, "not-ready", mention+" Wait for the next turn"))
	waiting := projectFields(t, resp, body, 201)
	issueField(t, waiting, "delivery", `"queued"`)
	issueField(t, nestedFields(t, waiting["comment"]), "body", jsonString(mention+" Wait for the next turn"))
	issueField(t, attachmentRows(t, waiting["run_inputs"])[0], "kind", `"followup_comment"`)

	daemon := "/api/daemon/runs/" + worker.Run.ID.String()
	resp, body = daemonRequest(t, f.projectFixture, f.pat, daemon+"/start", protocol.StartRunRequest{
		RuntimeID: run.RuntimeID, Generation: run.Generation, Steerable: true,
	})
	issueField(t, projectFields(t, resp, body, 200), "steerable", "true")

	steer := commentInput(target, "steer", "@Copywriter Also include 开业")
	resp, body = f.runRequest(t, "POST", path, steer)
	sent := projectFields(t, resp, body, 201)
	issueField(t, sent, "delivery", `"steered"`)
	issueField(t, nestedFields(t, sent["comment"]), "body", jsonString(mention+" Also include 开业"))
	issueField(t, nestedFields(t, sent["comment"]), "author", fmt.Sprintf(`{"type":"agent","id":%q}`, run.AgentID))
	input := attachmentRows(t, sent["run_inputs"])[0]
	issueField(t, input, "run_id", jsonString(worker.Run.ID.String()))
	issueField(t, input, "kind", `"steer_comment"`)
	issueField(t, input, "status", `"pending"`)
	resp, body = f.runRequest(t, "POST", path, steer)
	replay := projectFields(t, resp, body, 200)
	issueField(t, replay, "delivery", `"steered"`)
	sameRealtimeJSON(t, sent["run_inputs"], replay["run_inputs"])
}

func TestIssueMoveRunTokenWorkflowStepAndGuestGuards(t *testing.T) {
	t.Parallel()
	f := runAuthFixture{issueFixture: newIssueFixture(t)}
	f.pat = createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	rt := registerTestDaemon(t, f.projectFixture, f.pat, testDaemonRegistration())
	agent := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Handoff agent","runtime_id":%q}`, rt.ID))
	squad := collaborationFields(t, f.projectFixture, "POST", "/api/squads", squadRequestBody("Guest squad", agent), 201)
	squadID := fieldID(t, nestedFields(t, squad["squad"])["id"])
	claim := func() {
		t.Helper()
		resp, body := daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/claim",
			protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation})
		if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &f.bundle) != nil || f.bundle.RunToken == "" {
			t.Fatalf("claim run = %d", resp.StatusCode)
		}
	}
	_, owner := f.member(t, f.ws, "guest-owner@x.com", "member")
	guest, _ := f.create(t, fmt.Sprintf(`{"title":"Guest issue","assignee":{"type":"member","id":%q}}`, owner))
	created := collaborationFields(t, f.projectFixture, "POST", "/api/issues"+guest+"/comments",
		fmt.Sprintf(`{"body":"[@Squad](mention://squad/%s)"}`, squadID), 201)
	runs := attachmentRows(t, created["triggered_runs"])
	if len(runs) != 1 {
		t.Fatalf("triggered runs = %s", created["triggered_runs"])
	}
	issueField(t, runs[0], "squad_id", jsonString(squadID))
	issueField(t, runs[0], "scope", `"issue"`)
	assertWorkflowKeys(t, runs[0], "id", "workspace_id", "scope", "issue_id", "chat_id", "squad_id",
		"agent_id", "runtime_id", "trigger_kind", "status", "attempt", "steerable", "run_mode", "created_at", "updated_at")
	claim()
	if !f.bundle.Run.IsGuest || f.bundle.Run.ID.String() != fieldID(t, runs[0]["id"]) {
		t.Fatal("claimed run did not preserve guest squad routing")
	}
	resp, body := f.runRequest(t, "POST", "/api/issues"+guest+"/move", `{"status_key":"in_progress"}`)
	assertStatusError(t, resp, body, 403, "forbidden", "")
	resp, body = f.runRequest(t, "GET", "/api/squads/"+squadID, "")
	projectFields(t, resp, body, 200)

	project, _ := f.projectWithWorkflow(t, fmt.Sprintf(`{"name":"Run fence","steps":[
		{"status_key":"todo","handler":{"type":"agent","id":%q}},{"status_key":"in_progress"},
		{"status_key":"in_review"},{"status_key":"done"},{"status_key":"cancelled"}]}`, agent))
	issue, _ := f.create(t, fmt.Sprintf(`{"title":"Step bound","project_id":%q}`, project))
	claim()
	if f.bundle.WorkflowStep == nil || f.bundle.WorkflowStep.StatusKey != "todo" {
		t.Fatal("claimed run did not bind to todo")
	}
	f.write(t, "POST", issue+"/move", `{"status_key":"in_progress"}`, 200)
	resp, body = f.runRequest(t, "POST", "/api/issues"+issue+"/move", `{"status_key":"in_review"}`)
	assertStatusError(t, resp, body, 409, "workflow_step_moved", "")
}

func TestAssignIssueWithoutStarting(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	user := f.projectFixture
	agent := f.bundle.Run.AgentID.String()
	for _, status := range []string{"backlog", "cancelled"} {
		issue := collaborationFields(t, user, "POST", "/api/issues", fmt.Sprintf(`{"title":"Deferred work","status_key":%q}`, map[string]string{"backlog": "todo", "cancelled": "cancelled"}[status]), 201)
		path := "/api/issues/" + fieldID(t, issue["id"])
		updated := collaborationFields(t, user, "PATCH", path, fmt.Sprintf(`{"assignee":{"type":"agent","id":%q},"status_key":%q}`, agent, status), 200)
		issueField(t, updated, "status_key", jsonString(status))
		issueField(t, nestedFields(t, updated["assignee"]), "id", jsonString(agent))
		runs := collaborationFields(t, user, "GET", path+"/runs", "", 200)
		issueField(t, runs, "runs", "[]")
	}
}
