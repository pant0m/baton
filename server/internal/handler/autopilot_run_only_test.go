package handler_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"baton/server/internal/service"
)

func TestAutopilotRunOnlyHTTP(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	otherAdmin, _ := f.member(t, f.ws, "other-ap-admin@example.com", "admin")
	pat := createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	rt := registerTestDaemon(t, f.projectFixture, pat, testDaemonRegistration())
	agentID := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Autopilot Runner","runtime_id":%q}`, rt.ID))

	// 1. Invalid execution_mode rejected with HTTP 400 validation + field execution_mode.
	resp, body := collaborationRequest(t, f.projectFixture, "POST", "/api/autopilots",
		fmt.Sprintf(`{"name":"Bad Mode","execution_mode":"bad_mode","trigger_kind":"schedule","cron_expression":"0 9 * * *","assignee_type":"agent","assignee_id":%q}`, agentID))
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "execution_mode")

	// 2. run_only without an agent rejected with HTTP 400 validation + field assignee_id.
	resp, body = collaborationRequest(t, f.projectFixture, "POST", "/api/autopilots",
		`{"name":"No Agent","execution_mode":"run_only","trigger_kind":"schedule","cron_expression":"0 9 * * *"}`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "assignee_id")

	// 3. Create a run_only webhook autopilot via HTTP.
	created := collaborationFields(t, f.projectFixture, "POST", "/api/autopilots",
		fmt.Sprintf(`{"name":"Deploy Watcher","execution_mode":"run_only","trigger_kind":"webhook","assignee_type":"agent","assignee_id":%q,"issue_description_template":"Investigate {{payload.env}} deploy"}`, agentID),
		http.StatusCreated)
	apID := fieldID(t, created["id"])
	issueField(t, created, "execution_mode", `"run_only"`)
	issueField(t, created, "run_chat_id", `null`)
	var webhookToken string
	if err := json.Unmarshal(created["webhook_token"], &webhookToken); err != nil || webhookToken == "" {
		t.Fatalf("missing webhook_token: %s", created["webhook_token"])
	}

	// 4. Invalid execution_mode on PATCH rejected with HTTP 400 validation + field execution_mode.
	resp, body = collaborationRequest(t, f.projectFixture, "PATCH", "/api/autopilots/"+apID, `{"execution_mode":"bogus"}`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "execution_mode")

	// 5. Trigger via webhook -> 201 with chat_id + run_id and no issue_id.
	whResp, err := http.Post(f.server.URL+"/api/webhooks/autopilots/"+webhookToken, "application/json", strings.NewReader(`{"env":"staging"}`))
	if err != nil {
		t.Fatalf("webhook post: %v", err)
	}
	whBody, _ := io.ReadAll(whResp.Body)
	whResp.Body.Close()
	if whResp.StatusCode != http.StatusCreated {
		t.Fatalf("webhook trigger status = %d: %s", whResp.StatusCode, whBody)
	}
	var whResult struct {
		Status string                   `json:"status"`
		ChatID string                   `json:"chat_id"`
		RunID  string                   `json:"run_id"`
		Run    service.AutopilotRunView `json:"run"`
	}
	if err := json.Unmarshal(whBody, &whResult); err != nil {
		t.Fatalf("decode webhook response: %v (%s)", err, whBody)
	}
	if whResult.Status != "completed" || whResult.ChatID == "" || whResult.RunID == "" || whResult.Run.IssueID != nil {
		t.Fatalf("unexpected webhook run result: %+v", whResult)
	}

	// 6. Autopilot detail exposes run_chat_id and runs endpoint exposes chat_id + run_id.
	got := collaborationFields(t, f.projectFixture, "GET", "/api/autopilots/"+apID, "", http.StatusOK)
	issueField(t, got, "run_chat_id", jsonString(whResult.ChatID))

	runsObj := collaborationFields(t, f.projectFixture, "GET", "/api/autopilots/"+apID+"/runs", "", http.StatusOK)
	var runs []service.AutopilotRunView
	if err := json.Unmarshal(runsObj["runs"], &runs); err != nil || len(runs) != 1 {
		t.Fatalf("runs = %+v, %v", runs, err)
	}
	if runs[0].ChatID == nil || runs[0].ChatID.String() != whResult.ChatID || runs[0].RunID == nil || runs[0].RunID.String() != whResult.RunID {
		t.Fatalf("unexpected autopilot run row: %+v", runs[0])
	}

	// 7. Creator can open the dedicated chat and sees automated autopilot message; other admin gets 404.
	chatObj := collaborationFields(t, f.projectFixture, "GET", "/api/chats/"+whResult.ChatID, "", http.StatusOK)
	var msgs []struct {
		Role       string `json:"role"`
		AuthorType string `json:"author_type"`
		AuthorID   string `json:"author_id"`
		Body       string `json:"body"`
	}
	if err := json.Unmarshal(chatObj["messages"], &msgs); err != nil || len(msgs) != 1 {
		t.Fatalf("chat messages = %+v, %v", msgs, err)
	}
	if msgs[0].Role != "user" || msgs[0].AuthorType != "autopilot" || msgs[0].AuthorID != apID || msgs[0].Body != "Investigate staging deploy" {
		t.Fatalf("unexpected automated chat message: %+v", msgs[0])
	}
	resp, body = collaborationRequest(t, otherAdmin, "GET", "/api/chats/"+whResult.ChatID, "")
	assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")

	// 8. Switch execution_mode between run_only and create_issue via PATCH.
	switched := collaborationFields(t, f.projectFixture, "PATCH", "/api/autopilots/"+apID, `{"execution_mode":"create_issue"}`, http.StatusOK)
	issueField(t, switched, "execution_mode", `"create_issue"`)
	back := collaborationFields(t, f.projectFixture, "PATCH", "/api/autopilots/"+apID, `{"execution_mode":"run_only"}`, http.StatusOK)
	issueField(t, back, "execution_mode", `"run_only"`)
}
