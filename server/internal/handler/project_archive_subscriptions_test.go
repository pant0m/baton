package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"baton/server/internal/service"
	"baton/server/pkg/protocol"
)

func TestProjectArchiveRestorePermissionsAutopilotsAndIssueGuards(t *testing.T) {
	t.Parallel()
	f := runAuthFixture{issueFixture: newIssueFixture(t)}
	admin, adminID := f.member(t, f.ws, "archive-admin@example.com", "admin")
	lead, leadID := f.member(t, f.ws, "archive-lead@example.com", "member")
	creator, creatorID := f.member(t, f.ws, "archive-creator@example.com", "member")
	regular, regularID := f.member(t, f.ws, "archive-member@example.com", "member")
	ownerID := f.userID(t)

	// Workspace project created by creator, with lead as project lead.
	resp, body := creator.request(t, http.MethodPost, "", fmt.Sprintf(`{"name":"Roadmap","lead":{"type":"member","id":%q}}`, leadID))
	projID := fieldID(t, projectFields(t, resp, body, http.StatusCreated)["id"])
	projPath := "/" + projID

	// Create an existing issue in the project and another outside it.
	existingIssuePath, _ := f.create(t, fmt.Sprintf(`{"title":"Existing issue","project_id":%q}`, projID))
	outsideIssuePath, _ := f.create(t, `{"title":"Outside issue"}`)
	outsideIssueID := strings.TrimPrefix(outsideIssuePath, "/")

	// Create 2 enabled autopilots scoped to this project, 1 disabled autopilot scoped to it, and 1 enabled autopilot on another project.
	otherPath, _ := f.createProject(t, `{"name":"Other"}`)
	otherID := strings.TrimPrefix(otherPath, "/")

	createAP := func(name string, enabled bool, projectID string) string {
		t.Helper()
		payload := fmt.Sprintf(`{"name":%q,"trigger_kind":"webhook","enabled":%v,"project_id":%q,"issue_title_template":"Auto"}`, name, enabled, projectID)
		r, b := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/autopilots", payload)
		return fieldID(t, projectFields(t, r, b, http.StatusCreated)["id"])
	}
	ap1 := createAP("AP One", true, projID)
	ap2 := createAP("AP Two", true, projID)
	apDisabled := createAP("AP Disabled", false, projID)
	apOther := createAP("AP Other", true, otherID)
	wantPaused := []string{ap1, ap2}
	slices.Sort(wantPaused)

	// Regular member cannot archive.
	resp, body = regular.request(t, http.MethodPost, projPath+"/archive", "")
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")

	// Lead archives the project -> pauses both enabled autopilots in the same transaction.
	f.server.Clock.Advance(time.Second)
	resp, body = lead.request(t, http.MethodPost, projPath+"/archive", "")
	var archived struct {
		ID                 string   `json:"id"`
		ArchivedAt         *string  `json:"archived_at"`
		ArchivedBy         *string  `json:"archived_by"`
		PausedAutopilotIDs []string `json:"paused_autopilot_ids"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &archived) != nil {
		t.Fatalf("archive = %d %s", resp.StatusCode, body)
	}
	if archived.ArchivedAt == nil || archived.ArchivedBy == nil || *archived.ArchivedBy != leadID.String() {
		t.Fatalf("archived metadata = %+v", archived)
	}
	if !slices.Equal(archived.PausedAutopilotIDs, wantPaused) {
		t.Fatalf("paused_autopilot_ids = %v, want %v", archived.PausedAutopilotIDs, wantPaused)
	}

	// Verify autopilot states: ap1 and ap2 paused; apDisabled still disabled; apOther still enabled.
	apEnabled := func(id string) bool {
		t.Helper()
		r, b := workspaceResourceRequest(t, f.client, f.server, f.ws, "", http.MethodGet, "/api/autopilots/"+id, "")
		var ap struct {
			Enabled bool `json:"enabled"`
		}
		if r.StatusCode != http.StatusOK || json.Unmarshal([]byte(b), &ap) != nil {
			t.Fatalf("get autopilot %s = %d %s", id, r.StatusCode, b)
		}
		return ap.Enabled
	}
	if apEnabled(ap1) || apEnabled(ap2) || apEnabled(apDisabled) || !apEnabled(apOther) {
		t.Fatalf("autopilot enabled states: ap1=%v ap2=%v disabled=%v other=%v",
			apEnabled(ap1), apEnabled(ap2), apEnabled(apDisabled), apEnabled(apOther))
	}

	// Idempotent archive returns 200 and empty paused_autopilot_ids.
	resp, body = admin.request(t, http.MethodPost, projPath+"/archive", "")
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &archived) != nil || len(archived.PausedAutopilotIDs) != 0 {
		t.Fatalf("idempotent archive = %d %s", resp.StatusCode, body)
	}

	// While archived, adding or moving issues into the project is refused with 409 project_archived.
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/issues",
		fmt.Sprintf(`{"title":"Blocked new","project_id":%q}`, projID))
	assertStatusError(t, resp, body, http.StatusConflict, "project_archived", "")

	// Sub-issue inheriting parent's archived project is also refused.
	existingIssueID := strings.TrimPrefix(existingIssuePath, "/")
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/issues",
		fmt.Sprintf(`{"title":"Blocked sub","parent_id":%q}`, existingIssueID))
	assertStatusError(t, resp, body, http.StatusConflict, "project_archived", "")

	// Moving an outside issue into the archived project is refused.
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPatch, "/api/issues/"+outsideIssueID,
		fmt.Sprintf(`{"project_id":%q}`, projID))
	assertStatusError(t, resp, body, http.StatusConflict, "project_archived", "")

	// Batch updating project_id into the archived project is refused.
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/issues/batch",
		fmt.Sprintf(`{"action":"update","issue_ids":[%q],"project_id":%q}`, outsideIssueID, projID))
	assertStatusError(t, resp, body, http.StatusConflict, "project_archived", "")

	// Creating an autopilot or resuming/moving one into the archived project is refused.
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/autopilots",
		fmt.Sprintf(`{"name":"Blocked AP","trigger_kind":"webhook","enabled":true,"project_id":%q,"issue_title_template":"Auto"}`, projID))
	assertStatusError(t, resp, body, http.StatusConflict, "project_archived", "")
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPatch, "/api/autopilots/"+ap1, `{"enabled":true}`)
	assertStatusError(t, resp, body, http.StatusConflict, "project_archived", "")
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPatch, "/api/autopilots/"+apOther, fmt.Sprintf(`{"project_id":%q}`, projID))
	assertStatusError(t, resp, body, http.StatusConflict, "project_archived", "")

	// Existing issue in archived project can still be edited normally and moved out.
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPatch, "/api/issues/"+existingIssueID,
		`{"title":"Edited while archived","status_key":"in_progress"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("edit existing issue in archived project = %d %s", resp.StatusCode, body)
	}

	// Regular member cannot restore.
	resp, body = regular.request(t, http.MethodPost, projPath+"/restore", "")
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")

	// Creator restores the project; autopilots stay paused.
	f.server.Clock.Advance(time.Second)
	resp, body = creator.request(t, http.MethodPost, projPath+"/restore", "")
	restoredFields := projectFields(t, resp, body, http.StatusOK)
	if string(restoredFields["archived_at"]) != "null" || string(restoredFields["archived_by"]) != "null" {
		t.Fatalf("restored fields = %s", body)
	}
	if apEnabled(ap1) || apEnabled(ap2) {
		t.Fatal("restore unexpectedly resumed paused autopilots")
	}

	// After restore, adding an issue succeeds again.
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/issues",
		fmt.Sprintf(`{"title":"After restore","project_id":%q}`, projID))
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create issue after restore = %d %s", resp.StatusCode, body)
	}

	// Project activities include project_restored and project_archived with issue_id: null.
	resp, body = f.projectFixture.request(t, http.MethodGet, projPath+"/activities", "")
	var actEnv struct {
		Activities []struct {
			IssueID *string         `json:"issue_id"`
			Action  string          `json:"action"`
			Details json.RawMessage `json:"details"`
			Actor   struct {
				Type string `json:"type"`
				ID   string `json:"id"`
			} `json:"actor"`
		} `json:"activities"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &actEnv) != nil {
		t.Fatalf("project activities = %d %s", resp.StatusCode, body)
	}
	var sawArchived, sawRestored bool
	for _, act := range actEnv.Activities {
		if act.Action == service.ProjectActivityArchived {
			sawArchived = true
			if act.IssueID != nil || act.Actor.ID != leadID.String() {
				t.Errorf("archived activity = %+v", act)
			}
		}
		if act.Action == service.ProjectActivityRestored {
			sawRestored = true
			if act.IssueID != nil || act.Actor.ID != creatorID.String() {
				t.Errorf("restored activity = %+v", act)
			}
		}
	}
	if !sawArchived || !sawRestored {
		t.Fatalf("missing archive/restore activities: %+v", actEnv.Activities)
	}

	// Private project visibility + role rules: admin not in private project gets 404; regular project member gets 403; project lead member gets 200.
	resp, body = creator.request(t, http.MethodPost, "", `{"name":"Secret","visibility":"private"}`)
	privID := fieldID(t, projectFields(t, resp, body, http.StatusCreated)["id"])
	resp, body = creator.request(t, http.MethodPost, "/"+privID+"/members", fmt.Sprintf(`{"user_id":%q,"role":"member"}`, regularID))
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("add private member = %d %s", resp.StatusCode, body)
	}
	resp, body = admin.request(t, http.MethodPost, "/"+privID+"/archive", "")
	assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")
	resp, body = regular.request(t, http.MethodPost, "/"+privID+"/archive", "")
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	// Promote regular to project member lead -> can archive; owner can restore.
	resp, body = creator.request(t, http.MethodPost, "/"+privID+"/members", fmt.Sprintf(`{"user_id":%q,"role":"lead"}`, regularID))
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("promote private member = %d %s", resp.StatusCode, body)
	}
	resp, body = regular.request(t, http.MethodPost, "/"+privID+"/archive", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("private project lead archive = %d %s", resp.StatusCode, body)
	}
	resp, body = f.projectFixture.request(t, http.MethodPost, "/"+privID+"/restore", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("owner restore private project = %d %s", resp.StatusCode, body)
	}

	// Chief of Staff permissions follow originator; non-chief agent is forbidden.
	f.pat = createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	rt := registerTestDaemon(t, f.projectFixture, f.pat, testDaemonRegistration())
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, "", http.MethodGet, "/api/agents", "")
	var agentsEnv struct {
		Agents []service.AgentResponse `json:"agents"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &agentsEnv) != nil || len(agentsEnv.Agents) == 0 {
		t.Fatalf("list agents = %d %s", resp.StatusCode, body)
	}
	chiefID := agentsEnv.Agents[0].ID.String()
	workerID := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Worker","runtime_id":%q}`, rt.ID))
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
	_ = adminID
	// Regular member's Chief of Staff cannot archive Roadmap.
	memberChief := claimChat(regular, chiefID, "archive roadmap")
	resp, body = f.bearer(t, memberChief.RunToken, http.MethodPost, "/api/projects"+projPath+"/archive", "")
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	finishRun(memberChief.Run.ID.String())
	// Non-chief worker run cannot archive even when triggered by owner.
	workerRun := claimChat(f.projectFixture, workerID, "archive roadmap")
	resp, body = f.bearer(t, workerRun.RunToken, http.MethodPost, "/api/projects"+projPath+"/archive", "")
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	finishRun(workerRun.Run.ID.String())
	// Owner's Chief of Staff CAN archive, sets archived_by = ownerID, and cannot create issues into it while archived.
	ownerChief := claimChat(f.projectFixture, chiefID, "archive roadmap")
	resp, body = f.bearer(t, ownerChief.RunToken, http.MethodPost, "/api/projects"+projPath+"/archive", "")
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &archived) != nil || archived.ArchivedBy == nil || *archived.ArchivedBy != ownerID.String() {
		t.Fatalf("owner chief archive = %d %s", resp.StatusCode, body)
	}
	resp, body = f.bearer(t, ownerChief.RunToken, http.MethodPost, "/api/issues", fmt.Sprintf(`{"title":"Chief issue","project_id":%q}`, projID))
	assertStatusError(t, resp, body, http.StatusConflict, "project_archived", "")
	// Delegating issue creation into an archived project is also refused.
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/issues/delegate",
		fmt.Sprintf(`{"agent_id":%q,"project_id":%q,"prompt":"create task"}`, workerID, projID))
	assertStatusError(t, resp, body, http.StatusConflict, "project_archived", "")
	// Chief of Staff cannot subscribe to a project (members only).
	resp, body = f.bearer(t, ownerChief.RunToken, http.MethodPut, "/api/projects"+projPath+"/subscription", "")
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("chief subscribe = %d %s, want 403", resp.StatusCode, body)
	}
	resp, body = f.bearer(t, ownerChief.RunToken, http.MethodPost, "/api/projects"+projPath+"/restore", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("owner chief restore = %d %s", resp.StatusCode, body)
	}
	finishRun(ownerChief.Run.ID.String())
}

func TestProjectSubscriptionsInboxFanoutDedupAndCleanup(t *testing.T) {
	t.Parallel()
	f := runAuthFixture{issueFixture: newIssueFixture(t)}
	alice, aliceID := f.member(t, f.ws, "sub-alice@example.com", "member")
	bob, bobID := f.member(t, f.ws, "sub-bob@example.com", "member")
	outsider, _ := f.member(t, f.ws, "sub-outsider@example.com", "member")

	// Create workspace project.
	projPath, _ := f.createProject(t, `{"name":"Platform"}`)
	projID := strings.TrimPrefix(projPath, "/")

	getSub := func(u projectFixture, path string) service.ProjectSubscription {
		t.Helper()
		r, b := u.request(t, http.MethodGet, path+"/subscription", "")
		var sub service.ProjectSubscription
		if r.StatusCode != http.StatusOK || json.Unmarshal([]byte(b), &sub) != nil {
			t.Fatalf("get subscription = %d %s", r.StatusCode, b)
		}
		return sub
	}
	listInbox := func(u projectFixture) []service.InboxItemView {
		t.Helper()
		r, b := workspaceResourceRequest(t, u.client, u.server, u.ws, "", http.MethodGet, "/api/inbox?tab=inbox", "")
		var res service.InboxListResult
		if r.StatusCode != http.StatusOK || json.Unmarshal([]byte(b), &res) != nil {
			t.Fatalf("list inbox = %d %s", r.StatusCode, b)
		}
		return res.Items
	}

	// Initially unsubscribed, count 0.
	if got := getSub(alice, projPath); got.Subscribed || got.SubscriberCount != 0 {
		t.Fatalf("initial sub = %+v", got)
	}
	// Alice and Bob subscribe.
	for _, u := range []projectFixture{alice, bob} {
		r, b := u.request(t, http.MethodPut, projPath+"/subscription", "")
		if r.StatusCode != http.StatusOK {
			t.Fatalf("subscribe = %d %s", r.StatusCode, b)
		}
	}
	if got := getSub(alice, projPath); !got.Subscribed || got.SubscriberCount != 2 {
		t.Fatalf("after 2 subs = %+v", got)
	}

	// 1. Owner creates a new issue assigned to Bob -> Alice gets project_issue_added, Bob gets issue_assigned ONLY (no duplicate), Owner gets nothing.
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/issues",
		fmt.Sprintf(`{"title":"Ship v2","project_id":%q,"assignee":{"type":"member","id":%q}}`, projID, bobID))
	issueID := fieldID(t, projectFields(t, resp, body, http.StatusCreated)["id"])

	aliceInbox := listInbox(alice)
	if inboxNotificationCount(aliceInbox) != 1 || aliceInbox[0].Kind != service.ProjectInboxIssueAdded {
		t.Fatalf("alice inbox after create = %+v", aliceInbox)
	}
	bobInbox := listInbox(bob)
	if inboxNotificationCount(bobInbox) != 1 || bobInbox[0].Kind != "issue_assigned" {
		t.Fatalf("bob inbox after create (must not duplicate) = %+v", bobInbox)
	}
	if ownerInbox := listInbox(f.projectFixture); inboxNotificationCount(ownerInbox) != 0 {
		t.Fatalf("actor inbox should be empty, got %+v", ownerInbox)
	}

	// 2. Alice updates issue status -> Bob gets project_issue_status_changed; Alice (actor) does not.
	f.server.Clock.Advance(time.Second)
	resp, body = workspaceResourceRequest(t, alice.client, alice.server, alice.ws, alice.csrf, http.MethodPatch, "/api/issues/"+issueID,
		`{"status_key":"in_progress"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status update = %d %s", resp.StatusCode, body)
	}
	if inboxNotificationCount(listInbox(alice)) != 1 {
		t.Fatalf("alice got notified for own status change: %+v", listInbox(alice))
	}
	bobInbox = listInbox(bob)
	if inboxNotificationCount(bobInbox) != 2 || bobInbox[0].Kind != service.ProjectInboxIssueStatusChanged {
		t.Fatalf("bob inbox after status change = %+v", bobInbox)
	}

	// 3. Owner changes issue assignee to Alice -> Alice gets issue_assigned only (no duplicate); Bob gets project_issue_assignee_changed.
	f.server.Clock.Advance(time.Second)
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPatch, "/api/issues/"+issueID,
		fmt.Sprintf(`{"assignee":{"type":"member","id":%q}}`, aliceID))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("assignee update = %d %s", resp.StatusCode, body)
	}
	aliceInbox = listInbox(alice)
	if inboxNotificationCount(aliceInbox) != 2 || aliceInbox[0].Kind != "issue_assigned" {
		t.Fatalf("alice inbox after assign (must not duplicate) = %+v", aliceInbox)
	}
	bobInbox = listInbox(bob)
	if inboxNotificationCount(bobInbox) != 3 || bobInbox[0].Kind != service.ProjectInboxIssueAssigneeChanged {
		t.Fatalf("bob inbox after assignee change = %+v", bobInbox)
	}

	// 4. Owner changes project status, archives, and restores -> Alice and Bob each get 3 project-level inbox items (issue_id == nil).
	f.server.Clock.Advance(time.Second)
	resp, body = f.projectFixture.request(t, http.MethodPatch, projPath, `{"status":"in_progress"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("project status update = %d %s", resp.StatusCode, body)
	}
	f.server.Clock.Advance(time.Second)
	resp, body = f.projectFixture.request(t, http.MethodPost, projPath+"/archive", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("project archive = %d %s", resp.StatusCode, body)
	}
	f.server.Clock.Advance(time.Second)
	resp, body = f.projectFixture.request(t, http.MethodPost, projPath+"/restore", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("project restore = %d %s", resp.StatusCode, body)
	}
	aliceInbox = listInbox(alice)
	if inboxNotificationCount(aliceInbox) != 5 {
		t.Fatalf("alice inbox count = %d, want 5: %+v", inboxNotificationCount(aliceInbox), aliceInbox)
	}
	gotKinds := []string{aliceInbox[0].Kind, aliceInbox[1].Kind, aliceInbox[2].Kind}
	wantKinds := []string{service.ProjectInboxRestored, service.ProjectInboxArchived, service.ProjectInboxStatusChanged}
	if !slices.Equal(gotKinds, wantKinds) {
		t.Fatalf("project inbox kinds = %v, want %v", gotKinds, wantKinds)
	}
	if aliceInbox[0].IssueID != nil {
		t.Fatalf("project-level inbox item should have nil issue_id, got %v", *aliceInbox[0].IssueID)
	}

	// 5. Private project: outsider gets 404 on subscription endpoints; switching Platform to private hides project inbox items from Bob & drops count.
	resp, body = f.projectFixture.request(t, http.MethodPatch, projPath, `{"visibility":"private"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("make private = %d %s", resp.StatusCode, body)
	}
	resp, body = outsider.request(t, http.MethodGet, projPath+"/subscription", "")
	assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")
	resp, body = outsider.request(t, http.MethodPut, projPath+"/subscription", "")
	assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")
	// Neither Alice nor Bob is a project member yet, so visible subscriber_count is 0 and Bob's project-level inbox items are hidden.
	if got := getSub(f.projectFixture, projPath); got.SubscriberCount != 0 {
		t.Fatalf("visible subscriber_count after making private = %d, want 0", got.SubscriberCount)
	}
	if bobAfterPrivate := listInbox(bob); inboxNotificationCount(bobAfterPrivate) != 0 {
		t.Fatalf("bob should not see private project inbox items, got %+v", bobAfterPrivate)
	}
	// Switch back to workspace visibility -> both visible again.
	resp, body = f.projectFixture.request(t, http.MethodPatch, projPath, `{"visibility":"workspace"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("make workspace = %d %s", resp.StatusCode, body)
	}
	if got := getSub(alice, projPath); got.SubscriberCount != 2 {
		t.Fatalf("subscriber_count back to workspace = %d, want 2", got.SubscriberCount)
	}

	// 6. Unsubscribe works.
	resp, body = alice.request(t, http.MethodDelete, projPath+"/subscription", "")
	var unsub service.ProjectSubscription
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &unsub) != nil || unsub.Subscribed || unsub.SubscriberCount != 1 {
		t.Fatalf("unsubscribe = %d %s", resp.StatusCode, body)
	}

	// 7. Removing Bob from the workspace deletes Bob's project_subscribers row in the same transaction.
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodDelete, "/api/members/"+bobID.String(), "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("remove member = %d %s", resp.StatusCode, body)
	}
	var remaining int
	if err := f.server.Pool.QueryRow(t.Context(), "SELECT count(*) FROM project_subscribers WHERE workspace_id = $1 AND user_id = $2", f.ws, bobID).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("bob project_subscribers after removal = %d, err = %v", remaining, err)
	}

	// 8. Deleting the project cleans up project_subscribers and project_activities in the same transaction.
	resp, body = alice.request(t, http.MethodPut, projPath+"/subscription", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("re-subscribe alice = %d %s", resp.StatusCode, body)
	}
	resp, body = f.projectFixture.request(t, http.MethodDelete, projPath, "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete project = %d %s", resp.StatusCode, body)
	}
	if err := f.server.Pool.QueryRow(t.Context(), `SELECT
		(SELECT count(*) FROM project_subscribers WHERE workspace_id = $1 AND project_id = $2) +
		(SELECT count(*) FROM project_activities WHERE workspace_id = $1 AND project_id = $2)`, f.ws, projID).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("leftover project rows after delete = %d, err = %v", remaining, err)
	}
}

func (f projectFixture) createProject(t *testing.T, input string) (string, map[string]json.RawMessage) {
	t.Helper()
	return f.create(t, input)
}

// inboxNotificationCount counts the notifications behind inbox rows, which group by issue.
func inboxNotificationCount(rows []service.InboxItemView) int {
	total := 0
	for _, row := range rows {
		total += int(max(row.ItemsCount, 1))
	}
	return total
}
