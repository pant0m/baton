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
	"baton/server/pkg/protocol"
)

func TestChiefOpsEndpointsAndOriginatorBoundaries(t *testing.T) {
	t.Parallel()
	f := runAuthFixture{issueFixture: newIssueFixture(t)}
	member, memberID := f.member(t, f.ws, "chief-ops-member@example.com", "member")
	f.pat = createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	rt := registerTestDaemon(t, f.projectFixture, f.pat, testDaemonRegistration())

	// Locate Chief of Staff.
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, "", http.MethodGet, "/api/agents", "")
	var agentsEnv struct {
		Agents []service.AgentResponse `json:"agents"`
	}
	if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &agentsEnv) != nil || len(agentsEnv.Agents) != 1 {
		t.Fatalf("GET /api/agents = %d %s", resp.StatusCode, body)
	}
	chief := agentsEnv.Agents[0]
	workerID := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"OpsWorker","runtime_id":%q}`, rt.ID))
	humanIssuePath, _ := f.create(t, `{"title":"Human Issue","description":"Alpha beta\n\nGamma beta"}`)
	humanIssueID := strings.TrimPrefix(humanIssuePath, "/")

	claimChatRun := func(user projectFixture, agentID, prompt string) protocol.RunExecutionBundle {
		t.Helper()
		c := collaborationFields(t, user, http.MethodPost, "/api/chats", fmt.Sprintf(`{"agent_id":%q}`, agentID), 201)
		chatID := fieldID(t, nestedFields(t, c["chat"])["id"])
		m := collaborationFields(t, user, http.MethodPost, "/api/chats/"+chatID+"/messages", fmt.Sprintf(`{"body":%q}`, prompt), 201)
		runID := fieldID(t, nestedFields(t, m["run"])["id"])
		for range 12 {
			r, b := daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/claim", protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation})
			var bundle protocol.RunExecutionBundle
			if r.StatusCode != 200 || json.Unmarshal([]byte(b), &bundle) != nil {
				t.Fatalf("claim run = %d %s", r.StatusCode, b)
			}
			if bundle.Run.ID.String() == runID {
				return bundle
			}
			rFin, bFin := daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/"+bundle.Run.ID.String()+"/finish", protocol.FinishRunRequest{
				RuntimeID: rt.ID, Generation: rt.Generation, Outcome: "completed", FinalText: "skip",
			})
			if rFin.StatusCode != 200 {
				t.Fatalf("finish skipped run = %d %s", rFin.StatusCode, bFin)
			}
		}
		t.Fatalf("did not claim chat run %s", runID)
		return protocol.RunExecutionBundle{}
	}
	finishRun := func(runID uuid.UUID) {
		t.Helper()
		r, b := daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/"+runID.String()+"/finish", protocol.FinishRunRequest{
			RuntimeID: rt.ID, Generation: rt.Generation, Outcome: "completed", FinalText: "ok",
		})
		if r.StatusCode != 200 {
			t.Fatalf("finish run = %d %s", r.StatusCode, b)
		}
	}

	// Seed an inbox item for the owner (f) and a separate inbox item for member.
	_, _ = f.create(t, fmt.Sprintf(`{"title":"Assigned to member","assignee":{"type":"member","id":%q}}`, memberID))
	// Member assigns an issue to owner to give owner an inbox item.
	mResp, mBody := workspaceResourceRequest(t, member.client, member.server, member.ws, member.csrf, http.MethodPost, "/api/issues",
		fmt.Sprintf(`{"title":"Assigned to owner","assignee":{"type":"member","id":%q}}`, f.userID(t)))
	projectFields(t, mResp, mBody, 201)

	// Member creates a personal view that owner's Chief must NOT see.
	mvResp, mvBody := workspaceResourceRequest(t, member.client, member.server, member.ws, member.csrf, http.MethodPost, "/api/issue-views",
		`{"name":"Member Private View","layout":"list","filters":{},"shared":false}`)
	memberViewID := fieldID(t, projectFields(t, mvResp, mvBody, 201)["id"])

	// Start admin-triggered Chief run.
	adminChief := claimChatRun(f.projectFixture, chief.ID.String(), "run admin ops")

	// 1. Surgical PATCH /api/issues/{issue}/description.
	// Ambiguous old_text -> 400 validation.
	r, b := f.bearer(t, adminChief.RunToken, http.MethodPatch, "/api/issues/"+humanIssueID+"/description", `{"old_text":"beta","new_text":"BETA"}`)
	assertStatusError(t, r, b, 400, "validation", "old_text")
	// Missing old_text -> 400 validation.
	r, b = f.bearer(t, adminChief.RunToken, http.MethodPatch, "/api/issues/"+humanIssueID+"/description", `{"old_text":"nonexistent","new_text":"X"}`)
	assertStatusError(t, r, b, 400, "validation", "old_text")
	// Exact unique replacement -> 200.
	r, b = f.bearer(t, adminChief.RunToken, http.MethodPatch, "/api/issues/"+humanIssueID+"/description", `{"old_text":"Alpha beta","new_text":"Alpha UPDATED","revision":1}`)
	edited := projectFields(t, r, b, 200)
	issueField(t, edited, "description", `"Alpha UPDATED\n\nGamma beta"`)
	issueField(t, edited, "revision", "2")
	// Stale revision -> 409 stale_revision.
	r, b = f.bearer(t, adminChief.RunToken, http.MethodPatch, "/api/issues/"+humanIssueID+"/description", `{"old_text":"Gamma beta","new_text":"Gamma 2","revision":1}`)
	if r.StatusCode != 409 || !strings.Contains(b, "stale_revision") {
		t.Fatalf("expected 409 stale_revision, got %d %s", r.StatusCode, b)
	}

	// 2. Own-created DELETE /api/issues/{issue}.
	// Cannot delete human-created issue even as admin-triggered Chief -> 403.
	r, b = f.bearer(t, adminChief.RunToken, http.MethodDelete, "/api/issues/"+humanIssueID, "")
	assertStatusError(t, r, b, 403, "forbidden", "")
	// Create an issue as Chief -> CAN delete own-created issue -> 204!
	r, b = f.bearer(t, adminChief.RunToken, http.MethodPost, "/api/issues", `{"title":"Chief Temporary Issue"}`)
	chiefOwnIssueID := fieldID(t, projectFields(t, r, b, 201)["id"])
	r, b = f.bearer(t, adminChief.RunToken, http.MethodDelete, "/api/issues/"+chiefOwnIssueID, "")
	if r.StatusCode != 204 {
		t.Fatalf("DELETE own-created issue = %d %s, want 204", r.StatusCode, b)
	}

	// 3. Skills create/get/update + Agent skills list/bind/unbind + Agent archive/restore + Squad archive + Labels create/update.
	r, b = f.bearer(t, adminChief.RunToken, http.MethodPost, "/api/skills", `{"name":"chief-skill","description":"Created by chief","content":"# Skill\nHello"}`)
	skillID := fieldID(t, projectFields(t, r, b, 201)["id"])
	r, b = f.bearer(t, adminChief.RunToken, http.MethodGet, "/api/skills/"+skillID, "")
	projectFields(t, r, b, 200)
	r, b = f.bearer(t, adminChief.RunToken, http.MethodPatch, "/api/skills/"+skillID, `{"description":"Updated by chief"}`)
	projectFields(t, r, b, 200)
	r, b = f.bearer(t, adminChief.RunToken, http.MethodPost, "/api/skills/"+skillID+"/revisions/1/rollback", "")
	issueField(t, projectFields(t, r, b, 200), "description", `"Created by chief"`)
	r, b = f.bearer(t, adminChief.RunToken, http.MethodGet, "/api/skills/"+skillID+"/revisions", "")
	if latest := attachmentRows(t, projectFields(t, r, b, 200)["revisions"])[0]; string(latest["source_kind"]) != `"rollback"` ||
		string(latest["created_by_type"]) != `"agent"` || fieldID(t, latest["created_by_id"]) != chief.ID.String() {
		t.Fatalf("Chief of Staff rollback revision = %v", latest)
	}

	r, b = f.bearer(t, adminChief.RunToken, http.MethodPut, "/api/agents/"+workerID+"/skills/"+skillID, `{"enabled":true}`)
	projectFields(t, r, b, 200)
	r, b = f.bearer(t, adminChief.RunToken, http.MethodGet, "/api/agents/"+workerID+"/skills", "")
	projectFields(t, r, b, 200)
	r, b = f.bearer(t, adminChief.RunToken, http.MethodDelete, "/api/agents/"+workerID+"/skills/"+skillID, "")
	if r.StatusCode != 204 {
		t.Fatalf("unbind skill = %d %s", r.StatusCode, b)
	}

	r, b = f.bearer(t, adminChief.RunToken, http.MethodPost, "/api/agents/"+workerID+"/archive", "")
	projectFields(t, r, b, 200)
	r, b = f.bearer(t, adminChief.RunToken, http.MethodPost, "/api/agents/"+workerID+"/restore", "")
	projectFields(t, r, b, 200)

	r, b = f.bearer(t, adminChief.RunToken, http.MethodPost, "/api/squads", squadRequestBody("TempSquad", workerID))
	sqID := fieldID(t, nestedFields(t, projectFields(t, r, b, 201)["squad"])["id"])
	r, b = f.bearer(t, adminChief.RunToken, http.MethodPost, "/api/squads/"+sqID+"/archive", "")
	projectFields(t, r, b, 200)

	r, b = f.bearer(t, adminChief.RunToken, http.MethodPost, "/api/labels", `{"name":"chief-lbl","color":"#22c55e"}`)
	lblID := fieldID(t, projectFields(t, r, b, 201)["id"])
	r, b = f.bearer(t, adminChief.RunToken, http.MethodPatch, "/api/labels/"+lblID, `{"description":"managed by chief"}`)
	projectFields(t, r, b, 200)

	// 4. Saved views (originator-scoped).
	r, b = f.bearer(t, adminChief.RunToken, http.MethodPost, "/api/issue-views", `{"name":"Owner Chief View","layout":"list","filters":{},"shared":false}`)
	ownerViewID := fieldID(t, projectFields(t, r, b, 201)["id"])
	r, b = f.bearer(t, adminChief.RunToken, http.MethodPatch, "/api/issue-views/"+ownerViewID, `{"name":"Owner Chief View 2"}`)
	projectFields(t, r, b, 200)
	// Cannot access member's private view -> 404.
	r, b = f.bearer(t, adminChief.RunToken, http.MethodGet, "/api/issue-views/"+memberViewID, "")
	assertStatusError(t, r, b, 404, "not_found", "")

	// 5. Originator-scoped Inbox (owner's inbox ONLY, never member's inbox).
	r, b = f.bearer(t, adminChief.RunToken, http.MethodGet, "/api/inbox/count", "")
	projectFields(t, r, b, 200)
	r, b = f.bearer(t, adminChief.RunToken, http.MethodGet, "/api/inbox?tab=inbox", "")
	var ownerInbox service.InboxListResult
	if r.StatusCode != 200 || json.Unmarshal([]byte(b), &ownerInbox) != nil || len(ownerInbox.Items) == 0 {
		t.Fatalf("chief list owner inbox = %d %s", r.StatusCode, b)
	}
	ownerItemID := ownerInbox.Items[0].ID.String()
	// Mark read, unread, snooze, unsnooze, archive, unarchive on owner's item.
	for _, tc := range []struct{ path, payload string }{
		{"/api/inbox/" + ownerItemID + "/read", ""},
		{"/api/inbox/" + ownerItemID + "/unread", ""},
		{"/api/inbox/" + ownerItemID + "/snooze", fmt.Sprintf(`{"until":%q}`, time.Now().UTC().Add(time.Hour).Format(time.RFC3339))},
		{"/api/inbox/" + ownerItemID + "/unsnooze", ""},
		{"/api/inbox/" + ownerItemID + "/archive", ""},
		{"/api/inbox/" + ownerItemID + "/unarchive", ""},
	} {
		r, b = f.bearer(t, adminChief.RunToken, http.MethodPost, tc.path, tc.payload)
		projectFields(t, r, b, 200)
	}
	// Member's inbox item ID MUST NOT be accessible via owner's Chief token -> 404.
	mr, mb := workspaceResourceRequest(t, member.client, member.server, member.ws, "", http.MethodGet, "/api/inbox?tab=inbox", "")
	var memberInbox service.InboxListResult
	if mr.StatusCode != 200 || json.Unmarshal([]byte(mb), &memberInbox) != nil || len(memberInbox.Items) == 0 {
		t.Fatalf("member inbox = %d %s", mr.StatusCode, mb)
	}
	memberItemID := memberInbox.Items[0].ID.String()
	r, b = f.bearer(t, adminChief.RunToken, http.MethodPost, "/api/inbox/"+memberItemID+"/read", "")
	assertStatusError(t, r, b, 404, "not_found", "")

	// 6. Originator-scoped Autopilots (admin Chief can create/update/trigger/list/get/runs).
	r, b = f.bearer(t, adminChief.RunToken, http.MethodPost, "/api/autopilots", fmt.Sprintf(`{
		"name":"Daily Digest",
		"trigger_kind":"schedule",
		"cron_expression":"0 9 * * *",
		"timezone":"Asia/Shanghai",
		"assignee_type":"agent",
		"assignee_id":%q,
		"issue_title_template":"Daily Digest {{date}}",
		"issue_description_template":"Summarize workspace progress."
	}`, chief.ID))
	apCreated := projectFields(t, r, b, 201)
	apID := fieldID(t, apCreated["id"])
	r, b = f.bearer(t, adminChief.RunToken, http.MethodGet, "/api/autopilots", "")
	projectFields(t, r, b, 200)
	r, b = f.bearer(t, adminChief.RunToken, http.MethodGet, "/api/autopilots/"+apID, "")
	projectFields(t, r, b, 200)
	r, b = f.bearer(t, adminChief.RunToken, http.MethodPatch, "/api/autopilots/"+apID, `{"description":"Updated daily digest"}`)
	projectFields(t, r, b, 200)
	r, b = f.bearer(t, adminChief.RunToken, http.MethodPost, "/api/autopilots/"+apID+"/trigger", `{}`)
	projectFields(t, r, b, 201)
	r, b = f.bearer(t, adminChief.RunToken, http.MethodGet, "/api/autopilots/"+apID+"/runs", "")
	projectFields(t, r, b, 200)

	// 7. Run cancel & rerun by Chief.
	// Assign humanIssue to worker so an issue run is queued, then Chief cancels and retries it.
	r, b = f.bearer(t, adminChief.RunToken, http.MethodPatch, "/api/issues/"+humanIssueID, fmt.Sprintf(`{"assignee":{"type":"agent","id":%q}}`, workerID))
	projectFields(t, r, b, 200)
	r, b = f.bearer(t, adminChief.RunToken, http.MethodGet, "/api/issues/"+humanIssueID+"/runs", "")
	var runsEnv struct {
		Runs []struct {
			ID string `json:"id"`
		} `json:"runs"`
	}
	if r.StatusCode != 200 || json.Unmarshal([]byte(b), &runsEnv) != nil || len(runsEnv.Runs) == 0 {
		t.Fatalf("list issue runs = %d %s", r.StatusCode, b)
	}
	issueRunID := runsEnv.Runs[0].ID
	r, b = f.bearer(t, adminChief.RunToken, http.MethodPost, "/api/runs/"+issueRunID+"/cancel", "")
	projectFields(t, r, b, 200)
	r, b = f.bearer(t, adminChief.RunToken, http.MethodPost, "/api/runs/"+issueRunID+"/retry", "")
	projectFields(t, r, b, 201)

	finishRun(adminChief.Run.ID)

	// 8. Member-triggered Chief run MUST be denied admin-only writes (autopilot write, skills write, agent archive, squad archive, labels write).
	memberChief := claimChatRun(member, chief.ID.String(), "member chief check")
	for _, tc := range []struct{ method, path, payload string }{
		{http.MethodPost, "/api/autopilots", `{"name":"Denied","trigger_kind":"webhook"}`},
		{http.MethodPatch, "/api/autopilots/" + apID, `{"description":"Denied"}`},
		{http.MethodPost, "/api/autopilots/" + apID + "/trigger", `{}`},
		{http.MethodPost, "/api/skills", `{"name":"denied-skill","description":"no","content":"no"}`},
		{http.MethodPatch, "/api/skills/" + skillID, `{"description":"no"}`},
		{http.MethodPost, "/api/skills/" + skillID + "/revisions/1/rollback", ""},
		{http.MethodPost, "/api/agents/" + workerID + "/prompt-revisions/1/rollback", ""},
		{http.MethodPost, "/api/agents/" + workerID + "/archive", ""},
		{http.MethodPost, "/api/labels", `{"name":"denied-lbl","color":"#000000"}`},
	} {
		r, b = f.bearer(t, memberChief.RunToken, tc.method, tc.path, tc.payload)
		assertStatusError(t, r, b, 403, "forbidden", "")
	}
	// Member-triggered Chief CAN read autopilots, skills, and member's own inbox!
	r, b = f.bearer(t, memberChief.RunToken, http.MethodGet, "/api/autopilots", "")
	projectFields(t, r, b, 200)
	r, b = f.bearer(t, memberChief.RunToken, http.MethodGet, "/api/skills/"+skillID, "")
	projectFields(t, r, b, 200)
	r, b = f.bearer(t, memberChief.RunToken, http.MethodPost, "/api/inbox/"+memberItemID+"/read", "")
	projectFields(t, r, b, 200)
	// Member-triggered Chief CANNOT touch owner's inbox item!
	r, b = f.bearer(t, memberChief.RunToken, http.MethodPost, "/api/inbox/"+ownerItemID+"/read", "")
	assertStatusError(t, r, b, 404, "not_found", "")
	finishRun(memberChief.Run.ID)

	// 9. Ordinary non-Chief chat run MUST get 403 on inbox, autopilots, views, run cancel/retry, description edit.
	ordinary := claimChatRun(f.projectFixture, workerID, "ordinary check")
	for _, tc := range []struct{ method, path, payload string }{
		{http.MethodGet, "/api/inbox", ""},
		{http.MethodGet, "/api/inbox/count", ""},
		{http.MethodGet, "/api/autopilots", ""},
		{http.MethodGet, "/api/issue-views", ""},
		{http.MethodPost, "/api/runs/" + issueRunID + "/cancel", ""},
		{http.MethodPost, "/api/runs/" + issueRunID + "/retry", ""},
		{http.MethodPatch, "/api/issues/" + humanIssueID + "/description", `{"old_text":"Gamma beta","new_text":"x"}`},
	} {
		r, b = f.bearer(t, ordinary.RunToken, tc.method, tc.path, tc.payload)
		assertStatusError(t, r, b, 403, "forbidden", "")
	}
	finishRun(ordinary.Run.ID)
}

func TestChiefWorkspaceAgentProjectResourceAndWorkflowOps(t *testing.T) {
	t.Parallel()
	f := runAuthFixture{issueFixture: newIssueFixture(t)}
	member, memberID := f.member(t, f.ws, "chief-ops-wf-member@example.com", "member")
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

	// Create an agent with portable config and a secret env var; verify Chief sees portable config only.
	workerID := createAgent(t, f.projectFixture, fmt.Sprintf(`{
		"name":"ConfigurableWorker",
		"description":"Worker desc",
		"instructions":"Follow repo guidelines",
		"runtime_id":%q,
		"model":"gpt-test",
		"thinking_level":"medium",
		"max_concurrency":2,
		"visibility":"workspace",
		"conversation_starters":[{"label":"Check status","prompt":"Check status now"}],
		"env_vars":{"TOP_SECRET_TOKEN":"super-secret-value"},
		"custom_args":["--secret-flag"]
	}`, rt.ID))

	// Create a second workflow so we can preview and switch project workflows.
	wfResp, wfBody := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/workflows", `{
		"name":"Custom Flow",
		"steps":[
			{"status_key":"backlog","handler":{"type":"none"}},
			{"status_key":"todo","handler":{"type":"none"}},
			{"status_key":"in_progress","handler":{"type":"none"}},
			{"status_key":"done","handler":{"type":"none"}},
			{"status_key":"cancelled","handler":{"type":"none"}}
		]
	}`)
	customWorkflowID := fieldID(t, projectFields(t, wfResp, wfBody, 201)["id"])

	// Owner creates a workspace project (not led by member) and a private project (invisible to member).
	pubProjResp, pubProjBody := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/projects", `{"name":"Public Project"}`)
	pubProjID := fieldID(t, projectFields(t, pubProjResp, pubProjBody, 201)["id"])
	privProjResp, privProjBody := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/projects", `{"name":"Secret Project","visibility":"private"}`)
	privProjID := fieldID(t, projectFields(t, privProjResp, privProjBody, 201)["id"])
	privResResp, privResBody := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/projects/"+privProjID+"/resources", `{"kind":"repository","ref":{"url":"https://github.com/baton/private"}}`)
	privResID := fieldID(t, projectFields(t, privResResp, privResBody, 201)["id"])
	// Also create a project led by member so member-originated Chief can switch its workflow.
	memberProjResp, memberProjBody := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/projects",
		fmt.Sprintf(`{"name":"Member Led","lead":{"type":"member","id":%q}}`, memberID))
	memberProjID := fieldID(t, projectFields(t, memberProjResp, memberProjBody, 201)["id"])

	claimChatRun := func(user projectFixture, agentID, prompt string) protocol.RunExecutionBundle {
		t.Helper()
		c := collaborationFields(t, user, http.MethodPost, "/api/chats", fmt.Sprintf(`{"agent_id":%q}`, agentID), 201)
		chatID := fieldID(t, nestedFields(t, c["chat"])["id"])
		m := collaborationFields(t, user, http.MethodPost, "/api/chats/"+chatID+"/messages", fmt.Sprintf(`{"body":%q}`, prompt), 201)
		runID := fieldID(t, nestedFields(t, m["run"])["id"])
		for range 12 {
			r, b := daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/claim", protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation})
			var bundle protocol.RunExecutionBundle
			if r.StatusCode != 200 || json.Unmarshal([]byte(b), &bundle) != nil {
				t.Fatalf("claim run = %d %s", r.StatusCode, b)
			}
			if bundle.Run.ID.String() == runID {
				return bundle
			}
			rFin, bFin := daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/"+bundle.Run.ID.String()+"/finish", protocol.FinishRunRequest{
				RuntimeID: rt.ID, Generation: rt.Generation, Outcome: "completed", FinalText: "skip",
			})
			if rFin.StatusCode != 200 {
				t.Fatalf("finish skipped run = %d %s", rFin.StatusCode, bFin)
			}
		}
		t.Fatalf("did not claim chat run %s", runID)
		return protocol.RunExecutionBundle{}
	}
	finishRun := func(runID uuid.UUID) {
		t.Helper()
		r, b := daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/"+runID.String()+"/finish", protocol.FinishRunRequest{
			RuntimeID: rt.ID, Generation: rt.Generation, Outcome: "completed", FinalText: "ok",
		})
		if r.StatusCode != 200 {
			t.Fatalf("finish run = %d %s", r.StatusCode, b)
		}
	}

	// Admin-originated Chief run.
	adminChief := claimChatRun(f.projectFixture, chief.ID.String(), "inspect workspace and project")

	// 1. GET /api/workspace returns metadata + originator role.
	r, b := f.bearer(t, adminChief.RunToken, http.MethodGet, "/api/workspace", "")
	wsFields := projectFields(t, r, b, 200)
	issueField(t, wsFields, "id", jsonString(f.ws.String()))
	issueField(t, wsFields, "role", `"owner"`)

	// 2. GET /api/agents/{id} returns portable non-secret config for Chief and omits secrets/env_vars/custom_args.
	r, b = f.bearer(t, adminChief.RunToken, http.MethodGet, "/api/agents/"+workerID, "")
	agentFields := projectFields(t, r, b, 200)
	issueField(t, agentFields, "instructions", `"Follow repo guidelines"`)
	issueField(t, agentFields, "model", `"gpt-test"`)
	issueField(t, agentFields, "thinking_level", `"medium"`)
	issueField(t, agentFields, "max_concurrency", `2`)
	issueField(t, agentFields, "visibility", `"workspace"`)
	issueField(t, agentFields, "runtime_id", jsonString(rt.ID.String()))
	issueField(t, agentFields, "runtime_status", `"online"`)
	for _, forbidden := range []string{"env_vars", "env_var_keys", "custom_args", "fallback_routes"} {
		if _, ok := agentFields[forbidden]; ok {
			t.Fatalf("Chief GET /api/agents/{id} leaked field %q: %s", forbidden, b)
		}
	}
	if strings.Contains(b, "super-secret-value") || strings.Contains(b, "TOP_SECRET_TOKEN") || strings.Contains(b, "--secret-flag") {
		t.Fatalf("Chief GET /api/agents/{id} leaked secret data: %s", b)
	}
	// Chief's own detail includes builtin_instructions.
	r, b = f.bearer(t, adminChief.RunToken, http.MethodGet, "/api/agents/"+chief.ID.String(), "")
	chiefFields := projectFields(t, r, b, 200)
	if len(chiefFields["builtin_instructions"]) <= 2 {
		t.Fatalf("expected non-empty builtin_instructions for Chief, got %s", b)
	}

	// 3. Project resource add, update, remove via Chief.
	r, b = f.bearer(t, adminChief.RunToken, http.MethodPost, "/api/projects/"+pubProjID+"/resources", `{"kind":"repository","label":"main-repo","ref":{"url":"https://github.com/baton/public","git_ref":"main"}}`)
	resID := fieldID(t, projectFields(t, r, b, 201)["id"])
	r, b = f.bearer(t, adminChief.RunToken, http.MethodPatch, "/api/projects/"+pubProjID+"/resources/"+resID, `{"label":"updated-repo","ref":{"git_ref":"develop"}}`)
	updatedRes := projectFields(t, r, b, 200)
	issueField(t, updatedRes, "label", `"updated-repo"`)
	r, b = f.bearer(t, adminChief.RunToken, http.MethodDelete, "/api/projects/"+pubProjID+"/resources/"+resID, "")
	if r.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE project resource = %d %s", r.StatusCode, b)
	}

	// 4. Project workflow preview & switch via admin Chief.
	r, b = f.bearer(t, adminChief.RunToken, http.MethodGet, "/api/projects/"+pubProjID+"/workflow-preview?workflow_id="+customWorkflowID, "")
	projectFields(t, r, b, 200)
	r, b = f.bearer(t, adminChief.RunToken, http.MethodPut, "/api/projects/"+pubProjID+"/workflow", fmt.Sprintf(`{"workflow_id":%q}`, customWorkflowID))
	switched := projectFields(t, r, b, 200)
	issueField(t, switched, "workflow_id", jsonString(customWorkflowID))

	finishRun(adminChief.Run.ID)

	// Member-originated Chief run checks boundaries.
	memberChief := claimChatRun(member, chief.ID.String(), "member workspace check")
	r, b = f.bearer(t, memberChief.RunToken, http.MethodGet, "/api/workspace", "")
	memberWS := projectFields(t, r, b, 200)
	issueField(t, memberWS, "role", `"member"`)

	// Non-lead member Chief cannot switch pubProj workflow -> 403.
	r, b = f.bearer(t, memberChief.RunToken, http.MethodPut, "/api/projects/"+pubProjID+"/workflow", `{"workflow_id":null}`)
	assertStatusError(t, r, b, 403, "forbidden", "")

	// Member-lead Chief CAN switch memberProj workflow -> 200.
	r, b = f.bearer(t, memberChief.RunToken, http.MethodPut, "/api/projects/"+memberProjID+"/workflow", fmt.Sprintf(`{"workflow_id":%q}`, customWorkflowID))
	memberSwitched := projectFields(t, r, b, 200)
	issueField(t, memberSwitched, "workflow_id", jsonString(customWorkflowID))

	// Member Chief CANNOT inspect or modify invisible private project resources or workflow -> 404.
	for _, tc := range []struct{ method, path, payload string }{
		{http.MethodPatch, "/api/projects/" + privProjID + "/resources/" + privResID, `{"label":"hijack"}`},
		{http.MethodDelete, "/api/projects/" + privProjID + "/resources/" + privResID, ""},
		{http.MethodGet, "/api/projects/" + privProjID + "/workflow-preview?workflow_id=" + customWorkflowID, ""},
		{http.MethodPut, "/api/projects/" + privProjID + "/workflow", fmt.Sprintf(`{"workflow_id":%q}`, customWorkflowID)},
	} {
		r, b = f.bearer(t, memberChief.RunToken, tc.method, tc.path, tc.payload)
		assertStatusError(t, r, b, 404, "not_found", "")
	}
	finishRun(memberChief.Run.ID)
}
