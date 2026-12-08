package service_test

import (
	"encoding/json"
	"errors"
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
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

func TestBotMemberIdentityAndIssueDraft(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()
	peer := addPhase3Member(t, f, "member@example.test", "member")
	guest := addPhase3Member(t, f, "visitor@example.test", "guest")
	var mu sync.Mutex
	var replies []string
	failReply := false
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Text string `json:"text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		mu.Lock()
		defer mu.Unlock()
		replies = append(replies, body.Text)
		if failReply {
			w.WriteHeader(503)
		}
	}))
	defer platform.Close()
	last := func() string {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()
		if len(replies) == 0 {
			t.Fatal("no platform reply")
		}
		return replies[len(replies)-1]
	}
	app, _ := url.Parse("https://baton.example.test")
	s := service.NewIMChannelService(f.pool, f.q, service.NewChatService(f.pool, f.q, statusClock, f.runs), config.Config{AppURL: *app, JWTSecret: []byte("test-key")}, statusClock, nil)
	s.HTTPClient = platform.Client()
	s.Issues = f.issues
	defer s.Close()
	ch, err := s.UpsertChannel(ctx, f.ws, f.agent, f.owner, "owner", "slack", service.UpsertIMChannelInput{BaseURL: new(platform.URL + "/send")})
	if err != nil {
		t.Fatal(err)
	}
	event := 0
	send := func(sender, body string, group bool) service.IMInboundResponse {
		t.Helper()
		event++
		channel, kind := "D"+sender, "message"
		if group {
			channel, kind = "C1", "app_mention"
		}
		raw, _ := json.Marshal(map[string]any{"type": "event_callback", "event_id": fmt.Sprint(event), "event": map[string]string{"type": kind, "user": sender, "channel": channel, "thread_ts": "1.0", "text": body}})
		res, err := s.HandleInbound(ctx, service.IMInboundRequest{Method: "POST", Provider: "slack", Token: ch.WebhookURL[strings.LastIndex(ch.WebhookURL, "/")+1:], RawBody: raw})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	noRun := func(res service.IMInboundResponse) {
		t.Helper()
		if res.RunID != nil || res.ChatID != nil {
			t.Fatalf("unexpected chat/run: %+v", res)
		}
	}
	code := func(sender string) string {
		t.Helper()
		noRun(send(sender, "hello", false))
		u, err := url.Parse(strings.Fields(last())[len(strings.Fields(last()))-1])
		if err != nil || u.Query().Get("code") == "" {
			t.Fatalf("binding link missing: %q", last())
		}
		return u.Query().Get("code")
	}
	bind := func(sender string, user uuid.UUID) {
		t.Helper()
		c := code(sender)
		if err := s.BindSender(ctx, f.ws, user, c); err != nil {
			t.Fatal(err)
		}
		if err := s.BindSender(ctx, f.ws, user, c); !errors.Is(err, service.ErrIMBindingNotFound) {
			t.Fatalf("replayed code: %v", err)
		}
	}
	countChatActivity := func() (chats, messages, runs int) {
		t.Helper()
		err := f.pool.QueryRow(ctx, `
			SELECT (SELECT count(*) FROM chats WHERE workspace_id=$1 AND agent_id=$2),
			       (SELECT count(*) FROM chat_messages m JOIN chats c ON c.workspace_id=m.workspace_id AND c.id=m.chat_id WHERE m.workspace_id=$1 AND c.agent_id=$2),
			       (SELECT count(*) FROM runs WHERE workspace_id=$1 AND agent_id=$2)
		`, f.ws, f.agent).Scan(&chats, &messages, &runs)
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	beforeChats, beforeMessages, beforeRuns := countChatActivity()
	noRun(send("U1", "/issue group", true))
	if strings.Contains(last(), "code=") {
		t.Fatal("binding credential in a group")
	}
	expired := code("U3")
	if _, err := f.pool.Exec(ctx, "UPDATE im_binding_codes SET expires_at=$3 WHERE workspace_id=$1 AND channel_id=$2", f.ws, ch.ID, statusClock()); err != nil {
		t.Fatal(err)
	}
	if err := s.BindSender(ctx, f.ws, peer, expired); !errors.Is(err, service.ErrIMBindingNotFound) {
		t.Fatalf("expired code: %v", err)
	}
	c := code("U3")
	if err := s.BindSender(ctx, f.ws, guest, c); !errors.Is(err, service.ErrIMBindingAgentForbidden) || strings.Contains(err.Error(), "channel owner") {
		t.Fatalf("guest bind: %v", err)
	}
	if c, m, r := countChatActivity(); c != beforeChats || m != beforeMessages || r != beforeRuns {
		t.Fatalf("unbound messages changed chat activity: %d/%d/%d", c, m, r)
	}
	bind("U1", peer)
	bind("U2", f.owner)
	bindings, err := s.ListBindings(ctx, f.ws, peer)
	if err != nil || len(bindings) != 1 || bindings[0].SenderID != "U1" {
		t.Fatalf("personal bindings: %+v %v", bindings, err)
	}
	if err := s.RemoveBinding(ctx, f.ws, f.owner, bindings[0].ID); !errors.Is(err, service.ErrIMBindingNotFound) {
		t.Fatalf("removed another member's binding: %v", err)
	}
	first, second := send("U1", "hello", true), send("U2", "hello", true)
	if first.ChatID == nil || second.ChatID == nil || *first.ChatID == *second.ChatID {
		t.Fatalf("shared chats: %+v %+v", first, second)
	}
	for id, author := range map[uuid.UUID]uuid.UUID{*first.ChatID: peer, *second.ChatID: f.owner} {
		var got uuid.UUID
		if err := f.pool.QueryRow(ctx, "SELECT author_id FROM chat_messages WHERE workspace_id=$1 AND chat_id=$2 AND role='user'", f.ws, id).Scan(&got); err != nil || got != author {
			t.Fatalf("author %v want %v: %v", got, author, err)
		}
	}
	draft := func() uuid.UUID {
		t.Helper()
		noRun(send("U1", "/任务 title\ndescription", true))
		link, err := url.Parse(strings.Fields(last())[len(strings.Fields(last()))-1])
		if err != nil {
			t.Fatal(err)
		}
		id, err := uuid.Parse(link.Path[strings.LastIndex(link.Path, "/")+1:])
		if err != nil {
			t.Fatalf("draft link: %s", last())
		}
		return id
	}
	beforeChats, beforeMessages, beforeRuns = countChatActivity()
	id := draft()
	if c, m, r := countChatActivity(); c != beforeChats || m != beforeMessages || r != beforeRuns {
		t.Fatalf("task command changed chat activity: %d/%d/%d", c, m, r)
	}
	if _, err := s.GetDraft(ctx, f.ws, f.owner, id); !errors.Is(err, service.ErrMessageDraftNotFound) {
		t.Fatalf("other reader: %v", err)
	}
	item, err := s.GetDraft(ctx, f.ws, peer, id)
	if err != nil || item.Title != "title" || item.Description != "description" || item.Status != "pending" {
		t.Fatalf("draft %+v: %v", item, err)
	}
	var inbox bool
	if err := f.pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM inbox_items WHERE workspace_id=$1 AND user_id=$2 AND details->>'draft_id'=$3)", f.ws, peer, id.String()).Scan(&inbox); err != nil || !inbox {
		t.Fatalf("inbox %v: %v", inbox, err)
	}
	memberCtx := service.WithViewer(service.WithMemberActor(ctx, peer), peer, "member")
	input := service.IssueInput{Title: new("edited title")}
	if _, err := s.ConfirmDraft(ctx, f.ws, f.owner, id, input); !errors.Is(err, service.ErrMessageDraftNotFound) {
		t.Fatalf("other confirmation: %v", err)
	}
	if err := s.DiscardDraft(ctx, f.ws, f.owner, id); !errors.Is(err, service.ErrMessageDraftNotFound) {
		t.Fatalf("other discard: %v", err)
	}
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	project, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Archived")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, "UPDATE projects SET archived_at=$3 WHERE workspace_id=$1 AND id=$2", f.ws, project.ID, statusClock()); err != nil {
		t.Fatal(err)
	}
	archived := input
	archived.ProjectID = new(pgconv.UUID(project.ID))
	if _, err := s.ConfirmDraft(memberCtx, f.ws, peer, id, archived); !errors.Is(err, service.ErrProjectArchived) {
		t.Fatalf("archived project: %v", err)
	}
	item, err = s.GetDraft(ctx, f.ws, peer, id)
	if err != nil || item.Status != "pending" {
		t.Fatalf("failed confirmation consumed draft: %+v %v", item, err)
	}
	mu.Lock()
	failReply = true
	mu.Unlock()
	var wg sync.WaitGroup
	var results [2]service.Issue
	var errs [2]error
	for i := range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); results[i], errs[i] = s.ConfirmDraft(memberCtx, f.ws, peer, id, input) }()
	}
	wg.Wait()
	success := 0
	for i, err := range errs {
		if err == nil {
			success++
			if !strings.Contains(last(), results[i].Identifier) || !strings.Contains(last(), "edited title") {
				t.Errorf("bad receipt %s", last())
			}
		} else if !errors.Is(err, service.ErrMessageDraftProcessed) {
			t.Errorf("confirm: %v", err)
		}
	}
	if success != 1 {
		t.Fatalf("successful confirmations: %d", success)
	}
	mu.Lock()
	failReply = false
	mu.Unlock()
	id = draft()
	if _, err := f.pool.Exec(ctx, "UPDATE message_issue_drafts SET expires_at=$3 WHERE workspace_id=$1 AND id=$2", f.ws, id, statusClock()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ConfirmDraft(memberCtx, f.ws, peer, id, input); !errors.Is(err, service.ErrMessageDraftProcessed) {
		t.Fatalf("expired confirmation: %v", err)
	}
	item, err = s.GetDraft(ctx, f.ws, peer, id)
	if err != nil || item.Status != "expired" {
		t.Fatalf("expired draft: %+v %v", item, err)
	}
	id = draft()
	if err := s.DiscardDraft(ctx, f.ws, peer, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ConfirmDraft(memberCtx, f.ws, peer, id, input); !errors.Is(err, service.ErrMessageDraftProcessed) {
		t.Fatalf("discarded confirmation: %v", err)
	}
	mu.Lock()
	failReply = true
	mu.Unlock()
	noRun(send("U1", "/issue Unreachable reply", true))
	mu.Lock()
	failReply = false
	mu.Unlock()
	var saved bool
	var status string
	if err := f.pool.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM message_issue_drafts WHERE workspace_id=$1 AND user_id=$2 AND title='Unreachable reply' AND status='pending'),
		       (SELECT status FROM agent_messaging_channels WHERE workspace_id=$1 AND id=$3)
	`, f.ws, peer, ch.ID).Scan(&saved, &status); err != nil || !saved || status != "error" {
		t.Fatalf("draft after failed reply: saved=%v channel=%q err=%v", saved, status, err)
	}
	if _, err := f.pool.Exec(ctx, "UPDATE members SET role='guest' WHERE workspace_id=$1 AND user_id=$2", f.ws, peer); err != nil {
		t.Fatal(err)
	}
	noRun(send("U1", "guest", true))
	if _, err := f.pool.Exec(ctx, "UPDATE members SET role='member' WHERE workspace_id=$1 AND user_id=$2", f.ws, peer); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, "UPDATE agents SET visibility='private' WHERE workspace_id=$1 AND id=$2", f.ws, f.agent); err != nil {
		t.Fatal(err)
	}
	noRun(send("U1", "/issue hidden", true))
	if err := service.NewWorkspaceService(f.pool, f.q, statusClock).RemoveMember(ctx, f.ws, f.owner, peer); err != nil {
		t.Fatal(err)
	}
	if _, err := f.q.GetIMSenderBinding(ctx, db.GetIMSenderBindingParams{WorkspaceID: f.ws, ChannelID: ch.ID, SenderID: "U1"}); err == nil {
		t.Fatal("binding survived departure")
	}
	if err := f.pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM inbox_items WHERE workspace_id=$1 AND user_id=$2 AND kind='message_issue_draft')", f.ws, peer).Scan(&inbox); err != nil || inbox {
		t.Fatalf("draft inbox items survived departure: %v %v", inbox, err)
	}
	noRun(send("U1", "departed", true))
}
