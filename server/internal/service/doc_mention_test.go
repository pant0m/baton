package service_test

import (
	"baton/server/internal/service"
	"fmt"
	"github.com/google/uuid"
	"strings"
	"testing"
)

func TestChatDocReferenceContextAndVisibility(t *testing.T) {
	f := newMultiAgentSquadFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	chats := service.NewChatService(f.pool, f.q, statusClock, f.runs)
	docs := service.NewDocService(f.pool, f.q, chats, nil, statusClock)
	project, err := service.NewProjectService(f.pool, f.q, statusClock, nil).Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("private"), Visibility: new("private")})
	if err != nil {
		t.Fatal(err)
	}
	d, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "Current title", Content: "Do not inline this text", ProjectID: &project.ID})
	if err != nil {
		t.Fatal(err)
	}
	chat, err := chats.Create(ctx, f.ws, f.owner, service.CreateChatInput{AgentID: f.createBoundAgent(t, "Reader").ID})
	if err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf("[Old title](mention://doc/%s)", d.ID)
	sent, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: body})
	if err != nil {
		t.Fatal(err)
	}
	var extraRuns, notifications int
	if err := f.pool.QueryRow(ctx, "SELECT (SELECT count(*) FROM runs WHERE workspace_id=$1 AND chat_id=$2 AND id<>$3),(SELECT count(*) FROM inbox_items WHERE workspace_id=$1 AND details->>'doc_id'=$4)", f.ws, chat.ID, sent.Run.ID, d.ID.String()).Scan(&extraRuns, &notifications); err != nil || extraRuns != 0 || notifications != 0 {
		t.Fatal(extraRuns, notifications, err)
	}
	b := f.claimByRunID(t, sent.Run.ID)
	if len(b.Chat.ContextItems) != 1 {
		t.Fatal(b.Chat.ContextItems)
	}
	item := b.Chat.ContextItems[0]
	if item.Label != d.Title || item.ID != d.ID.String() || !strings.Contains(item.Summary, "revision 1") || !strings.Contains(item.Summary, "baton doc get") || strings.Contains(item.Summary, d.Content) {
		t.Fatal(item)
	}
	hidden := service.WithViewer(ctx, uuid.New(), service.RoleOwner)
	ref, err := docs.Reference(hidden, f.ws, d.ID)
	if err != nil || ref.Status != "forbidden" || ref.Title != "" {
		t.Fatal(ref, err)
	}
	if _, err = chats.SendMessage(hidden, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: body, BusyAction: "queue"}); err == nil {
		t.Fatal("accepted hidden document")
	}
}
