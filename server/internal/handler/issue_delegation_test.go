package handler_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"baton/server/pkg/protocol"
)

func TestDelegateIssueCreationBindsProjectAttributionAndSubscription(t *testing.T) {
	t.Parallel()
	f := runAuthFixture{issueFixture: newIssueFixture(t)}
	member, memberID := f.member(t, f.ws, "delegate-requester@example.com", "member")
	f.pat = createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	rt := registerTestDaemon(t, f.projectFixture, f.pat, testDaemonRegistration())
	agent := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Issue writer","runtime_id":%q}`, rt.ID))
	projectPath, _ := f.projectFixture.create(t, `{"name":"Member project"}`)
	projectID := strings.TrimPrefix(projectPath, "/")
	payload := fmt.Sprintf(`{"agent_id":%q,"project_id":%q,"prompt":"Track the staging rollout"}`, agent, projectID)
	readMember := func(method, path, input string, status int) map[string]json.RawMessage {
		t.Helper()
		return collaborationFields(t, member, method, path, input, status)
	}
	for _, tc := range []struct{ input, field string }{
		{`{"agent_id":"invalid","prompt":"Ship"}`, "agent_id"},
		{fmt.Sprintf(`{"agent_id":%q,"project_id":"invalid","prompt":"Ship"}`, agent), "project_id"},
		{fmt.Sprintf(`{"agent_id":%q,"prompt":"Ship","user_id":"untrusted"}`, agent), "user_id"},
	} {
		resp, body := workspaceResourceRequest(t, member.client, member.server, member.ws, member.csrf, "POST", "/api/issues/delegate", tc.input)
		assertStatusError(t, resp, body, 400, "validation", tc.field)
	}
	created := readMember("POST", "/api/issues/delegate", payload, 201)
	chatID, runID := fieldID(t, created["chat_id"]), fieldID(t, created["run_id"])
	chatPath := "/api/chats/" + chatID
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "GET", chatPath, "")
	assertStatusError(t, resp, body, 404, "not_found", "")

	resp, body = daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/claim", protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation})
	var bundle protocol.RunExecutionBundle
	if err := json.Unmarshal([]byte(body), &bundle); err != nil || resp.StatusCode != 200 || bundle.Run.ID.String() != runID || bundle.RunToken == "" {
		t.Fatalf("claim delegated chat run = %d: %v", resp.StatusCode, err)
	}
	f.bundle = bundle
	resp, body = f.runRequest(t, "POST", "/api/issues", `{"title":"Wrong project","project_id":null}`)
	assertStatusError(t, resp, body, 400, "validation", "project_id")
	resp, body = f.runRequest(t, "POST", "/api/issues", `{"title":"Fake creator","on_behalf_of_user_id":"spoofed"}`)
	if resp.StatusCode != 400 && resp.StatusCode != 403 {
		t.Fatalf("delegation accepted forged attribution: %d %s", resp.StatusCode, body)
	}
	resp, body = f.runRequest(t, "POST", "/api/issues", `{"title":"Staging rollout","description":"Verify the canary."}`)
	issue := projectFields(t, resp, body, 201)
	issueField(t, issue, "creator", fmt.Sprintf(`{"type":"agent","id":%q}`, agent))
	issueField(t, issue, "on_behalf_of_user_id", jsonString(memberID.String()))
	issueField(t, issue, "owner_id", jsonString(memberID.String()))
	issueField(t, issue, "project_id", jsonString(projectID))
	issueID := fieldID(t, issue["id"])
	issuePath := "/api/issues/" + issueID
	resp, body = f.runRequest(t, "PATCH", issuePath, `{"title":"Unauthorized edit"}`)
	assertStatusError(t, resp, body, 403, "forbidden", "")

	detail := readMember("GET", issuePath, "", 200)
	issueField(t, detail, "subscribed", "true")
	issueField(t, detail, "subscribed_by_agent", "true")
	inbox := readMember("GET", "/api/inbox", "", 200)
	var items []map[string]json.RawMessage
	if err := json.Unmarshal(inbox["items"], &items); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range items {
		if string(item["issue_id"]) == jsonString(issueID) {
			issueField(t, item, "creation_agent_name", `"Issue writer"`)
			issueField(t, item, "subscribed_by_agent", "true")
			found = true
		}
	}
	if !found {
		t.Fatalf("missing delegated issue in inbox: %s", inbox["items"])
	}
	readMember("POST", issuePath+"/subscribe", `{"subscribed":false}`, 200)
	readMember("POST", issuePath+"/subscribe", `{"subscribed":true}`, 200)
	if _, marked := readMember("GET", issuePath, "", 200)["subscribed_by_agent"]; marked {
		t.Fatal("manual resubscription kept the agent's attribution")
	}

	resp, body = f.runRequest(t, "GET", "/api/agents", "")
	agents := agentListByID(t, resp, body)
	for id, fields := range agents {
		if string(fields["is_chief_of_staff"]) != "true" {
			continue
		}
		chiefChat := readMember("POST", "/api/issues/delegate", fmt.Sprintf(`{"agent_id":%q,"prompt":"Follow up"}`, id), 201)
		chiefRunID := fieldID(t, chiefChat["run_id"])
		// A scheduled continuation may have an agent trigger, with no member to delegate on behalf of.
		if _, err := f.server.Pool.Exec(t.Context(), `UPDATE runs SET triggered_by_type = 'agent', triggered_by_id = $1
			WHERE workspace_id = $2 AND id = $3`, id, f.ws, chiefRunID); err != nil {
			t.Fatal(err)
		}
		resp, body = daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/claim", protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation})
		if err := json.Unmarshal([]byte(body), &f.bundle); err != nil || resp.StatusCode != 200 || f.bundle.Run.ID.String() != chiefRunID {
			t.Fatalf("claim agent-triggered continuation = %d: %v", resp.StatusCode, err)
		}
		resp, body = f.runRequest(t, "POST", "/api/issues", `{"title":"Unapproved continuation"}`)
		assertStatusError(t, resp, body, 403, "forbidden", "")
		return
	}
	t.Fatal("missing Chief of Staff")
}
