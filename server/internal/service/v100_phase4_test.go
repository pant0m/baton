package service_test

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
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

	"baton/server/internal/config"
	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

func TestV100Phase4SearchHybridCJKAndPrivacy(t *testing.T) {
	f := newRunFixture(t)
	now := statusNow
	clock := func() time.Time { return now }

	statuses := service.NewStatusService(f.pool, f.q, clock, service.StatusUsage{})
	issues := service.NewIssueService(f.pool, f.q, clock, statuses, &service.IssueDeleteHooks{RunService: f.runs})
	comments := service.NewCommentService(f.pool, f.q, clock, service.CommentHooks{})
	comments.Runs = f.runs
	chats := service.NewChatService(f.pool, f.q, clock, f.runs)
	inbox := service.NewInboxService(f.pool, f.q, clock)
	docs := service.NewDocService(f.pool, f.q, chats, inbox, clock)
	projects := service.NewProjectService(f.pool, f.q, clock, nil)
	search := service.NewSearchService(f.pool, f.q)

	ownerCtx := service.WithMemberActor(t.Context(), f.owner)
	peer := addPhase3Member(t, f, "phase4-search-peer@example.com", "member")

	// 1. Project with English & CJK description.
	proj, err := projects.Create(ownerCtx, f.ws, f.owner, service.ProjectInput{
		Name:        new("Distributed Payment Gateway"),
		Description: new("支持跨境结算与分布式幂等校验 architecture"),
	})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}

	// 2. Issue with long CJK description + wildcard literal characters.
	longPrefix := strings.Repeat("背景说明文字填充。", 10)
	longSuffix := strings.Repeat("后续扩展章节说明。", 10)
	iss, err := issues.Create(ownerCtx, f.ws, f.actor, service.IssueInput{
		Title:       new("Webhook retry backoff & 微信签名验证修复"),
		Description: new(longPrefix + "核心模块必须完成飞书机器人签名验证与 100%_safe\\path 校验逻辑。" + longSuffix),
		ProjectID:   new(pgconv.UUID(proj.ID)),
	})
	if err != nil {
		t.Fatalf("create issue: %v", err)
	}

	// 3. Active comment vs deleted comment.
	activeComment, err := comments.Create(ownerCtx, f.ws, iss.Identifier, f.actor, service.CreateCommentInput{
		Body: "已定位根因：回调验签需要读取原始请求字节流 raw payload verification",
	})
	if err != nil {
		t.Fatalf("create active comment: %v", err)
	}
	deletedComment, err := comments.Create(ownerCtx, f.ws, iss.Identifier, f.actor, service.CreateCommentInput{
		Body: "这条已删除评论包含机密词组 deleted_secret_token_xyz",
	})
	if err != nil {
		t.Fatalf("create deleted comment: %v", err)
	}
	if err := comments.Delete(ownerCtx, f.ws, deletedComment.ID, f.actor, "owner"); err != nil {
		t.Fatalf("delete comment: %v", err)
	}

	// 4. Active doc vs archived doc.
	activeDoc, err := docs.Create(ownerCtx, f.ws, f.actor, service.CreateDocInput{
		Title:   "OAuth 2.0 PKCE 接入指南",
		Content: "使用 S256 code_challenge 保护远程 MCP 授权码交换。",
	})
	if err != nil {
		t.Fatalf("create active doc: %v", err)
	}
	archivedDoc, err := docs.Create(ownerCtx, f.ws, f.actor, service.CreateDocInput{
		Title:   "Archived Legacy Spec",
		Content: "archived_only_keyword_999 should never appear",
	})
	if err != nil {
		t.Fatalf("create archived doc: %v", err)
	}
	if err := docs.Delete(ownerCtx, f.ws, archivedDoc.ID, f.actor, service.RoleOwner); err != nil {
		t.Fatalf("archive doc: %v", err)
	}

	// 5. Private chat vs shared workspace chat.
	privChat, err := chats.Create(ownerCtx, f.ws, f.owner, service.CreateChatInput{
		AgentID:    f.agent,
		Title:      "Owner 私人密钥讨论",
		Visibility: service.ChatVisibilityPrivate,
	})
	if err != nil {
		t.Fatalf("create private chat: %v", err)
	}
	if _, err := chats.SendMessage(ownerCtx, f.ws, f.owner, privChat.ID, service.SendChatMessageInput{
		Body: "这是仅限所有者可见的私密对话内容 ultra_private_phrase_777",
	}); err != nil {
		t.Fatalf("send private chat message: %v", err)
	}

	sharedChat, err := chats.Create(ownerCtx, f.ws, f.owner, service.CreateChatInput{
		AgentID:    f.agent,
		Title:      "团队共享架构评审",
		Visibility: service.ChatVisibilityWorkspace,
	})
	if err != nil {
		t.Fatalf("create shared chat: %v", err)
	}
	if _, err := chats.SendMessage(ownerCtx, f.ws, f.owner, sharedChat.ID, service.SendChatMessageInput{
		Body: "大家一起评审 team_shared_consensus_888 方案细节",
	}); err != nil {
		t.Fatalf("send shared chat message: %v", err)
	}

	// CJK 4-char substring match inside long continuous Chinese sentence + rune range verification.
	cjkRes, err := search.Search(t.Context(), f.ws, f.owner, service.SearchInput{Query: "签名验证"})
	if err != nil {
		t.Fatalf("search CJK: %v", err)
	}
	if len(cjkRes.Results) == 0 || cjkRes.Results[0].Kind != "issue" || cjkRes.Results[0].ID != iss.ID {
		t.Fatalf("expected issue match for CJK substring, got %+v", cjkRes.Results)
	}
	item := cjkRes.Results[0]
	if strings.Contains(item.Snippet, "<") || strings.Contains(item.Snippet, ">") {
		t.Fatalf("snippet must be plain text without HTML: %q", item.Snippet)
	}
	if len(item.MatchRanges) == 0 {
		t.Fatalf("expected non-empty rune match_ranges for %q", item.Snippet)
	}
	snippetRunes := []rune(item.Snippet)
	r0 := item.MatchRanges[0]
	if r0[0] < 0 || r0[1] > len(snippetRunes) || string(snippetRunes[r0[0]:r0[1]]) != "签名验证" {
		t.Fatalf("rune slice snippet[%d:%d] = %q, want 签名验证 (full snippet=%q)", r0[0], r0[1], string(snippetRunes[r0[0]:r0[1]]), item.Snippet)
	}

	// Multi-word English FTS match in any word order.
	enRes, err := search.Search(t.Context(), f.ws, f.owner, service.SearchInput{Query: "backoff retry webhook"})
	if err != nil || len(enRes.Results) == 0 || enRes.Results[0].ID != iss.ID {
		t.Fatalf("multi-word English search = %+v, %v", enRes.Results, err)
	}

	// Escaped ILIKE wildcards %, _, \ match ONLY literal occurrence, never everything.
	wildOnly, err := search.Search(t.Context(), f.ws, f.owner, service.SearchInput{Query: "100%_safe\\path"})
	if err != nil || len(wildOnly.Results) != 1 || wildOnly.Results[0].ID != iss.ID {
		t.Fatalf("escaped wildcard search = %+v, %v (want exactly 1 match)", wildOnly.Results, err)
	}
	percentOnly, err := search.Search(t.Context(), f.ws, f.owner, service.SearchInput{Query: "%%%"})
	if err != nil || len(percentOnly.Results) != 0 {
		t.Fatalf("pure percent query matched rows unexpectedly: %+v, %v", percentOnly.Results, err)
	}

	// Deleted comment and archived doc must be excluded; active comment and active doc found.
	delRes, err := search.Search(t.Context(), f.ws, f.owner, service.SearchInput{Query: "deleted_secret_token_xyz"})
	if err != nil || len(delRes.Results) != 0 {
		t.Fatalf("deleted comment leaked into search: %+v, %v", delRes.Results, err)
	}
	archRes, err := search.Search(t.Context(), f.ws, f.owner, service.SearchInput{Query: "archived_only_keyword_999"})
	if err != nil || len(archRes.Results) != 0 {
		t.Fatalf("archived doc leaked into search: %+v, %v", archRes.Results, err)
	}
	commRes, err := search.Search(t.Context(), f.ws, f.owner, service.SearchInput{Query: "回调验签", Category: "comment"})
	if err != nil || len(commRes.Results) != 1 || commRes.Results[0].ID != activeComment.ID {
		t.Fatalf("comment category search = %+v, %v", commRes.Results, err)
	}
	docRes, err := search.Search(t.Context(), f.ws, f.owner, service.SearchInput{Query: "PKCE", Category: "doc"})
	if err != nil || len(docRes.Results) != 1 || docRes.Results[0].DocID == nil || *docRes.Results[0].DocID != activeDoc.ID {
		t.Fatalf("doc category search = %+v, %v", docRes.Results, err)
	}

	// Strict Chat Privacy: owner sees private chat; peer does NOT see private chat; peer DOES see shared chat!
	ownerPriv, err := search.Search(t.Context(), f.ws, f.owner, service.SearchInput{Query: "ultra_private_phrase_777", Category: "chat"})
	if err != nil || len(ownerPriv.Results) != 1 || ownerPriv.Results[0].ChatID == nil || *ownerPriv.Results[0].ChatID != privChat.ID {
		t.Fatalf("owner private chat search = %+v, %v", ownerPriv.Results, err)
	}
	peerPriv, err := search.Search(t.Context(), f.ws, peer, service.SearchInput{Query: "ultra_private_phrase_777"})
	if err != nil || len(peerPriv.Results) != 0 {
		t.Fatalf("PRIVACY BREACH: peer saw owner's private chat: %+v", peerPriv.Results)
	}
	peerPrivTitle, err := search.Search(t.Context(), f.ws, peer, service.SearchInput{Query: "私人密钥讨论"})
	if err != nil || len(peerPrivTitle.Results) != 0 {
		t.Fatalf("PRIVACY BREACH: peer saw owner's private chat title: %+v", peerPrivTitle.Results)
	}
	peerShared, err := search.Search(t.Context(), f.ws, peer, service.SearchInput{Query: "team_shared_consensus_888", Category: "chat"})
	if err != nil || len(peerShared.Results) != 1 || peerShared.Results[0].ChatID == nil || *peerShared.Results[0].ChatID != sharedChat.ID {
		t.Fatalf("peer shared chat search = %+v, %v", peerShared.Results, err)
	}
}

func TestV100Phase4IMChannelsSignaturesDedupEchoAndOutbound(t *testing.T) {
	f := newRunFixture(t)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	var outboundMu sync.Mutex
	var outboundCalls []struct {
		Path string
		Auth string
		Body string
	}
	outboundSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		outboundMu.Lock()
		outboundCalls = append(outboundCalls, struct {
			Path string
			Auth string
			Body string
		}{
			Path: r.URL.RequestURI(),
			Auth: r.Header.Get("Authorization"),
			Body: string(raw),
		})
		outboundMu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer outboundSrv.Close()

	appURL, _ := url.Parse("https://baton.example.com")
	cfg := config.Config{
		Env:       "production",
		JWTSecret: []byte("0123456789abcdef0123456789abcdef"),
		AppURL:    *appURL,
	}
	chats := service.NewChatService(f.pool, f.q, clock, f.runs)
	imSvc := service.NewIMChannelService(f.pool, f.q, chats, cfg, clock, nil)
	imSvc.HTTPClient = outboundSrv.Client()
	imSvc.RunPollInterval = 15 * time.Millisecond
	t.Cleanup(imSvc.Close)

	peer := addPhase3Member(t, f, "phase4-im-peer@example.com", "member")

	bindFixture := func(channel, user uuid.UUID, sender string) {
		t.Helper()
		_, err := f.q.CreateIMSenderBinding(t.Context(), db.CreateIMSenderBindingParams{WorkspaceID: f.ws, ChannelID: channel, UserID: user, SenderID: sender, CreatedAt: now})
		if err != nil {
			t.Fatal(err)
		}
	}

	// 1. Configure Feishu channel & verify secret encryption + webhook_url visibility.
	feishuSecret := "feishu-signing-secret-001"
	feishuBotTok := "feishu-bot-token-001"
	feishuView, err := imSvc.UpsertChannel(t.Context(), f.ws, f.agent, peer, "member", "feishu", service.UpsertIMChannelInput{
		AppID:         new("cli_feishu_1"),
		BotToken:      new(feishuBotTok),
		SigningSecret: new(feishuSecret),
		BaseURL:       new(outboundSrv.URL),
	})
	if err != nil {
		t.Fatalf("upsert feishu channel: %v", err)
	}
	if !feishuView.HasBotToken || !feishuView.HasSigningSecret || !strings.HasPrefix(feishuView.WebhookURL, "https://baton.example.com/api/im/inbound/feishu/bat_im_") {
		t.Fatalf("unexpected feishu view: %+v", feishuView)
	}
	// Another non-admin member cannot see webhook_url; workspace owner CAN see webhook_url.
	otherPeer := addPhase3Member(t, f, "phase4-im-other@example.com", "member")
	otherList, err := imSvc.ListAgentChannels(t.Context(), f.ws, f.agent, otherPeer, "member")
	if err != nil || len(otherList) != 1 || otherList[0].WebhookURL != "" {
		t.Fatalf("expected webhook_url hidden from non-owner member, got %+v, %v", otherList, err)
	}
	ownerList, err := imSvc.ListAgentChannels(t.Context(), f.ws, f.agent, f.owner, "owner")
	if err != nil || len(ownerList) != 1 || ownerList[0].WebhookURL == "" {
		t.Fatalf("expected webhook_url visible to workspace owner, got %+v, %v", ownerList, err)
	}
	bindFixture(feishuView.ID, peer, "ou_sender")
	feishuToken := feishuView.WebhookURL[strings.LastIndex(feishuView.WebhookURL, "/")+1:]

	// Feishu challenge + signature check + bot echo ignore + valid message + dedup + outbound reply.
	chalRaw := []byte(`{"type":"url_verification","challenge":"feishu_chal_123","token":"feishu-signing-secret-001"}`)
	chalRes, err := imSvc.HandleInbound(t.Context(), service.IMInboundRequest{
		Method: http.MethodPost, Provider: "feishu", Token: feishuToken, RawBody: chalRaw,
	})
	if err != nil || chalRes.Challenge == nil || *chalRes.Challenge != "feishu_chal_123" {
		t.Fatalf("feishu challenge = %+v, %v", chalRes, err)
	}
	// Bad Feishu signature rejected BEFORE dedup.
	feishuMsgRaw := []byte(`{"schema":"2.0","header":{"event_id":"ev_1"},"event":{"sender":{"sender_type":"user","sender_id":{"open_id":"ou_sender"}},"message":{"chat_type":"p2p","message_id":"om_msg_1","chat_id":"oc_chat_1","message_type":"text","content":"{\"text\":\"@_user_1 请总结今日进度\"}"}}}`)
	badHeaders := http.Header{}
	badHeaders.Set("X-Lark-Request-Timestamp", "1700000000")
	badHeaders.Set("X-Lark-Request-Nonce", "n1")
	badHeaders.Set("X-Lark-Signature", "deadbeef")
	if _, err := imSvc.HandleInbound(t.Context(), service.IMInboundRequest{
		Method: http.MethodPost, Provider: "feishu", Token: feishuToken, Headers: badHeaders, RawBody: feishuMsgRaw,
	}); !errors.Is(err, service.ErrIMSignatureInvalid) {
		t.Fatalf("expected invalid feishu signature to fail, got %v", err)
	}

	signFeishu := func(raw []byte) http.Header {
		ts, nonce := "1700000000", "nonce-abc"
		sum := sha256.Sum256([]byte(ts + nonce + feishuSecret + string(raw)))
		h := http.Header{}
		h.Set("X-Lark-Request-Timestamp", ts)
		h.Set("X-Lark-Request-Nonce", nonce)
		h.Set("X-Lark-Signature", hex.EncodeToString(sum[:]))
		return h
	}
	// Bot echo ignored.
	botEchoRaw := []byte(`{"schema":"2.0","event":{"sender":{"sender_type":"app"},"message":{"message_id":"om_bot_1","chat_id":"oc_chat_1","content":"{\"text\":\"echo\"}"}}}`)
	echoRes, err := imSvc.HandleInbound(t.Context(), service.IMInboundRequest{
		Method: http.MethodPost, Provider: "feishu", Token: feishuToken, Headers: signFeishu(botEchoRaw), RawBody: botEchoRaw,
	})
	if err != nil || !echoRes.Ignored {
		t.Fatalf("expected feishu bot sender ignored, got %+v, %v", echoRes, err)
	}

	// Valid Feishu user message creates chat + run, and duplicate replay returns Duplicate=true.
	okRes, err := imSvc.HandleInbound(t.Context(), service.IMInboundRequest{
		Method: http.MethodPost, Provider: "feishu", Token: feishuToken, Headers: signFeishu(feishuMsgRaw), RawBody: feishuMsgRaw,
	})
	if err != nil || okRes.ChatID == nil || okRes.RunID == nil {
		t.Fatalf("feishu valid inbound = %+v, %v", okRes, err)
	}
	dupRes, err := imSvc.HandleInbound(t.Context(), service.IMInboundRequest{
		Method: http.MethodPost, Provider: "feishu", Token: feishuToken, Headers: signFeishu(feishuMsgRaw), RawBody: feishuMsgRaw,
	})
	if err != nil || !dupRes.Duplicate {
		t.Fatalf("expected duplicate feishu event detected, got %+v, %v", dupRes, err)
	}

	// Complete the queued chat run and verify async outbound delivery to Feishu API!
	completeTestChatRun(t, f, *okRes.ChatID, *okRes.RunID, "今日已完成全部核心模块。")
	waitForCondition(t, 2*time.Second, func() bool {
		outboundMu.Lock()
		defer outboundMu.Unlock()
		return len(outboundCalls) >= 1
	})
	outboundMu.Lock()
	gotFeishuOut := outboundCalls[0]
	outboundMu.Unlock()
	if gotFeishuOut.Auth != "Bearer "+feishuBotTok || !strings.Contains(gotFeishuOut.Body, "今日已完成全部核心模块") {
		t.Fatalf("unexpected feishu outbound call: %+v", gotFeishuOut)
	}

	// 2. Slack: HMAC-SHA256 + 5-min timestamp replay + bot_id echo ignore + thread session reuse.
	slackSecret := "slack-secret-xyz"
	slackView, err := imSvc.UpsertChannel(t.Context(), f.ws, f.agent, f.owner, "owner", "slack", service.UpsertIMChannelInput{
		BotToken:      new("xoxb-slack-bot"),
		SigningSecret: new(slackSecret),
		BaseURL:       new(outboundSrv.URL),
	})
	if err != nil {
		t.Fatal(err)
	}
	bindFixture(slackView.ID, f.owner, "U123")
	slackToken := slackView.WebhookURL[strings.LastIndex(slackView.WebhookURL, "/")+1:]
	signSlack := func(ts int64, raw []byte) http.Header {
		tsStr := strconv.FormatInt(ts, 10)
		mac := hmac.New(sha256.New, []byte(slackSecret))
		mac.Write([]byte("v0:" + tsStr + ":"))
		mac.Write(raw)
		h := http.Header{}
		h.Set("X-Slack-Request-Timestamp", tsStr)
		h.Set("X-Slack-Signature", "v0="+hex.EncodeToString(mac.Sum(nil)))
		return h
	}
	slackRaw := []byte(`{"type":"event_callback","event_id":"EvSlack1","event":{"type":"app_mention","user":"U123","text":"<@U999> check deployment","channel":"C111","ts":"1700.01","thread_ts":"1700.00"}}`)
	// Replay > 5 min old rejected.
	if _, err := imSvc.HandleInbound(t.Context(), service.IMInboundRequest{
		Method: http.MethodPost, Provider: "slack", Token: slackToken, Headers: signSlack(now.Add(-10*time.Minute).Unix(), slackRaw), RawBody: slackRaw,
	}); !errors.Is(err, service.ErrIMSignatureInvalid) {
		t.Fatalf("expected stale slack timestamp rejected, got %v", err)
	}
	// Bot echo ignored.
	slackBotRaw := []byte(`{"type":"event_callback","event_id":"EvBot","event":{"type":"message","bot_id":"B111","text":"bot reply","channel":"C111","ts":"1700.02"}}`)
	slackBotRes, err := imSvc.HandleInbound(t.Context(), service.IMInboundRequest{
		Method: http.MethodPost, Provider: "slack", Token: slackToken, Headers: signSlack(now.Unix(), slackBotRaw), RawBody: slackBotRaw,
	})
	if err != nil || !slackBotRes.Ignored {
		t.Fatalf("expected slack bot echo ignored, got %+v, %v", slackBotRes, err)
	}
	slackOK1, err := imSvc.HandleInbound(t.Context(), service.IMInboundRequest{
		Method: http.MethodPost, Provider: "slack", Token: slackToken, Headers: signSlack(now.Unix(), slackRaw), RawBody: slackRaw,
	})
	if err != nil || slackOK1.ChatID == nil {
		t.Fatalf("slack inbound 1 = %+v, %v", slackOK1, err)
	}
	// Second message in same Slack thread reuses the exact same ChatID!
	slackRaw2 := []byte(`{"type":"event_callback","event_id":"EvSlack2","event":{"type":"app_mention","user":"U123","text":"<@U999> follow up in thread","channel":"C111","ts":"1700.05","thread_ts":"1700.00"}}`)
	slackOK2, err := imSvc.HandleInbound(t.Context(), service.IMInboundRequest{
		Method: http.MethodPost, Provider: "slack", Token: slackToken, Headers: signSlack(now.Unix(), slackRaw2), RawBody: slackRaw2,
	})
	if err != nil || slackOK2.ChatID == nil || *slackOK2.ChatID != *slackOK1.ChatID {
		t.Fatalf("expected same Slack thread to reuse chat %v, got %+v, %v", *slackOK1.ChatID, slackOK2, err)
	}

	// 3. Telegram: secret token header + is_bot ignore.
	tgSecret := "tg-secret-token"
	tgView, err := imSvc.UpsertChannel(t.Context(), f.ws, f.agent, f.owner, "owner", "telegram", service.UpsertIMChannelInput{
		BotToken:      new("12345:tg-bot"),
		SigningSecret: new(tgSecret),
		BaseURL:       new(outboundSrv.URL),
	})
	if err != nil {
		t.Fatal(err)
	}
	bindFixture(tgView.ID, f.owner, "42")
	tgToken := tgView.WebhookURL[strings.LastIndex(tgView.WebhookURL, "/")+1:]
	tgRaw := []byte(`{"update_id":9001,"message":{"message_id":1,"from":{"id":42,"is_bot":false},"chat":{"type":"private","id":42},"text":"hello from telegram"}}`)
	if _, err := imSvc.HandleInbound(t.Context(), service.IMInboundRequest{
		Method: http.MethodPost, Provider: "telegram", Token: tgToken, Headers: http.Header{"X-Telegram-Bot-Api-Secret-Token": []string{"wrong"}}, RawBody: tgRaw,
	}); !errors.Is(err, service.ErrIMSignatureInvalid) {
		t.Fatalf("expected invalid telegram secret rejected, got %v", err)
	}
	tgBotRaw := []byte(`{"update_id":9002,"message":{"message_id":2,"from":{"id":99,"is_bot":true},"chat":{"id":-10088},"text":"bot self"}}`)
	tgBotRes, err := imSvc.HandleInbound(t.Context(), service.IMInboundRequest{
		Method: http.MethodPost, Provider: "telegram", Token: tgToken, Headers: http.Header{"X-Telegram-Bot-Api-Secret-Token": []string{tgSecret}}, RawBody: tgBotRaw,
	})
	if err != nil || !tgBotRes.Ignored {
		t.Fatalf("expected telegram bot ignored, got %+v, %v", tgBotRes, err)
	}
	tgOK, err := imSvc.HandleInbound(t.Context(), service.IMInboundRequest{
		Method: http.MethodPost, Provider: "telegram", Token: tgToken, Headers: http.Header{"X-Telegram-Bot-Api-Secret-Token": []string{tgSecret}}, RawBody: tgRaw,
	})
	if err != nil || tgOK.ChatID == nil {
		t.Fatalf("telegram inbound = %+v, %v", tgOK, err)
	}

	// 4. DingTalk: base64(hmac_sha256(secret, timestamp + "\n" + secret)).
	dtSecret := "dingtalk-secret-key"
	dtView, err := imSvc.UpsertChannel(t.Context(), f.ws, f.agent, f.owner, "owner", "dingtalk", service.UpsertIMChannelInput{
		SigningSecret: new(dtSecret),
		BaseURL:       new(outboundSrv.URL + "/dingtalk/send"),
	})
	if err != nil {
		t.Fatal(err)
	}
	bindFixture(dtView.ID, f.owner, "sender")
	dtToken := dtView.WebhookURL[strings.LastIndex(dtView.WebhookURL, "/")+1:]
	dtTS := strconv.FormatInt(now.UnixMilli(), 10)
	dtMac := hmac.New(sha256.New, []byte(dtSecret))
	dtMac.Write([]byte(dtTS + "\n" + dtSecret))
	dtSign := base64.StdEncoding.EncodeToString(dtMac.Sum(nil))
	dtRaw := []byte(`{"msgId":"dt_msg_1","senderId":"sender","conversationType":"1","conversationId":"cid_ding_1","text":{"content":"钉钉消息测试"}}`)
	dtHeaders := http.Header{}
	dtHeaders.Set("timestamp", dtTS)
	dtHeaders.Set("sign", dtSign)
	dtOK, err := imSvc.HandleInbound(t.Context(), service.IMInboundRequest{
		Method: http.MethodPost, Provider: "dingtalk", Token: dtToken, Headers: dtHeaders, RawBody: dtRaw,
	})
	if err != nil || dtOK.ChatID == nil {
		t.Fatalf("dingtalk inbound = %+v, %v", dtOK, err)
	}

	// 5. WeCom: GET echostr & POST sha1 sorted [signingSecret, timestamp, nonce].
	wcSecret := "wecom-token-secret"
	wcView, err := imSvc.UpsertChannel(t.Context(), f.ws, f.agent, f.owner, "owner", "wecom", service.UpsertIMChannelInput{
		BotToken:      new("wecom-key"),
		SigningSecret: new(wcSecret),
		BaseURL:       new(outboundSrv.URL),
	})
	if err != nil {
		t.Fatal(err)
	}
	bindFixture(wcView.ID, f.owner, "member")
	wcToken := wcView.WebhookURL[strings.LastIndex(wcView.WebhookURL, "/")+1:]
	wcParts := []string{wcSecret, "1700000123", "nonce99"}
	slices.Sort(wcParts)
	wcSum := sha1.Sum([]byte(strings.Join(wcParts, "")))
	wcSig := hex.EncodeToString(wcSum[:])
	wcQuery := url.Values{
		"msg_signature": []string{wcSig},
		"timestamp":     []string{"1700000123"},
		"nonce":         []string{"nonce99"},
		"echostr":       []string{"wecom_echo_ok"},
	}
	wcGet, err := imSvc.HandleInbound(t.Context(), service.IMInboundRequest{
		Method: http.MethodGet, Provider: "wecom", Token: wcToken, Query: wcQuery,
	})
	if err != nil || wcGet.PlainText == nil || *wcGet.PlainText != "wecom_echo_ok" {
		t.Fatalf("wecom GET echostr = %+v, %v", wcGet, err)
	}
	wcPostRaw := []byte(`{"msgid":"wc_101","chattype":"single","from":{"userid":"member"},"text":{"content":"企业微信群消息"}}`)
	wcPost, err := imSvc.HandleInbound(t.Context(), service.IMInboundRequest{
		Method: http.MethodPost, Provider: "wecom", Token: wcToken, Query: wcQuery, RawBody: wcPostRaw,
	})
	if err != nil || wcPost.ChatID == nil {
		t.Fatalf("wecom POST = %+v, %v", wcPost, err)
	}
}

func TestV100Phase4AutopilotMultiConditionsAntiLoopAndHandoffDedup(t *testing.T) {
	f := newRunFixture(t)
	now := statusNow
	clock := func() time.Time { return now }

	publisher := &testutil.RecordingPublisher{}
	statuses := service.NewStatusService(f.pool, f.q, clock, service.StatusUsage{})
	issues := service.NewIssueService(f.pool, f.q, clock, statuses, &service.IssueDeleteHooks{RunService: f.runs})
	issues.SetPublisher(publisher)
	comments := service.NewCommentService(f.pool, f.q, clock, service.CommentHooks{})
	comments.Runs = f.runs
	comments.SetPublisher(publisher)
	workflows := service.NewWorkflowService(f.pool, f.q, clock, statuses, service.WorkflowUsage{})
	projects := service.NewProjectService(f.pool, f.q, clock, nil)
	autopilots := service.NewAutopilotService(f.pool, f.q, issues, clock, nil)
	autopilots.SetPublisher(publisher)
	comments.Autopilots = autopilots

	ownerCtx := service.WithMemberActor(t.Context(), f.owner)

	// Phrase < 3 runes rejected.
	if _, err := autopilots.Create(ownerCtx, f.ws, f.owner, service.CreateAutopilotInput{
		Name:        "Short Phrase",
		TriggerKind: "comment_phrase",
		Conditions: &service.AutopilotConditions{
			CommentTrigger: &service.AutopilotCommentTrigger{Enabled: true, Phrase: "ab"},
		},
	}); err == nil {
		t.Fatal("expected < 3 rune comment phrase to fail validation")
	}

	// Create a second agent so we can test both handoff deduplication (same agent) and non-duplicate firing (different agent).
	secondAgent, err := service.NewAgentService(f.pool, f.q, clock).Create(ownerCtx, f.ws, f.owner, service.AgentInput{
		Name:      new("QA Verifier"),
		RuntimeID: new(pgconv.UUID(f.claim.RuntimeID)),
	})
	if err != nil {
		t.Fatal(err)
	}

	// Create workflow where moving into "in_progress" hands off to f.agent!
	wf, err := workflows.Create(ownerCtx, f.ws, f.owner, service.WorkflowInput{
		Name: "Handoff WF",
		Steps: []service.Step{
			{StatusKey: "backlog", Handler: service.StepHandler{Type: "none"}},
			{StatusKey: "todo", Handler: service.StepHandler{Type: "none"}},
			{StatusKey: "in_progress", Handler: service.StepHandler{Type: service.ActorAgent, ID: &f.agent}},
			{StatusKey: "in_review", Handler: service.StepHandler{Type: "none"}},
			{StatusKey: "done", Handler: service.StepHandler{Type: "none"}},
			{StatusKey: "cancelled", Handler: service.StepHandler{Type: "none"}},
		},
	})
	if err != nil {
		t.Fatalf("create workflow: %v", err)
	}
	proj, err := projects.Create(ownerCtx, f.ws, f.owner, service.ProjectInput{
		Name:       new("Autopilot Project"),
		WorkflowID: &wf.ID,
	})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}

	// Autopilot A targets f.agent on todo -> in_progress (MUST be skipped when workflow handoff already queues f.agent!).
	apSameAssignee, err := autopilots.Create(ownerCtx, f.ws, f.owner, service.CreateAutopilotInput{
		Name:         "Duplicate With Handoff",
		TriggerKind:  "issue_status",
		ProjectID:    &proj.ID,
		AssigneeType: service.ActorAgent,
		AssigneeID:   &f.agent,
		Conditions: &service.AutopilotConditions{
			StatusTrigger: &service.AutopilotStatusTrigger{
				Enabled:       true,
				FromStatusKey: "todo",
				ToStatusKey:   "in_progress",
			},
		},
		IssueTitleTemplate: "Should skip {{issue.identifier}}",
	})
	if err != nil {
		t.Fatalf("create apSameAssignee: %v", err)
	}

	// Autopilot B is a multi-trigger autopilot targeting secondAgent on status_trigger (in_progress) AND comment_trigger ("/run-qa").
	apMulti, err := autopilots.Create(ownerCtx, f.ws, f.owner, service.CreateAutopilotInput{
		Name:           "Multi QA Autopilot",
		TriggerKind:    "multi",
		CronExpression: "0 9 * * *",
		ProjectID:      &proj.ID,
		AssigneeType:   service.ActorAgent,
		AssigneeID:     &secondAgent.ID,
		Conditions: &service.AutopilotConditions{
			EnableSchedule: true,
			EnableWebhook:  true,
			StatusTrigger: &service.AutopilotStatusTrigger{
				Enabled:       true,
				FromStatusKey: "todo",
				ToStatusKey:   "in_progress",
			},
			CommentTrigger: &service.AutopilotCommentTrigger{
				Enabled: true,
				Phrase:  "/run-qa",
			},
		},
		IssueTitleTemplate: "QA follow-up for {{issue.identifier}}",
	})
	if err != nil {
		t.Fatalf("create apMulti: %v", err)
	}

	srcIssue, err := issues.Create(ownerCtx, f.ws, f.actor, service.IssueInput{
		Title:     new("Feature Implementation"),
		ProjectID: new(pgconv.UUID(proj.ID)),
	})
	if err != nil {
		t.Fatalf("create srcIssue: %v", err)
	}

	// Move srcIssue from todo -> in_progress as human member:
	// - Workflow handoff queues run for f.agent -> apSameAssignee MUST NOT fire!
	// - apMulti targets secondAgent -> apMulti MUST fire with trigger_source="status_change" and source_issue_id=srcIssue.ID!
	if _, err := issues.Move(ownerCtx, f.ws, srcIssue.Identifier, service.IssueMoveInput{StatusKey: "in_progress"}); err != nil {
		t.Fatalf("move issue: %v", err)
	}

	sameRuns, err := autopilots.ListRuns(ownerCtx, f.ws, apSameAssignee.ID, 10)
	if err != nil || len(sameRuns) != 0 {
		t.Fatalf("expected apSameAssignee skipped due to workflow handoff dedup, got %+v, %v", sameRuns, err)
	}
	multiRuns, err := autopilots.ListRuns(ownerCtx, f.ws, apMulti.ID, 10)
	if err != nil || len(multiRuns) != 1 {
		t.Fatalf("expected apMulti to fire once on status_change, got %+v, %v", multiRuns, err)
	}
	if multiRuns[0].TriggerSource != "status_change" || multiRuns[0].SourceIssueID == nil || *multiRuns[0].SourceIssueID != srcIssue.ID {
		t.Fatalf("unexpected status_change provenance: %+v", multiRuns[0])
	}

	// Anti-loop: Agent posting a comment with "/run-qa" MUST NOT fire apMulti!
	agentActor := service.Actor{Type: service.ActorAgent, ID: f.agent}
	var claimedBundle *protocol.RunExecutionBundle
	for range 2 {
		b := f.claimCollaborationRun(t)
		if b.Issue.ID == srcIssue.ID && b.Agent.ID == f.agent {
			claimedBundle = b
			break
		}
		if _, err := f.runs.FinishRun(t.Context(), f.ws, f.owner, b.Run.ID, f.finishRequest("completed", "")); err != nil {
			t.Fatalf("finish other run: %v", err)
		}
	}
	if claimedBundle == nil {
		t.Fatal("did not claim srcIssue run for f.agent")
	}
	principal, err := f.runs.AuthenticateRunToken(t.Context(), claimedBundle.RunToken)
	if err != nil {
		t.Fatalf("authenticate run token: %v", err)
	}
	agentCtx := service.WithRunPrincipal(t.Context(), principal, claimedBundle.RunToken)
	if _, err := comments.Create(agentCtx, f.ws, srcIssue.Identifier, agentActor, service.CreateCommentInput{
		Body: "Agent completed check /run-qa",
	}); err != nil {
		t.Fatalf("agent create comment: %v", err)
	}
	multiRunsAfterAgent, err := autopilots.ListRuns(ownerCtx, f.ws, apMulti.ID, 10)
	if err != nil || len(multiRunsAfterAgent) != 1 {
		t.Fatalf("ANTI-LOOP BREACH: agent comment triggered autopilot: %+v, %v", multiRunsAfterAgent, err)
	}
	if _, err := f.runs.FinishRun(t.Context(), f.ws, f.owner, claimedBundle.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatalf("finish claimed run: %v", err)
	}

	// Human member posting comment with "/run-qa" DOES fire apMulti with trigger_source="comment_phrase" & source_comment_id!
	humanComm, err := comments.Create(ownerCtx, f.ws, srcIssue.Identifier, f.actor, service.CreateCommentInput{
		Body: "Please execute /run-qa suite on staging",
	})
	if err != nil {
		t.Fatalf("human create comment: %v", err)
	}
	multiRunsAfterHuman, err := autopilots.ListRuns(ownerCtx, f.ws, apMulti.ID, 10)
	if err != nil || len(multiRunsAfterHuman) != 2 {
		t.Fatalf("expected 2 runs after human comment_phrase, got %+v, %v", multiRunsAfterHuman, err)
	}
	latest := multiRunsAfterHuman[0]
	for _, r := range multiRunsAfterHuman {
		if r.TriggerSource == "comment_phrase" {
			latest = r
			break
		}
	}
	if latest.TriggerSource != "comment_phrase" ||
		latest.SourceIssueID == nil || *latest.SourceIssueID != srcIssue.ID ||
		latest.SourceCommentID == nil || *latest.SourceCommentID != humanComm.ID {
		t.Fatalf("unexpected comment_phrase provenance: %+v", latest)
	}
}

func TestV100Phase4MCPOAuthPKCEAndRunHeaderInjection(t *testing.T) {
	f := newRunFixture(t)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	var expectedCodeChallenge string
	var refreshCalls int
	oauthIdP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		grantType := r.Form.Get("grant_type")
		switch grantType {
		case "authorization_code":
			verifier := r.Form.Get("code_verifier")
			sum := sha256.Sum256([]byte(verifier))
			gotChallenge := base64.RawURLEncoding.EncodeToString(sum[:])
			if gotChallenge != expectedCodeChallenge || r.Form.Get("client_secret") != "top-secret-client-sec" {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "mcp_access_initial_111",
				"refresh_token": "mcp_refresh_token_222",
				"token_type":    "Bearer",
				"expires_in":    600,
			})
		case "refresh_token":
			if r.Form.Get("refresh_token") != "mcp_refresh_token_222" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			mu.Lock()
			refreshCalls++
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "mcp_access_refreshed_333",
				"refresh_token": "mcp_refresh_token_444",
				"token_type":    "Bearer",
				"expires_in":    3600,
			})
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer oauthIdP.Close()

	mcpSvc := service.NewMCPService(f.pool, f.q, clock)
	// The fixture and its agent secrets share the test workspace master key.
	var jwtKey []byte

	// SSRF validation in production WITHOUT OAuthHTTPClient rejects http://127.0.0.1 and https://10.0.0.1!
	mcpSvc.SetOAuthConfig(jwtKey, "production", false, nil)
	if _, err := mcpSvc.Create(t.Context(), f.ws, f.owner, service.MCPInput{
		Name:          new("ssrf_loopback"),
		Transport:     new("http"),
		URL:           new("https://mcp.example.com/sse"),
		OAuthEnabled:  new(true),
		OAuthClientID: new("cid"),
		OAuthAuthURL:  new("http://127.0.0.1:8080/authorize"),
		OAuthTokenURL: new("https://auth.example.com/token"),
	}); err == nil {
		t.Fatal("expected http://127.0.0.1 oauth_auth_url rejected in production when OAuthHTTPClient is nil")
	}
	if _, err := mcpSvc.Create(t.Context(), f.ws, f.owner, service.MCPInput{
		Name:          new("ssrf_private"),
		Transport:     new("http"),
		URL:           new("https://mcp.example.com/sse"),
		OAuthEnabled:  new(true),
		OAuthClientID: new("cid"),
		OAuthAuthURL:  new("https://10.0.0.1/authorize"),
		OAuthTokenURL: new("https://auth.example.com/token"),
	}); err == nil {
		t.Fatal("expected private IP oauth_auth_url rejected in production")
	}

	// Inject OAuthHTTPClient for deterministic local IdP testing.
	mcpSvc.SetOAuthConfig(jwtKey, "production", false, oauthIdP.Client())
	f.runs.MCP = mcpSvc

	srvView, err := mcpSvc.Create(t.Context(), f.ws, f.owner, service.MCPInput{
		Name:              new("linear_remote"),
		Transport:         new("http"),
		URL:               new("https://mcp.linear.example/mcp"),
		Headers:           map[string]*string{"X-Custom": new("static-val")},
		OAuthEnabled:      new(true),
		OAuthClientID:     new("linear-client-id"),
		OAuthClientSecret: new("top-secret-client-sec"),
		OAuthAuthURL:      new(oauthIdP.URL + "/authorize"),
		OAuthTokenURL:     new(oauthIdP.URL + "/token"),
		OAuthScopes:       new("read write"),
	})
	if err != nil {
		t.Fatalf("create OAuth MCP server: %v", err)
	}
	if !srvView.OAuthEnabled || srvView.OAuthStatus != "none" {
		t.Fatalf("unexpected initial MCP view: %+v", srvView)
	}
	if _, err := mcpSvc.Assign(t.Context(), f.ws, f.agent, srvView.ID, true); err != nil {
		t.Fatal(err)
	}

	// Start PKCE OAuth flow.
	redirectURI := "https://baton.example.com/api/mcp/oauth/callback"
	startRes, err := mcpSvc.StartOAuth(t.Context(), f.ws, srvView.ID, f.owner, redirectURI, "settings")
	if err != nil {
		t.Fatalf("StartOAuth: %v", err)
	}
	parsedAuth, err := url.Parse(startRes.AuthorizeURL)
	if err != nil {
		t.Fatal(err)
	}
	if parsedAuth.Query().Get("code_challenge_method") != "S256" || parsedAuth.Query().Get("state") != startRes.State {
		t.Fatalf("unexpected authorize_url query: %s", startRes.AuthorizeURL)
	}
	expectedCodeChallenge = parsedAuth.Query().Get("code_challenge")

	// Another user attempting to complete callback is rejected with ErrMCPOAuthForbidden (and does NOT consume owner's state!).
	peer := addPhase3Member(t, f, "mcp-peer@example.com", "member")
	if _, err := mcpSvc.CompleteOAuthCallback(t.Context(), peer, startRes.State, "auth-code-1", redirectURI); !errors.Is(err, service.ErrMCPOAuthForbidden) {
		t.Fatalf("expected peer callback forbidden, got %v", err)
	}

	// Owner completes callback; second replay of state fails with ErrMCPOAuthStateInvalid.
	cbRes, err := mcpSvc.CompleteOAuthCallback(t.Context(), f.owner, startRes.State, "auth-code-1", redirectURI)
	if err != nil || cbRes.Status != "connected" || cbRes.MCPServerID != srvView.ID {
		t.Fatalf("CompleteOAuthCallback = %+v, %v", cbRes, err)
	}
	if _, err := mcpSvc.CompleteOAuthCallback(t.Context(), f.owner, startRes.State, "auth-code-1", redirectURI); !errors.Is(err, service.ErrMCPOAuthStateInvalid) {
		t.Fatalf("expected replayed state rejected, got %v", err)
	}

	// Verify run config injects Authorization Bearer initial token while preserving X-Custom!
	wsMCP, _, err := mcpSvc.LoadAgentMCPLayersForRun(t.Context(), f.ws, f.agent)
	if err != nil || len(wsMCP) != 1 {
		t.Fatalf("LoadAgentMCPLayersForRun = %+v, %v", wsMCP, err)
	}
	if wsMCP[0].Headers["Authorization"] != "Bearer mcp_access_initial_111" || wsMCP[0].Headers["X-Custom"] != "static-val" {
		t.Fatalf("unexpected injected run headers: %+v", wsMCP[0].Headers)
	}

	security := service.NewSecurityService(f.pool, f.q, clock)
	if _, err := security.RotateDEK(t.Context(), f.ws, service.RoleOwner); err != nil {
		t.Fatal(err)
	}

	// Advance clock past token expiry (10m) and verify automatic refresh under row lock injects refreshed token!
	advance(15 * time.Minute)
	wsMCPRefreshed, _, err := mcpSvc.LoadAgentMCPLayersForRun(t.Context(), f.ws, f.agent)
	if err != nil || len(wsMCPRefreshed) != 1 {
		t.Fatalf("LoadAgentMCPLayersForRun after expiry = %+v, %v", wsMCPRefreshed, err)
	}
	if wsMCPRefreshed[0].Headers["Authorization"] != "Bearer mcp_access_refreshed_333" {
		t.Fatalf("expected refreshed Bearer token, got %+v", wsMCPRefreshed[0].Headers)
	}
	mu.Lock()
	gotRefreshes := refreshCalls
	mu.Unlock()
	if gotRefreshes != 1 {
		t.Fatalf("refreshCalls = %d, want 1", gotRefreshes)
	}

	// Disconnect clears tokens and sets status="none".
	disconnected, err := mcpSvc.DisconnectOAuth(t.Context(), f.ws, srvView.ID)
	if err != nil || disconnected.OAuthStatus != "none" || disconnected.OAuthExpiresAt != nil {
		t.Fatalf("DisconnectOAuth = %+v, %v", disconnected, err)
	}
	wsMCPAfterDisc, _, err := mcpSvc.LoadAgentMCPLayersForRun(t.Context(), f.ws, f.agent)
	if err != nil || len(wsMCPAfterDisc) != 1 {
		t.Fatal(err)
	}
	if _, hasAuth := wsMCPAfterDisc[0].Headers["Authorization"]; hasAuth {
		t.Fatalf("expected Authorization header removed after disconnect, got %+v", wsMCPAfterDisc[0].Headers)
	}
}

func TestV100Phase4ChatSuggestionsLanguageAndVisibility(t *testing.T) {
	f := newRunFixture(t)
	clock := func() time.Time { return statusNow }
	chats := service.NewChatService(f.pool, f.q, clock, f.runs)
	peer := addPhase3Member(t, f, "sug-peer@example.com", "member")

	privChat, err := chats.Create(t.Context(), f.ws, f.owner, service.CreateChatInput{
		AgentID:    f.agent,
		Title:      "数据库索引优化方案",
		Visibility: service.ChatVisibilityPrivate,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Non-owner cannot read private chat suggestions.
	if _, err := chats.Suggestions(t.Context(), f.ws, peer, privChat.ID); !errors.Is(err, service.ErrChatNotFound) {
		t.Fatalf("expected ErrChatNotFound for peer on private chat, got %v", err)
	}

	// Empty chat -> empty suggestions.
	emptySugs, err := chats.Suggestions(t.Context(), f.ws, f.owner, privChat.ID)
	if err != nil || len(emptySugs.Suggestions) != 0 {
		t.Fatalf("expected 0 suggestions on empty chat, got %+v, %v", emptySugs, err)
	}

	// Send message -> run is queued/active -> returns empty suggestions while run is active!
	sent, err := chats.SendMessage(t.Context(), f.ws, f.owner, privChat.ID, service.SendChatMessageInput{
		Body: "请给出 PostgreSQL 全文检索索引方案",
	})
	if err != nil || sent.Run == nil {
		t.Fatalf("send message: %+v, %v", sent, err)
	}
	activeSugs, err := chats.Suggestions(t.Context(), f.ws, f.owner, privChat.ID)
	if err != nil || len(activeSugs.Suggestions) != 0 {
		t.Fatalf("expected 0 suggestions while run is unfinished, got %+v, %v", activeSugs, err)
	}

	reply := "## 索引迁移方案\n1. 添加 GIN 索引"
	completeTestChatRun(t, f, privChat.ID, sent.Run.ID, reply+"\n\n<baton-followups>\n怎样验证 GIN 索引生效？\n如何回滚索引迁移？\n</baton-followups>")
	cjkSugs, err := chats.Suggestions(t.Context(), f.ws, f.owner, privChat.ID)
	wantCJK := []service.ChatSuggestion{
		{ID: "followup-1", Label: "怎样验证 GIN 索引生效？", Prompt: "怎样验证 GIN 索引生效？"},
		{ID: "followup-2", Label: "如何回滚索引迁移？", Prompt: "如何回滚索引迁移？"},
	}
	if err != nil || !slices.Equal(cjkSugs.Suggestions, wantCJK) {
		t.Fatalf("Suggestions = %+v, %v, want %+v", cjkSugs, err, wantCJK)
	}
	detail, err := chats.Get(t.Context(), f.ws, f.owner, privChat.ID, service.ChatGetInput{})
	if err != nil {
		t.Fatal(err)
	}
	assistant := slices.IndexFunc(detail.Messages, func(msg db.ChatMessage) bool { return msg.Role == "assistant" })
	if assistant < 0 || detail.Messages[assistant].Body != reply {
		t.Fatalf("stored messages = %+v, want assistant body %q", detail.Messages, reply)
	}

	// Shared English chat -> peer CAN read suggestions, and suggestions are in English!
	enChat, err := chats.Create(t.Context(), f.ws, f.owner, service.CreateChatInput{
		AgentID:    f.agent,
		Title:      "API Rate Limiter Design",
		Visibility: service.ChatVisibilityWorkspace,
	})
	if err != nil {
		t.Fatal(err)
	}
	enSent, err := chats.SendMessage(t.Context(), f.ws, f.owner, enChat.ID, service.SendChatMessageInput{
		Body: "How should we implement token bucket rate limiting?",
	})
	if err != nil || enSent.Run == nil {
		t.Fatal(err)
	}
	completeTestChatRun(t, f, enChat.ID, enSent.Run.ID, "## Token Bucket Implementation\n1. Track tokens per tenant.\n\n<baton-followups>\nHow can I test burst traffic?\n</baton-followups>")
	enSugs, err := chats.Suggestions(t.Context(), f.ws, peer, enChat.ID)
	wantEN := []service.ChatSuggestion{{ID: "followup-1", Label: "How can I test burst traffic?", Prompt: "How can I test burst traffic?"}}
	if err != nil || !slices.Equal(enSugs.Suggestions, wantEN) {
		t.Fatalf("shared chat suggestions = %+v, %v, want %+v", enSugs, err, wantEN)
	}

	next, err := chats.SendMessage(t.Context(), f.ws, f.owner, enChat.ID, service.SendChatMessageInput{Body: "How can I test burst traffic?"})
	if err != nil || next.Run == nil {
		t.Fatalf("send second message: %+v, %v", next, err)
	}
	completeTestChatRun(t, f, enChat.ID, next.Run.ID, "Use a load generator to send requests above the burst capacity.")
	noFollowUps, err := chats.Suggestions(t.Context(), f.ws, peer, enChat.ID)
	if err != nil || len(noFollowUps.Suggestions) != 0 {
		t.Fatalf("suggestions for reply without follow-ups = %#v, %v, want none", noFollowUps, err)
	}
}

func completeTestChatRun(t *testing.T, f runFixture, chatID, runID uuid.UUID, replyText string) {
	t.Helper()
	ctx := t.Context()
	bundle := f.claimCollaborationRun(t)
	if bundle.Run.ID != runID {
		t.Fatalf("claim chat run %s = %+v", runID, bundle)
	}
	if _, err := f.runs.StartRun(ctx, f.ws, f.owner, runID, protocol.StartRunRequest{
		RuntimeID:  f.claim.RuntimeID,
		Generation: f.claim.Generation,
	}); err != nil {
		t.Fatalf("start chat run: %v", err)
	}
	evPayload, _ := json.Marshal(map[string]any{"type": "block", "text": replyText})
	if _, err := f.runs.IngestEvents(ctx, f.ws, f.owner, runID, protocol.EventsBatchRequest{
		RuntimeID:  f.claim.RuntimeID,
		Generation: f.claim.Generation,
		Events:     []protocol.RunEventItem{{Seq: 1, Kind: "message", Payload: evPayload}},
	}); err != nil {
		t.Fatalf("ingest chat run message: %v", err)
	}
	req := f.finishRequest("completed", "")
	req.SessionID = "chat-session"
	req.FinalText = replyText
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, runID, req); err != nil {
		t.Fatalf("finish chat run: %v", err)
	}
	_ = chatID
}

func waitForCondition(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("timed out waiting for condition")
}
