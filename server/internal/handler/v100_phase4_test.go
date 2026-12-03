package handler_test

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/handler"
	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
)

func TestV100Phase4SearchHTTP(t *testing.T) {
	f := newIssueFixture(t)
	peerFixture, _ := f.member(t, f.ws, "phase4-http-peer@example.com", "member")
	peer := issueFixture{peerFixture}

	agentID := createAgent(t, f.projectFixture, `{"name":"Search Helper"}`)

	// Create issue, comment, doc, project, private chat, and shared chat via HTTP.
	issuePath, issueFields := f.create(t, `{"title":"跨工作区混合检索网关","description":"Hybrid full-text search with escaped_wildcard_100% support"}`)
	issueID := fieldID(t, issueFields["id"])
	f.createComment(t, issuePath+"/comments", `{"body":"请在发布前核对飞书签名回调逻辑"}`)

	resp, docBody := collaborationRequest(t, f.projectFixture, "POST", "/api/docs", `{"title":"Remote MCP PKCE Spec","content":"Authorization code flow with S256 challenge"}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create doc = %d %s", resp.StatusCode, docBody)
	}

	privChatResp := collaborationFields(t, f.projectFixture, "POST", "/api/chats", fmt.Sprintf(`{"agent_id":%q,"title":"Private Strategy","visibility":"private"}`, agentID), http.StatusCreated)
	privChatID := fieldID(t, nestedFields(t, privChatResp["chat"])["id"])
	collaborationFields(t, f.projectFixture, "POST", "/api/chats/"+privChatID+"/messages", `{"body":"secret_roadmap_token_alpha"}`, http.StatusCreated)

	sharedChatResp := collaborationFields(t, f.projectFixture, "POST", "/api/chats", fmt.Sprintf(`{"agent_id":%q,"title":"Shared Architecture","visibility":"workspace"}`, agentID), http.StatusCreated)
	sharedChatID := fieldID(t, nestedFields(t, sharedChatResp["chat"])["id"])
	collaborationFields(t, f.projectFixture, "POST", "/api/chats/"+sharedChatID+"/messages", `{"body":"public_roadmap_token_beta"}`, http.StatusCreated)

	// 1. CJK search returns issue & match_ranges.
	resp, body := collaborationRequest(t, f.projectFixture, "GET", "/api/search?q="+url.QueryEscape("混合检索"), "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/search CJK = %d %s", resp.StatusCode, body)
	}
	var searchOut struct {
		Query   string                     `json:"query"`
		Results []service.SearchResultItem `json:"results"`
	}
	if err := json.Unmarshal([]byte(body), &searchOut); err != nil {
		t.Fatal(err)
	}
	if len(searchOut.Results) != 1 || searchOut.Results[0].ID.String() != issueID || len(searchOut.Results[0].MatchRanges) == 0 {
		t.Fatalf("unexpected CJK HTTP search results: %+v", searchOut)
	}

	// 2. Private chat isolation: owner finds secret_roadmap_token_alpha; peer gets 0 results; peer finds public_roadmap_token_beta.
	_, ownerChatBody := collaborationRequest(t, f.projectFixture, "GET", "/api/search?q=secret_roadmap_token_alpha&category=chat", "")
	_ = json.Unmarshal([]byte(ownerChatBody), &searchOut)
	if len(searchOut.Results) != 1 || searchOut.Results[0].ChatID == nil || searchOut.Results[0].ChatID.String() != privChatID {
		t.Fatalf("owner expected private chat match, got %+v", searchOut.Results)
	}
	_, peerPrivBody := collaborationRequest(t, peer.projectFixture, "GET", "/api/search?q=secret_roadmap_token_alpha", "")
	_ = json.Unmarshal([]byte(peerPrivBody), &searchOut)
	if len(searchOut.Results) != 0 {
		t.Fatalf("peer must not see private chat in HTTP search: %+v", searchOut.Results)
	}
	_, peerSharedBody := collaborationRequest(t, peer.projectFixture, "GET", "/api/search?q=public_roadmap_token_beta&category=chat", "")
	_ = json.Unmarshal([]byte(peerSharedBody), &searchOut)
	if len(searchOut.Results) != 1 || searchOut.Results[0].ChatID == nil || searchOut.Results[0].ChatID.String() != sharedChatID {
		t.Fatalf("peer expected shared chat match, got %+v", searchOut.Results)
	}

	// 3. Validation errors use "validation" code.
	badResp, badBody := collaborationRequest(t, f.projectFixture, "GET", "/api/search?q=test&category=bogus", "")
	assertStatusError(t, badResp, badBody, http.StatusBadRequest, "validation", "category")
	badLimitResp, badLimitBody := collaborationRequest(t, f.projectFixture, "GET", "/api/search?q=test&limit=999", "")
	assertStatusError(t, badLimitResp, badLimitBody, http.StatusBadRequest, "validation", "limit")
}

func TestV100Phase4IMChannelsHTTP(t *testing.T) {
	var outboundMu sync.Mutex
	var outboundBodies []string
	imMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		outboundMu.Lock()
		outboundBodies = append(outboundBodies, r.URL.Path+":"+string(raw))
		outboundMu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer imMock.Close()

	s := testutil.NewServerWithDeps(t, handler.Deps{IMHTTPClient: imMock.Client()})
	ownerClient, ownerCSRF := loginClient(t, s)
	ws := createStatusWorkspace(t, s, ownerClient, ownerCSRF)

	memberClient, memberCSRF := loginClientForEmail(t, s, "im-member@x.com")
	memberUser, err := db.New(s.Pool).GetUserByEmail(t.Context(), "im-member@x.com")
	if err != nil {
		t.Fatal(err)
	}
	testutil.AddWorkspaceMember(t, s.Pool, ws, memberUser.ID, "member")

	otherClient, otherCSRF := loginClientForEmail(t, s, "im-other@x.com")
	otherUser, err := db.New(s.Pool).GetUserByEmail(t.Context(), "im-other@x.com")
	if err != nil {
		t.Fatal(err)
	}
	testutil.AddWorkspaceMember(t, s.Pool, ws, otherUser.ID, "member")

	resp, agentBody := workspaceResourceRequest(t, ownerClient, s, ws, ownerCSRF, http.MethodPost, "/api/agents", `{"name":"IM Bridge Agent"}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create agent = %d %s", resp.StatusCode, agentBody)
	}
	var ag struct {
		ID uuid.UUID `json:"id"`
	}
	_ = json.Unmarshal([]byte(agentBody), &ag)

	// Malformed UUID answers 404 not_found via readResourceIDWith.
	badIDResp, badIDBody := workspaceResourceRequest(t, ownerClient, s, ws, ownerCSRF, http.MethodGet, "/api/agents/not-a-uuid/messaging-channels", "")
	assertStatusError(t, badIDResp, badIDBody, http.StatusNotFound, "not_found", "")

	// Member configures Feishu channel.
	putBody := fmt.Sprintf(`{"app_id":"cli_99","bot_token":"secret_bot_tok_xyz","signing_secret":"secret_sign_xyz","base_url":%q}`, imMock.URL)
	resp, chBody := workspaceResourceRequest(t, memberClient, s, ws, memberCSRF, http.MethodPut, "/api/agents/"+ag.ID.String()+"/messaging-channels/feishu", putBody)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT feishu channel = %d %s", resp.StatusCode, chBody)
	}
	if strings.Contains(chBody, "secret_bot_tok_xyz") || strings.Contains(chBody, "secret_sign_xyz") {
		t.Fatalf("PUT response leaked raw secret: %s", chBody)
	}
	var chView service.MessagingChannelView
	if err := json.Unmarshal([]byte(chBody), &chView); err != nil {
		t.Fatal(err)
	}
	if !chView.HasBotToken || !chView.HasSigningSecret || chView.WebhookURL == "" {
		t.Fatalf("unexpected channel view: %+v", chView)
	}
	feishuTok := chView.WebhookURL[strings.LastIndex(chView.WebhookURL, "/")+1:]

	// Non-owner member listing channels does NOT receive webhook_url; owner DOES receive webhook_url.
	_, otherListBody := workspaceResourceRequest(t, otherClient, s, ws, otherCSRF, http.MethodGet, "/api/agents/"+ag.ID.String()+"/messaging-channels", "")
	if strings.Contains(otherListBody, feishuTok) || strings.Contains(otherListBody, "secret_bot_tok_xyz") {
		t.Fatalf("GET messaging-channels leaked webhook_url or secret to other member: %s", otherListBody)
	}
	_, ownerListBody := workspaceResourceRequest(t, ownerClient, s, ws, ownerCSRF, http.MethodGet, "/api/agents/"+ag.ID.String()+"/messaging-channels", "")
	if !strings.Contains(ownerListBody, feishuTok) {
		t.Fatalf("expected owner to see webhook_url: %s", ownerListBody)
	}

	// Rotate webhook_token generates a fresh token.
	resp, rotBody := workspaceResourceRequest(t, memberClient, s, ws, memberCSRF, http.MethodPut, "/api/agents/"+ag.ID.String()+"/messaging-channels/feishu", `{"rotate_webhook_token":true}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("rotate token = %d %s", resp.StatusCode, rotBody)
	}
	var rotView service.MessagingChannelView
	_ = json.Unmarshal([]byte(rotBody), &rotView)
	newFeishuTok := rotView.WebhookURL[strings.LastIndex(rotView.WebhookURL, "/")+1:]
	if newFeishuTok == feishuTok || !strings.HasPrefix(newFeishuTok, "bat_im_") {
		t.Fatalf("expected rotated webhook token, got %q vs %q", newFeishuTok, feishuTok)
	}

	// Oversized >256 KiB inbound payload rejected with 413.
	bigReq, _ := http.NewRequest(http.MethodPost, s.URL+"/api/im/inbound/feishu/"+newFeishuTok, bytes.NewReader(bytes.Repeat([]byte("x"), (256<<10)+100)))
	bigResp, err := http.DefaultClient.Do(bigReq)
	if err != nil {
		t.Fatal(err)
	}
	bigResp.Body.Close()
	if bigResp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for >256 KiB payload, got %d", bigResp.StatusCode)
	}

	// Signed Feishu inbound webhook + duplicate check over public HTTP endpoint.
	rawEvent := []byte(`{"schema":"2.0","event":{"sender":{"sender_type":"user"},"message":{"message_id":"om_http_1","chat_id":"oc_http_1","content":"{\"text\":\"@_user_1 你好机器人\"}"}}}`)
	ts, nonce := "1700000001", "n_http"
	sum := sha256.Sum256([]byte(ts + nonce + "secret_sign_xyz" + string(rawEvent)))
	postInbound := func(sig string) (*http.Response, string) {
		req, _ := http.NewRequest(http.MethodPost, s.URL+"/api/im/inbound/feishu/"+newFeishuTok, bytes.NewReader(rawEvent))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Lark-Request-Timestamp", ts)
		req.Header.Set("X-Lark-Request-Nonce", nonce)
		req.Header.Set("X-Lark-Signature", sig)
		res, reqErr := http.DefaultClient.Do(req)
		if reqErr != nil {
			t.Fatal(reqErr)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res, string(b)
	}
	badSigResp, _ := postInbound("0000")
	if badSigResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad signature, got %d", badSigResp.StatusCode)
	}
	okInResp, okInBody := postInbound(hex.EncodeToString(sum[:]))
	if okInResp.StatusCode != http.StatusOK || !strings.Contains(okInBody, `"ok":true`) {
		t.Fatalf("expected 200 ok on valid feishu webhook, got %d %s", okInResp.StatusCode, okInBody)
	}
	dupInResp, dupInBody := postInbound(hex.EncodeToString(sum[:]))
	if dupInResp.StatusCode != http.StatusOK || !strings.Contains(dupInBody, `"duplicate":true`) {
		t.Fatalf("expected 200 duplicate:true on replay, got %d %s", dupInResp.StatusCode, dupInBody)
	}

	// Also verify Slack challenge, Telegram secret, DingTalk HMAC, and WeCom GET echostr over HTTP!
	for _, tc := range []struct {
		provider string
		secret   string
	}{
		{"slack", "slack_sec"},
		{"telegram", "tg_sec"},
		{"dingtalk", "dt_sec"},
		{"wecom", "wc_sec"},
	} {
		r, b := workspaceResourceRequest(t, ownerClient, s, ws, ownerCSRF, http.MethodPut,
			"/api/agents/"+ag.ID.String()+"/messaging-channels/"+tc.provider,
			fmt.Sprintf(`{"bot_token":"tok_%s","signing_secret":%q,"base_url":%q}`, tc.provider, tc.secret, imMock.URL))
		if r.StatusCode != http.StatusOK {
			t.Fatalf("PUT %s = %d %s", tc.provider, r.StatusCode, b)
		}
		var v service.MessagingChannelView
		_ = json.Unmarshal([]byte(b), &v)
		tok := v.WebhookURL[strings.LastIndex(v.WebhookURL, "/")+1:]

		switch tc.provider {
		case "slack":
			chal := []byte(`{"type":"url_verification","challenge":"slack_ok"}`)
			tsStr := strconv.FormatInt(s.Clock.Now().Unix(), 10)
			mac := hmac.New(sha256.New, []byte(tc.secret))
			mac.Write([]byte("v0:" + tsStr + ":"))
			mac.Write(chal)
			req, _ := http.NewRequest(http.MethodPost, s.URL+"/api/im/inbound/slack/"+tok, bytes.NewReader(chal))
			req.Header.Set("X-Slack-Request-Timestamp", tsStr)
			req.Header.Set("X-Slack-Signature", "v0="+hex.EncodeToString(mac.Sum(nil)))
			res, _ := http.DefaultClient.Do(req)
			rb, _ := io.ReadAll(res.Body)
			res.Body.Close()
			if res.StatusCode != http.StatusOK || !strings.Contains(string(rb), `"challenge":"slack_ok"`) {
				t.Fatalf("slack HTTP challenge = %d %s", res.StatusCode, rb)
			}
		case "telegram":
			raw := []byte(`{"update_id":55,"message":{"message_id":1,"from":{"id":7,"is_bot":false},"chat":{"id":88},"text":"hi tg"}}`)
			req, _ := http.NewRequest(http.MethodPost, s.URL+"/api/im/inbound/telegram/"+tok, bytes.NewReader(raw))
			req.Header.Set("X-Telegram-Bot-Api-Secret-Token", tc.secret)
			res, _ := http.DefaultClient.Do(req)
			res.Body.Close()
			if res.StatusCode != http.StatusOK {
				t.Fatalf("telegram HTTP = %d", res.StatusCode)
			}
		case "dingtalk":
			raw := []byte(`{"msgId":"m1","conversationId":"c1","text":{"content":"hi dt"}}`)
			tsStr := strconv.FormatInt(s.Clock.Now().UnixMilli(), 10)
			mac := hmac.New(sha256.New, []byte(tc.secret))
			mac.Write([]byte(tsStr + "\n" + tc.secret))
			req, _ := http.NewRequest(http.MethodPost, s.URL+"/api/im/inbound/dingtalk/"+tok, bytes.NewReader(raw))
			req.Header.Set("timestamp", tsStr)
			req.Header.Set("sign", base64.StdEncoding.EncodeToString(mac.Sum(nil)))
			res, _ := http.DefaultClient.Do(req)
			res.Body.Close()
			if res.StatusCode != http.StatusOK {
				t.Fatalf("dingtalk HTTP = %d", res.StatusCode)
			}
		case "wecom":
			parts := []string{tc.secret, "1700000999", "n99"}
			slices.Sort(parts)
			sum := sha1.Sum([]byte(strings.Join(parts, "")))
			sig := hex.EncodeToString(sum[:])
			res, _ := http.Get(s.URL + "/api/im/inbound/wecom/" + tok + "?msg_signature=" + sig + "&timestamp=1700000999&nonce=n99&echostr=echo_wecom_http")
			rb, _ := io.ReadAll(res.Body)
			res.Body.Close()
			if res.StatusCode != http.StatusOK || string(rb) != "echo_wecom_http" {
				t.Fatalf("wecom GET HTTP = %d %q", res.StatusCode, rb)
			}
		}
	}
	_ = outboundBodies
}

func TestV100Phase4AutopilotMultiTriggerHTTP(t *testing.T) {
	f := newIssueFixture(t)
	conn := openRealtime(t, f.projectFixture)

	// Validation: < 3 rune phrase rejected with 400 "validation".
	badResp, badBody := collaborationRequest(t, f.projectFixture, "POST", "/api/autopilots",
		`{"name":"Bad Phrase","trigger_kind":"comment_phrase","conditions":{"comment_trigger":{"enabled":true,"phrase":"hi"}}}`)
	assertStatusError(t, badResp, badBody, http.StatusBadRequest, "validation", "conditions")

	// Create multi-condition autopilot via HTTP.
	createBody := `{
		"name": "Phase 4 Multi Autopilot",
		"trigger_kind": "multi",
		"cron_expression": "0 8 * * *",
		"conditions": {
			"enable_schedule": true,
			"enable_webhook": true,
			"status_trigger": {"enabled": true, "from_status_key": "todo", "to_status_key": "in_progress"},
			"comment_trigger": {"enabled": true, "phrase": "/ship-check"}
		},
		"issue_title_template": "Followup for {{issue.identifier}}"
	}`
	created := collaborationFields(t, f.projectFixture, "POST", "/api/autopilots", createBody, http.StatusCreated)
	apID := fieldID(t, created["id"])
	expectPayload(t, conn, f.ws, service.EventAutopilotChanged, fmt.Sprintf(`{"id":%q}`, apID))

	// Manual trigger sets trigger_source = "manual".
	manualRun := collaborationFields(t, f.projectFixture, "POST", "/api/autopilots/"+apID+"/trigger", `{}`, http.StatusCreated)
	issueField(t, manualRun, "trigger_source", `"manual"`)
	f.server.Clock.Advance(time.Second)

	// Move an issue todo -> in_progress triggers status_change run!
	issPath, issFields := f.create(t, `{"title":"Status Trigger Source"}`)
	issID := fieldID(t, issFields["id"])
	f.write(t, "POST", issPath+"/move", `{"status_key":"in_progress"}`, http.StatusOK)
	f.server.Clock.Advance(time.Second)

	// Comment containing "/ship-check" triggers comment_phrase run!
	commFields := f.createComment(t, issPath+"/comments", `{"body":"Ready for /ship-check verification"}`)
	commID := fieldID(t, commFields["id"])

	runsResp := collaborationFields(t, f.projectFixture, "GET", "/api/autopilots/"+apID+"/runs", "", http.StatusOK)
	var runs []service.AutopilotRunView
	if err := json.Unmarshal(runsResp["runs"], &runs); err != nil {
		t.Fatal(err)
	}
	if len(runs) != 3 {
		t.Fatalf("expected 3 autopilot runs (manual + status_change + comment_phrase), got %d: %+v", len(runs), runs)
	}
	if runs[0].TriggerSource != "comment_phrase" || runs[0].SourceIssueID == nil || runs[0].SourceIssueID.String() != issID || runs[0].SourceCommentID == nil || runs[0].SourceCommentID.String() != commID {
		t.Fatalf("unexpected comment_phrase run wire JSON: %+v", runs[0])
	}
	if runs[1].TriggerSource != "status_change" || runs[1].SourceIssueID == nil || runs[1].SourceIssueID.String() != issID {
		t.Fatalf("unexpected status_change run wire JSON: %+v", runs[1])
	}
	if runs[2].TriggerSource != "manual" {
		t.Fatalf("unexpected manual run wire JSON: %+v", runs[2])
	}
}

func TestV100Phase4MCPOAuthAndChatSuggestionsHTTP(t *testing.T) {
	var challengeSeen string
	oauthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		verifier := r.Form.Get("code_verifier")
		sum := sha256.Sum256([]byte(verifier))
		if base64.RawURLEncoding.EncodeToString(sum[:]) != challengeSeen {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "http_oauth_access_tok",
			"refresh_token": "http_oauth_refresh_tok",
			"expires_in":    1800,
		})
	}))
	defer oauthSrv.Close()

	s := testutil.NewServerWithDeps(t, handler.Deps{OAuthHTTPClient: oauthSrv.Client()})
	ownerClient, ownerCSRF := loginClient(t, s)
	ws := createStatusWorkspace(t, s, ownerClient, ownerCSRF)

	// 1. Create OAuth-enabled MCP server using nested oauth object (@baton/core wire shape) and verify secrets are never returned in POST/GET.
	mcpPayload := fmt.Sprintf(`{
		"name": "sentry_oauth",
		"transport": "http",
		"url": "https://mcp.sentry.example/sse",
		"oauth": {
			"enabled": true,
			"client_id": "sentry-cid",
			"client_secret": "ultra_secret_oauth_client_secret",
			"auth_url": %q,
			"token_url": %q,
			"scopes": "org:read event:read"
		}
	}`, oauthSrv.URL+"/authorize", oauthSrv.URL+"/token")
	resp, mcpBody := workspaceResourceRequest(t, ownerClient, s, ws, ownerCSRF, http.MethodPost, "/api/mcp-servers", mcpPayload)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/mcp-servers = %d %s", resp.StatusCode, mcpBody)
	}
	if strings.Contains(mcpBody, "ultra_secret_oauth_client_secret") {
		t.Fatalf("MCP create leaked oauth_client_secret: %s", mcpBody)
	}
	var createdMCP service.WorkspaceMCPServer
	_ = json.Unmarshal([]byte(mcpBody), &createdMCP)

	// Start OAuth PKCE #1 -> complete via JSON Accept header.
	resp, startBody := workspaceResourceRequest(t, ownerClient, s, ws, ownerCSRF, http.MethodPost, "/api/mcp-servers/"+createdMCP.ID.String()+"/oauth/start", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST oauth/start = %d %s", resp.StatusCode, startBody)
	}
	var startOut service.MCPOAuthStartResult
	_ = json.Unmarshal([]byte(startBody), &startOut)
	u1, _ := url.Parse(startOut.AuthorizeURL)
	challengeSeen = u1.Query().Get("code_challenge")

	cbReq, _ := http.NewRequest(http.MethodGet, s.URL+"/api/mcp/oauth/callback?state="+url.QueryEscape(startOut.State)+"&code=code_123", nil)
	cbReq.Header.Set("Accept", "application/json")
	cbResp, err := ownerClient.Do(cbReq)
	if err != nil {
		t.Fatal(err)
	}
	cbRaw, _ := io.ReadAll(cbResp.Body)
	cbResp.Body.Close()
	if cbResp.StatusCode != http.StatusOK || !strings.Contains(string(cbRaw), `"status":"connected"`) {
		t.Fatalf("JSON callback = %d %s", cbResp.StatusCode, cbRaw)
	}

	// Verify GET /api/mcp-servers shows oauth_status = "connected" and NEVER leaks access/refresh/client secrets.
	_, listMCPBody := workspaceResourceRequest(t, ownerClient, s, ws, ownerCSRF, http.MethodGet, "/api/mcp-servers", "")
	if !strings.Contains(listMCPBody, `"oauth_status":"connected"`) ||
		strings.Contains(listMCPBody, "http_oauth_access_tok") ||
		strings.Contains(listMCPBody, "http_oauth_refresh_tok") ||
		strings.Contains(listMCPBody, "ultra_secret_oauth_client_secret") {
		t.Fatalf("GET /api/mcp-servers unexpected body: %s", listMCPBody)
	}

	// Start OAuth PKCE #2 -> complete via browser GET (no Accept: application/json) -> 302 redirect to /{slug}/settings/mcp?oauth=connected!
	_, startBody2 := workspaceResourceRequest(t, ownerClient, s, ws, ownerCSRF, http.MethodPost, "/api/mcp-servers/"+createdMCP.ID.String()+"/oauth/start", "")
	var startOut2 service.MCPOAuthStartResult
	_ = json.Unmarshal([]byte(startBody2), &startOut2)
	u2, _ := url.Parse(startOut2.AuthorizeURL)
	challengeSeen = u2.Query().Get("code_challenge")

	noRedirectClient := *ownerClient
	noRedirectClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	redirResp, err := noRedirectClient.Get(s.URL + "/api/mcp/oauth/callback?state=" + url.QueryEscape(startOut2.State) + "&code=code_456")
	if err != nil {
		t.Fatal(err)
	}
	redirResp.Body.Close()
	if redirResp.StatusCode != http.StatusFound || !strings.HasSuffix(redirResp.Header.Get("Location"), "/settings/mcp?oauth=connected") {
		t.Fatalf("expected 302 redirect to /settings/mcp?oauth=connected, got %d Location=%q", redirResp.StatusCode, redirResp.Header.Get("Location"))
	}

	// Disconnect OAuth resets status to "none".
	resp, discBody := workspaceResourceRequest(t, ownerClient, s, ws, ownerCSRF, http.MethodPost, "/api/mcp-servers/"+createdMCP.ID.String()+"/oauth/disconnect", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(discBody, `"oauth_status":"none"`) {
		t.Fatalf("POST oauth/disconnect = %d %s", resp.StatusCode, discBody)
	}

	// 2. Chat follow-up suggestions HTTP endpoint.
	_, agBody := workspaceResourceRequest(t, ownerClient, s, ws, ownerCSRF, http.MethodPost, "/api/agents", `{"name":"Suggestion Agent"}`)
	var sugAg struct {
		ID uuid.UUID `json:"id"`
	}
	_ = json.Unmarshal([]byte(agBody), &sugAg)
	_, chatCreateBody := workspaceResourceRequest(t, ownerClient, s, ws, ownerCSRF, http.MethodPost, "/api/chats",
		fmt.Sprintf(`{"agent_id":%q,"title":"中文建议测试"}`, sugAg.ID.String()))
	var chatEnv struct {
		Chat struct {
			ID uuid.UUID `json:"id"`
		} `json:"chat"`
	}
	_ = json.Unmarshal([]byte(chatCreateBody), &chatEnv)

	// A reply written with the pre-follow-up columns uses the database default.
	if _, err := db.New(s.Pool).InsertChatMessage(t.Context(), db.InsertChatMessageParams{
		WorkspaceID: ws,
		ChatID:      chatEnv.Chat.ID,
		TurnSeq:     1,
		Role:        "assistant",
		AuthorType:  "agent",
		AuthorID:    sugAg.ID,
		Body:        "## 认证模块改造方案\n1. 增加 PKCE 校验\n```go\nfunc verifyPKCE() {}\n```",
		Status:      "committed",
		CreatedAt:   s.Clock.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	sugResp, sugBody := workspaceResourceRequest(t, ownerClient, s, ws, ownerCSRF, http.MethodGet, "/api/chats/"+chatEnv.Chat.ID.String()+"/suggestions", "")
	if sugResp.StatusCode != http.StatusOK {
		t.Fatalf("GET suggestions = %d %s", sugResp.StatusCode, sugBody)
	}
	var sugPayload struct {
		Suggestions []service.ChatSuggestion `json:"suggestions"`
	}
	if err := json.Unmarshal([]byte(sugBody), &sugPayload); err != nil || len(sugPayload.Suggestions) != 3 {
		t.Fatalf("expected three suggestions for a legacy reply, got %s (%v)", sugBody, err)
	}
	sugPath := "/api/chats/" + chatEnv.Chat.ID.String() + "/suggestions"
	refreshResp, refreshBody := workspaceResourceRequest(t, ownerClient, s, ws, ownerCSRF, http.MethodGet, sugPath+"?refresh=1", "")
	if refreshResp.StatusCode != http.StatusOK || refreshBody == sugBody {
		t.Fatalf("refresh suggestions = %d %s", refreshResp.StatusCode, refreshBody)
	}
	badRefreshResp, badRefreshBody := workspaceResourceRequest(t, ownerClient, s, ws, ownerCSRF, http.MethodGet, sugPath+"?refresh=-1", "")
	assertStatusError(t, badRefreshResp, badRefreshBody, 400, "validation", "refresh")
}
