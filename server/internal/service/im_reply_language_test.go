package service_test

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
)

func TestIMRepliesUseOneLanguage(t *testing.T) {
	t.Parallel()
	h := newIMHarness(t, "slack", service.UpsertIMChannelInput{})
	ctx := t.Context()
	member := addPhase3Member(t, h.f, "reader@example.test", "member")
	setLanguage := func(user uuid.UUID, language string) {
		t.Helper()
		if _, err := h.f.pool.Exec(ctx, "UPDATE users SET interface_language=$2 WHERE id=$1", user, language); err != nil {
			t.Fatal(err)
		}
	}
	han := func(r rune) bool { return r >= 0x4e00 && r <= 0x9fff }
	english := func(text string) bool { return !strings.ContainsFunc(text, han) }
	// Links, the product name and slash commands may stay in Latin script inside a Chinese reply.
	allowedLatin := regexp.MustCompile(`https?://\S+|Baton|/[A-Za-z]+`)
	chinese := func(text string) bool {
		return strings.ContainsFunc(text, han) && !regexp.MustCompile(`[A-Za-z]{3,}`).MatchString(allowedLatin.ReplaceAllString(text, ""))
	}

	h.slack("U9", "hello", true)
	if group := h.last(); !chinese(group) || strings.Contains(group, "http") {
		t.Fatalf("group reply for an unbound sender: %q", group)
	}
	h.slack("U9", "hello", false)
	if direct := h.last(); !chinese(direct) || !strings.Contains(direct, "code=") {
		t.Fatalf("direct reply for an unbound sender: %q", direct)
	}
	setLanguage(h.f.owner, "en")
	h.slack("U9", "hello", false)
	if direct := h.last(); !english(direct) {
		t.Fatalf("unbound reply in the owner's language: %q", direct)
	}

	setLanguage(member, "zh-CN")
	h.bind("U2", member)
	h.slack("U2", "/issue", false)
	if usage := h.last(); !chinese(usage) {
		t.Fatalf("usage reply in the member's language: %q", usage)
	}
	setLanguage(member, "")
	h.slack("U2", "/issue", false)
	if usage := h.last(); !english(usage) {
		t.Fatalf("usage reply falls back to the owner's language: %q", usage)
	}

	res := h.slack("U2", "hello agent", false)
	if res.ChatID == nil {
		t.Fatalf("bound message did not reach a chat: %+v", res)
	}
	var title string
	if err := h.f.pool.QueryRow(ctx, "SELECT title FROM chats WHERE workspace_id=$1 AND id=$2", h.f.ws, *res.ChatID).Scan(&title); err != nil {
		t.Fatal(err)
	}
	if title != "Slack · Runner" {
		t.Fatalf("chat title %q", title)
	}
}

func TestIMChatTitleUsesLocalizedProvider(t *testing.T) {
	t.Parallel()
	h := newIMHarness(t, "feishu", service.UpsertIMChannelInput{ExternalBotID: new("ou_bot")})
	ctx := t.Context()
	message := func(sender, text string) service.IMInboundResponse {
		h.event++
		raw, _ := json.Marshal(map[string]any{"event": map[string]any{
			"sender":  map[string]any{"sender_type": "user", "sender_id": map[string]string{"open_id": sender}},
			"message": map[string]string{"chat_type": "p2p", "chat_id": "oc_" + sender, "message_id": fmt.Sprint("om_", h.event), "message_type": "text", "content": text},
		}})
		return h.post("feishu", raw)
	}
	message("ou_owner", "hello")
	fields := strings.Fields(h.last())
	link, _ := url.Parse(fields[len(fields)-1])
	if err := h.s.BindSender(ctx, h.f.ws, h.f.owner, link.Query().Get("code")); err != nil {
		t.Fatal(err)
	}
	res := message("ou_owner", "hello agent")
	if res.ChatID == nil {
		t.Fatalf("bound message did not reach a chat: %+v", res)
	}
	var title string
	if err := h.f.pool.QueryRow(ctx, "SELECT title FROM chats WHERE workspace_id=$1 AND id=$2", h.f.ws, *res.ChatID).Scan(&title); err != nil {
		t.Fatal(err)
	}
	if title != "飞书 / Lark · Runner" {
		t.Fatalf("chat title %q", title)
	}
}
