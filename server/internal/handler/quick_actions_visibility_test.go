package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"baton/server/internal/service"
	"baton/server/pkg/protocol"
)

func TestQuickActionsVisibilityPermissionsAndChiefOfStaff(t *testing.T) {
	t.Parallel()
	f := runAuthFixture{issueFixture: newIssueFixture(t)}
	memberA, memberAID := f.member(t, f.ws, "qa-member-a@example.com", "member")
	memberB, _ := f.member(t, f.ws, "qa-member-b@example.com", "member")
	ownerID := f.userID(t)

	// Create an issue so we can run quick actions on it.
	issuePath, _ := f.create(t, `{"title":"Quick Action Target"}`)
	issueID := issuePath[1:]

	// Register a daemon + create a workspace agent and a private agent owned by owner.
	f.pat = createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	rt := registerTestDaemon(t, f.projectFixture, f.pat, testDaemonRegistration())
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, "", http.MethodGet, "/api/agents", "")
	var agentsEnv struct {
		Agents []service.AgentResponse `json:"agents"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &agentsEnv) != nil || len(agentsEnv.Agents) == 0 {
		t.Fatalf("list agents = %d %s", resp.StatusCode, body)
	}
	chiefID := agentsEnv.Agents[0].ID.String()
	workerID := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"QA Worker","runtime_id":%q}`, rt.ID))
	privateAgentID := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Owner Secret Agent","runtime_id":%q,"visibility":"private"}`, rt.ID))

	// 1. Owner creates a workspace quick action (default visibility = workspace).
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/quick-actions",
		fmt.Sprintf(`{"name":"Team Audit","prompt":"Audit auth","target_agent_id":%q}`, workerID))
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("owner create workspace QA = %d %s", resp.StatusCode, body)
	}
	var wsQA service.QuickActionView
	if err := json.Unmarshal([]byte(body), &wsQA); err != nil {
		t.Fatal(err)
	}
	if wsQA.Visibility != "workspace" {
		t.Fatalf("default visibility = %q, want workspace", wsQA.Visibility)
	}

	// Workspace quick action cannot bind a private agent.
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/quick-actions",
		fmt.Sprintf(`{"name":"Bad Public","prompt":"Use secret","visibility":"workspace","target_agent_id":%q}`, privateAgentID))
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "target_agent_id")

	// Owner's private quick action CAN bind owner's private agent.
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/quick-actions",
		fmt.Sprintf(`{"name":"Owner Private","prompt":"Personal check","visibility":"private","target_agent_id":%q}`, privateAgentID))
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("owner create private QA with own private agent = %d %s", resp.StatusCode, body)
	}
	var ownerPrivQA service.QuickActionView
	if err := json.Unmarshal([]byte(body), &ownerPrivQA); err != nil {
		t.Fatal(err)
	}
	// Promoting ownerPrivQA to workspace must fail because its bound agent is private.
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPatch, "/api/quick-actions/"+ownerPrivQA.ID.String(),
		`{"visibility":"workspace"}`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "target_agent_id")

	// 2. Regular member cannot create workspace quick action (403), nor invalid visibility (400).
	resp, body = workspaceResourceRequest(t, memberA.client, f.server, f.ws, memberA.csrf, http.MethodPost, "/api/quick-actions",
		`{"name":"Blocked Shared","prompt":"Shared prompt","visibility":"workspace"}`)
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = workspaceResourceRequest(t, memberA.client, f.server, f.ws, memberA.csrf, http.MethodPost, "/api/quick-actions",
		`{"name":"Bad Vis","prompt":"Prompt","visibility":"public"}`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "visibility")

	// 3. Regular member A CAN create, edit, and run their own private quick action.
	resp, body = workspaceResourceRequest(t, memberA.client, f.server, f.ws, memberA.csrf, http.MethodPost, "/api/quick-actions",
		`{"name":"Member A Private","prompt":"Check my diff","visibility":"private"}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("memberA create private QA = %d %s", resp.StatusCode, body)
	}
	var memberAPrivQA service.QuickActionView
	if err := json.Unmarshal([]byte(body), &memberAPrivQA); err != nil {
		t.Fatal(err)
	}
	if memberAPrivQA.Visibility != "private" || memberAPrivQA.CreatedBy != memberAID {
		t.Fatalf("memberA private QA = %+v", memberAPrivQA)
	}

	// Member A cannot bind owner's private agent.
	resp, body = workspaceResourceRequest(t, memberA.client, f.server, f.ws, memberA.csrf, http.MethodPatch, "/api/quick-actions/"+memberAPrivQA.ID.String(),
		fmt.Sprintf(`{"target_agent_id":%q}`, privateAgentID))
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "target_agent_id")

	// Member A edits own private quick action.
	resp, body = workspaceResourceRequest(t, memberA.client, f.server, f.ws, memberA.csrf, http.MethodPatch, "/api/quick-actions/"+memberAPrivQA.ID.String(),
		`{"name":"Member A Private Renamed"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("memberA edit own private QA = %d %s", resp.StatusCode, body)
	}
	// Member A cannot promote private -> workspace (403), nor edit/delete workspace QA (403).
	resp, body = workspaceResourceRequest(t, memberA.client, f.server, f.ws, memberA.csrf, http.MethodPatch, "/api/quick-actions/"+memberAPrivQA.ID.String(),
		`{"visibility":"workspace"}`)
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = workspaceResourceRequest(t, memberA.client, f.server, f.ws, memberA.csrf, http.MethodPatch, "/api/quick-actions/"+wsQA.ID.String(),
		`{"name":"Hijack"}`)
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = workspaceResourceRequest(t, memberA.client, f.server, f.ws, memberA.csrf, http.MethodDelete, "/api/quick-actions/"+wsQA.ID.String(), "")
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")

	// 4. List visibility isolation:
	// - Owner sees wsQA + ownerPrivQA, NOT memberAPrivQA.
	// - Member A sees wsQA + memberAPrivQA, NOT ownerPrivQA.
	// - Member B sees ONLY wsQA.
	listIDs := func(client *http.Client) map[string]bool {
		t.Helper()
		r, b := workspaceResourceRequest(t, client, f.server, f.ws, "", http.MethodGet, "/api/quick-actions", "")
		if r.StatusCode != http.StatusOK {
			t.Fatalf("list quick actions = %d %s", r.StatusCode, b)
		}
		var env struct {
			QuickActions []service.QuickActionView `json:"quick_actions"`
		}
		if err := json.Unmarshal([]byte(b), &env); err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, qa := range env.QuickActions {
			out[qa.ID.String()] = true
		}
		return out
	}
	ownerList := listIDs(f.client)
	memberAList := listIDs(memberA.client)
	memberBList := listIDs(memberB.client)
	if !ownerList[wsQA.ID.String()] || !ownerList[ownerPrivQA.ID.String()] || ownerList[memberAPrivQA.ID.String()] {
		t.Fatalf("owner list = %v", ownerList)
	}
	if !memberAList[wsQA.ID.String()] || !memberAList[memberAPrivQA.ID.String()] || memberAList[ownerPrivQA.ID.String()] {
		t.Fatalf("memberA list = %v", memberAList)
	}
	if !memberBList[wsQA.ID.String()] || memberBList[ownerPrivQA.ID.String()] || memberBList[memberAPrivQA.ID.String()] {
		t.Fatalf("memberB list = %v", memberBList)
	}

	// 5. Private quick action cannot be edited, deleted, or run by anyone else (including workspace owner -> 404).
	for _, actor := range []projectFixture{f.projectFixture, memberB} {
		r, b := workspaceResourceRequest(t, actor.client, f.server, f.ws, actor.csrf, http.MethodPatch, "/api/quick-actions/"+memberAPrivQA.ID.String(), `{"name":"Nope"}`)
		assertStatusError(t, r, b, http.StatusNotFound, "not_found", "")
		r, b = workspaceResourceRequest(t, actor.client, f.server, f.ws, actor.csrf, http.MethodDelete, "/api/quick-actions/"+memberAPrivQA.ID.String(), "")
		assertStatusError(t, r, b, http.StatusNotFound, "not_found", "")
		r, b = workspaceResourceRequest(t, actor.client, f.server, f.ws, actor.csrf, http.MethodPost, "/api/issues/"+issueID+"/quick-actions/"+memberAPrivQA.ID.String()+"/run", "")
		assertStatusError(t, r, b, http.StatusNotFound, "not_found", "")
	}

	// Creator member A CAN run their own private quick action.
	resp, body = workspaceResourceRequest(t, memberA.client, f.server, f.ws, memberA.csrf, http.MethodPost, "/api/issues/"+issueID+"/quick-actions/"+memberAPrivQA.ID.String()+"/run", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("memberA run own private QA = %d %s", resp.StatusCode, body)
	}

	// 6. Chief of Staff acting for member A sees & runs member A's private quick actions (not owner's),
	// cannot create workspace quick actions, and non-chief worker runs are rejected (403).
	claimChat := func(user projectFixture, agentID, prompt string) protocol.RunExecutionBundle {
		t.Helper()
		c := collaborationFields(t, user, http.MethodPost, "/api/chats", fmt.Sprintf(`{"agent_id":%q}`, agentID), 201)
		chatID := fieldID(t, nestedFields(t, c["chat"])["id"])
		m := collaborationFields(t, user, http.MethodPost, "/api/chats/"+chatID+"/messages", fmt.Sprintf(`{"body":%q}`, prompt), 201)
		runID := fieldID(t, nestedFields(t, m["run"])["id"])
		for range 12 {
			r, b := daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/claim", protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation})
			var bundle protocol.RunExecutionBundle
			if r.StatusCode != http.StatusOK || json.Unmarshal([]byte(b), &bundle) != nil {
				t.Fatalf("claim = %d %s", r.StatusCode, b)
			}
			if bundle.Run.ID.String() == runID {
				return bundle
			}
			daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/"+bundle.Run.ID.String()+"/finish", protocol.FinishRunRequest{
				RuntimeID: rt.ID, Generation: rt.Generation, Outcome: "completed", FinalText: "skip",
			})
		}
		t.Fatalf("did not claim %s", runID)
		return protocol.RunExecutionBundle{}
	}
	finishRun := func(runID string) {
		t.Helper()
		r, b := daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/"+runID+"/finish", protocol.FinishRunRequest{
			RuntimeID: rt.ID, Generation: rt.Generation, Outcome: "completed", FinalText: "ok",
		})
		if r.StatusCode != http.StatusOK {
			t.Fatalf("finish run = %d %s", r.StatusCode, b)
		}
	}

	// Non-chief agent run is rejected on quick-action endpoints.
	workerRun := claimChat(f.projectFixture, workerID, "list quick actions")
	resp, body = f.bearer(t, workerRun.RunToken, http.MethodGet, "/api/quick-actions", "")
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	finishRun(workerRun.Run.ID.String())

	// Chief of Staff acting for member A.
	chiefA := claimChat(memberA, chiefID, "manage my quick actions")
	resp, body = f.bearer(t, chiefA.RunToken, http.MethodGet, "/api/quick-actions", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chiefA list QA = %d %s", resp.StatusCode, body)
	}
	var chiefAEnv struct {
		QuickActions []service.QuickActionView `json:"quick_actions"`
	}
	if err := json.Unmarshal([]byte(body), &chiefAEnv); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, qa := range chiefAEnv.QuickActions {
		seen[qa.ID.String()] = true
	}
	if !seen[wsQA.ID.String()] || !seen[memberAPrivQA.ID.String()] || seen[ownerPrivQA.ID.String()] {
		t.Fatalf("chiefA list = %v", seen)
	}
	// ChiefA cannot run owner's private QA (404), CAN run memberA's private QA (200).
	resp, body = f.bearer(t, chiefA.RunToken, http.MethodPost, "/api/issues/"+issueID+"/quick-actions/"+ownerPrivQA.ID.String()+"/run", "")
	assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")
	resp, body = f.bearer(t, chiefA.RunToken, http.MethodPost, "/api/issues/"+issueID+"/quick-actions/"+memberAPrivQA.ID.String()+"/run", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chiefA run memberA private QA = %d %s", resp.StatusCode, body)
	}
	// ChiefA cannot create workspace QA (403), CAN create private QA for memberA.
	resp, body = f.bearer(t, chiefA.RunToken, http.MethodPost, "/api/quick-actions", `{"name":"Chief Shared","prompt":"nope","visibility":"workspace"}`)
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = f.bearer(t, chiefA.RunToken, http.MethodPost, "/api/quick-actions", `{"name":"Chief Private","prompt":"for A","visibility":"private"}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("chiefA create private QA = %d %s", resp.StatusCode, body)
	}
	var chiefCreatedQA service.QuickActionView
	if err := json.Unmarshal([]byte(body), &chiefCreatedQA); err != nil || chiefCreatedQA.CreatedBy != memberAID {
		t.Fatalf("chiefA created QA = %+v, %v", chiefCreatedQA, err)
	}
	// ChiefA can delete memberA's private QA.
	resp, body = f.bearer(t, chiefA.RunToken, http.MethodDelete, "/api/quick-actions/"+chiefCreatedQA.ID.String(), "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("chiefA delete own private QA = %d %s", resp.StatusCode, body)
	}
	finishRun(chiefA.Run.ID.String())

	// Member A deletes their own private QA directly.
	resp, body = workspaceResourceRequest(t, memberA.client, f.server, f.ws, memberA.csrf, http.MethodDelete, "/api/quick-actions/"+memberAPrivQA.ID.String(), "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("memberA delete own private QA = %d %s", resp.StatusCode, body)
	}
	_ = ownerID
}
