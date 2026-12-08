package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/config"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
)

func TestAgentWorkloadHTTPIncludesRunCountAndLastActiveAt(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	member, memberID := f.member(t, f.ws, "workload-member@x.com", "member")
	q := db.New(f.server.Pool)
	owner, err := q.GetUserByEmail(t.Context(), "alice@x.com")
	if err != nil {
		t.Fatal(err)
	}

	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/agents", `{"name":"Worker Agent"}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create agent = %d %s", resp.StatusCode, body)
	}
	var agent1 struct {
		ID uuid.UUID `json:"id"`
	}
	_ = json.Unmarshal([]byte(body), &agent1)

	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/agents", `{"name":"Idle Agent"}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create idle agent = %d %s", resp.StatusCode, body)
	}
	var agent2 struct {
		ID uuid.UUID `json:"id"`
	}
	_ = json.Unmarshal([]byte(body), &agent2)

	issueResp, issueBody := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/issues", `{"title":"Track workload"}`)
	if issueResp.StatusCode != http.StatusCreated {
		t.Fatalf("create issue = %d %s", issueResp.StatusCode, issueBody)
	}
	var issue struct {
		ID uuid.UUID `json:"id"`
	}
	_ = json.Unmarshal([]byte(issueBody), &issue)

	base := f.server.Clock.Now()
	issueTime := base.Add(1 * time.Minute)
	ownerChatTime := base.Add(2 * time.Minute)
	memberChatTime := base.Add(4 * time.Minute)

	testutil.InsertRun(t, f.server.Pool, testutil.SeedRun{
		WorkspaceID: f.ws, IssueID: issue.ID, AgentID: agent1.ID, Status: "completed", CreatedAt: issueTime,
	})
	testutil.InsertRun(t, f.server.Pool, testutil.SeedRun{
		WorkspaceID: f.ws, ChatID: testutil.InsertChat(t, f.server.Pool, f.ws, owner.ID, agent1.ID), AgentID: agent1.ID, Status: "completed", CreatedAt: ownerChatTime,
	})
	testutil.InsertRun(t, f.server.Pool, testutil.SeedRun{
		WorkspaceID: f.ws, ChatID: testutil.InsertChat(t, f.server.Pool, f.ws, memberID, agent1.ID), AgentID: agent1.ID, Status: "queued", CreatedAt: memberChatTime,
	})

	type workloadItem struct {
		AgentID      uuid.UUID  `json:"agent_id"`
		Online       bool       `json:"online"`
		Queued       int64      `json:"queued"`
		Running      int64      `json:"running"`
		RunCount     int64      `json:"run_count"`
		LastActiveAt *time.Time `json:"last_active_at"`
	}
	fetch := func(client *http.Client, csrf string) map[uuid.UUID]workloadItem {
		t.Helper()
		resp, body := workspaceResourceRequest(t, client, f.server, f.ws, csrf, http.MethodGet, "/api/agents/workload", "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/agents/workload = %d %s", resp.StatusCode, body)
		}
		var out struct {
			Agents []workloadItem `json:"agents"`
		}
		if err := json.Unmarshal([]byte(body), &out); err != nil {
			t.Fatalf("decode workload: %v (%s)", err, body)
		}
		byID := make(map[uuid.UUID]workloadItem, len(out.Agents))
		for _, a := range out.Agents {
			byID[a.AgentID] = a
		}
		return byID
	}

	ownerMap := fetch(f.client, f.csrf)
	w1 := ownerMap[agent1.ID]
	if w1.RunCount != 2 || w1.Queued != 0 || w1.LastActiveAt == nil || !w1.LastActiveAt.Equal(ownerChatTime) {
		t.Fatalf("owner workload for agent1 = %+v, want run_count=2 queued=0 last_active_at=%s", w1, ownerChatTime)
	}
	w2 := ownerMap[agent2.ID]
	if w2.RunCount != 0 || w2.LastActiveAt != nil {
		t.Fatalf("owner workload for idle agent2 = %+v, want run_count=0 last_active_at=nil", w2)
	}

	memberMap := fetch(member.client, member.csrf)
	mw1 := memberMap[agent1.ID]
	if mw1.RunCount != 2 || mw1.Queued != 1 || mw1.LastActiveAt == nil || !mw1.LastActiveAt.Equal(memberChatTime) {
		t.Fatalf("member workload for agent1 = %+v, want run_count=2 queued=1 last_active_at=%s", mw1, memberChatTime)
	}
}

func TestProjectCreateOptionalWorkflowID(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	// Create a custom workflow in the workspace.
	wfResp, wfBody := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/workflows", `{
		"name":"Release Pipeline",
		"steps":[
			{"status_key":"todo","handler_type":"member"},
			{"status_key":"done","handler_type":"member"},
			{"status_key":"cancelled","handler_type":"member"}
		]
	}`)
	if wfResp.StatusCode != http.StatusCreated {
		t.Fatalf("create workflow = %d %s", wfResp.StatusCode, wfBody)
	}
	var wf struct {
		ID uuid.UUID `json:"id"`
	}
	_ = json.Unmarshal([]byte(wfBody), &wf)

	// 1. Create project with explicit custom workflow_id.
	path, fields := f.create(t, fmt.Sprintf(`{"name":"Custom Flow","workflow_id":%q}`, wf.ID))
	issueField(t, fields, "workflow_id", fmt.Sprintf("%q", wf.ID))

	// 2. Create project with explicit workflow_id: null (defaults to default workflow).
	defaultID, err := db.New(f.server.Pool).GetDefaultWorkflowID(t.Context(), f.ws)
	if err != nil {
		t.Fatal(err)
	}
	_, nullFields := f.create(t, `{"name":"Null Flow","workflow_id":null}`)
	issueField(t, nullFields, "workflow_id", fmt.Sprintf("%q", defaultID))

	// 3. Create project with explicit default workflow UUID.
	_, defFields := f.create(t, fmt.Sprintf(`{"name":"Default Flow","workflow_id":%q}`, defaultID))
	issueField(t, defFields, "workflow_id", fmt.Sprintf("%q", defaultID))

	// 4. Reject unknown workflow or workflow belonging to another workspace -> 404.
	otherWS := f.otherWorkspace(t)
	otherDefault, err := db.New(f.server.Pool).GetDefaultWorkflowID(t.Context(), otherWS)
	if err != nil {
		t.Fatal(err)
	}
	for _, badID := range []uuid.UUID{uuid.New(), otherDefault} {
		resp, body := f.request(t, http.MethodPost, "", fmt.Sprintf(`{"name":"Bad","workflow_id":%q}`, badID))
		assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")
	}

	// 5. PATCH /api/projects/{id} still forbids workflow_id changes directly.
	resp, body := f.request(t, http.MethodPatch, path, fmt.Sprintf(`{"workflow_id":%q}`, defaultID))
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "workflow_id")
}

func TestWorkspaceCodeSettings(t *testing.T) {
	t.Parallel()
	s := testutil.NewServer(t, testutil.WithConfig(func(c *config.Config) {
		c.GitHubClientID = "gh-client-id-123"
	}))
	ownerClient, ownerCSRF := loginClient(t, s)
	ws := createStatusWorkspace(t, s, ownerClient, ownerCSRF)

	memberClient, memberCSRF := loginClientForEmail(t, s, "code-member@x.com")
	memberUser, err := db.New(s.Pool).GetUserByEmail(t.Context(), "code-member@x.com")
	if err != nil {
		t.Fatal(err)
	}
	testutil.AddWorkspaceMember(t, s.Pool, ws, memberUser.ID, "member")

	// 1. GET returns defaults with github_oauth_configured=true.
	resp, body := workspaceResourceRequest(t, memberClient, s, ws, memberCSRF, http.MethodGet, "/api/workspace/code-settings", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET code-settings = %d %s", resp.StatusCode, body)
	}
	var got struct {
		CodeSettings struct {
			PRSidebarEnabled      bool   `json:"pr_sidebar_enabled"`
			AutoLinkPR            bool   `json:"auto_link_pr"`
			AddCoAuthoredBy       bool   `json:"add_co_authored_by"`
			OnPRMergedStatusKey   string `json:"on_pr_merged_status_key"`
			GitHubOAuthConfigured bool   `json:"github_oauth_configured"`
		} `json:"code_settings"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	if !got.CodeSettings.PRSidebarEnabled || !got.CodeSettings.AutoLinkPR || got.CodeSettings.AddCoAuthoredBy ||
		got.CodeSettings.OnPRMergedStatusKey != "done" || !got.CodeSettings.GitHubOAuthConfigured {
		t.Fatalf("unexpected default code settings: %+v", got.CodeSettings)
	}

	// 2. Non-admin member cannot PATCH -> 403.
	resp, body = workspaceResourceRequest(t, memberClient, s, ws, memberCSRF, http.MethodPatch, "/api/workspace/code-settings", `{"add_co_authored_by":true}`)
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")

	// 3. Invalid on_pr_merged_status_key (>64 chars) -> 400 validation.
	tooLong := strings.Repeat("a", 65)
	resp, body = workspaceResourceRequest(t, ownerClient, s, ws, ownerCSRF, http.MethodPatch, "/api/workspace/code-settings", fmt.Sprintf(`{"on_pr_merged_status_key":%q}`, tooLong))
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "on_pr_merged_status_key")

	// 4. Owner partial PATCH updates cleanly, including empty string to disable.
	resp, body = workspaceResourceRequest(t, ownerClient, s, ws, ownerCSRF, http.MethodPatch, "/api/workspace/code-settings", `{"pr_sidebar_enabled":false,"add_co_authored_by":true,"on_pr_merged_status_key":""}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH code-settings = %d %s", resp.StatusCode, body)
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	if got.CodeSettings.PRSidebarEnabled || !got.CodeSettings.AutoLinkPR || !got.CodeSettings.AddCoAuthoredBy ||
		got.CodeSettings.OnPRMergedStatusKey != "" || !got.CodeSettings.GitHubOAuthConfigured {
		t.Fatalf("unexpected updated code settings: %+v", got.CodeSettings)
	}

	// 5. Re-GET reflects persisted settings.
	resp, body = workspaceResourceRequest(t, ownerClient, s, ws, ownerCSRF, http.MethodGet, "/api/workspace/code-settings", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("re-GET code-settings = %d %s", resp.StatusCode, body)
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	if got.CodeSettings.PRSidebarEnabled || !got.CodeSettings.AddCoAuthoredBy || got.CodeSettings.OnPRMergedStatusKey != "" {
		t.Fatalf("re-GET did not persist: %+v", got.CodeSettings)
	}

	// 6. Server without GitHubClientID reports github_oauth_configured=false.
	sNoGH := testutil.NewServer(t)
	c2, csrf2 := loginClient(t, sNoGH)
	ws2 := createStatusWorkspace(t, sNoGH, c2, csrf2)
	resp, body = workspaceResourceRequest(t, c2, sNoGH, ws2, csrf2, http.MethodGet, "/api/workspace/code-settings", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"github_oauth_configured":false`) {
		t.Fatalf("expected github_oauth_configured=false, got %d %s", resp.StatusCode, body)
	}
}

func TestWorkspaceRepositoriesAggregate(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	member, _ := f.member(t, f.ws, "repo-viewer@x.com", "member")

	p1, _ := f.create(t, `{"name":"Backend","icon":"🦊"}`)
	f.addResource(t, p1, `{"kind":"repository","ref":{"url":"https://github.com/acme/backend.git","git_ref":"main"},"label":"API"}`)
	f.server.Clock.Advance(time.Minute)

	p2, _ := f.create(t, `{"name":"Frontend","icon":"✨"}`)
	f.addResource(t, p2, `{"kind":"local_directory","ref":{"machine_id":"mac-1","path":"/work/web"},"label":"Local Web"}`)

	// Create resource in another workspace to verify workspace scoping.
	other := f
	other.ws = f.otherWorkspace(t)
	otherProj, _ := other.create(t, `{"name":"Other"}`)
	other.addResource(t, otherProj, `{"kind":"repository","ref":{"url":"https://github.com/other/repo.git"},"label":"Other"}`)

	resp, body := workspaceResourceRequest(t, member.client, f.server, f.ws, member.csrf, http.MethodGet, "/api/workspace/repositories", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/workspace/repositories = %d %s", resp.StatusCode, body)
	}
	var out struct {
		Repositories []struct {
			ID          uuid.UUID       `json:"id"`
			ProjectID   uuid.UUID       `json:"project_id"`
			ProjectName string          `json:"project_name"`
			ProjectIcon string          `json:"project_icon"`
			Kind        string          `json:"kind"`
			Label       string          `json:"label"`
			Ref         json.RawMessage `json:"ref"`
			CreatedAt   time.Time       `json:"created_at"`
		} `json:"repositories"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Repositories) != 2 {
		t.Fatalf("repositories len = %d, want 2 (%s)", len(out.Repositories), body)
	}
	// Ordered by created_at DESC -> local_directory first, repository second.
	if out.Repositories[0].ProjectName != "Frontend" || out.Repositories[0].ProjectIcon != "✨" || out.Repositories[0].Kind != "local_directory" || out.Repositories[0].Label != "Local Web" {
		t.Fatalf("first repo = %+v", out.Repositories[0])
	}
	if out.Repositories[1].ProjectName != "Backend" || out.Repositories[1].ProjectIcon != "🦊" || out.Repositories[1].Kind != "repository" || out.Repositories[1].Label != "API" {
		t.Fatalf("second repo = %+v", out.Repositories[1])
	}
	if !strings.Contains(string(out.Repositories[1].Ref), "https://github.com/acme/backend.git") {
		t.Fatalf("unexpected ref json: %s", out.Repositories[1].Ref)
	}
}

func TestUserNotificationPreferences(t *testing.T) {
	t.Parallel()
	s := testutil.NewServer(t)
	client, csrf := loginClient(t, s)

	// Works WITHOUT X-Workspace-ID header.
	resp, body := authRequest(t, client, s, http.MethodGet, "/api/me/notification-preferences", "", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/me/notification-preferences = %d %s", resp.StatusCode, body)
	}
	var got struct {
		Preferences struct {
			DesktopEnabled  bool `json:"desktop_enabled"`
			RunCompleted    bool `json:"run_completed"`
			RunFailed       bool `json:"run_failed"`
			ReviewRequested bool `json:"review_requested"`
			CommentMentions bool `json:"comment_mentions"`
			IssueAssigned   bool `json:"issue_assigned"`
			ChatReplies     bool `json:"chat_replies"`
		} `json:"preferences"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	p := got.Preferences
	if !p.DesktopEnabled || !p.RunCompleted || !p.RunFailed || !p.ReviewRequested || !p.CommentMentions || !p.IssueAssigned || !p.ChatReplies {
		t.Fatalf("expected all 7 defaults true, got %+v", p)
	}

	// Partial PATCH merges cleanly.
	resp, body = authRequest(t, client, s, http.MethodPatch, "/api/me/notification-preferences", `{"desktop_enabled":false,"run_completed":false}`, csrf)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH /api/me/notification-preferences = %d %s", resp.StatusCode, body)
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	p = got.Preferences
	if p.DesktopEnabled || p.RunCompleted || !p.RunFailed || !p.ReviewRequested || !p.CommentMentions || !p.IssueAssigned {
		t.Fatalf("unexpected merged prefs 1: %+v", p)
	}

	// Second partial PATCH preserves earlier changes.
	resp, body = authRequest(t, client, s, http.MethodPatch, "/api/me/notification-preferences", `{"issue_assigned":false}`, csrf)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH 2 = %d %s", resp.StatusCode, body)
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	p = got.Preferences
	if p.DesktopEnabled || p.RunCompleted || !p.RunFailed || !p.ReviewRequested || !p.CommentMentions || p.IssueAssigned || !p.ChatReplies {
		t.Fatalf("unexpected merged prefs 2: %+v", p)
	}

	// Chat replies have their own switch.
	resp, body = authRequest(t, client, s, http.MethodPatch, "/api/me/notification-preferences", `{"chat_replies":false}`, csrf)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH 3 = %d %s", resp.StatusCode, body)
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	if p = got.Preferences; p.ChatReplies || p.IssueAssigned || !p.RunFailed {
		t.Fatalf("unexpected merged prefs 3: %+v", p)
	}
}

func TestWeixinMessagingChannelHTTPFlow(t *testing.T) {
	t.Parallel()
	var (
		mu       sync.Mutex
		pollStep int
	)
	stopFake := make(chan struct{})
	var fakeURL string
	fakeILink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ilink/bot/get_bot_qrcode":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ret":                0,
				"qrcode":             "http-qr-1",
				"qrcode_img_content": "https://weixin.qq.com/qr/http-1",
			})
		case "/ilink/bot/get_qrcode_status":
			mu.Lock()
			pollStep++
			step := pollStep
			mu.Unlock()
			switch step {
			case 1:
				_ = json.NewEncoder(w).Encode(map[string]any{"ret": 0, "status": "wait"})
			case 2:
				_ = json.NewEncoder(w).Encode(map[string]any{"ret": 0, "status": "scaned"})
			default:
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ret":           0,
					"status":        "confirmed",
					"bot_token":     "super-secret-bot-token",
					"ilink_bot_id":  "bot-http-1",
					"ilink_user_id": "wx-user-http-1",
					"baseurl":       fakeURL,
				})
			}
		case "/ilink/bot/getupdates":
			select {
			case <-r.Context().Done():
			case <-stopFake:
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer func() {
		close(stopFake)
		fakeILink.Close()
	}()
	fakeURL = fakeILink.URL

	s := testutil.NewServer(t, testutil.WithConfig(func(c *config.Config) {
		c.WeixinILinkBaseURL = fakeILink.URL
	}))
	ownerClient, ownerCSRF := loginClient(t, s)
	ws := createStatusWorkspace(t, s, ownerClient, ownerCSRF)

	memberClient, memberCSRF := loginClientForEmail(t, s, "wx-member@x.com")
	memberUser, err := db.New(s.Pool).GetUserByEmail(t.Context(), "wx-member@x.com")
	if err != nil {
		t.Fatal(err)
	}
	testutil.AddWorkspaceMember(t, s.Pool, ws, memberUser.ID, "member")

	otherMemberClient, otherMemberCSRF := loginClientForEmail(t, s, "wx-other@x.com")
	otherMemberUser, err := db.New(s.Pool).GetUserByEmail(t.Context(), "wx-other@x.com")
	if err != nil {
		t.Fatal(err)
	}
	testutil.AddWorkspaceMember(t, s.Pool, ws, otherMemberUser.ID, "member")

	resp, body := workspaceResourceRequest(t, ownerClient, s, ws, ownerCSRF, http.MethodPost, "/api/agents", `{"name":"Weixin Bot Agent"}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create agent = %d %s", resp.StatusCode, body)
	}
	var agent struct {
		ID uuid.UUID `json:"id"`
	}
	_ = json.Unmarshal([]byte(body), &agent)

	// Member starts QR login.
	resp, body = workspaceResourceRequest(t, memberClient, s, ws, memberCSRF, http.MethodPost, "/api/agents/"+agent.ID.String()+"/weixin/qr", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST weixin/qr = %d %s", resp.StatusCode, body)
	}
	var qrStart struct {
		SessionID        string `json:"session_id"`
		QRCodeContent    string `json:"qrcode_content"`
		QRSVG            string `json:"qr_svg"`
		Status           string `json:"status"`
		ExpiresInSeconds int    `json:"expires_in_seconds"`
	}
	if err := json.Unmarshal([]byte(body), &qrStart); err != nil {
		t.Fatal(err)
	}
	if qrStart.SessionID == "" || qrStart.Status != "wait" || qrStart.ExpiresInSeconds != 300 || !strings.Contains(qrStart.QRSVG, "<svg") {
		t.Fatalf("unexpected qr start: %+v", qrStart)
	}

	// Another user polling member's session gets expired (cannot hijack session).
	resp, body = workspaceResourceRequest(t, otherMemberClient, s, ws, otherMemberCSRF, http.MethodGet, "/api/agents/"+agent.ID.String()+"/weixin/qr/"+qrStart.SessionID, "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"status":"expired"`) {
		t.Fatalf("cross-user poll = %d %s, want expired", resp.StatusCode, body)
	}

	// Member polls wait -> scanned -> confirmed.
	pollPath := "/api/agents/" + agent.ID.String() + "/weixin/qr/" + qrStart.SessionID
	resp, body = workspaceResourceRequest(t, memberClient, s, ws, memberCSRF, http.MethodGet, pollPath, "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"status":"wait"`) {
		t.Fatalf("poll 1 = %d %s", resp.StatusCode, body)
	}
	resp, body = workspaceResourceRequest(t, memberClient, s, ws, memberCSRF, http.MethodGet, pollPath, "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"status":"scanned"`) {
		t.Fatalf("poll 2 = %d %s", resp.StatusCode, body)
	}
	resp, body = workspaceResourceRequest(t, memberClient, s, ws, memberCSRF, http.MethodGet, pollPath, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("poll 3 = %d %s", resp.StatusCode, body)
	}
	if strings.Contains(body, "super-secret-bot-token") || strings.Contains(body, `"bot_token"`) || strings.Contains(body, `"bot_token_enc"`) {
		t.Fatalf("poll 3 leaked secret token: %s", body)
	}
	var confirmed struct {
		Status  string `json:"status"`
		Channel struct {
			ID             uuid.UUID `json:"id"`
			AgentID        uuid.UUID `json:"agent_id"`
			OwnerUserID    uuid.UUID `json:"owner_user_id"`
			Provider       string    `json:"provider"`
			ExternalBotID  string    `json:"external_bot_id"`
			ExternalUserID string    `json:"external_user_id"`
			Status         string    `json:"status"`
		} `json:"channel"`
	}
	if err := json.Unmarshal([]byte(body), &confirmed); err != nil {
		t.Fatal(err)
	}
	if confirmed.Status != "confirmed" || confirmed.Channel.ID == uuid.Nil || confirmed.Channel.OwnerUserID != memberUser.ID || confirmed.Channel.Provider != "weixin" {
		t.Fatalf("unexpected confirmed payload: %+v", confirmed)
	}

	// GET /api/messaging-channels?agent_id=... lists the channel without secrets.
	resp, body = workspaceResourceRequest(t, ownerClient, s, ws, ownerCSRF, http.MethodGet, "/api/messaging-channels?agent_id="+agent.ID.String(), "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET messaging-channels = %d %s", resp.StatusCode, body)
	}
	if strings.Contains(body, "super-secret-bot-token") || strings.Contains(body, `"bot_token"`) || strings.Contains(body, `"bot_token_enc"`) {
		t.Fatalf("GET messaging-channels leaked secret token: %s", body)
	}
	if !strings.Contains(body, confirmed.Channel.ID.String()) {
		t.Fatalf("expected channel %s in list: %s", confirmed.Channel.ID, body)
	}

	// Another non-admin member cannot delete member's channel -> 403.
	resp, body = workspaceResourceRequest(t, otherMemberClient, s, ws, otherMemberCSRF, http.MethodDelete, "/api/messaging-channels/"+confirmed.Channel.ID.String(), "")
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")

	// Workspace owner (or channel owner) can delete -> 204.
	resp, body = workspaceResourceRequest(t, ownerClient, s, ws, ownerCSRF, http.MethodDelete, "/api/messaging-channels/"+confirmed.Channel.ID.String(), "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE messaging-channel = %d %s", resp.StatusCode, body)
	}

	// Subsequent GET shows empty channels list.
	resp, body = workspaceResourceRequest(t, ownerClient, s, ws, ownerCSRF, http.MethodGet, "/api/messaging-channels", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"channels":[]`) {
		t.Fatalf("expected empty channels list after delete, got %d %s", resp.StatusCode, body)
	}
}
