package handler_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/handler"
	"baton/server/internal/testutil"
)

func TestMessagingBindingRoutesRejectUnknownFields(t *testing.T) {
	f := newProjectFixture(t)
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{"GET", "/api/me/messaging-bindings", "", 200},
		{"POST", "/api/me/messaging-bindings", `{"code":"a","user_id":"other"}`, 400},
		{"POST", "/api/me/messaging-bindings", `{"code":""}`, 400},
		{"POST", "/api/me/messaging-bindings", `{"code":"unknown"}`, 404},
		{"POST", "/api/me/messaging-bindings/preview", `{"code":"a","user_id":"other"}`, 400},
		{"POST", "/api/me/messaging-bindings/preview", `{"code":"unknown"}`, 404},
		{"DELETE", "/api/me/messaging-bindings/" + uuid.NewString(), "", 404},
	} {
		resp, body := collaborationRequest(t, f, tc.method, tc.path, tc.body)
		if resp.StatusCode != tc.status || tc.status == http.StatusBadRequest && (!strings.Contains(body, "validation") || !strings.Contains(body, `"field":`)) {
			t.Errorf("%s %s = %d %s, want %v", tc.method, tc.path, resp.StatusCode, body, tc.status)
		}
	}
}

func TestMessagingBindingsRequireMemberSessions(t *testing.T) {
	f := newRunAuthFixture(t)
	for _, tc := range []struct{ method, path, body string }{
		{"GET", "/api/me/messaging-bindings", ""},
		{"POST", "/api/me/messaging-bindings", `{"code":"fixture"}`},
		{"POST", "/api/me/messaging-bindings/preview", `{"code":"fixture"}`},
		{"DELETE", "/api/me/messaging-bindings/" + uuid.NewString(), ""},
	} {
		for _, token := range []string{f.pat, f.bundle.RunToken} {
			resp, body := f.bearer(t, token, tc.method, tc.path, tc.body, f.ws.String())
			if resp.StatusCode != http.StatusForbidden {
				t.Errorf("%s %s returned %d %s, want forbidden", tc.method, tc.path, resp.StatusCode, body)
			}
		}
	}
}

func TestIMWebhookExtractsSenderAndDropsUnaddressedGroups(t *testing.T) {
	s := testutil.NewServerWithDeps(t, handler.Deps{IMHTTPClient: http.DefaultClient})
	client, csrf := loginClient(t, s)
	f := projectFixture{s, client, csrf, createStatusWorkspace(t, s, client, csrf)}
	ctx := t.Context()
	ag := collaborationFields(t, f, "POST", "/api/agents", `{"name":"Bridge"}`, 201)
	for _, tc := range []struct{ provider, sender, direct, group string }{
		{"feishu", "ou_sender", `{"event":{"sender":{"sender_type":"user","sender_id":{"open_id":"ou_sender"}},"message":{"chat_type":"p2p","chat_id":"dm","message_id":"one","message_type":"text","content":"hello"}}}`, `{"event":{"sender":{"sender_type":"user","sender_id":{"open_id":"ou_sender"}},"message":{"chat_type":"group","chat_id":"group","message_id":"two","message_type":"text","content":"hello"}}}`},
		{"wecom", "user", `{"msgid":"one","chattype":"single","from":{"userid":"user"},"text":{"content":"hello"}}`, `{"msgid":"two","chattype":"group","chatid":"group","from":{"userid":"user"},"text":{"content":"hello"}}`},
		{"dingtalk", "sender", `{"msgId":"one","conversationId":"dm","conversationType":"1","senderId":"sender","text":{"content":"hello"}}`, `{"msgId":"two","conversationId":"group","conversationType":"2","senderId":"sender","text":{"content":"hello"}}`},
		{"telegram", "42", `{"update_id":1,"message":{"from":{"id":42},"chat":{"id":42,"type":"private"},"text":"hello"}}`, `{"update_id":2,"message":{"from":{"id":42},"chat":{"id":-42,"type":"supergroup"},"text":"hello"}}`},
		{"slack", "U1", `{"type":"event_callback","event_id":"one","event":{"type":"message","user":"U1","channel":"D1","text":"hello"}}`, `{"type":"event_callback","event_id":"two","event":{"type":"message","user":"U1","channel":"C1","text":"hello"}}`},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			// A conversation-addressable adapter keeps outbound traffic inside the fixture.
			out := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
			defer out.Close()
			ch := collaborationFields(t, f, "PUT", "/api/agents/"+strings.Trim(string(ag["id"]), `"`)+"/messaging-channels/"+tc.provider, fmt.Sprintf(`{"base_url":%q}`, out.URL+"/send"), 200)
			endpoint := f.server.URL + "/api/im/inbound/" + tc.provider + "/" + strings.Trim(string(ch["webhook_url"][strings.LastIndex(string(ch["webhook_url"]), "/")+1:]), `"`)
			for _, payload := range []string{tc.direct, tc.group} {
				res, err := http.Post(endpoint, "application/json", strings.NewReader(payload))
				if err != nil {
					t.Fatal(err)
				}
				b, err := io.ReadAll(res.Body)
				res.Body.Close()
				if err != nil || res.StatusCode != 200 || payload == tc.group && !strings.Contains(string(b), `"ignored":true`) {
					t.Fatalf("webhook %d %s %v", res.StatusCode, b, err)
				}
			}
			var got string
			if err := f.server.Pool.QueryRow(ctx, "SELECT sender_id FROM im_binding_codes WHERE workspace_id=$1 AND channel_id=$2", f.ws, strings.Trim(string(ch["id"]), `"`)).Scan(&got); err != nil || got != tc.sender {
				t.Fatalf("sender %q: %v", got, err)
			}
		})
	}
}
