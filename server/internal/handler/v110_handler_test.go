package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"baton/server/pkg/protocol"
)

func TestV110MultiAgentChatPeerAsksAndCheckpointsHTTP(t *testing.T) {
	t.Parallel()
	f := runAuthFixture{issueFixture: newIssueFixture(t)}
	peerMember, _ := f.member(t, f.ws, "v110-peer@example.com", "member")
	f.pat = createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token

	// Register two distinct runtimes and agents (using non-engine test names).
	reg1, _ := json.Marshal(protocol.RegisterRequest{
		MachineID: "v110-machine-1", MachineName: "Machine 1", BootID: uuid.New(), DaemonSecret: "daemon-secret-machine-1",
		Runtimes: []protocol.RegisterRuntimeSpec{{CLIKind: "test", MaxConcurrency: 4}},
	})
	resp, body := f.bearer(t, f.pat, "POST", "/api/daemon/register", string(reg1), f.ws.String())
	var registered1 protocol.RegisterResponse
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &registered1) != nil || len(registered1.Runtimes) != 1 {
		t.Fatalf("register runtime 1 = %d %s", resp.StatusCode, body)
	}
	rt1 := registered1.Runtimes[0]

	reg2, _ := json.Marshal(protocol.RegisterRequest{
		MachineID: "v110-machine-2", MachineName: "Machine 2", BootID: uuid.New(), DaemonSecret: "daemon-secret-machine-2",
		Runtimes: []protocol.RegisterRuntimeSpec{{CLIKind: "test", MaxConcurrency: 4}},
	})
	resp, body = f.bearer(t, f.pat, "POST", "/api/daemon/register", string(reg2), f.ws.String())
	var registered2 protocol.RegisterResponse
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &registered2) != nil || len(registered2.Runtimes) != 1 {
		t.Fatalf("register runtime 2 = %d %s", resp.StatusCode, body)
	}
	rt2 := registered2.Runtimes[0]

	agent1ID := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"AlphaBot","runtime_id":%q}`, rt1.ID))
	agent2ID := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"BravoBot","runtime_id":%q}`, rt2.ID))

	chatCreated := collaborationFields(t, f.projectFixture, "POST", "/api/chats",
		fmt.Sprintf(`{"agent_id":%q,"title":"Harness handoff","visibility":"workspace"}`, agent1ID), http.StatusCreated)
	chatPath := "/api/chats/" + fieldID(t, nestedFields(t, chatCreated["chat"])["id"])
	for _, endpoint := range []struct{ method, path, payload string }{
		{"PATCH", chatPath, fmt.Sprintf(`{"agent_id":%q}`, agent2ID)},
		{"POST", chatPath + "/messages", fmt.Sprintf(`{"agent_id":%q,"body":"change responder"}`, agent2ID)},
	} {
		resp, body := collaborationRequest(t, peerMember, endpoint.method, endpoint.path, endpoint.payload)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s responder override = %d %s", endpoint.method, resp.StatusCode, body)
		}
	}
	claim1Req, _ := json.Marshal(protocol.ClaimRequest{RuntimeID: rt1.ID, Generation: rt1.Generation})
	claim2Req, _ := json.Marshal(protocol.ClaimRequest{RuntimeID: rt2.ID, Generation: rt2.Generation})
	for i, turn := range []struct {
		runtime                uuid.UUID
		generation             int64
		session, prompt, reply string
	}{
		{rt1.ID, rt1.Generation, "codex-s1", "Plan", "First plan"},
		{rt2.ID, rt2.Generation, "claude-s1", "Review", "Reviewed plan"},
		{rt1.ID, rt1.Generation, "codex-s1", "Continue", "Done"},
	} {
		if i > 0 {
			collaborationFields(t, f.projectFixture, "PATCH", "/api/agents/"+agent1ID, fmt.Sprintf(`{"runtime_id":%q}`, turn.runtime), http.StatusOK)
		}
		sent := collaborationFields(t, f.projectFixture, "POST", chatPath+"/messages", fmt.Sprintf(`{"body":%q}`, turn.prompt), http.StatusCreated)
		run := nestedFields(t, sent["run"])
		issueField(t, run, "agent_id", jsonString(agent1ID))
		runID := fieldID(t, run["id"])
		call := func(path string, request any) string {
			t.Helper()
			data, err := json.Marshal(request)
			if err != nil {
				t.Fatal(err)
			}
			resp, body := f.bearer(t, f.pat, "POST", "/api/daemon/runs/"+path, string(data), f.ws.String())
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("%s = %d %s", path, resp.StatusCode, body)
			}
			return body
		}
		var bundle protocol.RunExecutionBundle
		if err := json.Unmarshal([]byte(call("claim", protocol.ClaimRequest{RuntimeID: turn.runtime, Generation: turn.generation})), &bundle); err != nil || bundle.Run.ID.String() != runID || bundle.Chat == nil {
			t.Fatalf("claim turn %d: %+v %v", i+1, bundle, err)
		}
		if i == 1 && (bundle.Run.SessionID != "" || len(bundle.Chat.History) != 2) {
			t.Fatalf("cold harness history = %+v", bundle.Chat)
		}
		if i == 2 && (bundle.Run.SessionID != turn.session || !bundle.Chat.SessionSynced || len(bundle.Chat.Delta) != 2 || bundle.Chat.Delta[0].Body != "Review" || bundle.Chat.Delta[1].Body != "Reviewed plan") {
			t.Fatalf("returning harness session=%q chat=%+v", bundle.Run.SessionID, bundle.Chat)
		}
		call(runID+"/start", protocol.StartRunRequest{RuntimeID: turn.runtime, Generation: turn.generation})
		call(runID+"/finish", protocol.FinishRunRequest{RuntimeID: turn.runtime, Generation: turn.generation, Outcome: "completed", SessionID: turn.session, FinalText: turn.reply})
	}

	// =========================================================================
	// Part 2: Peer Asks & Checkpoints HTTP Endpoints + Auth Boundaries
	// =========================================================================
	issueRelPath, issueData := f.create(t, fmt.Sprintf(`{"title":"Peer Mailbox & Checkpoints Issue","status_key":"in_progress","assignee":{"type":"agent","id":%q}}`, agent1ID))
	var issueIdentifier string
	_ = json.Unmarshal(issueData["identifier"], &issueIdentifier)
	issueByIDPath := "/api/issues" + issueRelPath
	issueByIdentPath := "/api/issues/" + issueIdentifier

	// Claim & start issue run for AlphaBot.
	resp, body = f.bearer(t, f.pat, "POST", "/api/daemon/runs/claim", string(claim1Req), f.ws.String())
	var issueBundleA1 protocol.RunExecutionBundle
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &issueBundleA1) != nil || issueBundleA1.RunToken == "" {
		t.Fatalf("claim issueBundleA1 = %d %s", resp.StatusCode, body)
	}
	startIssueA1, _ := json.Marshal(protocol.StartRunRequest{RuntimeID: rt1.ID, Generation: rt1.Generation})
	resp, body = f.bearer(t, f.pat, "POST", "/api/daemon/runs/"+issueBundleA1.Run.ID.String()+"/start", string(startIssueA1), f.ws.String())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("start issueBundleA1 = %d %s", resp.StatusCode, body)
	}

	// Human member calling POST /peer-asks or POST /checkpoints MUST get 403 forbidden.
	resp, body = collaborationRequest(t, f.projectFixture, "POST", issueByIdentPath+"/peer-asks",
		fmt.Sprintf(`{"target_agent_id":%q,"body":"Human ask forbidden"}`, agent2ID))
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")

	resp, body = collaborationRequest(t, f.projectFixture, "POST", issueByIdentPath+"/checkpoints",
		`{"body":"Human checkpoint forbidden"}`)
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")

	// AlphaBot run token creates PeerAsk (tolerating unknown future CLI fields via allowUnknownJSONFields) -> 201 Created!
	askPayload := fmt.Sprintf(`{"target_agent_id":%q,"body":"What rate limit burst size should we configure?","client_op_id":"http-ask-1","ttl_seconds":1800,"future_cli_flag":"ignored"}`, agent2ID)
	resp, body = f.bearer(t, issueBundleA1.RunToken, "POST", issueByIdentPath+"/peer-asks", askPayload)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST peer-asks = %d %s, want 201", resp.StatusCode, body)
	}
	var askEnvelope struct {
		PeerAsk map[string]json.RawMessage `json:"peer_ask"`
	}
	if err := json.Unmarshal([]byte(body), &askEnvelope); err != nil {
		t.Fatalf("decode peer_ask envelope: %v (%s)", err, body)
	}
	askID := fieldID(t, askEnvelope.PeerAsk["id"])
	issueField(t, askEnvelope.PeerAsk, "status", `"pending"`)
	issueField(t, askEnvelope.PeerAsk, "depth", "0")
	issueField(t, askEnvelope.PeerAsk, "asker_agent_id", jsonString(agent1ID))
	issueField(t, askEnvelope.PeerAsk, "target_agent_id", jsonString(agent2ID))

	// Idempotent replay returns 200 OK with identical ask ID.
	resp, body = f.bearer(t, issueBundleA1.RunToken, "POST", issueByIDPath+"/peer-asks", askPayload)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("replay POST peer-asks = %d %s, want 200", resp.StatusCode, body)
	}

	// Both run token AND human member can GET /api/issues/{issue}/peer-asks.
	resp, body = f.bearer(t, issueBundleA1.RunToken, "GET", issueByIdentPath+"/peer-asks", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("run token GET peer-asks = %d %s", resp.StatusCode, body)
	}
	memberList := collaborationFields(t, f.projectFixture, "GET", issueByIDPath+"/peer-asks", "", http.StatusOK)
	if len(attachmentRows(t, memberList["peer_asks"])) != 1 {
		t.Fatalf("member GET peer-asks = %s", memberList["peer_asks"])
	}

	// Claim & start BravoBot's peer_ask run on rt2.
	resp, body = f.bearer(t, f.pat, "POST", "/api/daemon/runs/claim", string(claim2Req), f.ws.String())
	var issueBundleB1 protocol.RunExecutionBundle
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &issueBundleB1) != nil {
		t.Fatalf("claim BravoBot peer_ask run = %d %s", resp.StatusCode, body)
	}
	startIssueB1, _ := json.Marshal(protocol.StartRunRequest{RuntimeID: rt2.ID, Generation: rt2.Generation})
	_, _ = f.bearer(t, f.pat, "POST", "/api/daemon/runs/"+issueBundleB1.Run.ID.String()+"/start", string(startIssueB1), f.ws.String())

	// BravoBot attempting a cycle ask back to AlphaBot returns 409 conflict!
	resp, body = f.bearer(t, issueBundleB1.RunToken, "POST", issueByIdentPath+"/peer-asks",
		fmt.Sprintf(`{"target_agent_id":%q,"body":"Cycle ask"}`, agent1ID))
	assertStatusError(t, resp, body, http.StatusConflict, "conflict", "")

	// Run token attempting POST .../cancel MUST be rejected with 403 forbidden!
	resp, body = f.bearer(t, issueBundleB1.RunToken, "POST", issueByIdentPath+"/peer-asks/"+askID+"/cancel", `{}`)
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")

	// Malformed UUID in {ask_id} answers 404 not_found via readResourceIDWith.
	resp, body = f.bearer(t, issueBundleB1.RunToken, "POST", issueByIdentPath+"/peer-asks/not-a-uuid/reply", `{"body":"x"}`)
	assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")
	resp, body = collaborationRequest(t, f.projectFixture, "POST", issueByIdentPath+"/peer-asks/not-a-uuid/cancel", `{}`)
	assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")

	// BravoBot replies via POST .../reply (tolerating unknown CLI fields) -> 200 OK!
	resp, body = f.bearer(t, issueBundleB1.RunToken, "POST", issueByIdentPath+"/peer-asks/"+askID+"/reply",
		`{"body":"Use burst=50 with 10 req/s refill.","unknown_cli_field":123}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST peer-asks/reply = %d %s", resp.StatusCode, body)
	}
	var replyEnv struct {
		PeerAsk map[string]json.RawMessage `json:"peer_ask"`
	}
	if err := json.Unmarshal([]byte(body), &replyEnv); err != nil {
		t.Fatal(err)
	}
	issueField(t, replyEnv.PeerAsk, "status", `"answered"`)
	issueField(t, replyEnv.PeerAsk, "resolution", `"agent_reply"`)
	issueField(t, replyEnv.PeerAsk, "reply_body", `"Use burst=50 with 10 req/s refill."`)

	// Create a second ask from AlphaBot and cancel it as workspace member (POST .../cancel with {}).
	resp, body = f.bearer(t, issueBundleA1.RunToken, "POST", issueByIdentPath+"/peer-asks",
		fmt.Sprintf(`{"target_agent_id":%q,"body":"Second question to cancel"}`, agent2ID))
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create second ask = %d %s", resp.StatusCode, body)
	}
	var ask2Env struct {
		PeerAsk map[string]json.RawMessage `json:"peer_ask"`
	}
	_ = json.Unmarshal([]byte(body), &ask2Env)
	ask2ID := fieldID(t, ask2Env.PeerAsk["id"])

	cancelEnv := collaborationFields(t, peerMember, "POST", issueByIdentPath+"/peer-asks/"+ask2ID+"/cancel", `{}`, http.StatusOK)
	cancelledAsk := nestedFields(t, cancelEnv["peer_ask"])
	issueField(t, cancelledAsk, "status", `"cancelled"`)
	issueField(t, cancelledAsk, "resolution", `"cancelled_by_member"`)

	// Finish BravoBot run & drain AlphaBot's woken peer_reply run so we can test clean Checkpoint continuation!
	finishB1, _ := json.Marshal(protocol.FinishRunRequest{
		RuntimeID: rt2.ID, Generation: rt2.Generation, Outcome: "completed", FinalText: "Done",
	})
	_, _ = f.bearer(t, f.pat, "POST", "/api/daemon/runs/"+issueBundleB1.Run.ID.String()+"/finish", string(finishB1), f.ws.String())

	// AlphaBot records a checkpoint on its active run via POST /api/issues/{issue}/checkpoints -> 201 Created!
	resp, body = f.bearer(t, issueBundleA1.RunToken, "POST", issueByIdentPath+"/checkpoints",
		`{"body":"Completed rate limiter core; next: integration tests","continue":true,"fresh_session":true,"extra_cli_field":true}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST checkpoints = %d %s, want 201", resp.StatusCode, body)
	}
	var cpResp struct {
		CommentID    uuid.UUID `json:"comment_id"`
		RunID        uuid.UUID `json:"run_id"`
		Continue     bool      `json:"continue"`
		FreshSession bool      `json:"fresh_session"`
		NextHop      int       `json:"next_hop"`
	}
	if err := json.Unmarshal([]byte(body), &cpResp); err != nil {
		t.Fatalf("decode checkpoint response: %v (%s)", err, body)
	}
	if cpResp.CommentID == uuid.Nil || cpResp.RunID != issueBundleA1.Run.ID || !cpResp.Continue || !cpResp.FreshSession || cpResp.NextHop != 1 {
		t.Fatalf("unexpected checkpoint response: %+v", cpResp)
	}

	// Drain any queued peer_reply run first or cancel it so HasUnfinishedIssueRun is false when testing standalone continuation,
	// or test continuation directly on a fresh issue!
	issue2Rel, issue2Data := f.create(t, fmt.Sprintf(`{"title":"Standalone Checkpoint Issue","status_key":"in_progress","assignee":{"type":"agent","id":%q}}`, agent1ID))
	_ = issue2Rel
	var issue2Ident string
	_ = json.Unmarshal(issue2Data["identifier"], &issue2Ident)

	// Finish issueBundleA1 and drain issue1's peer_reply run so rt1 claims issue2's run.
	finishA1, _ := json.Marshal(protocol.FinishRunRequest{
		RuntimeID: rt1.ID, Generation: rt1.Generation, Outcome: "completed", SessionID: "sess-a1-old", FinalText: "Done A1",
	})
	_, _ = f.bearer(t, f.pat, "POST", "/api/daemon/runs/"+issueBundleA1.Run.ID.String()+"/finish", string(finishA1), f.ws.String())

	for range 3 {
		resp, body = f.bearer(t, f.pat, "POST", "/api/daemon/runs/claim", string(claim1Req), f.ws.String())
		if body == "null" || body == "" || resp.StatusCode == http.StatusNoContent {
			break
		}
		var b protocol.RunExecutionBundle
		if json.Unmarshal([]byte(body), &b) != nil || b.Run.ID == uuid.Nil {
			break
		}
		st, _ := json.Marshal(protocol.StartRunRequest{RuntimeID: rt1.ID, Generation: rt1.Generation})
		_, _ = f.bearer(t, f.pat, "POST", "/api/daemon/runs/"+b.Run.ID.String()+"/start", string(st), f.ws.String())
		if b.Issue.Identifier == issue2Ident {
			// Foreign issue check: token for issue2 CANNOT post checkpoint on issue1!
			fResp, fBody := f.bearer(t, b.RunToken, "POST", issueByIdentPath+"/checkpoints", `{"body":"Wrong issue"}`)
			assertStatusError(t, fResp, fBody, http.StatusForbidden, "forbidden", "")

			// Valid checkpoint on issue2 -> finish -> claim hop 1!
			cp2Resp, cp2Body := f.bearer(t, b.RunToken, "POST", "/api/issues/"+issue2Ident+"/checkpoints",
				`{"body":"Hop 0 summary","continue":true,"fresh_session":true}`)
			if cp2Resp.StatusCode != http.StatusCreated {
				t.Fatalf("issue2 checkpoint = %d %s", cp2Resp.StatusCode, cp2Body)
			}
			fin, _ := json.Marshal(protocol.FinishRunRequest{
				RuntimeID: rt1.ID, Generation: rt1.Generation, Outcome: "completed", SessionID: "sess-to-wipe", FinalText: "Finished hop 0",
			})
			_, _ = f.bearer(t, f.pat, "POST", "/api/daemon/runs/"+b.Run.ID.String()+"/finish", string(fin), f.ws.String())
			break
		}
		fin, _ := json.Marshal(protocol.FinishRunRequest{
			RuntimeID: rt1.ID, Generation: rt1.Generation, Outcome: "completed", FinalText: "Drained",
		})
		_, _ = f.bearer(t, f.pat, "POST", "/api/daemon/runs/"+b.Run.ID.String()+"/finish", string(fin), f.ws.String())
	}

	// Claim issue2's continuation run (draining any remaining issue1 peer_reply/continuation run first) and verify fresh session + continuation_hop == 1!
	var contBundle protocol.RunExecutionBundle
	for range 5 {
		resp, body = f.bearer(t, f.pat, "POST", "/api/daemon/runs/claim", string(claim1Req), f.ws.String())
		if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &contBundle) != nil || contBundle.Run.ID == uuid.Nil {
			t.Fatalf("claim continuation bundle = %d %s", resp.StatusCode, body)
		}
		if contBundle.Issue.Identifier == issue2Ident {
			break
		}
		st, _ := json.Marshal(protocol.StartRunRequest{RuntimeID: rt1.ID, Generation: rt1.Generation})
		_, _ = f.bearer(t, f.pat, "POST", "/api/daemon/runs/"+contBundle.Run.ID.String()+"/start", string(st), f.ws.String())
		fin, _ := json.Marshal(protocol.FinishRunRequest{
			RuntimeID: rt1.ID, Generation: rt1.Generation, Outcome: "completed", FinalText: "Drained earlier issue1 run",
		})
		_, _ = f.bearer(t, f.pat, "POST", "/api/daemon/runs/"+contBundle.Run.ID.String()+"/finish", string(fin), f.ws.String())
	}
	if contBundle.Issue.Identifier != issue2Ident || contBundle.Run.TriggerKind != "checkpoint_continue" || contBundle.Run.SessionID != "" || contBundle.Issue.ContinuationHop != 1 || contBundle.Issue.ContinuationSummary != "Hop 0 summary" {
		t.Fatalf("unexpected continuation bundle: run=%+v issue=%+v", contBundle.Run, contBundle.Issue)
	}
}
