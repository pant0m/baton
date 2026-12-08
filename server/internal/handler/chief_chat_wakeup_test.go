package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

func TestRunTokenChatHistoryAndSilentWakeupCheckin(t *testing.T) {
	t.Parallel()
	f := runAuthFixture{issueFixture: newIssueFixture(t)}
	otherMember, _ := f.member(t, f.ws, "other-chat-reader@example.com", "member")
	f.pat = createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	rt := registerTestDaemon(t, f.projectFixture, f.pat, testDaemonRegistration())

	// Locate the built-in Chief of Staff.
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, "", http.MethodGet, "/api/agents", "")
	var agentsEnv struct {
		Agents []service.AgentResponse `json:"agents"`
	}
	if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &agentsEnv) != nil || len(agentsEnv.Agents) != 1 {
		t.Fatalf("GET /api/agents = %d %s", resp.StatusCode, body)
	}
	chief := agentsEnv.Agents[0]

	claimNext := func() protocol.RunExecutionBundle {
		t.Helper()
		r, b := daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/claim", protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation})
		var bundle protocol.RunExecutionBundle
		if r.StatusCode != 200 || json.Unmarshal([]byte(b), &bundle) != nil || bundle.RunToken == "" {
			t.Fatalf("claim run = %d %s", r.StatusCode, b)
		}
		return bundle
	}
	finishRun := func(runID string, finalText string) {
		t.Helper()
		r, b := daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/"+runID+"/finish", protocol.FinishRunRequest{
			RuntimeID: rt.ID, Generation: rt.Generation, Outcome: "completed", FinalText: finalText,
		})
		if r.StatusCode != 200 {
			t.Fatalf("finish run %s = %d %s", runID, r.StatusCode, b)
		}
	}

	// Create two private Chief chats and seed 3 turns in chat1.
	c1 := collaborationFields(t, f.projectFixture, http.MethodPost, "/api/chats", fmt.Sprintf(`{"agent_id":%q,"title":"Chat 1"}`, chief.ID), 201)
	chat1ID := fieldID(t, nestedFields(t, c1["chat"])["id"])
	c2 := collaborationFields(t, f.projectFixture, http.MethodPost, "/api/chats", fmt.Sprintf(`{"agent_id":%q,"title":"Chat 2"}`, chief.ID), 201)
	chat2ID := fieldID(t, nestedFields(t, c2["chat"])["id"])

	for i := 1; i <= 2; i++ {
		collaborationFields(t, f.projectFixture, http.MethodPost, "/api/chats/"+chat1ID+"/messages", fmt.Sprintf(`{"body":"Turn %d question"}`, i), 201)
		b := claimNext()
		finishRun(b.Run.ID.String(), fmt.Sprintf("Turn %d answer", i))
	}
	// Turn 3 remains active so we can test its run token.
	collaborationFields(t, f.projectFixture, http.MethodPost, "/api/chats/"+chat1ID+"/messages", `{"body":"Turn 3 active"}`, 201)
	turn3 := claimNext()

	// 1. Run token reads its own chat history with pagination.
	resp, body = f.bearer(t, turn3.RunToken, http.MethodGet, "/api/chats/"+chat1ID+"/messages?limit=2", "")
	if resp.StatusCode != 200 {
		t.Fatalf("GET chat1 messages (run token) = %d %s", resp.StatusCode, body)
	}
	var page1 struct {
		ChatID            string `json:"chat_id"`
		Messages          []struct {
			TurnSeq    int64  `json:"turn_seq"`
			Role       string `json:"role"`
			AuthorName string `json:"author_name"`
			Body       string `json:"body"`
		} `json:"messages"`
		NextBeforeTurnSeq *int64 `json:"next_before_turn_seq"`
	}
	if err := json.Unmarshal([]byte(body), &page1); err != nil {
		t.Fatalf("decode page1: %v (%s)", err, body)
	}
	if page1.ChatID != chat1ID || page1.NextBeforeTurnSeq == nil || *page1.NextBeforeTurnSeq != 2 {
		t.Fatalf("unexpected page1 pagination: %+v", page1)
	}
	if len(page1.Messages) != 3 || page1.Messages[0].Body != "Turn 2 question" || page1.Messages[2].Body != "Turn 3 active" {
		t.Fatalf("unexpected page1 messages: %+v", page1.Messages)
	}
	// Fetch older page using before_turn_seq.
	resp, body = f.bearer(t, turn3.RunToken, http.MethodGet, fmt.Sprintf("/api/chats/%s/messages?limit=2&before_turn_seq=%d", chat1ID, *page1.NextBeforeTurnSeq), "")
	if resp.StatusCode != 200 {
		t.Fatalf("GET chat1 older messages = %d %s", resp.StatusCode, body)
	}
	var page2 struct {
		Messages []struct {
			TurnSeq int64  `json:"turn_seq"`
			Body    string `json:"body"`
		} `json:"messages"`
		NextBeforeTurnSeq *int64 `json:"next_before_turn_seq"`
	}
	if err := json.Unmarshal([]byte(body), &page2); err != nil {
		t.Fatalf("decode page2: %v", err)
	}
	if len(page2.Messages) != 2 || page2.Messages[0].Body != "Turn 1 question" || page2.Messages[1].Body != "Turn 1 answer" || page2.NextBeforeTurnSeq != nil {
		t.Fatalf("unexpected page2: %+v", page2)
	}

	// 2. Run token CANNOT read a different chat (even Chief of Staff!).
	resp, body = f.bearer(t, turn3.RunToken, http.MethodGet, "/api/chats/"+chat2ID+"/messages", "")
	assertStatusError(t, resp, body, 403, "forbidden", "")

	// Other member cannot read private chat1.
	resp, body = workspaceResourceRequest(t, otherMember.client, otherMember.server, otherMember.ws, "", http.MethodGet, "/api/chats/"+chat1ID+"/messages", "")
	assertStatusError(t, resp, body, 404, "not_found", "")

	// Schedule a chat wakeup on chat1 from turn3, then finish turn3.
	fireAt := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)
	wResp, wBody := f.bearer(t, turn3.RunToken, http.MethodPost, "/api/chats/"+chat1ID+"/wakeups", fmt.Sprintf(`{"fire_at":%q,"prompt":"Quiet periodic check"}`, fireAt))
	wakeupID := fieldID(t, projectFields(t, wResp, wBody, 201)["id"])

	for _, update := range []string{`{"prompt":"Updated instruction"}`, `{"wake_now":true}`} {
		resp, body = workspaceResourceRequest(t, otherMember.client, otherMember.server, otherMember.ws, otherMember.csrf, http.MethodPatch, "/api/wakeups/"+wakeupID, update)
		assertStatusError(t, resp, body, 404, "not_found", "")
	}

	// Non-wakeup run token cannot check in on wakeupID.
	resp, body = f.bearer(t, turn3.RunToken, http.MethodPost, "/api/wakeups/"+wakeupID+"/checkin", `{"note":"not a wakeup run"}`)
	assertStatusError(t, resp, body, 403, "forbidden", "")
	// Human user cannot check in on wakeupID.
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/wakeups/"+wakeupID+"/checkin", `{"note":"human"}`)
	assertStatusError(t, resp, body, 403, "forbidden", "")

	finishRun(turn3.Run.ID.String(), "Scheduled quiet check.")

	// Fire due wakeups via WakeupService.RunDueOnce.
	service.NewWakeupService(f.server.Pool, db.New(f.server.Pool), nil, f.server.Clock.Now, nil).RunDueOnce(t.Context())

	// Claim the fired wakeup run.
	wakeupBundle := claimNext()
	if wakeupBundle.Run.TriggerKind != "wakeup" || wakeupBundle.Run.WakeupID == nil || wakeupBundle.Run.WakeupID.String() != wakeupID {
		t.Fatalf("expected wakeup run for %s, got %+v", wakeupID, wakeupBundle.Run)
	}

	// Check in silently via POST /api/wakeups/current/checkin (and also test explicit wakeup ID).
	resp, body = f.bearer(t, wakeupBundle.RunToken, http.MethodPost, "/api/wakeups/current/checkin", `{"note":"still running; nothing to report"}`)
	if resp.StatusCode != 200 {
		t.Fatalf("POST /api/wakeups/current/checkin = %d %s", resp.StatusCode, body)
	}
	checkinFields := projectFields(t, resp, body, 200)
	issueField(t, checkinFields, "wakeup_id", jsonString(wakeupID))
	issueField(t, checkinFields, "silent", "true")

	// Complete the wakeup run. Even if the model emitted empty or brief ack text,
	// silent check-in must leave ZERO visual clutter in chat messages!
	finishRun(wakeupBundle.Run.ID.String(), "")

	// Chat messages must NOT contain the wakeup divider or an empty assistant reply!
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, "", http.MethodGet, "/api/chats/"+chat1ID+"/messages", "")
	if resp.StatusCode != 200 {
		t.Fatalf("GET chat1 messages after silent checkin = %d %s", resp.StatusCode, body)
	}
	var afterCheckin struct {
		Messages []struct {
			TurnSeq  int64   `json:"turn_seq"`
			Role     string  `json:"role"`
			Body     string  `json:"body"`
			WakeupID *string `json:"wakeup_id"`
		} `json:"messages"`
	}
	if err := json.Unmarshal([]byte(body), &afterCheckin); err != nil {
		t.Fatalf("decode afterCheckin: %v", err)
	}
	// Should still have exactly the 6 messages from turns 1..3 (3 user + 3 assistant), zero wakeup messages!
	if len(afterCheckin.Messages) != 6 {
		t.Fatalf("expected 6 messages after silent checkin, got %d: %+v", len(afterCheckin.Messages), afterCheckin.Messages)
	}
	for _, m := range afterCheckin.Messages {
		if m.WakeupID != nil {
			t.Fatalf("unexpected visible wakeup message after silent checkin: %+v", m)
		}
	}

	// Verify run completion + silent checkin audit is preserved in the runs table.
	var status, note string
	var checkinAt *time.Time
	if err := f.server.Pool.QueryRow(t.Context(),
		`SELECT status, silent_checkin_at, silent_checkin_note FROM runs WHERE workspace_id = $1 AND id = $2`,
		f.ws, wakeupBundle.Run.ID).Scan(&status, &checkinAt, &note); err != nil {
		t.Fatalf("query wakeup run audit: %v", err)
	}
	if status != "completed" || checkinAt == nil || note != "still running; nothing to report" {
		t.Fatalf("unexpected run audit: status=%q checkinAt=%v note=%q", status, checkinAt, note)
	}

	// Verify wakeup list exposes last_checkin_at and last_checkin_note.
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, "", http.MethodGet, "/api/chats/"+chat1ID+"/wakeups", "")
	if resp.StatusCode != 200 {
		t.Fatalf("GET chat1 wakeups = %d %s", resp.StatusCode, body)
	}
	var wList struct {
		Wakeups []service.Wakeup `json:"wakeups"`
	}
	if err := json.Unmarshal([]byte(body), &wList); err != nil || len(wList.Wakeups) != 1 {
		t.Fatalf("decode wakeups: %v (%s)", err, body)
	}
	if wList.Wakeups[0].LastCheckinAt == nil || wList.Wakeups[0].LastCheckinNote != "still running; nothing to report" {
		t.Fatalf("expected wakeup last_checkin audit, got %+v", wList.Wakeups[0])
	}
}

func TestSilentWakeupCheckinRefusesExpiredDeadlineAndMarksRunChangedSilent(t *testing.T) {
	t.Parallel()
	f := runAuthFixture{issueFixture: newIssueFixture(t)}
	f.pat = createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	rt := registerTestDaemon(t, f.projectFixture, f.pat, testDaemonRegistration())

	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, "", http.MethodGet, "/api/agents", "")
	var agentsEnv struct {
		Agents []service.AgentResponse `json:"agents"`
	}
	if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &agentsEnv) != nil || len(agentsEnv.Agents) != 1 {
		t.Fatalf("GET /api/agents = %d %s", resp.StatusCode, body)
	}
	chief := agentsEnv.Agents[0]

	issuePath, _ := f.create(t, `{"title":"Watched task"}`)
	issueID := issuePath[1:]

	c := collaborationFields(t, f.projectFixture, http.MethodPost, "/api/chats", fmt.Sprintf(`{"agent_id":%q,"title":"Deadline Watch"}`, chief.ID), 201)
	chatID := fieldID(t, nestedFields(t, c["chat"])["id"])

	// Schedule a condition wakeup whose deadline is already reached (deadline_action=wake) while condition is unmet.
	collaborationFields(t, f.projectFixture, http.MethodPost, "/api/chats/"+chatID+"/messages", `{"body":"watch task"}`, 201)
	rClaim, bClaim := daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/claim", protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation})
	var turn1 protocol.RunExecutionBundle
	if rClaim.StatusCode != 200 || json.Unmarshal([]byte(bClaim), &turn1) != nil {
		t.Fatalf("claim turn1 = %d %s", rClaim.StatusCode, bClaim)
	}

	futureDeadline := f.server.Clock.Now().Add(time.Minute).Format(time.RFC3339)
	wResp, wBody := f.bearer(t, turn1.RunToken, http.MethodPost, "/api/chats/"+chatID+"/wakeups", fmt.Sprintf(
		`{"fire_at":%q,"prompt":"Check watched task","deadline_action":"wake","condition":{"type":"issue_status","issue":%q,"statuses":["done"]}}`,
		futureDeadline, issueID,
	))
	deadlineWakeupID := fieldID(t, projectFields(t, wResp, wBody, 201)["id"])

	rFin, bFin := daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/"+turn1.Run.ID.String()+"/finish", protocol.FinishRunRequest{
		RuntimeID: rt.ID, Generation: rt.Generation, Outcome: "completed", FinalText: "Watching.",
	})
	if rFin.StatusCode != 200 {
		t.Fatalf("finish turn1 = %d %s", rFin.StatusCode, bFin)
	}

	// Advance clock past the deadline and fire due wakeups.
	f.server.Clock.Advance(2 * time.Minute)
	service.NewWakeupService(f.server.Pool, db.New(f.server.Pool), nil, f.server.Clock.Now, nil).RunDueOnce(t.Context())

	rClaim, bClaim = daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/claim", protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation})
	var deadlineBundle protocol.RunExecutionBundle
	if rClaim.StatusCode != 200 || json.Unmarshal([]byte(bClaim), &deadlineBundle) != nil {
		t.Fatalf("claim deadline run = %d %s", rClaim.StatusCode, bClaim)
	}
	if deadlineBundle.Run.WakeupID == nil || deadlineBundle.Run.WakeupID.String() != deadlineWakeupID {
		t.Fatalf("expected deadline wakeup run %s, got %+v", deadlineWakeupID, deadlineBundle.Run)
	}

	// Silent check-in MUST be refused with 400 validation on an expired deadline wakeup.
	resp, body = f.bearer(t, deadlineBundle.RunToken, http.MethodPost, "/api/wakeups/current/checkin", `{"note":"trying to skip deadline report"}`)
	assertStatusError(t, resp, body, 400, "validation", "wakeup_id")

	// Finish deadline run normally, then schedule a time wakeup and verify silent RunChanged event carries silent=true.
	rFin, bFin = daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/"+deadlineBundle.Run.ID.String()+"/finish", protocol.FinishRunRequest{
		RuntimeID: rt.ID, Generation: rt.Generation, Outcome: "completed", FinalText: "Deadline reached; still in progress.",
	})
	if rFin.StatusCode != 200 {
		t.Fatalf("finish deadline run = %d %s", rFin.StatusCode, bFin)
	}

	// Schedule a time wakeup and subscribe to realtime events before completing it silently.
	ws := openRealtime(t, f.projectFixture)
	defer ws.Close()

	pastTime := f.server.Clock.Now().Add(-time.Minute).Format(time.RFC3339)
	wResp, wBody = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/chats/"+chatID+"/wakeups", fmt.Sprintf(
		`{"fire_at":%q,"prompt":"Quiet tick"}`, pastTime,
	))
	projectFields(t, wResp, wBody, 201)
	service.NewWakeupService(f.server.Pool, db.New(f.server.Pool), nil, f.server.Clock.Now, nil).RunDueOnce(t.Context())

	rClaim, bClaim = daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/claim", protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation})
	var silentBundle protocol.RunExecutionBundle
	if rClaim.StatusCode != 200 || json.Unmarshal([]byte(bClaim), &silentBundle) != nil {
		t.Fatalf("claim silent run = %d %s", rClaim.StatusCode, bClaim)
	}
	resp, body = f.bearer(t, silentBundle.RunToken, http.MethodPost, "/api/wakeups/current/checkin", `{"note":"all quiet"}`)
	projectFields(t, resp, body, 200)
	rFin, bFin = daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/"+silentBundle.Run.ID.String()+"/finish", protocol.FinishRunRequest{
		RuntimeID: rt.ID, Generation: rt.Generation, Outcome: "completed", FinalText: "",
	})
	if rFin.StatusCode != 200 {
		t.Fatalf("finish silent run = %d %s", rFin.StatusCode, bFin)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if err := ws.SetReadDeadline(deadline); err != nil {
			t.Fatal(err)
		}
		_, rawFrame, err := ws.ReadMessage()
		if err != nil {
			t.Fatalf("did not receive silent run:changed event: %v", err)
		}
		var evt receivedEvent
		if err := json.Unmarshal(rawFrame, &evt); err != nil || evt.Type != string(service.EventRunChanged) {
			continue
		}
		var payload struct {
			ID     string `json:"id"`
			Status string `json:"status"`
			Silent bool   `json:"silent"`
		}
		if err := json.Unmarshal(evt.Payload, &payload); err == nil && payload.ID == silentBundle.Run.ID.String() && payload.Status == "completed" {
			if !payload.Silent {
				t.Fatalf("expected silent=true in run:changed payload, got %s", string(evt.Payload))
			}
			return
		}
	}
	t.Fatal("timed out waiting for completed silent run:changed event")
}
