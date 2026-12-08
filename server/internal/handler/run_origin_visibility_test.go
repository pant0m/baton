package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestRunOriginMemberVisibilityAndDepartureAcrossHops(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	// Complete the fixture's initial run so our runtime claims only the runs we enqueue below.
	if _, err := f.server.Pool.Exec(t.Context(), `UPDATE runs SET status = 'completed' WHERE workspace_id = $1 AND id = $2`, f.ws, f.bundle.Run.ID); err != nil {
		t.Fatal(err)
	}

	alice, aliceID := f.member(t, f.ws, "alice-chain@example.com", "admin")
	bob, bobID := f.member(t, f.ws, "bob-chain@example.com", "admin")
	rtID := f.bundle.Run.RuntimeID.String()

	agentA := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"ChainAgentA","runtime_id":%q}`, rtID))
	agentB := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"ChainAgentB","runtime_id":%q}`, rtID))
	agentC := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"ChainAgentC","runtime_id":%q}`, rtID))
	alicePrivAgent := createAgent(t, alice, `{"name":"AliceSoloAgent","visibility":"private"}`)
	bobPrivAgent := createAgent(t, bob, `{"name":"BobSoloAgent","visibility":"private"}`)
	collaborationFields(t, f.projectFixture, "PATCH", "/api/members/"+aliceID.String(), `{"role":"member"}`, 200)
	collaborationFields(t, f.projectFixture, "PATCH", "/api/members/"+bobID.String(), `{"role":"member"}`, 200)
	aliceNamedAgent := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"AliceNamedAgent","visibility":"members","shared_user_ids":[%q]}`, aliceID))
	bobNamedAgent := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"BobNamedAgent","visibility":"members","shared_user_ids":[%q]}`, bobID))

	pubProj := fieldID(t, collaborationFields(t, f.projectFixture, "POST", "/api/projects", `{"name":"PublicProj","visibility":"workspace"}`, 201)["id"])
	aliceProj := fieldID(t, collaborationFields(t, alice, "POST", "/api/projects", `{"name":"AliceVaultProj","visibility":"private"}`, 201)["id"])
	bobProj := fieldID(t, collaborationFields(t, bob, "POST", "/api/projects", `{"name":"BobVaultProj","visibility":"private"}`, 201)["id"])

	aliceIssueFields := collaborationFields(t, alice, "POST", "/api/issues", fmt.Sprintf(`{"title":"AliceUniqueTokenTask","project_id":%q}`, aliceProj), 201)
	aliceIssueID := fieldID(t, aliceIssueFields["id"])
	bobIssueFields := collaborationFields(t, bob, "POST", "/api/issues", fmt.Sprintf(`{"title":"BobUniqueTokenTask","project_id":%q,"status_key":"todo","assignee":{"type":"agent","id":%q}}`, bobProj, agentC), 201)
	bobIssueID := fieldID(t, bobIssueFields["id"])
	// Cancel Bob's queued run so we have a finished/cancelled run in Bob's private project to test GET /api/runs/{id} & GET /api/runs!
	var bobRunID string
	if err := f.server.Pool.QueryRow(t.Context(), `SELECT id::text FROM runs WHERE workspace_id = $1 AND issue_id = $2`, f.ws, bobIssueID).Scan(&bobRunID); err != nil {
		t.Fatal(err)
	}
	collaborationFields(t, bob, "POST", "/api/runs/"+bobRunID+"/cancel", "", 200)

	aliceDocID := fieldID(t, collaborationFields(t, alice, "POST", "/api/docs", fmt.Sprintf(`{"title":"AliceUniqueDoc","content":"AliceVaultBody","project_id":%q}`, aliceProj), 201)["id"])
	bobDocID := fieldID(t, collaborationFields(t, bob, "POST", "/api/docs", fmt.Sprintf(`{"title":"BobUniqueDoc","content":"BobVaultBody","project_id":%q}`, bobProj), 201)["id"])

	// Start 3-hop chain from Alice in Alice's private project (so we also test bound-issue survival when Alice later leaves!).
	chainIssueFields := collaborationFields(t, alice, "POST", "/api/issues", fmt.Sprintf(`{"title":"AliceChainBoundTask","status_key":"in_progress","project_id":%q,"assignee":{"type":"agent","id":%q}}`, aliceProj, agentA), 201)
	chainIssueID := fieldID(t, chainIssueFields["id"])
	hop1 := f.claim(t)
	if hop1.Run.IssueID.String() != chainIssueID {
		t.Fatalf("claimed unexpected run %+v, want issue %s", hop1.Run, chainIssueID)
	}
	// Hop 1 -> Hop 2
	resp, body := f.bearer(t, hop1.RunToken, "POST", "/api/issues/"+chainIssueID+"/comments", fmt.Sprintf(`{"body":"[@ChainAgentB](mention://agent/%s) step 2"}`, agentB))
	projectFields(t, resp, body, http.StatusCreated)
	if _, err := f.server.Pool.Exec(t.Context(), `UPDATE runs SET status = 'completed' WHERE workspace_id = $1 AND id = $2`, f.ws, hop1.Run.ID); err != nil {
		t.Fatal(err)
	}
	hop2 := f.claim(t)

	// Hop 2 -> Hop 3
	resp, body = f.bearer(t, hop2.RunToken, "POST", "/api/issues/"+chainIssueID+"/comments", fmt.Sprintf(`{"body":"[@ChainAgentC](mention://agent/%s) step 3"}`, agentC))
	projectFields(t, resp, body, http.StatusCreated)
	if _, err := f.server.Pool.Exec(t.Context(), `UPDATE runs SET status = 'completed' WHERE workspace_id = $1 AND id = $2`, f.ws, hop2.Run.ID); err != nil {
		t.Fatal(err)
	}
	hop3 := f.claim(t)

	// Verify Hop 3 (3rd link in Alice's chain) sees Alice's private resources and gets 404 / filtered results on Bob's!
	resp, body = f.bearer(t, hop3.RunToken, "GET", "/api/projects/"+aliceProj, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("hop 3 GET Alice project = %d %s", resp.StatusCode, body)
	}
	resp, body = f.bearer(t, hop3.RunToken, "GET", "/api/projects/"+bobProj, "")
	assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")

	resp, body = f.bearer(t, hop3.RunToken, "GET", "/api/projects", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, aliceProj) || strings.Contains(body, bobProj) {
		t.Fatalf("hop 3 GET /api/projects = %d %s", resp.StatusCode, body)
	}

	resp, body = f.bearer(t, hop3.RunToken, "GET", "/api/issues/"+aliceIssueID, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("hop 3 GET Alice issue = %d %s", resp.StatusCode, body)
	}
	resp, body = f.bearer(t, hop3.RunToken, "GET", "/api/issues/"+bobIssueID, "")
	assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")

	resp, body = f.bearer(t, hop3.RunToken, "GET", "/api/issues", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, aliceIssueID) || strings.Contains(body, bobIssueID) {
		t.Fatalf("hop 3 GET /api/issues = %d %s", resp.StatusCode, body)
	}

	resp, body = f.bearer(t, hop3.RunToken, "GET", "/api/docs/"+aliceDocID, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("hop 3 GET Alice doc = %d %s", resp.StatusCode, body)
	}
	resp, body = f.bearer(t, hop3.RunToken, "GET", "/api/docs/"+bobDocID, "")
	assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")

	resp, body = f.bearer(t, hop3.RunToken, "GET", "/api/search?q=Unique", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "AliceUnique") || strings.Contains(body, "BobUnique") {
		t.Fatalf("hop 3 GET /api/search = %d %s", resp.StatusCode, body)
	}

	resp, body = f.bearer(t, hop3.RunToken, "GET", "/api/runs/"+bobRunID, "")
	assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")
	resp, body = f.bearer(t, hop3.RunToken, "GET", "/api/runs", "")
	if resp.StatusCode != http.StatusOK || strings.Contains(body, bobRunID) {
		t.Fatalf("hop 3 GET /api/runs exposed Bob's private run: %d %s", resp.StatusCode, body)
	}

	for _, allowed := range []string{alicePrivAgent, aliceNamedAgent} {
		resp, body = f.bearer(t, hop3.RunToken, "GET", "/api/agents/"+allowed, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("hop 3 GET accessible agent %s = %d %s", allowed, resp.StatusCode, body)
		}
	}
	for _, hidden := range []string{bobPrivAgent, bobNamedAgent} {
		resp, body = f.bearer(t, hop3.RunToken, "GET", "/api/agents/"+hidden, "")
		assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")
	}

	// Non-goal check: chained run CANNOT borrow origin_user_id to read Alice's personal inbox!
	resp, body = f.bearer(t, hop3.RunToken, "GET", "/api/inbox", "")
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")

	// A chained run sees what the origin member sees but does not act in that member's name:
	// managing subscribers stays with a run a member triggered directly.
	var chiefID string
	if err := f.server.Pool.QueryRow(t.Context(), `SELECT id::text FROM agents WHERE workspace_id = $1 AND is_chief_of_staff AND archived_at IS NULL`, f.ws).Scan(&chiefID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.server.Pool.Exec(t.Context(), `UPDATE agents SET runtime_id = $3 WHERE workspace_id = $1 AND id = $2`, f.ws, chiefID, rtID); err != nil {
		t.Fatal(err)
	}
	resp, body = f.bearer(t, hop3.RunToken, "POST", "/api/issues/"+chainIssueID+"/comments", fmt.Sprintf(`{"body":"[@Chief](mention://agent/%s) subscribe check"}`, chiefID))
	projectFields(t, resp, body, http.StatusCreated)
	chiefHop := f.claim(t)
	for _, issueID := range []string{chainIssueID, bobIssueID} {
		resp, body = f.bearer(t, chiefHop.RunToken, "PUT", "/api/issues/"+issueID+"/subscribers/"+aliceID.String(), "")
		assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	}
	if _, err := f.server.Pool.Exec(t.Context(), `UPDATE runs SET status = 'completed' WHERE workspace_id = $1 AND id = $2`, f.ws, chiefHop.Run.ID); err != nil {
		t.Fatal(err)
	}

	// Now Alice leaves the workspace!
	// Hop 3 (agent-triggered chained run) stays alive on its bound issue & bound project and can read public content,
	// while losing access to Alice's other private issues, private docs, and private/named agents!
	resp, body = collaborationRequest(t, f.projectFixture, "DELETE", "/api/members/"+aliceID.String(), "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("remove Alice from workspace = %d %s", resp.StatusCode, body)
	}

	// Bound issue and bound project remain readable & writable!
	resp, body = f.bearer(t, hop3.RunToken, "GET", "/api/issues/"+chainIssueID, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("hop 3 after origin departure GET bound issue = %d %s", resp.StatusCode, body)
	}
	resp, body = f.bearer(t, hop3.RunToken, "PATCH", "/api/issues/"+chainIssueID, `{"description":"Finished after departure"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("hop 3 after origin departure PATCH bound issue = %d %s", resp.StatusCode, body)
	}
	resp, body = f.bearer(t, hop3.RunToken, "GET", "/api/projects/"+aliceProj, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("hop 3 after origin departure GET bound project = %d %s", resp.StatusCode, body)
	}
	resp, body = f.bearer(t, hop3.RunToken, "GET", "/api/projects/"+pubProj, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("hop 3 after origin departure GET public project = %d %s", resp.StatusCode, body)
	}

	// Other private issues, private docs, and private/named agents are now hidden!
	resp, body = f.bearer(t, hop3.RunToken, "GET", "/api/issues/"+aliceIssueID, "")
	assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")
	resp, body = f.bearer(t, hop3.RunToken, "GET", "/api/docs/"+aliceDocID, "")
	assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")
	resp, body = f.bearer(t, hop3.RunToken, "GET", "/api/agents/"+aliceNamedAgent, "")
	assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")
	resp, body = f.bearer(t, hop3.RunToken, "GET", "/api/projects/"+bobProj, "")
	assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")

	// Spawning a 4th hop AFTER Alice departed preserves the departed origin (does NOT escalate to unfiltered workspace access!).
	resp, body = f.bearer(t, hop3.RunToken, "POST", "/api/issues/"+chainIssueID+"/comments", fmt.Sprintf(`{"body":"[@ChainAgentA](mention://agent/%s) step 4"}`, agentA))
	projectFields(t, resp, body, http.StatusCreated)
	if _, err := f.server.Pool.Exec(t.Context(), `UPDATE runs SET status = 'completed' WHERE workspace_id = $1 AND id = $2`, f.ws, hop3.Run.ID); err != nil {
		t.Fatal(err)
	}
	hop4 := f.claim(t)
	resp, body = f.bearer(t, hop4.RunToken, "GET", "/api/projects/"+bobProj, "")
	assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")
	if _, err := f.server.Pool.Exec(t.Context(), `UPDATE runs SET status = 'completed' WHERE workspace_id = $1 AND id = $2`, f.ws, hop4.Run.ID); err != nil {
		t.Fatal(err)
	}

	// A chain the workspace owner started does not hand the owner's authority down the chain:
	// the Chief of Staff may administer only when a workspace admin triggered it directly.
	adminChainIssueID := fieldID(t, collaborationFields(t, f.projectFixture, "POST", "/api/issues", fmt.Sprintf(`{"title":"OwnerAuthorityTask","status_key":"in_progress","project_id":%q,"assignee":{"type":"agent","id":%q}}`, pubProj, agentA), 201)["id"])
	adminChainHop := f.claim(t)
	if adminChainHop.Run.IssueID.String() != adminChainIssueID {
		t.Fatalf("claimed unexpected run %+v, want issue %s", adminChainHop.Run, adminChainIssueID)
	}
	resp, body = f.bearer(t, adminChainHop.RunToken, "POST", "/api/issues/"+adminChainIssueID+"/comments", fmt.Sprintf(`{"body":"[@Chief](mention://agent/%s) add an agent"}`, chiefID))
	projectFields(t, resp, body, http.StatusCreated)
	if _, err := f.server.Pool.Exec(t.Context(), `UPDATE runs SET status = 'completed' WHERE workspace_id = $1 AND id = $2`, f.ws, adminChainHop.Run.ID); err != nil {
		t.Fatal(err)
	}
	ownerChiefHop := f.claim(t)
	if ownerChiefHop.Run.AgentID.String() != chiefID {
		t.Fatalf("claimed unexpected run %+v, want the Chief of Staff", ownerChiefHop.Run)
	}
	resp, body = f.bearer(t, ownerChiefHop.RunToken, "POST", "/api/agents", `{"name":"ChainMadeAgent"}`)
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")

	// Owner-originated 2-hop chain remains unfiltered across private projects & issues!
	ownerIssueFields := collaborationFields(t, f.projectFixture, "POST", "/api/issues", fmt.Sprintf(`{"title":"OwnerChainTask","status_key":"in_progress","project_id":%q,"assignee":{"type":"agent","id":%q}}`, pubProj, agentA), 201)
	ownerIssueID := fieldID(t, ownerIssueFields["id"])
	ownerHop1 := f.claim(t)
	resp, body = f.bearer(t, ownerHop1.RunToken, "POST", "/api/issues/"+ownerIssueID+"/comments", fmt.Sprintf(`{"body":"[@ChainAgentB](mention://agent/%s) owner step 2"}`, agentB))
	projectFields(t, resp, body, http.StatusCreated)
	if _, err := f.server.Pool.Exec(t.Context(), `UPDATE runs SET status = 'completed' WHERE workspace_id = $1 AND id = $2`, f.ws, ownerHop1.Run.ID); err != nil {
		t.Fatal(err)
	}
	ownerHop2 := f.claim(t)
	resp, body = f.bearer(t, ownerHop2.RunToken, "GET", "/api/projects/"+bobProj, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("owner chain hop 2 GET Bob private project = %d %s", resp.StatusCode, body)
	}
	resp, body = f.bearer(t, ownerHop2.RunToken, "GET", "/api/issues/"+bobIssueID, "")
	var parsed map[string]json.RawMessage
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &parsed) != nil {
		t.Fatalf("owner chain hop 2 GET Bob private issue = %d %s", resp.StatusCode, body)
	}
}
