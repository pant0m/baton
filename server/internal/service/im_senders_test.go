package service

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	db "baton/server/pkg/db/generated"
)

func TestIMSenderAddressing(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		provider, bot, payload, sender, text string
		ignored                              bool
	}{
		{"feishu", "ou_bot", `{"event":{"sender":{"sender_type":"user","sender_id":{"open_id":"ou_member"}},"message":{"chat_type":"group","message_type":"text","content":"{\"text\":\"@_user_1 hello\"}","mentions":[{"key":"@_user_1","id":{"open_id":"ou_bot"}}]}}}`, "ou_member", "hello", false},
		{"feishu", "ou_bot", `{"event":{"sender":{"sender_type":"user","sender_id":{"open_id":"ou_member"}},"message":{"chat_type":"group","message_type":"text","content":"{\"text\":\"@_user_1 hello\"}","mentions":[{"key":"@_user_1","id":{"open_id":"ou_peer"}}]}}}`, "", "", true},
		{"wecom", "TeamBot", `{"chattype":"group","chatid":"group","msgtype":"text","from":{"userid":"member"},"text":{"content":"@TeamBot hello"}}`, "member", "hello", false},
		{"wecom", "TeamBot", `{"chattype":"group","chatid":"group","from":{"userid":"member"},"text":{"content":"@TeamBot2 hello"}}`, "", "", true},
		{"wecom", "TeamBot", `{"chattype":"group","chatid":"group","msgtype":"text","from":{"userid":"member"},"text":{"content":"@TeamBot/任务 标题"}}`, "member", "/任务 标题", false},
		{"wecom", "TeamBot", `{"chattype":"group","chatid":"group","msgtype":"text","from":{"userid":"member"},"text":{"content":"@TeamBot／issue Title"}}`, "member", "／issue Title", false},
		{"wecom", "TeamBot", `{"chattype":"group","chatid":"group","from":{"userid":"member"},"text":{"content":"@TeamBots/任务 标题"}}`, "", "", true},
		{"wecom", "TeamBot", `<xml><MsgType>text</MsgType><FromUserName>member</FromUserName><Content>hello</Content></xml>`, "member", "hello", false},
		{"dingtalk", "", `{"conversationType":"2","senderId":"sender","isInAtList":true,"text":{"content":" hello"}}`, "sender", "hello", false},
		{"dingtalk", "", `{"conversationType":"2","senderId":"sender","text":{"content":"hello"}}`, "", "", true},
		{"telegram", "TeamBot", `{"message":{"from":{"id":42},"chat":{"id":-12,"type":"supergroup"},"text":"😀 @TeamBot hello","entities":[{"type":"mention","offset":3,"length":8}]}}`, "42", "😀  hello", false},
		{"telegram", "TeamBot", `{"message":{"from":{"id":42},"chat":{"id":-12,"type":"group"},"text":"@TeamBot2 hello","entities":[{"type":"mention","offset":0,"length":9}]}}`, "", "", true},
		{"slack", "", `{"type":"event_callback","authorizations":[{"is_bot":true,"user_id":"UBOT"}],"event":{"type":"app_mention","user":"U123","channel":"C11","text":"<@UBOT> hi <@U234>"}}`, "U123", "hi <@U234>", false},
		{"slack", "", `{"type":"event_callback","event":{"type":"app_mention","user":"U123","channel":"C11","text":"<@UBOT> /issue Important"}}`, "U123", "/issue Important", false},
		{"slack", "", `{"type":"event_callback","event":{"type":"message","user":"U123","channel":"C11","text":"hi <@U234>"}}`, "", "", true},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			s := &IMChannelService{}
			ev, err := s.verifyAndParseInbound(tc.provider, "", tc.bot, IMInboundRequest{Method: http.MethodPost, RawBody: []byte(tc.payload)})
			if err != nil || ev.Ignored != tc.ignored || !tc.ignored && (ev.SenderID != tc.sender || ev.Text != tc.text) {
				t.Fatalf("event=%+v err=%v", ev, err)
			}
		})
	}
}

func TestMessageIssueCommand(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		input, title, description string
		command                   bool
	}{
		{"/任务 标题", "标题", "", true},
		{"/issue title\r\nline 1\r\n\r\nline 2", "title", "line 1\n\nline 2", true},
		{"/任务\nonly description", "", "only description", true},
		{"/issue  ", "", "", true},
		{"/issues list", "", "", false},
		{"hi /任务 title", "", "", false},
		{"/任务标题", "标题", "", true},
		{"／任务 全角", "全角", "", true},
		{"/Issue Mixed case", "Mixed case", "", true},
		{"/ISSUE\tTabbed", "Tabbed", "", true},
		{"/issue@helper_bot Title", "Title", "", true},
		{"/任务@helper_bot 标题", "标题", "", true},
		{"  /issue Leading space", "Leading space", "", true},
		{"/issuetracker", "", "", false},
		{"/任务清单\n明细", "清单", "明细", true},
		{"/Issue: 冒号后的标题", "冒号后的标题", "", true},
		{"/任务：全角冒号", "全角冒号", "", true},
		{"/issue : spaced colon", "spaced colon", "", true},
		{"/issue@helper_bot: addressed", "addressed", "", true},
		{"/任务 ::只去掉一个", ":只去掉一个", "", true},
	} {
		title, description, ok := parseMessageIssueCommand(tc.input)
		if title != tc.title || description != tc.description || ok != tc.command {
			t.Errorf("%q = (%q, %q, %v)", tc.input, title, description, ok)
		}
	}
}

func TestMessageDraftMentionsAreReadable(t *testing.T) {
	t.Parallel()
	s := &IMChannelService{}
	feishu, err := s.verifyAndParseInbound("feishu", "", "ou_bot", IMInboundRequest{Method: http.MethodPost, RawBody: []byte(`{"event":{"sender":{"sender_type":"user","sender_id":{"open_id":"ou_member"}},"message":{"chat_type":"group","message_type":"text","content":"{\"text\":\"@_user_1 /任务 请 @_user_2 跟进 @_user_3\"}","mentions":[{"key":"@_user_1","name":"Helper","id":{"open_id":"ou_bot"}},{"key":"@_user_2","name":"Alice","id":{"open_id":"ou_alice"}},{"key":"@_user_3","id":{"open_id":"ou_nameless"}}]}}}`)})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		provider, text, want string
		ev                   parsedIMInboundEvent
	}{
		{"slack", "请 <@U_CCC> 跟进…", "请 跟进…", parsedIMInboundEvent{}},
		{"slack", "<@U_CCC> 跟进", "跟进", parsedIMInboundEvent{}},
		{"slack", "请<@U_CCC>跟进", "请跟进", parsedIMInboundEvent{}},
		{"slack", "请 <@U234|alice> 跟进", "请 @alice 跟进", parsedIMInboundEvent{}},
		{"slack", "第一行 <@U1>\n第二行 <@U2|bob>", "第一行\n第二行 @bob", parsedIMInboundEvent{}},
		{"feishu", feishu.Text, "/任务 请 @Alice 跟进", feishu},
		{"telegram", "请 @alice 跟进", "请 @alice 跟进", parsedIMInboundEvent{}},
		{"wecom", "请 <@U_CCC> 跟进", "请 <@U_CCC> 跟进", parsedIMInboundEvent{}},
	} {
		if got := tc.ev.readableMentions(tc.provider, tc.text); got != tc.want {
			t.Errorf("%s %q = %q, want %q", tc.provider, tc.text, got, tc.want)
		}
	}
}

func TestSlackConfiguredBotMentionAnywhere(t *testing.T) {
	t.Parallel()
	s := &IMChannelService{}
	raw := []byte(`{"type":"event_callback","event":{"type":"app_mention","user":"U1","channel":"C1","ts":"1.0","text":"<@U234> 请和 <@UBOT> 一起看"}}`)
	ev, err := s.parseChannelInbound(t.Context(), db.AgentMessagingChannel{Provider: "slack", ExternalBotID: "UBOT"}, "", IMInboundRequest{Method: http.MethodPost, RawBody: raw})
	if err != nil || ev.Text != "<@U234> 请和 一起看" {
		t.Fatalf("configured Slack bot mention: %q %v", ev.Text, err)
	}
}

func TestSlackBotMentionWithoutAuthorizations(t *testing.T) {
	t.Parallel()
	var lookups atomic.Int32
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/auth.test" || r.Header.Get("Authorization") != "Bearer xoxb-fixture" {
			http.NotFound(w, r)
			return
		}
		lookups.Add(1)
		_, _ = w.Write([]byte(`{"ok":true,"user_id":"UBOT"}`))
	}))
	defer platform.Close()
	secret := []byte("test-key")
	token, err := EncryptWeixinToken(secret, "xoxb-fixture")
	if err != nil {
		t.Fatal(err)
	}
	s := &IMChannelService{HTTPClient: platform.Client(), jwtSecret: secret}
	row := db.AgentMessagingChannel{ID: uuid.New(), Provider: "slack", BaseUrl: platform.URL + "/api/chat.postMessage", BotTokenEnc: token}
	for _, tc := range []struct{ text, want string }{
		{"<@U234> 请和 <@UBOT> 一起看", "<@U234> 请和 一起看"},
		{"<@UBOT> /issue Title <@U234>", "/issue Title <@U234>"},
	} {
		raw, _ := json.Marshal(map[string]any{"type": "event_callback", "event": map[string]string{"type": "app_mention", "user": "U1", "channel": "C1", "ts": "1.0", "text": tc.text}})
		ev, err := s.parseChannelInbound(t.Context(), row, "", IMInboundRequest{Method: http.MethodPost, RawBody: raw})
		if err != nil || ev.Text != tc.want {
			t.Fatalf("%q parsed as %q: %v", tc.text, ev.Text, err)
		}
	}
	if lookups.Load() != 1 {
		t.Fatalf("bot identity lookups: %d", lookups.Load())
	}
	offline := &IMChannelService{}
	raw := []byte(`{"type":"event_callback","event":{"type":"app_mention","user":"U1","channel":"C1","ts":"1.0","text":"<@UBOT> /issue Title <@U234>"}}`)
	ev, err := offline.parseChannelInbound(t.Context(), db.AgentMessagingChannel{Provider: "slack"}, "", IMInboundRequest{Method: http.MethodPost, RawBody: raw})
	if err != nil || ev.Text != "/issue Title <@U234>" {
		t.Fatalf("leading mention without a bot identity: %q %v", ev.Text, err)
	}
}

func TestIMReplyDestination(t *testing.T) {
	t.Parallel()
	s := &IMChannelService{}
	slack, err := s.verifyAndParseInbound("slack", "", "", IMInboundRequest{Method: "POST", RawBody: []byte(`{"event":{"type":"message","user":"U1","channel":"D1","ts":"1.0","text":"first"}}`)})
	if err != nil || slack.ExternalThreadKey != "D1" {
		t.Fatalf("Slack DM destination: %+v %v", slack, err)
	}
	tg, err := s.verifyAndParseInbound("telegram", "", "helper_bot", IMInboundRequest{Method: "POST", RawBody: []byte(`{"update_id":4,"message":{"from":{"id":42},"chat":{"id":-12,"type":"supergroup"},"message_thread_id":9,"text":"/issue@helper_bot Title","entities":[{"type":"bot_command","offset":0,"length":17}]}}`)})
	if err != nil || tg.Text != "/issue Title" {
		t.Fatalf("Telegram topic command: %+v %v", tg, err)
	}
	_, _, raw, err := s.buildOutboundRequest("telegram", "https://chat.example.test/send", "", tg.ExternalThreadKey, "", "receipt")
	var topic struct {
		ID   int    `json:"message_thread_id"`
		Chat string `json:"chat_id"`
	}
	if err != nil || json.Unmarshal(raw, &topic) != nil || topic.ID != 9 || topic.Chat != "-12" {
		t.Fatalf("Telegram topic receipt: %s %v", raw, err)
	}
	feishu, err := s.verifyAndParseInbound("feishu", "", "bot", IMInboundRequest{Method: "POST", RawBody: []byte(`{"event":{"sender":{"sender_type":"user","sender_id":{"open_id":"member"}},"message":{"chat_type":"group","chat_id":"oc_chat","message_id":"om_msg","thread_id":"omt_thread","root_id":"om_root","message_type":"text","content":"@_user_1 /issue Title @_user_10","mentions":[{"key":"@_user_1","id":{"open_id":"bot"}},{"key":"@_user_10","id":{"open_id":"peer"}}]}}}`)})
	if err != nil || feishu.Text != "/issue Title @_user_10" {
		t.Fatalf("Feishu topic command: %+v %v", feishu, err)
	}
	address, _, body, err := s.buildOutboundRequest("feishu", "", "fixture-token", feishu.ExternalThreadKey, "", "receipt")
	if err != nil || !strings.HasSuffix(address, "/messages/om_root/reply") || !strings.Contains(string(body), `"reply_in_thread":true`) {
		t.Fatalf("Feishu thread receipt: %s %s %v", address, body, err)
	}
	for _, provider := range []string{"wecom", "dingtalk"} {
		_, _, _, err := s.buildOutboundRequest(provider, "", "fixture-token", "thread", "https://unknown.example.test/reply", "receipt")
		if err == nil {
			t.Errorf("%s accepted an unconfigured session destination", provider)
		}
	}
	if _, _, _, err := s.buildOutboundRequest("wecom", "", "", "thread", "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=fixture", "receipt"); err == nil {
		t.Fatal("fixed group webhook accepted as a session reply")
	}
	target, headers, _, err := s.buildOutboundRequest("dingtalk", "", "fixture-token", "thread", "https://oapi.dingtalk.com/robot/sendBySession?session=fixture", "receipt")
	if err != nil || target == "" || headers["Authorization"] != "" {
		t.Fatalf("DingTalk session delivery target or authorization: %v", err)
	}
}

func TestIMReplyChecksPlatformAcknowledgment(t *testing.T) {
	t.Parallel()
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ok":false,"error":"channel_not_found"}`))
	}))
	defer platform.Close()
	s := &IMChannelService{HTTPClient: platform.Client()}
	if err := s.deliverOutboundReply(t.Context(), db.AgentMessagingChannel{Provider: "slack", BaseUrl: platform.URL + "/send"}, "D1", "", "receipt"); err == nil {
		t.Fatal("rejected platform delivery was accepted")
	}
}
