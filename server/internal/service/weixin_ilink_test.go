package service_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"baton/server/internal/config"
	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

func TestWeixinTokenEncryptionRoundTrip(t *testing.T) {
	t.Parallel()
	secret := []byte("0123456789abcdef0123456789abcdef")
	plain := "ilink_bot_secret_token_987654321"
	enc1, err := service.EncryptWeixinToken(secret, plain)
	if err != nil {
		t.Fatalf("encrypt 1: %v", err)
	}
	enc2, err := service.EncryptWeixinToken(secret, plain)
	if err != nil {
		t.Fatalf("encrypt 2: %v", err)
	}
	if enc1 == enc2 {
		t.Fatal("expected distinct random nonces to produce distinct ciphertexts")
	}
	if strings.Contains(enc1, plain) {
		t.Fatal("ciphertext must not contain plaintext token")
	}
	got, err := service.DecryptWeixinToken(secret, enc1)
	if err != nil || got != plain {
		t.Fatalf("decrypt = %q, %v; want %q", got, err, plain)
	}
	if _, err := service.DecryptWeixinToken([]byte("different-secret-0123456789abcdef"), enc1); err == nil {
		t.Fatal("expected decryption with wrong key to fail")
	}
	if _, err := service.DecryptWeixinToken(secret, "not-valid-base64!!!"); err == nil {
		t.Fatal("expected decryption of invalid base64 to fail")
	}
}

func TestWeixinGenerateQRSVGAndChunking(t *testing.T) {
	t.Parallel()
	svg, err := service.GenerateQRSVG("https://weixin.qq.com/x/baton-test")
	if err != nil {
		t.Fatalf("GenerateQRSVG: %v", err)
	}
	for _, want := range []string{`<svg xmlns="http://www.w3.org/2000/svg"`, `viewBox="0 0 `, `shape-rendering="crispEdges"`, `fill="#fff"`, `fill="#000"`, `</svg>`} {
		if !strings.Contains(svg, want) {
			t.Fatalf("svg missing %q: %s", want, svg[:min(len(svg), 200)])
		}
	}
	if _, err := service.GenerateQRSVG("   "); err == nil {
		t.Fatal("expected empty QR content to fail")
	}

	longReply := strings.Repeat("中文回复测试内容", 300) // 2400 runes
	chunks := service.ChunkWeixinReply(longReply, 1800)
	if len(chunks) != 2 {
		t.Fatalf("chunks = %d, want 2", len(chunks))
	}
	for i, c := range chunks {
		if !utf8.ValidString(c) {
			t.Fatalf("chunk %d invalid UTF-8", i)
		}
		if utf8.RuneCountInString(c) > 1800 {
			t.Fatalf("chunk %d too long: %d runes", i, utf8.RuneCountInString(c))
		}
	}
	if strings.Join(chunks, "") != longReply {
		t.Fatal("rejoined chunks do not match original text")
	}
}

type fakeILinkSend struct {
	ToUserID     string
	ContextToken string
	Text         string
	AuthHeader   string
	AuthType     string
	WechatUIN    string
}

func TestWeixinQRFlowAndBridgeEndToEnd(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	q := db.New(pool)
	clock := &testutil.Clock{}
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	nowFn := func() time.Time { return now }
	_ = clock

	user, err := q.CreateUser(t.Context(), db.CreateUserParams{Email: "weixin-owner@example.com", Name: "Weixin Owner"})
	if err != nil {
		t.Fatal(err)
	}
	wsRow, err := service.NewWorkspaceService(pool, q, nowFn).Create(t.Context(), user.ID, service.CreateWorkspaceInput{
		Name: "Weixin WS", Slug: "weixin-ws", IssuePrefix: "WXS",
	})
	if err != nil {
		t.Fatal(err)
	}
	ws, owner := wsRow.ID, user.ID
	agents := service.NewAgentService(pool, q, nowFn)
	agent, err := agents.Create(t.Context(), ws, owner, service.AgentInput{Name: new("领航助手")})
	if err != nil {
		t.Fatal(err)
	}
	runs := service.NewRunService(pool, q, nowFn)
	chats := service.NewChatService(pool, q, nowFn, runs)

	const (
		fakeQRCode    = "wx-qr-code-abc"
		fakeQRURL     = "https://weixin.qq.com/qr/abc"
		fakeBotToken  = "bot_secret_tok_xyz_999"
		fakeBotID     = "bot-id-001"
		fakeOwnerWXID = "wx-user-owner-1"
	)

	var (
		mu             sync.Mutex
		qrPollCount    int
		updatesStep    int
		seenUpdateBufs []string
		sentMessages   []fakeILinkSend
		updateReady    = make(chan struct{}, 10)
		sendDone       = make(chan fakeILinkSend, 10)
		expiredHit     = make(chan struct{}, 1)
		stopFake       = make(chan struct{})
	)
	var serverURL string
	fakeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ilink/bot/get_bot_qrcode":
			if r.URL.Query().Get("bot_type") != "3" {
				http.Error(w, "bad bot_type", http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ret":                0,
				"qrcode":             fakeQRCode,
				"qrcode_img_content": fakeQRURL,
			})
		case "/ilink/bot/get_qrcode_status":
			if r.Header.Get("iLink-App-ClientVersion") != "1" {
				http.Error(w, "missing client version header", http.StatusBadRequest)
				return
			}
			if r.URL.Query().Get("qrcode") != fakeQRCode {
				http.Error(w, "bad qrcode", http.StatusBadRequest)
				return
			}
			mu.Lock()
			qrPollCount++
			step := qrPollCount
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
					"bot_token":     fakeBotToken,
					"ilink_bot_id":  fakeBotID,
					"ilink_user_id": fakeOwnerWXID,
					"baseurl":       serverURL,
				})
			}
		case "/ilink/bot/getupdates":
			if r.Header.Get("AuthorizationType") != "ilink_bot_token" || r.Header.Get("Authorization") != "Bearer "+fakeBotToken {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			uinRaw, err := base64.StdEncoding.DecodeString(r.Header.Get("X-WECHAT-UIN"))
			if err != nil {
				http.Error(w, "invalid uin", http.StatusBadRequest)
				return
			}
			if _, err := strconv.ParseUint(string(uinRaw), 10, 32); err != nil {
				http.Error(w, "invalid uin number", http.StatusBadRequest)
				return
			}
			var body struct {
				GetUpdatesBuf string `json:"get_updates_buf"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			seenUpdateBufs = append(seenUpdateBufs, body.GetUpdatesBuf)
			updatesStep++
			step := updatesStep
			mu.Unlock()

			switch step {
			case 1:
				// Include an intruder message, a non-user message, and a valid owner message.
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ret":             0,
					"get_updates_buf": "buf-step-1",
					"msgs": []map[string]any{
						{
							"from_user_id":  "intruder-wx",
							"message_type":  1,
							"context_token": "ctx-intruder",
							"item_list":     []map[string]any{{"type": 1, "text_item": map[string]string{"text": "/issue Ignore other sender"}}},
						},
						{
							"from_user_id":  fakeOwnerWXID,
							"message_type":  2,
							"context_token": "ctx-bot",
							"item_list":     []map[string]any{{"type": 1, "text_item": map[string]string{"text": "echo"}}},
						},
						{
							"from_user_id":  fakeOwnerWXID,
							"message_type":  1,
							"context_token": "ctx-msg-1",
							"item_list":     []map[string]any{{"type": 1, "text_item": map[string]string{"text": "你好 Baton"}}},
						},
					},
				})
				select {
				case updateReady <- struct{}{}:
				default:
				}
			case 2:
				command := map[string]any{
					"from_user_id": fakeOwnerWXID, "message_type": 1, "message_id": 123,
					"context_token": "ctx-draft",
					"item_list":     []map[string]any{{"type": 1, "text_item": map[string]string{"text": "/任务 Owner task\nOriginal description"}}},
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ret":             0,
					"get_updates_buf": "buf-step-2",
					"msgs": []map[string]any{
						{
							"from_user_id":  fakeOwnerWXID,
							"message_type":  1,
							"context_token": "ctx-new-cmd",
							"item_list":     []map[string]any{{"type": 1, "text_item": map[string]string{"text": "/new"}}},
						},
						command, command,
					},
				})
			case 3:
				// Simulate session expiration (-14).
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ret":     0,
					"errcode": -14,
					"errmsg":  "session expired",
				})
				select {
				case expiredHit <- struct{}{}:
				default:
				}
			default:
				select {
				case <-r.Context().Done():
				case <-stopFake:
				}
			}
		case "/ilink/bot/sendmessage":
			var body struct {
				Msg struct {
					ToUserID     string `json:"to_user_id"`
					ContextToken string `json:"context_token"`
					ItemList     []struct {
						Type     int `json:"type"`
						TextItem *struct {
							Text string `json:"text"`
						} `json:"text_item"`
					} `json:"item_list"`
				} `json:"msg"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			text := ""
			if len(body.Msg.ItemList) > 0 && body.Msg.ItemList[0].TextItem != nil {
				text = body.Msg.ItemList[0].TextItem.Text
			}
			rec := fakeILinkSend{
				ToUserID:     body.Msg.ToUserID,
				ContextToken: body.Msg.ContextToken,
				Text:         text,
				AuthHeader:   r.Header.Get("Authorization"),
				AuthType:     r.Header.Get("AuthorizationType"),
				WechatUIN:    r.Header.Get("X-WECHAT-UIN"),
			}
			mu.Lock()
			sentMessages = append(sentMessages, rec)
			mu.Unlock()
			select {
			case sendDone <- rec:
			default:
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ret": 0})
		default:
			http.NotFound(w, r)
		}
	}))
	defer func() {
		close(stopFake)
		fakeServer.Close()
	}()
	serverURL = fakeServer.URL

	app, _ := url.Parse("https://baton.example.test")
	cfg := config.Config{
		AppURL:             *app,
		JWTSecret:          []byte("0123456789abcdef0123456789abcdef"),
		WeixinILinkBaseURL: fakeServer.URL,
	}
	svc := service.NewWeixinService(pool, q, chats, cfg, nowFn, nil)
	svc.RunPollInterval = 15 * time.Millisecond
	svc.ReplyTimeout = 5 * time.Second
	svc.RetryBaseDelay = 15 * time.Millisecond
	svc.RetryMaxDelay = 50 * time.Millisecond
	defer svc.Close()

	// 1. Start QR login.
	start, err := svc.StartQRLogin(t.Context(), ws, agent.ID, owner)
	if err != nil {
		t.Fatalf("StartQRLogin: %v", err)
	}
	if start.Status != "wait" || start.ExpiresInSeconds != 300 || start.QRCodeContent != fakeQRURL || !strings.Contains(start.QRSVG, "<svg") {
		t.Fatalf("unexpected start result: %+v", start)
	}

	// 2. Poll: wait -> scanned -> confirmed.
	p1, err := svc.PollQRLogin(t.Context(), ws, agent.ID, owner, start.SessionID)
	if err != nil || p1.Status != "wait" || p1.Channel != nil {
		t.Fatalf("poll 1 = %+v, %v", p1, err)
	}
	p2, err := svc.PollQRLogin(t.Context(), ws, agent.ID, owner, start.SessionID)
	if err != nil || p2.Status != "scanned" || p2.Channel != nil {
		t.Fatalf("poll 2 = %+v, %v", p2, err)
	}
	p3, err := svc.PollQRLogin(t.Context(), ws, agent.ID, owner, start.SessionID)
	if err != nil || p3.Status != "confirmed" || p3.Channel == nil {
		t.Fatalf("poll 3 = %+v, %v", p3, err)
	}
	if p3.Channel.ExternalBotID != fakeBotID || p3.Channel.ExternalUserID != fakeOwnerWXID || p3.Channel.Status != "connected" {
		t.Fatalf("unexpected channel: %+v", p3.Channel)
	}
	// Verify stored token is encrypted at rest and never exposed in view JSON.
	rawView, _ := json.Marshal(p3.Channel)
	if strings.Contains(string(rawView), fakeBotToken) || strings.Contains(string(rawView), `"bot_token"`) || strings.Contains(string(rawView), `"bot_token_enc"`) {
		t.Fatalf("channel view leaked token: %s", rawView)
	}
	stored, err := q.GetAgentMessagingChannel(t.Context(), db.GetAgentMessagingChannelParams{WorkspaceID: ws, ID: p3.Channel.ID})
	if err != nil {
		t.Fatal(err)
	}
	if stored.BotTokenEnc == "" || strings.Contains(stored.BotTokenEnc, fakeBotToken) {
		t.Fatalf("bot_token_enc was not encrypted properly: %q", stored.BotTokenEnc)
	}

	// 3. Simulate daemon completing the queued chat run with a long >1800-rune assistant reply.
	longAssistantReply := strings.Repeat("这是智能体的长回复。", 230) // 2300 runes -> 2 chunks
	go func() {
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			var runID, chatID uuid.UUID
			var turnSeq int64
			err := pool.QueryRow(context.Background(), `
				SELECT id, chat_id, chat_turn_seq FROM runs
				WHERE workspace_id = $1 AND agent_id = $2 AND chat_id IS NOT NULL AND status = 'queued'
				ORDER BY created_at DESC LIMIT 1
			`, ws, agent.ID).Scan(&runID, &chatID, &turnSeq)
			if err == nil {
				if _, err := q.UpsertAssistantChatMessage(context.Background(), db.UpsertAssistantChatMessageParams{
					WorkspaceID: ws,
					ChatID:      chatID,
					TurnSeq:     turnSeq,
					AuthorID:    agent.ID,
					Body:        longAssistantReply,
					RunID:       pgconv.UUID(runID),
					Status:      "committed",
					CreatedAt:   nowFn(),
				}); err != nil {
					t.Errorf("UpsertAssistantChatMessage failed: %v", err)
				}
				if _, err := q.SetRunTerminal(context.Background(), db.SetRunTerminalParams{
					WorkspaceID: ws,
					ID:          runID,
					Status:      "completed",
					FinishedAt:  pgconv.Timestamptz(nowFn()),
				}); err != nil {
					t.Errorf("SetRunTerminal failed: %v", err)
				}
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
	}()

	// Expect two assistant chunks, the reset acknowledgment and one personal draft link.
	var received []fakeILinkSend
	for len(received) < 4 {
		select {
		case rec := <-sendDone:
			received = append(received, rec)
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for weixin replies, got %d: %+v", len(received), received)
		}
	}

	// Wait for -14 session expiration to be processed and persisted.
	select {
	case <-expiredHit:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for -14 session expiration")
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		ch, err := q.GetAgentMessagingChannel(t.Context(), db.GetAgentMessagingChannelParams{WorkspaceID: ws, ID: p3.Channel.ID})
		if err == nil && ch.Status == "error" {
			stored = ch
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if stored.Status != "error" || !strings.Contains(stored.LastError, "expired") {
		t.Fatalf("expected channel status=error after -14, got status=%q err=%q", stored.Status, stored.LastError)
	}
	if stored.ActiveChatID.Valid {
		t.Fatalf("expected /new to clear active_chat_id, still %v", stored.ActiveChatID)
	}
	if stored.UpdatesBuf != "buf-step-2" {
		t.Fatalf("updates_buf = %q, want buf-step-2", stored.UpdatesBuf)
	}
	if !stored.LastMessageAt.Valid {
		t.Fatal("expected last_message_at to be updated")
	}

	// Verify chunked reply + /new reply contents and context_tokens.
	if received[0].ContextToken != "ctx-msg-1" || received[1].ContextToken != "ctx-msg-1" {
		t.Fatalf("expected chunked replies to echo ctx-msg-1, got %+v", received[:2])
	}
	if received[0].Text+received[1].Text != longAssistantReply {
		t.Fatalf("chunked reply mismatch: len=%d vs %d", len(received[0].Text+received[1].Text), len(longAssistantReply))
	}
	if utf8.RuneCountInString(received[0].Text) > 1800 || utf8.RuneCountInString(received[1].Text) > 1800 {
		t.Fatalf("chunk exceeded 1800 runes: %d, %d", utf8.RuneCountInString(received[0].Text), utf8.RuneCountInString(received[1].Text))
	}
	if received[2].ContextToken != "ctx-new-cmd" || received[2].Text != "已开启新对话，请直接发送消息。" {
		t.Fatalf("unexpected /new reply: %+v", received[2])
	}

	if received[3].ContextToken != "ctx-draft" || received[3].ToUserID != fakeOwnerWXID {
		t.Fatalf("unexpected draft destination: %+v", received[3])
	}
	words := strings.Fields(received[3].Text)
	link, err := url.Parse(words[len(words)-1])
	if err != nil {
		t.Fatal(err)
	}
	draftID, err := uuid.Parse(strings.TrimPrefix(link.Path, "/weixin-ws/message-drafts/"))
	if err != nil {
		t.Fatalf("draft link: %s", link)
	}
	var draftCount int
	var contextEnc string
	if err := pool.QueryRow(t.Context(), "SELECT count(*), min(reply_context_enc) FROM message_issue_drafts WHERE workspace_id=$1 AND user_id=$2 AND channel_id=$3", ws, owner, stored.ID).Scan(&draftCount, &contextEnc); err != nil || draftCount != 1 || contextEnc == "" || strings.Contains(contextEnc, "ctx-draft") {
		t.Fatalf("owner draft count or encrypted context: %d %v", draftCount, err)
	}
	im := service.NewIMChannelService(pool, q, chats, cfg, nowFn, nil)
	defer im.Close()
	im.Weixin = svc
	im.Issues = service.NewIssueService(pool, q, nowFn, service.NewStatusService(pool, q, nowFn, service.StatusUsage{}), nil)
	issue, err := im.ConfirmDraft(t.Context(), ws, owner, draftID, service.IssueInput{Title: new("Owner task")})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case receipt := <-sendDone:
		if receipt.ContextToken != "ctx-draft" || receipt.ToUserID != fakeOwnerWXID || !strings.Contains(receipt.Text, issue.Identifier+" Owner task") || !strings.Contains(receipt.Text, "/weixin-ws/issues/"+issue.Identifier) {
			t.Fatalf("WeChat issue receipt: %+v", receipt)
		}
	case <-time.After(time.Second):
		t.Fatal("missing WeChat issue receipt")
	}

	// Verify only 1 chat was created (intruder and non-user messages were ignored) with expected title & visibility.
	var chatCount int
	var chatTitle, chatVis string
	if err := pool.QueryRow(t.Context(), `
		SELECT count(*), max(title), max(visibility) FROM chats WHERE workspace_id = $1 AND agent_id = $2
	`, ws, agent.ID).Scan(&chatCount, &chatTitle, &chatVis); err != nil {
		t.Fatal(err)
	}
	if chatCount != 1 || chatTitle != "微信 · 领航助手" || chatVis != "private" {
		t.Fatalf("chat = count:%d title:%q vis:%q", chatCount, chatTitle, chatVis)
	}

	// Verify Start(ctx) resumes connected channels and stops cleanly on cancel.
	if err := q.UpdateMessagingChannelStatus(t.Context(), db.UpdateMessagingChannelStatusParams{
		ID:        p3.Channel.ID,
		Status:    "connected",
		LastError: "",
		UpdatedAt: nowFn(),
	}); err != nil {
		t.Fatal(err)
	}
	svc2 := service.NewWeixinService(pool, q, chats, cfg, nowFn, nil)
	svc2.RetryBaseDelay = 10 * time.Millisecond
	ctx, cancel := context.WithCancel(t.Context())
	done := svc2.Start(ctx)
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("WeixinService.Start did not exit cleanly on context cancel")
	}
}
