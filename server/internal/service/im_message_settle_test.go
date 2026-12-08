package service_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/config"
	"baton/server/internal/service"
)

type imHarness struct {
	t       *testing.T
	f       runFixture
	s       *service.IMChannelService
	channel service.MessagingChannelView
	mu      sync.Mutex
	replies []string
	event   int
}

func newIMHarness(t *testing.T, provider string, in service.UpsertIMChannelInput) *imHarness {
	t.Helper()
	h := &imHarness{t: t, f: newRunFixture(t)}
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Text    string `json:"text"`
			Content struct {
				Text string `json:"text"`
			} `json:"content"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		h.mu.Lock()
		h.replies = append(h.replies, body.Text+body.Content.Text)
		h.mu.Unlock()
	}))
	t.Cleanup(platform.Close)
	app, _ := url.Parse("https://baton.example.test")
	h.s = service.NewIMChannelService(h.f.pool, h.f.q, service.NewChatService(h.f.pool, h.f.q, statusClock, h.f.runs), config.Config{AppURL: *app, JWTSecret: []byte("test-key")}, statusClock, nil)
	h.s.HTTPClient = platform.Client()
	h.s.Issues = h.f.issues
	t.Cleanup(h.s.Close)
	in.BaseURL = new(platform.URL + "/send")
	ch, err := h.s.UpsertChannel(t.Context(), h.f.ws, h.f.agent, h.f.owner, "owner", provider, in)
	if err != nil {
		t.Fatal(err)
	}
	h.channel = ch
	return h
}

func (h *imHarness) last() string {
	h.t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.replies) == 0 {
		h.t.Fatal("no platform reply")
	}
	return h.replies[len(h.replies)-1]
}

func (h *imHarness) slack(sender, text string, group bool) service.IMInboundResponse {
	h.t.Helper()
	h.event++
	channel, kind := "D"+sender, "message"
	if group {
		channel, kind = "C1", "app_mention"
	}
	raw, _ := json.Marshal(map[string]any{"type": "event_callback", "event_id": fmt.Sprint(h.event), "event": map[string]string{"type": kind, "user": sender, "channel": channel, "thread_ts": "1.0", "text": text}})
	return h.post("slack", raw)
}

func (h *imHarness) post(provider string, raw []byte) service.IMInboundResponse {
	h.t.Helper()
	res, err := h.s.HandleInbound(h.t.Context(), service.IMInboundRequest{Method: "POST", Provider: provider, Token: h.channel.WebhookURL[strings.LastIndex(h.channel.WebhookURL, "/")+1:], RawBody: raw})
	if err != nil {
		h.t.Fatal(err)
	}
	return res
}

func (h *imHarness) code(sender string) string {
	h.t.Helper()
	h.slack(sender, "hello", false)
	fields := strings.Fields(h.last())
	u, err := url.Parse(fields[len(fields)-1])
	if err != nil || u.Query().Get("code") == "" {
		h.t.Fatalf("binding link missing: %q", h.last())
	}
	return u.Query().Get("code")
}

func (h *imHarness) bind(sender string, user uuid.UUID) {
	h.t.Helper()
	if err := h.s.BindSender(h.t.Context(), h.f.ws, user, h.code(sender)); err != nil {
		h.t.Fatal(err)
	}
}

func (h *imHarness) draft(sender, command string) uuid.UUID {
	h.t.Helper()
	h.slack(sender, command, false)
	fields := strings.Fields(h.last())
	link, err := url.Parse(fields[len(fields)-1])
	if err != nil {
		h.t.Fatal(err)
	}
	id, err := uuid.Parse(link.Path[strings.LastIndex(link.Path, "/")+1:])
	if err != nil {
		h.t.Fatalf("draft link: %s", h.last())
	}
	return id
}

func TestMessageDraftInboxItemSettles(t *testing.T) {
	t.Parallel()
	h := newIMHarness(t, "slack", service.UpsertIMChannelInput{})
	ctx := t.Context()
	h.bind("U1", h.f.owner)
	inbox := func(id uuid.UUID) (read bool, status string, issue *uuid.UUID) {
		t.Helper()
		if err := h.f.pool.QueryRow(ctx, `SELECT read_at IS NOT NULL, coalesce(details->>'draft_status',''), issue_id FROM inbox_items
			WHERE workspace_id=$1 AND user_id=$2 AND kind='message_issue_draft' AND details->>'draft_id'=$3`, h.f.ws, h.f.owner, id.String()).Scan(&read, &status, &issue); err != nil {
			t.Fatal(err)
		}
		return
	}
	created := h.draft("U1", "/issue Created")
	if read, status, _ := inbox(created); read || status != "" {
		t.Fatalf("new draft inbox item: read=%v status=%q", read, status)
	}
	issue, err := h.s.ConfirmDraft(service.WithViewer(service.WithMemberActor(ctx, h.f.owner), h.f.owner, "owner"), h.f.ws, h.f.owner, created, service.IssueInput{Title: new("Created")})
	if err != nil {
		t.Fatal(err)
	}
	if read, status, linked := inbox(created); !read || status != "created" || linked == nil || *linked != issue.ID {
		t.Fatalf("created draft inbox item: read=%v status=%q issue=%v", read, status, linked)
	}
	view, err := h.s.GetDraft(ctx, h.f.ws, h.f.owner, created)
	if err != nil || view.IssueIdentifier != issue.Identifier || view.IssueTitle != "Created" {
		t.Fatalf("created draft view: %+v %v", view, err)
	}
	if _, err := h.f.issues.Update(service.WithMemberActor(ctx, h.f.owner), h.f.ws, issue.Identifier, service.IssueInput{Title: new("Renamed")}); err != nil {
		t.Fatal(err)
	}
	if view, err := h.s.GetDraft(ctx, h.f.ws, h.f.owner, created); err != nil || view.Title != "Created" || view.IssueTitle != "Renamed" {
		t.Fatalf("renamed issue draft view: %+v %v", view, err)
	}

	discarded := h.draft("U1", "/issue Discarded")
	if err := h.s.DiscardDraft(ctx, h.f.ws, h.f.owner, discarded); err != nil {
		t.Fatal(err)
	}
	if read, status, _ := inbox(discarded); !read || status != "discarded" {
		t.Fatalf("discarded draft inbox item: read=%v status=%q", read, status)
	}

	expired := h.draft("U1", "/issue Expired")
	if _, err := h.f.pool.Exec(ctx, "UPDATE message_issue_drafts SET expires_at=$3 WHERE workspace_id=$1 AND id=$2", h.f.ws, expired, statusClock()); err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.GetDraft(ctx, h.f.ws, h.f.owner, expired); err != nil {
		t.Fatal(err)
	}
	if read, status, _ := inbox(expired); !read || status != "expired" {
		t.Fatalf("expired draft inbox item: read=%v status=%q", read, status)
	}
}
