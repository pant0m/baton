package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/pkg/protocol"
)

func TestChiefOfStaffRunTokenPermissionsAndBoundaries(t *testing.T) {
	t.Parallel()
	f := runAuthFixture{issueFixture: newIssueFixture(t)}
	member, memberID := f.member(t, f.ws, "cos-member@example.com", "member")
	f.pat = createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	rt := registerTestDaemon(t, f.projectFixture, f.pat, testDaemonRegistration())

	// Chief of Staff is auto-seeded and auto-bound to rt on daemon register
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, "", http.MethodGet, "/api/agents", "")
	var agentsEnv struct {
		Agents []service.AgentResponse `json:"agents"`
	}
	if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &agentsEnv) != nil || len(agentsEnv.Agents) != 1 {
		t.Fatalf("GET /api/agents = %d %s", resp.StatusCode, body)
	}
	chief := agentsEnv.Agents[0]
	if !chief.IsChiefOfStaff || chief.RuntimeID == nil || *chief.RuntimeID != rt.ID {
		t.Fatalf("unexpected chief = %+v", chief)
	}

	// Chief of Staff can be archived and restored cleanly without creating a second duplicate Chief.
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/agents/"+chief.ID.String()+"/archive", "")
	archivedChief := projectFields(t, resp, body, 200)
	if string(archivedChief["archived_at"]) == "null" {
		t.Fatalf("expected chief archived_at to be set, got %s", body)
	}
	// Restore the Chief cleanly.
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/agents/"+chief.ID.String()+"/restore", "")
	restoredChief := projectFields(t, resp, body, 200)
	if string(restoredChief["archived_at"]) != "null" {
		t.Fatalf("expected chief archived_at to be null after restore, got %s", body)
	}

	// Custom conversation_starters round-trip and validation (max 6).
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPatch, "/api/agents/"+chief.ID.String(),
		`{"conversation_starters":[{"label":"项目体检","prompt":"帮我检查当前项目阻塞项"}]}`)
	withStarters := projectFields(t, resp, body, 200)
	if !strings.Contains(string(withStarters["conversation_starters"]), `"label":"项目体检"`) {
		t.Fatalf("expected conversation_starters in response, got %s", body)
	}
	// Reject > 6 starters with 400 validation.
	sevenStarters := `{"conversation_starters":[{"label":"1","prompt":"p1"},{"label":"2","prompt":"p2"},{"label":"3","prompt":"p3"},{"label":"4","prompt":"p4"},{"label":"5","prompt":"p5"},{"label":"6","prompt":"p6"},{"label":"7","prompt":"p7"}]}`
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPatch, "/api/agents/"+chief.ID.String(), sevenStarters)
	assertStatusError(t, resp, body, 400, "validation", "conversation_starters")
	// Clear custom starters back to empty.
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPatch, "/api/agents/"+chief.ID.String(), `{"conversation_starters":[]}`)
	projectFields(t, resp, body, 200)

	// Create a normal (non-Chief-of-Staff) agent bound to the same runtime
	ordinaryAgent := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"NormalWorker","runtime_id":%q}`, rt.ID))
	baseProject, _ := f.projectFixture.create(t, `{"name":"BaseProject"}`)
	baseProjectID := strings.TrimPrefix(baseProject, "/")
	baseIssue, _ := f.create(t, fmt.Sprintf(`{"title":"Existing Issue","project_id":%q}`, baseProjectID))
	baseIssuePath := "/api/issues" + baseIssue

	claimChatRun := func(user projectFixture, agentID, messageBody string) protocol.RunExecutionBundle {
		t.Helper()
		created := collaborationFields(t, user, http.MethodPost, "/api/chats", fmt.Sprintf(`{"agent_id":%q}`, agentID), 201)
		chatID := fieldID(t, nestedFields(t, created["chat"])["id"])
		msgResp := collaborationFields(t, user, http.MethodPost, "/api/chats/"+chatID+"/messages", fmt.Sprintf(`{"body":%q}`, messageBody), 201)
		runID := fieldID(t, nestedFields(t, msgResp["run"])["id"])
		claim := protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation}
		for range 8 {
			r, b := daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/claim", claim)
			var bundle protocol.RunExecutionBundle
			if r.StatusCode != 200 || json.Unmarshal([]byte(b), &bundle) != nil || bundle.RunToken == "" {
				t.Fatalf("claim chat run = %d %s (want %s)", r.StatusCode, b, runID)
			}
			if bundle.Run.ID.String() == runID {
				return bundle
			}
		}
		t.Fatalf("did not claim target chat run %s", runID)
		return protocol.RunExecutionBundle{}
	}
	finishRun := func(runID uuid.UUID) {
		t.Helper()
		r, b := daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/"+runID.String()+"/finish", protocol.FinishRunRequest{
			RuntimeID: rt.ID, Generation: rt.Generation, Outcome: "completed", FinalText: "done",
		})
		if r.StatusCode != 200 {
			t.Fatalf("finish run = %d %s", r.StatusCode, b)
		}
	}

	// 1. Ordinary (non-Chief-of-Staff) chat run MUST be denied all write/admin endpoints
	ordinaryBundle := claimChatRun(f.projectFixture, ordinaryAgent, "hello worker")
	ordinaryChatWakeups := "/api/chats/" + ordinaryBundle.Run.ChatID.String() + "/wakeups"
	wakeupInput := fmt.Sprintf(`{"prompt":"Report back","condition":{"type":"children_done","issue":%q}}`, strings.TrimPrefix(baseIssue, "/"))
	resp, body = f.bearer(t, ordinaryBundle.RunToken, http.MethodPost, ordinaryChatWakeups, wakeupInput)
	issueField(t, projectFields(t, resp, body, 201), "created_run_id", jsonString(ordinaryBundle.Run.ID.String()))
	resp, body = f.bearer(t, ordinaryBundle.RunToken, http.MethodPost, baseIssuePath+"/wakeups", wakeupInput)
	assertStatusError(t, resp, body, 403, "forbidden", "")
	otherChat := collaborationFields(t, f.projectFixture, "POST", "/api/chats", fmt.Sprintf(`{"agent_id":%q}`, ordinaryAgent), 201)
	otherChatPath := "/api/chats/" + fieldID(t, nestedFields(t, otherChat["chat"])["id"])
	resp, body = f.bearer(t, ordinaryBundle.RunToken, http.MethodPost, otherChatPath+"/wakeups", wakeupInput)
	assertStatusError(t, resp, body, 403, "forbidden", "")
	for _, tc := range []struct{ method, path, payload string }{
		{http.MethodGet, "/api/runtimes", ""},
		{http.MethodPost, "/api/projects", `{"name":"DeniedProj"}`},
		{http.MethodPatch, "/api/projects/" + baseProjectID, `{"name":"DeniedRename"}`},
		{http.MethodPost, "/api/projects/" + baseProjectID + "/resources", `{"kind":"repository","ref":{"url":"https://github.com/org/repo"}}`},
		{http.MethodPost, "/api/agents", `{"name":"DeniedAgent"}`},
		{http.MethodPatch, "/api/agents/" + ordinaryAgent, `{"description":"Denied"}`},
		{http.MethodPost, "/api/squads", squadRequestBody("DeniedSquad", ordinaryAgent)},
		{http.MethodPost, "/api/issues", `{"title":"DeniedIssue"}`},
		{http.MethodPatch, baseIssuePath, `{"description":"Denied edit"}`},
		{http.MethodPost, baseIssuePath + "/move", `{"status_key":"in_progress"}`},
		{http.MethodPost, baseIssuePath + "/comments", `{"body":"DeniedComment"}`},
	} {
		r, b := f.bearer(t, ordinaryBundle.RunToken, tc.method, tc.path, tc.payload)
		assertStatusError(t, r, b, 403, "forbidden", "")
	}
	finishRun(ordinaryBundle.Run.ID)

	// 2. Chief of Staff chat run triggered by workspace OWNER (admin) -> allowed all Chief of Staff routes
	adminCosBundle := claimChatRun(f.projectFixture, chief.ID.String(), "set up project and team")
	if !adminCosBundle.Agent.IsChiefOfStaff {
		t.Fatal("expected adminCosBundle.Agent.IsChiefOfStaff == true")
	}
	if adminCosBundle.Chat == nil || !adminCosBundle.Chat.OpeningAlreadySent {
		t.Fatalf("expected OpeningAlreadySent == true on new Chief chat turn 1, got %+v", adminCosBundle.Chat)
	}

	resp, body = f.bearer(t, adminCosBundle.RunToken, http.MethodPost, ordinaryChatWakeups, wakeupInput)
	assertStatusError(t, resp, body, 403, "forbidden", "")
	distinctCondition := fmt.Sprintf(`{"prompt":"Report when done","condition":{"type":"issue_status","issue":%q,"statuses":["done"]}}`, strings.TrimPrefix(baseIssue, "/"))
	resp, body = f.bearer(t, adminCosBundle.RunToken, http.MethodPost, ordinaryChatWakeups, distinctCondition)
	issueField(t, projectFields(t, resp, body, 201), "created_run_id", jsonString(adminCosBundle.Run.ID.String()))
	resp, body = f.bearer(t, adminCosBundle.RunToken, http.MethodPost, baseIssuePath+"/wakeups", wakeupInput)
	issueField(t, projectFields(t, resp, body, 201), "created_run_id", jsonString(adminCosBundle.Run.ID.String()))

	r, b := f.bearer(t, adminCosBundle.RunToken, http.MethodGet, "/api/runtimes", "")
	projectFields(t, r, b, 200)

	r, b = f.bearer(t, adminCosBundle.RunToken, http.MethodGet, "/api/skills", "")
	issueField(t, projectFields(t, r, b, 200), "skills", "[]")
	r, b = f.bearer(t, adminCosBundle.RunToken, http.MethodGet, "/api/runtimes/"+uuid.NewString()+"/models", "")
	assertStatusError(t, r, b, 404, "not_found", "")

	r, b = f.bearer(t, adminCosBundle.RunToken, http.MethodGet, "/api/agents", "")
	listAgent := agentListByID(t, r, b)[ordinaryAgent]
	r, b = f.bearer(t, adminCosBundle.RunToken, http.MethodGet, "/api/agents/"+ordinaryAgent, "")
	for _, row := range []map[string]json.RawMessage{listAgent, projectFields(t, r, b, 200)} {
		issueField(t, row, "runtime_status", `"online"`)
		issueField(t, row, "runtime_id", jsonString(rt.ID.String()))
	}

	r, b = f.bearer(t, adminCosBundle.RunToken, http.MethodPost, "/api/projects", `{"name":"ChiefProject"}`)
	createdProj := projectFields(t, r, b, 201)
	cosProjID := fieldID(t, createdProj["id"])

	r, b = f.bearer(t, adminCosBundle.RunToken, http.MethodPatch, "/api/projects/"+cosProjID, `{"description":"Updated by Chief"}`)
	projectFields(t, r, b, 200)

	r, b = f.bearer(t, adminCosBundle.RunToken, http.MethodPost, "/api/projects/"+cosProjID+"/resources", `{"kind":"repository","ref":{"url":"https://github.com/baton/demo"}}`)
	projectFields(t, r, b, 201)

	r, b = f.bearer(t, adminCosBundle.RunToken, http.MethodPost, "/api/agents", fmt.Sprintf(`{"name":"ChiefCreatedAgent","runtime_id":%q}`, rt.ID))
	createdAgent := projectFields(t, r, b, 201)
	cosAgentID := fieldID(t, createdAgent["id"])

	r, b = f.bearer(t, adminCosBundle.RunToken, http.MethodPatch, "/api/agents/"+cosAgentID, `{"description":"Tuned by Chief"}`)
	projectFields(t, r, b, 200)

	r, b = f.bearer(t, adminCosBundle.RunToken, http.MethodPost, "/api/squads", squadRequestBody("ChiefSquad", cosAgentID))
	createdSquad := projectFields(t, r, b, 201)
	cosSquadID := fieldID(t, nestedFields(t, createdSquad["squad"])["id"])

	r, b = f.bearer(t, adminCosBundle.RunToken, http.MethodPatch, "/api/squads/"+cosSquadID, `{"description":"Squad updated by Chief"}`)
	projectFields(t, r, b, 200)

	r, b = f.bearer(t, adminCosBundle.RunToken, http.MethodPost, "/api/issues", fmt.Sprintf(`{"title":"Chief Task","project_id":%q,"assignee":{"type":"agent","id":%q}}`, cosProjID, cosAgentID))
	createdIssue := projectFields(t, r, b, 201)
	cosIssueID := fieldID(t, createdIssue["id"])

	r, b = f.bearer(t, adminCosBundle.RunToken, http.MethodPost, "/api/issues/"+cosIssueID+"/move", `{"status_key":"in_progress"}`)
	projectFields(t, r, b, 200)

	r, b = f.bearer(t, adminCosBundle.RunToken, http.MethodPost, "/api/issues/"+cosIssueID+"/comments", `{"body":"Dispatched by Chief"}`)
	projectFields(t, r, b, 201)

	r, b = f.bearer(t, adminCosBundle.RunToken, http.MethodPatch, "/api/issues/"+cosIssueID, fmt.Sprintf(`{"assignee":{"type":"agent","id":%q}}`, ordinaryAgent))
	reassigned := projectFields(t, r, b, 200)
	issueField(t, reassigned, "assignee", fmt.Sprintf(`{"type":"agent","id":%q}`, ordinaryAgent))

	finishRun(adminCosBundle.Run.ID)

	// 3. Chief of Staff chat run triggered by non-admin MEMBER -> projects/runtimes/issues allowed, agents/squads MUST return 403!
	memberCosBundle := claimChatRun(member, chief.ID.String(), "help me organize issues")

	r, b = f.bearer(t, memberCosBundle.RunToken, http.MethodGet, "/api/runtimes", "")
	projectFields(t, r, b, 200)

	r, b = f.bearer(t, memberCosBundle.RunToken, http.MethodPatch, baseIssuePath, `{"description":"Also include 开业"}`)
	issueField(t, projectFields(t, r, b, 200), "description", `"Also include 开业"`)

	r, b = f.bearer(t, memberCosBundle.RunToken, http.MethodPost, "/api/projects", `{"name":"MemberCosProject"}`)
	memberProj := projectFields(t, r, b, 201)
	memberProjID := fieldID(t, memberProj["id"])

	r, b = f.bearer(t, memberCosBundle.RunToken, http.MethodPatch, "/api/projects/"+memberProjID, `{"description":"Member update"}`)
	projectFields(t, r, b, 200)

	r, b = f.bearer(t, memberCosBundle.RunToken, http.MethodPost, "/api/projects/"+memberProjID+"/resources", `{"kind":"repository","ref":{"url":"https://github.com/baton/member-repo"}}`)
	projectFields(t, r, b, 201)

	r, b = f.bearer(t, memberCosBundle.RunToken, http.MethodPost, "/api/issues", fmt.Sprintf(`{"title":"MemberCos Issue","project_id":%q,"assignee":{"type":"agent","id":%q}}`, memberProjID, ordinaryAgent))
	memberIssue := projectFields(t, r, b, 201)
	if got := fieldID(t, memberIssue["owner_id"]); got != memberID.String() {
		t.Fatalf("chat-created issue owner = %s", got)
	}
	memberIssueID := fieldID(t, memberIssue["id"])

	r, b = f.bearer(t, memberCosBundle.RunToken, http.MethodPost, "/api/issues/"+memberIssueID+"/move", `{"status_key":"in_progress"}`)
	projectFields(t, r, b, 200)

	r, b = f.bearer(t, memberCosBundle.RunToken, http.MethodPost, "/api/issues/"+memberIssueID+"/comments", `{"body":"MemberCos comment"}`)
	projectFields(t, r, b, 201)

	// Admin-only routes MUST return 403 when Chief of Staff is triggered by a non-admin member!
	for _, tc := range []struct{ method, path, payload string }{
		{http.MethodGet, "/api/runtimes/" + rt.ID.String() + "/models", ""},
		{http.MethodPost, "/api/agents", `{"name":"ForbiddenAgent"}`},
		{http.MethodPatch, "/api/agents/" + cosAgentID, `{"description":"Forbidden"}`},
		{http.MethodPost, "/api/squads", squadRequestBody("ForbiddenSquad", cosAgentID)},
		{http.MethodPatch, "/api/squads/" + cosSquadID, `{"description":"Forbidden"}`},
	} {
		r, b := f.bearer(t, memberCosBundle.RunToken, tc.method, tc.path, tc.payload)
		assertStatusError(t, r, b, 403, "forbidden", "")
	}
	finishRun(memberCosBundle.Run.ID)
	var worker protocol.RunExecutionBundle
	for range 8 {
		r, b := daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/claim", protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation})
		if r.StatusCode != 200 || json.Unmarshal([]byte(b), &worker) != nil {
			t.Fatalf("claim delivery: %d %s", r.StatusCode, b)
		}
		if worker.Issue.ID.String() == memberIssueID {
			break
		}
		finishRun(worker.Run.ID)
	}
	if worker.Issue.ID.String() != memberIssueID || worker.Issue.DeliveryStatus != "in_review" {
		t.Fatal("missing member delivery run")
	}
	r, b = f.bearer(t, worker.RunToken, http.MethodPost, "/api/issues/"+memberIssueID+"/comments", `{"body":"Member task delivery"}`)
	projectFields(t, r, b, 201)
	r, b = f.bearer(t, worker.RunToken, http.MethodPost, "/api/issues/"+memberIssueID+"/move", `{"status_key":"in_review"}`)
	projectFields(t, r, b, 200)
	finishRun(worker.Run.ID)
	// Inbox rows group notifications by issue, so the worker's notifications are read one by one.
	rows, err := f.server.Pool.Query(t.Context(), `
		SELECT kind, body FROM inbox_items
		WHERE workspace_id = $1 AND user_id = $2 AND issue_id = $3 AND actor_id = $4 AND archived_at IS NULL`,
		f.ws, memberID, memberIssueID, worker.Run.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	var workerItems []service.InboxItemView
	for rows.Next() {
		var item service.InboxItemView
		if err := rows.Scan(&item.Kind, &item.Body); err != nil {
			t.Fatal(err)
		}
		workerItems = append(workerItems, item)
	}
	rows.Close()
	if len(workerItems) != 1 || workerItems[0].Kind != "review_requested" || workerItems[0].Body != "" {
		t.Fatalf("worker delivery inbox items = %+v, want single review_requested without copying the delivery body", workerItems)
	}

}

func TestSquadBriefPreviewAndMeAboutMeHTTP(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	pat := createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	rt := registerTestDaemon(t, f.projectFixture, pat, testDaemonRegistration())

	leader := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"SquadLead","runtime_id":%q}`, rt.ID))
	peer := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"SquadPeer","runtime_id":%q}`, rt.ID))

	squadBody := fmt.Sprintf(`{
		"name":"Review Team",
		"mode":"parallel_review",
		"instructions":"Audit everything",
		"leader_agent_id":%q,
		"members":[
			{"member_type":"agent","member_id":%q,"role":"Lead"},
			{"member_type":"agent","member_id":%q,"role":"Reviewer"}
		]
	}`, leader, leader, peer)
	created := collaborationFields(t, f.projectFixture, http.MethodPost, "/api/squads", squadBody, 201)
	squadID := fieldID(t, nestedFields(t, created["squad"])["id"])

	// GET /api/squads/{id}/brief-preview
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, "", http.MethodGet, "/api/squads/"+squadID+"/brief-preview", "")
	var preview struct {
		Members []service.SquadMemberBriefPreview `json:"members"`
	}
	if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &preview) != nil || len(preview.Members) != 2 {
		t.Fatalf("GET /api/squads/{id}/brief-preview = %d %s", resp.StatusCode, body)
	}
	foundSynthesis := false
	foundReview := false
	for _, m := range preview.Members {
		if m.IsLeader && strings.Contains(m.BriefMarkdown, "Rules (parallel_review synthesis)") {
			foundSynthesis = true
		}
		if !m.IsLeader && strings.Contains(m.BriefMarkdown, "Review Rule (parallel_review)") {
			foundReview = true
		}
	}
	if !foundSynthesis || !foundReview {
		t.Fatalf("brief preview missing expected sections: %+v", preview.Members)
	}

	// PATCH /api/me with about_me only
	resp, body = authRequest(t, f.client, f.server, http.MethodPatch, "/api/me", `{"about_me":"  Backend lead preferring concise answers.  "}`, f.csrf)
	if resp.StatusCode != 200 || !strings.Contains(body, `"about_me":"Backend lead preferring concise answers."`) {
		t.Fatalf("PATCH /api/me about_me = %d %s", resp.StatusCode, body)
	}

	// GET /api/me returns updated about_me
	resp, body = authRequest(t, f.client, f.server, http.MethodGet, "/api/me", "", "")
	if resp.StatusCode != 200 || !strings.Contains(body, `"about_me":"Backend lead preferring concise answers."`) {
		t.Fatalf("GET /api/me = %d %s", resp.StatusCode, body)
	}

	// Backward-compatible name-only PATCH /api/me preserves about_me
	resp, body = authRequest(t, f.client, f.server, http.MethodPatch, "/api/me", `{"name":"Renamed Owner"}`, f.csrf)
	if resp.StatusCode != 200 || !strings.Contains(body, `"name":"Renamed Owner"`) || !strings.Contains(body, `"about_me":"Backend lead preferring concise answers."`) {
		t.Fatalf("PATCH /api/me name-only = %d %s", resp.StatusCode, body)
	}

	// Validation: about_me > 2000 runes returns 400
	tooLong, _ := json.Marshal(map[string]string{"about_me": strings.Repeat("x", 2001)})
	resp, body = authRequest(t, f.client, f.server, http.MethodPatch, "/api/me", string(tooLong), f.csrf)
	assertStatusError(t, resp, body, 400, "validation", "about_me")

	// Chat message with skill_slug & context_project_id over HTTP populates claim bundle
	proj, _ := f.projectFixture.create(t, `{"name":"ChatCtxProj","description":"Context project"}`)
	projID := strings.TrimPrefix(proj, "/")
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/skills", `{"name":"deploy-check","description":"Deploy skill","content":"Check rollout"}`)
	projectFields(t, resp, body, 201)

	chatCreated := collaborationFields(t, f.projectFixture, http.MethodPost, "/api/chats", fmt.Sprintf(`{"agent_id":%q}`, leader), 201)
	chatID := fieldID(t, nestedFields(t, chatCreated["chat"])["id"])
	msgPayload := fmt.Sprintf(`{"body":"Check [Review Team](mention://squad/%s)","skill_slug":"DEPLOY-CHECK","context_project_id":%q}`, squadID, projID)
	collaborationFields(t, f.projectFixture, http.MethodPost, "/api/chats/"+chatID+"/messages", msgPayload, 201)

	claimResp, claimBody := daemonRequest(t, f.projectFixture, pat, "/api/daemon/runs/claim", protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation})
	var bundle protocol.RunExecutionBundle
	if claimResp.StatusCode != 200 || json.Unmarshal([]byte(claimBody), &bundle) != nil {
		t.Fatalf("claim chat run = %d %s", claimResp.StatusCode, claimBody)
	}
	if bundle.UserAboutMe != "Backend lead preferring concise answers." {
		t.Fatalf("bundle.UserAboutMe = %q", bundle.UserAboutMe)
	}
	if bundle.Chat == nil || bundle.Chat.RequestedSkill == nil || bundle.Chat.RequestedSkill.Name != "deploy-check" {
		t.Fatalf("bundle.Chat.RequestedSkill = %+v", bundle.Chat)
	}
	if len(bundle.Chat.ContextItems) != 2 {
		t.Fatalf("bundle.Chat.ContextItems = %+v, want 2 (project + squad)", bundle.Chat.ContextItems)
	}
}

func TestChiefSecurityAndAssignBoundaries(t *testing.T) {
	t.Parallel()
	f := runAuthFixture{issueFixture: newIssueFixture(t)}
	member, _ := f.member(t, f.ws, "chief-sec-member@example.com", "member")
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

	const secretVal = "sk-super-secret-value-never-leak"
	workerID := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"SecWorker","runtime_id":%q,"env_vars":{"SECRET_API_KEY":%q}}`, rt.ID, secretVal))
	projPath, _ := f.projectFixture.create(t, `{"name":"SecProj"}`)
	projID := strings.TrimPrefix(projPath, "/")
	lblResp, lblBody := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/labels", `{"name":"urgent-sec","color":"#ff0000"}`)
	labelID := fieldID(t, projectFields(t, lblResp, lblBody, 201)["id"])
	parentPath, _ := f.create(t, `{"title":"Parent Task"}`)
	parentID := strings.TrimPrefix(parentPath, "/")
	memberIssuePath, _ := f.create(t, `{"title":"Human Owned Issue"}`)
	memberIssueID := strings.TrimPrefix(memberIssuePath, "/")

	// Claim an admin-triggered Chief chat run.
	createdChat := collaborationFields(t, f.projectFixture, http.MethodPost, "/api/chats", fmt.Sprintf(`{"agent_id":%q}`, chief.ID), 201)
	chatID := fieldID(t, nestedFields(t, createdChat["chat"])["id"])
	msgResp := collaborationFields(t, f.projectFixture, http.MethodPost, "/api/chats/"+chatID+"/messages", `{"body":"manage workspace"}`, 201)
	runID := fieldID(t, nestedFields(t, msgResp["run"])["id"])
	var chiefBundle protocol.RunExecutionBundle
	for range 8 {
		r, b := daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/claim", protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation})
		if r.StatusCode != 200 || json.Unmarshal([]byte(b), &chiefBundle) != nil {
			t.Fatalf("claim chief run = %d %s", r.StatusCode, b)
		}
		if chiefBundle.Run.ID.String() == runID {
			break
		}
	}
	if chiefBundle.Run.ID.String() != runID {
		t.Fatalf("did not claim chief run %s", runID)
	}

	// 1. Block env_vars and custom_args on POST /api/agents and PATCH /api/agents/{id} via run token.
	for _, tc := range []struct{ method, path, payload string }{
		{http.MethodPost, "/api/agents", fmt.Sprintf(`{"name":"EnvAgent","runtime_id":%q,"env_vars":{"FOO":"bar"}}`, rt.ID)},
		{http.MethodPost, "/api/agents", fmt.Sprintf(`{"name":"EmptyEnvAgent","runtime_id":%q,"env_vars":{}}`, rt.ID)},
		{http.MethodPost, "/api/agents", fmt.Sprintf(`{"name":"ArgsAgent","runtime_id":%q,"custom_args":["--danger"]}`, rt.ID)},
		{http.MethodPost, "/api/agents", fmt.Sprintf(`{"name":"EmptyArgsAgent","runtime_id":%q,"custom_args":[]}`, rt.ID)},
		{http.MethodPatch, "/api/agents/" + workerID, `{"env_vars":{"SECRET_API_KEY":null}}`},
		{http.MethodPatch, "/api/agents/" + workerID, `{"env_vars":{"INJECT":"1"}}`},
		{http.MethodPatch, "/api/agents/" + workerID, `{"custom_args":["--flag"]}`},
		{http.MethodPatch, "/api/agents/" + workerID, `{"custom_args":[]}`},
	} {
		r, b := f.bearer(t, chiefBundle.RunToken, tc.method, tc.path, tc.payload)
		assertStatusError(t, r, b, 403, "forbidden", "")
	}

	// Safe PATCH on agent succeeds and never leaks secret values.
	r, b := f.bearer(t, chiefBundle.RunToken, http.MethodPatch, "/api/agents/"+workerID, `{"description":"Safe chief update"}`)
	projectFields(t, r, b, 200)
	if strings.Contains(b, secretVal) {
		t.Fatalf("agent update response leaked secret value: %s", b)
	}
	r, b = f.bearer(t, chiefBundle.RunToken, http.MethodGet, "/api/agents/"+workerID, "")
	if r.StatusCode != 200 || strings.Contains(b, secretVal) {
		t.Fatalf("agent get response status=%d leaked secret: %s", r.StatusCode, b)
	}

	// 2. Block bulk delete via run token (even for admin-triggered Chief!).
	r, b = f.bearer(t, chiefBundle.RunToken, http.MethodPost, "/api/issues", `{"title":"Chief Owned Issue"}`)
	chiefIssueID := fieldID(t, projectFields(t, r, b, 201)["id"])
	r, b = f.bearer(t, chiefBundle.RunToken, http.MethodPost, "/api/issues/batch", fmt.Sprintf(`{"issue_ids":[%q,%q],"action":"delete"}`, memberIssueID, chiefIssueID))
	assertStatusError(t, r, b, 403, "forbidden", "")
	// Confirm neither issue was deleted.
	r, b = workspaceResourceRequest(t, f.client, f.server, f.ws, "", http.MethodGet, "/api/issues/"+memberIssueID, "")
	projectFields(t, r, b, 200)
	r, b = workspaceResourceRequest(t, f.client, f.server, f.ws, "", http.MethodGet, "/api/issues/"+chiefIssueID, "")
	projectFields(t, r, b, 200)

	// 3. Chief PATCH /api/issues/{issue} can update priority, project_id, label_ids, parent_id, due_date, start_date, and assignee.
	patchBody := fmt.Sprintf(`{
		"priority":"high",
		"project_id":%q,
		"label_ids":[%q],
		"parent_id":%q,
		"start_date":"2026-05-01",
		"due_date":"2026-05-10"
	}`, projID, labelID, parentID)
	r, b = f.bearer(t, chiefBundle.RunToken, http.MethodPatch, "/api/issues/"+memberIssueID, patchBody)
	updated := projectFields(t, r, b, 200)
	issueField(t, updated, "priority", `"high"`)
	issueField(t, updated, "project_id", jsonString(projID))
	issueField(t, updated, "parent_id", jsonString(parentID))
	issueField(t, updated, "start_date", `"2026-05-01"`)
	issueField(t, updated, "due_date", `"2026-05-10"`)

	// Assigning the issue via Chief PATCH dispatches the worker run.
	r, b = f.bearer(t, chiefBundle.RunToken, http.MethodPatch, "/api/issues/"+memberIssueID, fmt.Sprintf(`{"assignee":{"type":"agent","id":%q}}`, workerID))
	assigned := projectFields(t, r, b, 200)
	issueField(t, assigned, "assignee", fmt.Sprintf(`{"type":"agent","id":%q}`, workerID))

	// Finish chief run and verify ordinary issue run is still strictly restricted.
	r, b = daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/"+chiefBundle.Run.ID.String()+"/finish", protocol.FinishRunRequest{
		RuntimeID: rt.ID, Generation: rt.Generation, Outcome: "completed", FinalText: "done",
	})
	if r.StatusCode != 200 {
		t.Fatalf("finish chief run = %d %s", r.StatusCode, b)
	}

	// Claim the worker's run on memberIssueID (triggered by the Chief assign above!).
	var workerBundle protocol.RunExecutionBundle
	for range 8 {
		r, b := daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/claim", protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation})
		if r.StatusCode != 200 || json.Unmarshal([]byte(b), &workerBundle) != nil {
			t.Fatalf("claim worker run = %d %s", r.StatusCode, b)
		}
		if workerBundle.Issue.ID.String() == memberIssueID {
			break
		}
	}
	if workerBundle.Issue.ID.String() != memberIssueID {
		t.Fatalf("expected worker run on %s", memberIssueID)
	}
	// Ordinary worker cannot assign, change priority, or edit another issue.
	for _, tc := range []struct{ path, payload string }{
		{"/api/issues/" + memberIssueID, `{"priority":"urgent"}`},
		{"/api/issues/" + memberIssueID, fmt.Sprintf(`{"assignee":{"type":"agent","id":%q}}`, chief.ID)},
		{"/api/issues/" + chiefIssueID, `{"title":"Not mine"}`},
	} {
		r, b := f.bearer(t, workerBundle.RunToken, http.MethodPatch, tc.path, tc.payload)
		assertStatusError(t, r, b, 403, "forbidden", "")
	}
	// Ordinary worker CAN still edit its own issue's title/description.
	r, b = f.bearer(t, workerBundle.RunToken, http.MethodPatch, "/api/issues/"+memberIssueID, `{"description":"Worker refined description"}`)
	projectFields(t, r, b, 200)

	// 4. Delegated issue-creation session with Chief MUST still be locked down on PATCH /api/issues/{issue}.
	delegated := collaborationFields(t, member, http.MethodPost, "/api/issues/delegate", fmt.Sprintf(`{"agent_id":%q,"prompt":"Create a task"}`, chief.ID), 201)
	delRunID := fieldID(t, delegated["run_id"])
	var delBundle protocol.RunExecutionBundle
	for range 8 {
		r, b := daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/claim", protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation})
		if r.StatusCode != 200 || json.Unmarshal([]byte(b), &delBundle) != nil {
			t.Fatalf("claim delegated run = %d %s", r.StatusCode, b)
		}
		if delBundle.Run.ID.String() == delRunID {
			break
		}
	}
	if delBundle.Run.ID.String() != delRunID {
		t.Fatalf("did not claim delegated run %s", delRunID)
	}
	r, b = f.bearer(t, delBundle.RunToken, http.MethodPatch, "/api/issues/"+memberIssueID, fmt.Sprintf(`{"assignee":{"type":"agent","id":%q}}`, workerID))
	assertStatusError(t, r, b, 403, "forbidden", "")
}
