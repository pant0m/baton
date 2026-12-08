package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"baton/server/internal/config"
	"baton/server/internal/service"
	"baton/server/internal/testutil"
	"baton/server/pkg/agent"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

func TestTeamModeInviteHTTP(t *testing.T) {
	t.Parallel()
	type emailMessage struct {
		To   []string `json:"to"`
		Text string   `json:"text"`
	}
	messages := make(chan emailMessage, 2)
	resend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg emailMessage
		if r.URL.Path != "/emails" || json.NewDecoder(r.Body).Decode(&msg) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if slices.Contains(msg.To, "delivery-failure@example.com") {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		select {
		case messages <- msg:
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	t.Cleanup(resend.Close)
	server := testutil.NewServer(t, testutil.WithConfig(func(cfg *config.Config) {
		cfg.AllowSignup = false
		cfg.AllowedEmails = []string{"alice@x.com"}
		cfg.ResendAPIKey, cfg.ResendAPIURL = "test-key", resend.URL
	}))
	client, csrf := loginClient(t, server)
	f := projectFixture{server, client, csrf, createStatusWorkspace(t, server, client, csrf)}

	path := "/api/workspace/invites"
	for _, tc := range []struct{ body, field string }{
		{`{"role":"owner"}`, "role"},
		{`{"role":"member","email":"bad"}`, "email"},
		{`{"role":"member","expires_in_days":0}`, "expires_in_days"},
		{`{"role":"member","expires_in_days":31}`, "expires_in_days"},
	} {
		resp, body := collaborationRequest(t, f, "POST", path, tc.body)
		assertStatusError(t, resp, body, 400, "validation", tc.field)
	}
	created := collaborationFields(t, f, "POST", path, `{"role":"member","email":"Invited@Example.com"}`, 201)
	issueField(t, created, "email_sent", "true")
	inviteURL := teamModeString(t, created["invite_url"])
	invite := nestedFields(t, created["invite"])
	token := strings.TrimPrefix(inviteURL, realtimeOrigin+"/invite/")
	if !strings.HasPrefix(token, "bati_") || len(token) != len("bati_")+40 {
		t.Fatal("invite URL uses unexpected origin or token format")
	}
	issueField(t, invite, "token_prefix", jsonString(token[:12]))
	if _, ok := invite["token_hash"]; ok {
		t.Fatal("invite response exposes the stored hash")
	}
	select {
	case msg := <-messages:
		if !slices.Equal(msg.To, []string{"invited@example.com"}) || !strings.Contains(msg.Text, inviteURL) {
			t.Fatal("invite mail did not include the expected recipient and link")
		}
	default:
		t.Fatal("no invite mail delivered")
	}

	public := "/api/invites/" + token
	resp, body := authRequest(t, http.DefaultClient, server, "GET", public, "", "")
	issueField(t, nestedFields(t, projectFields(t, resp, body, 200)["invite"]), "status", `"pending"`)
	resp, body = authRequest(t, client, server, "POST", public+"/accept", "", csrf)
	assertStatusError(t, resp, body, 403, "forbidden", "")
	invitee, inviteeCSRF := loginClientForEmail(t, server, "invited@example.com")
	resp, body = authRequest(t, invitee, server, "POST", public+"/accept", "", "")
	assertStatusError(t, resp, body, 403, "csrf", "")
	resp, body = authRequest(t, invitee, server, "POST", public+"/accept", "", inviteeCSRF)
	workspace := nestedFields(t, projectFields(t, resp, body, 200)["workspace"])
	issueField(t, workspace, "id", jsonString(f.ws.String()))
	issueField(t, workspace, "role", `"member"`)
	resp, body = authRequest(t, http.DefaultClient, server, "GET", public, "", "")
	issueField(t, nestedFields(t, projectFields(t, resp, body, 200)["invite"]), "status", `"accepted"`)
	peer := projectFixture{server, invitee, inviteeCSRF, f.ws}
	resp, body = collaborationRequest(t, peer, "GET", path, "")
	assertStatusError(t, resp, body, 403, "forbidden", "")

	f.server.Clock.Advance(time.Microsecond)
	link := collaborationFields(t, f, "POST", path, `{"role":"admin","expires_in_days":1}`, 201)
	issueField(t, link, "email_sent", "false")
	linkID := fieldID(t, nestedFields(t, link["invite"])["id"])
	linkToken := strings.TrimPrefix(teamModeString(t, link["invite_url"]), realtimeOrigin+"/invite/")
	listed := collaborationFields(t, f, "GET", path, "", 200)
	rows := attachmentRows(t, listed["invites"])
	if len(rows) != 2 {
		t.Fatalf("invite count = %d", len(rows))
	}
	issueField(t, rows[0], "id", jsonString(linkID))
	issueField(t, rows[1], "id", string(invite["id"]))
	resp, body = collaborationRequest(t, f, "DELETE", path+"/"+linkID, "")
	if resp.StatusCode != http.StatusNoContent || body != "" {
		t.Fatalf("revoke = %d %s", resp.StatusCode, body)
	}
	resp, body = authRequest(t, http.DefaultClient, server, "GET", "/api/invites/"+linkToken, "", "")
	issueField(t, nestedFields(t, projectFields(t, resp, body, 200)["invite"]), "status", `"revoked"`)
	resp, body = authRequest(t, invitee, server, "POST", "/api/invites/"+linkToken+"/accept", "", inviteeCSRF)
	assertStatusError(t, resp, body, 409, "invite_unavailable", "")
	resp, body = authRequest(t, http.DefaultClient, server, "GET", "/api/invites/bati_invalid", "", "")
	assertStatusError(t, resp, body, 404, "not_found", "")
	failedDelivery := collaborationFields(t, f, "POST", path, `{"role":"member","email":"delivery-failure@example.com"}`, 201)
	issueField(t, failedDelivery, "email_sent", "false")
	failedToken := strings.TrimPrefix(teamModeString(t, failedDelivery["invite_url"]), realtimeOrigin+"/invite/")
	resp, body = authRequest(t, http.DefaultClient, server, "GET", "/api/invites/"+failedToken, "", "")
	issueField(t, nestedFields(t, projectFields(t, resp, body, 200)["invite"]), "status", `"pending"`)
}

func TestTeamModeMemberRemovalDisconnectsOnlyAffectedWorkspace(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	owner, err := db.New(f.server.Pool).GetUserByEmail(t.Context(), "alice@x.com")
	if err != nil {
		t.Fatal(err)
	}
	peer, peerID := f.member(t, f.ws, "remove-member@example.com", "member")
	otherOwner, otherPeer := f, peer
	otherOwner.ws = f.otherWorkspace(t)
	otherPeer.ws = otherOwner.ws
	testutil.AddWorkspaceMember(t, f.server.Pool, otherPeer.ws, peerID, "member")

	ownerPath, peerPath := "/api/members/"+owner.ID.String(), "/api/members/"+peerID.String()
	resp, body := collaborationRequest(t, f, "PATCH", ownerPath, `{"role":"member"}`)
	assertStatusError(t, resp, body, 409, "last_owner", "")
	resp, body = collaborationRequest(t, f, "DELETE", ownerPath, "")
	assertStatusError(t, resp, body, 409, "last_owner", "")
	ownerWS := openRealtime(t, f)
	updated := collaborationFields(t, f, "PATCH", peerPath, `{"role":"admin"}`, 200)
	row := nestedFields(t, updated["member"])
	issueField(t, row, "role", `"admin"`)
	issueField(t, row, "email", `"remove-member@example.com"`)
	var createdAt time.Time
	if json.Unmarshal(row["created_at"], &createdAt) != nil || createdAt.IsZero() {
		t.Fatalf("member created_at = %s", row["created_at"])
	}
	expectRealtime(t, ownerWS, f.ws, service.EventMemberChanged)
	resp, body = collaborationRequest(t, peer, "PATCH", ownerPath, `{"role":"member"}`)
	assertStatusError(t, resp, body, 403, "forbidden", "")

	pat := createAccessToken(t, peer.server, peer.client, peer.csrf, tokenPayload).Token
	rt := registerTestDaemon(t, peer, pat, testDaemonRegistration())
	otherRT := registerTestDaemon(t, otherPeer, pat, testDaemonRegistration())
	expectRealtime(t, ownerWS, f.ws, service.EventRuntimeChanged, service.EventAgentChanged)
	peerWS, otherWS := openRealtime(t, peer), openRealtime(t, otherPeer)
	peerDaemon, otherDaemon := openDaemon(t, peer, pat, rt), openDaemon(t, otherPeer, pat, otherRT)

	resp, body = collaborationRequest(t, f, "DELETE", peerPath, "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("remove workspace member = %d %s", resp.StatusCode, body)
	}
	expectRealtime(t, ownerWS, f.ws, service.EventMemberChanged)
	realtimeClose(t, peerWS, 4401)
	expectDaemonClosed(t, peerDaemon)
	resp, body = collaborationRequest(t, peer, "GET", "/api/members", "")
	assertStatusError(t, resp, body, 403, "forbidden", "")

	collaborationFields(t, otherOwner, "PATCH", "/api/workspace", `{"name":"Other workspace renamed"}`, 200)
	expectRealtime(t, otherWS, otherPeer.ws, service.EventWorkspaceChanged)
	sendDaemonMessage(t, otherDaemon, protocol.TypeHeartbeat, "", protocol.HeartbeatPayload{RuntimeID: otherRT.ID, Generation: otherRT.Generation})
	readDaemonMessage(t, otherDaemon, protocol.TypeHeartbeatAck)

	resp, body = collaborationRequest(t, otherPeer, "DELETE", peerPath, "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("workspace self-leave = %d %s", resp.StatusCode, body)
	}
	realtimeClose(t, otherWS, 4401)
	expectDaemonClosed(t, otherDaemon)
}

func TestTeamModeSharedChatHTTP(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	peer, _ := f.member(t, f.ws, "shared-peer@example.com", "member")
	admin, _ := f.member(t, f.ws, "shared-admin@example.com", "admin")
	pat := createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	rt := registerTestDaemon(t, f, pat, testDaemonRegistration())
	agentID := createAgent(t, f, fmt.Sprintf(`{"name":"Workspace chat agent","runtime_id":%q}`, rt.ID))
	ownerWS, peerWS := openRealtime(t, f), openRealtime(t, peer)
	private := collaborationFields(t, f, "POST", "/api/chats", fmt.Sprintf(`{"agent_id":%q,"title":"Private"}`, agentID), 201)
	privateID := fieldID(t, nestedFields(t, private["chat"])["id"])
	expectRealtime(t, ownerWS, f.ws, service.EventChatChanged)
	resp, body := collaborationRequest(t, peer, "GET", "/api/chats/"+privateID, "")
	assertStatusError(t, resp, body, 404, "not_found", "")

	created := collaborationFields(t, f, "POST", "/api/chats", fmt.Sprintf(`{"agent_id":%q,"visibility":"workspace"}`, agentID), 201)
	chat := nestedFields(t, created["chat"])
	chatID := fieldID(t, chat["id"])
	path := "/api/chats/" + chatID
	for _, member := range []projectFixture{f, peer} {
		list := collaborationFields(t, member, "GET", "/api/chats?visibility=workspace", "", 200)
		rows := attachmentRows(t, list["chats"])
		if len(rows) != 1 {
			t.Fatalf("workspace chat count = %d", len(rows))
		}
		issueField(t, rows[0], "id", jsonString(chatID))
	}
	expectPayload(t, ownerWS, f.ws, service.EventChatChanged, fmt.Sprintf(`{"id":%q}`, chatID))
	expectPayload(t, peerWS, f.ws, service.EventChatChanged, fmt.Sprintf(`{"id":%q}`, chatID))
	issueField(t, collaborationFields(t, peer, "GET", "/api/chats?visibility=private", "", 200), "chats", "[]")
	resp, body = collaborationRequest(t, peer, "GET", "/api/chats?visibility=invalid", "")
	assertStatusError(t, resp, body, 400, "validation", "visibility")
	for _, test := range []struct{ method, path, payload string }{
		{"PATCH", path, `{"title":"No"}`},
		{"PATCH", path, `{"visibility":"private"}`},
		{"POST", path + "/archive", ""},
		{"DELETE", path, ""},
	} {
		resp, body := collaborationRequest(t, peer, test.method, test.path, test.payload)
		assertStatusError(t, resp, body, 403, "forbidden", "")
	}
	updated := collaborationFields(t, peer, "PATCH", path, `{"auto_mode":true}`, 200)
	issueField(t, nestedFields(t, updated["chat"]), "auto_mode", "true")
	detail := collaborationFields(t, peer, "GET", path, "", 200)
	issueField(t, nestedFields(t, detail["chat"]), "auto_mode", "true")
	expectRealtime(t, ownerWS, f.ws, service.EventChatChanged)
	expectRealtime(t, peerWS, f.ws, service.EventChatChanged)
	message := collaborationFields(t, peer, "POST", path+"/messages", `{"body":"A teammate's work item"}`, 201)
	messageID := fieldID(t, nestedFields(t, message["message"])["id"])
	runID := fieldID(t, nestedFields(t, message["run"])["id"])
	expectRealtime(t, ownerWS, f.ws, service.EventChatChanged, service.EventChatMessageChanged, service.EventRunChanged)
	expectRealtime(t, peerWS, f.ws, service.EventChatChanged, service.EventChatMessageChanged, service.EventRunChanged)
	collaborationFields(t, peer, "POST", path+"/messages/"+messageID+"/issue", `{"title":"Published shared work"}`, 200)
	expectRealtime(t, ownerWS, f.ws, service.EventIssueCreated, service.EventActivityCreated, service.EventChatMessageChanged)
	expectRealtime(t, peerWS, f.ws, service.EventIssueCreated, service.EventActivityCreated, service.EventChatMessageChanged)
	collaborationFields(t, peer, "POST", path+"/runs/"+runID+"/stop", "", 200)
	collaborationFields(t, admin, "POST", path+"/archive", "", 200)
	collaborationFields(t, admin, "POST", path+"/restore", "", 200)
	expectRealtime(t, peerWS, f.ws, service.EventRunChanged, service.EventChatChanged, service.EventChatChanged, service.EventChatChanged)
	collaborationFields(t, admin, "PATCH", path, `{"title":"Shared topic","visibility":"private"}`, 200)
	expectPayload(t, peerWS, f.ws, service.EventChatDeleted, fmt.Sprintf(`{"id":%q}`, chatID))
	resp, body = collaborationRequest(t, peer, "GET", path, "")
	assertStatusError(t, resp, body, 404, "not_found", "")
	collaborationFields(t, f, "GET", path, "", 200)
}

func TestTeamModeSetupTokenHTTP(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	pat := createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	registerTestDaemon(t, f, pat, testDaemonRegistration())
	fixture := runAuthFixture{issueFixture: issueFixture{projectFixture: f}}
	createPath := "/api/daemon/setup-tokens"
	resp, body := fixture.bearer(t, pat, "POST", createPath, "", f.ws.String())
	assertStatusError(t, resp, body, 403, "session_required", "")

	created := collaborationFields(t, f, "POST", createPath, "", 201)
	plain := teamModeString(t, created["token"])
	prompt := teamModeString(t, created["prompt"])
	contextPath := "/api/daemon/setup/context"
	exchangePath := "/api/daemon/setup/exchange"
	if !strings.HasPrefix(plain, service.DaemonSetupTokenPrefix) || len(plain) != len(service.DaemonSetupTokenPrefix)+40 ||
		!strings.Contains(prompt, "BATON_SETUP_TOKEN="+plain+" baton setup --setup-token --all-workspaces") ||
		!strings.Contains(prompt, f.server.URL+contextPath) || !strings.Contains(prompt, f.server.URL+"/api/cli/install.sh") {
		t.Fatal("setup token or prompt format is incorrect")
	}
	var expiry time.Time
	if err := json.Unmarshal(created["expires_at"], &expiry); err != nil || !expiry.Equal(f.server.Clock.Now().Add(30*time.Minute)) {
		t.Fatalf("setup token expiry = %v, %v", expiry, err)
	}
	issueField(t, created, "context_url", jsonString(f.server.URL+contextPath))
	issueField(t, created, "install_script_url", jsonString(f.server.URL+"/api/cli/install.sh"))

	for _, path := range []string{"/api/me", "/api/members", "/api/cli/install.sh"} {
		resp, body := fixture.bearer(t, plain, "GET", path, "", f.ws.String())
		assertStatusError(t, resp, body, 401, "unauthorized", "")
	}
	resp, body = bearerRequest(t, f.server, "GET", contextPath, pat, "")
	assertStatusError(t, resp, body, 401, "unauthorized", "")
	resp, body = bearerRequest(t, f.server, "GET", contextPath, plain, "")
	var details protocol.SetupContextResponse
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &details) != nil ||
		details.WorkspaceID != f.ws || details.OnlineRuntimeCount != 1 || !details.ExpiresAt.Equal(expiry) ||
		details.ServerURL != f.server.URL || details.AppURL != realtimeOrigin || !slices.Equal(details.SupportedCLIs, agent.EngineKinds()) {
		t.Fatalf("setup context = %d %s", resp.StatusCode, body)
	}
	resp, body = bearerRequest(t, f.server, "POST", exchangePath, plain, `{"machine_name":"Workstation","future_field":true}`)
	var exchanged protocol.SetupExchangeResponse
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &exchanged) != nil ||
		exchanged.WorkspaceID != f.ws || exchanged.Token == plain || exchanged.ExpiresAt == nil ||
		!exchanged.ExpiresAt.Equal(f.server.Clock.Now().Add(90*24*time.Hour)) {
		t.Fatalf("exchange returned invalid status or credential metadata: %d", resp.StatusCode)
	}
	resp, body = bearerRequest(t, f.server, "GET", "/api/me", exchanged.Token, "")
	projectFields(t, resp, body, 200)
	resp, body = bearerRequest(t, f.server, "POST", exchangePath, plain, `{}`)
	assertStatusError(t, resp, body, 401, "unauthorized", "")
	resp, body = bearerRequest(t, f.server, "GET", contextPath, plain, "")
	assertStatusError(t, resp, body, 401, "unauthorized", "")

	expiring := teamModeString(t, collaborationFields(t, f, "POST", createPath, "", 201)["token"])
	f.server.Clock.Advance(30 * time.Minute)
	resp, body = bearerRequest(t, f.server, "GET", contextPath, expiring, "")
	assertStatusError(t, resp, body, 401, "unauthorized", "")
}

func TestTeamModeChiefCanReadProjectResources(t *testing.T) {
	t.Parallel()
	f := runAuthFixture{issueFixture: newIssueFixture(t)}
	f.pat = createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	rt := registerTestDaemon(t, f.projectFixture, f.pat, testDaemonRegistration())
	project, _ := f.projectFixture.create(t, `{"name":"Project with resources"}`)
	resources := "/api/projects" + project + "/resources"
	collaborationFields(t, f.projectFixture, "POST", resources, `{"kind":"repository","ref":{"url":"https://github.com/example/repository"}}`, 201)
	agents := collaborationFields(t, f.projectFixture, "GET", "/api/agents", "", 200)
	chief := fieldID(t, attachmentRows(t, agents["agents"])[0]["id"])
	ordinary := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Ordinary agent","runtime_id":%q}`, rt.ID))
	for _, tc := range []struct {
		agentID string
		allowed bool
	}{{chief, true}, {ordinary, false}} {
		created := collaborationFields(t, f.projectFixture, "POST", "/api/chats", fmt.Sprintf(`{"agent_id":%q}`, tc.agentID), 201)
		chatID := fieldID(t, nestedFields(t, created["chat"])["id"])
		collaborationFields(t, f.projectFixture, "POST", "/api/chats/"+chatID+"/messages", `{"body":"List project resources"}`, 201)
		resp, body := daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/claim", protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation})
		var bundle protocol.RunExecutionBundle
		if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &bundle) != nil || bundle.RunToken == "" || bundle.Agent.IsChiefOfStaff != tc.allowed {
			t.Fatalf("unexpected project-resource test claim: %d", resp.StatusCode)
		}
		resp, body = f.bearer(t, bundle.RunToken, "GET", resources, "")
		if tc.allowed {
			fields := projectFields(t, resp, body, 200)
			if len(attachmentRows(t, fields["resources"])) != 1 {
				t.Fatalf("project resources = %s", fields["resources"])
			}
		} else {
			assertStatusError(t, resp, body, 403, "forbidden", "")
		}
		resp, body = daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/"+bundle.Run.ID.String()+"/finish", protocol.FinishRunRequest{
			RuntimeID: rt.ID, Generation: rt.Generation, Outcome: "completed",
		})
		projectFields(t, resp, body, 200)
	}
}

func teamModeString(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var value string
	if err := json.Unmarshal(raw, &value); err != nil || value == "" {
		t.Fatalf("expected nonempty JSON string: %v", err)
	}
	return value
}
