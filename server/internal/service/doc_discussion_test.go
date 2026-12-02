package service_test

import (
	"baton/server/internal/service"
	"baton/server/internal/testutil"
	"fmt"
	"github.com/google/uuid"
	"strings"
	"testing"
)

func TestDocDiscussionRoutingQueueAndLifecycle(t *testing.T) {
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	chats := service.NewChatService(f.pool, f.q, statusClock, f.runs)
	inbox := service.NewInboxService(f.pool, f.q, statusClock)
	f.runs.Inbox = inbox
	docs := service.NewDocService(f.pool, f.q, chats, inbox, statusClock)
	d, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "Discussion", Content: "body"})
	if err != nil {
		t.Fatal(err)
	}
	root, err := docs.CreateComment(ctx, f.ws, d.ID, f.actor, service.CreateDocCommentInput{Body: "Please review", MentionAgentID: &f.agent})
	if err != nil || root.RunID == nil {
		t.Fatal(root, err)
	}
	list, _, err := chats.List(ctx, f.ws, f.owner, service.ChatListInput{})
	if err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	if _, err := chats.SendMessage(ctx, f.ws, f.owner, *root.ChatID, service.SendChatMessageInput{Body: "direct", BusyAction: "queue"}); err == nil {
		t.Fatal("carrier accepted direct message")
	}
	first := f.claimCollaborationRun(t)
	f.startSteerable(t, first.Run.ID)
	reply, err := docs.CreateComment(ctx, f.ws, d.ID, f.actor, service.CreateDocCommentInput{ParentID: &root.ID, Body: "Also check title"})
	if err != nil || reply.ChatID == nil || *reply.ChatID != *root.ChatID || *reply.RunID == *root.RunID {
		t.Fatal(reply, err)
	}
	req := f.finishRequest("completed", "")
	req.SessionID = "same-session"
	req.FinalText = "First reply"
	if _, err = f.runs.FinishRun(ctx, f.ws, f.owner, first.Run.ID, req); err != nil {
		t.Fatal(err)
	}
	next := f.claimCollaborationRun(t)
	if next.Run.ID != *reply.RunID || next.Run.SessionID != "same-session" {
		t.Fatal(next.Run)
	}
	if _, err = f.runs.FinishRun(ctx, f.ws, f.owner, next.Run.ID, f.finishRequest("failed", "permanent")); err != nil {
		t.Fatal(err)
	}
	comments, err := docs.ListComments(ctx, f.ws, d.ID)
	if err != nil || len(comments) != 4 {
		t.Fatal(comments, err)
	}
	var answer service.DocComment
	failed := false
	for _, c := range comments {
		if c.AuthorType == "agent" && c.RunID != nil && c.ParentID != nil && *c.ParentID == root.ID {
			if c.Body == "First reply" {
				answer = c
			}
			if strings.Contains(c.Body, "failed") {
				failed = true
			}
		}
	}
	if answer.RunID == nil || !failed {
		t.Fatal(comments)
	}
	member := createWorkspaceUser(t, f.q, "discussion@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, member, service.RoleMember)
	mention, err := docs.CreateComment(ctx, f.ws, d.ID, f.actor, service.CreateDocCommentInput{ParentID: &answer.ID, Body: fmt.Sprintf("[Member](mention://member/%s)", member)})
	if err != nil || mention.RunID != nil || *mention.ParentID != root.ID {
		t.Fatal(mention, err)
	}
	items, err := inbox.List(ctx, f.ws, member, "inbox", 20)
	if err != nil || len(items.Items) != 1 || items.Items[0].Kind != "doc_mentioned" {
		t.Fatal(items, err)
	}
	again, err := docs.CreateComment(ctx, f.ws, d.ID, f.actor, service.CreateDocCommentInput{ParentID: &answer.ID, Body: "Follow up"})
	if err != nil || again.ChatID == nil || *again.ChatID != *root.ChatID {
		t.Fatal(again, err)
	}
	for _, resolved := range []bool{true, false} {
		c, e := docs.UpdateComment(ctx, f.ws, d.ID, again.ID, f.actor, service.RoleOwner, service.UpdateDocCommentInput{Resolved: &resolved})
		if e != nil || c.ID != root.ID || (c.ResolvedAt != nil) != resolved {
			t.Fatal(c, e)
		}
	}
	if err = docs.DeleteComment(ctx, f.ws, d.ID, root.ID, f.actor, service.RoleOwner); err != nil {
		t.Fatal(err)
	}
	comments, err = docs.ListComments(ctx, f.ws, d.ID)
	if err != nil || len(comments) != 0 {
		t.Fatal(comments, err)
	}
}

func TestDocThreadNotificationPrecedence(t *testing.T) {
	f := newRunFixture(t)
	docs := service.NewDocService(f.pool, f.q, nil, nil, statusClock)
	inbox := service.NewInboxService(f.pool, f.q, statusClock)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	d, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "Review"})
	if err != nil {
		t.Fatal(err)
	}
	root, err := docs.CreateComment(ctx, f.ws, d.ID, f.actor, service.CreateDocCommentInput{Body: "Review"})
	if err != nil {
		t.Fatal(err)
	}
	a := createWorkspaceUser(t, f.q, "first@example.test")
	b := createWorkspaceUser(t, f.q, "second@example.test")
	for _, member := range []uuid.UUID{a, b} {
		testutil.AddWorkspaceMember(t, f.pool, f.ws, member, service.RoleMember)
		if _, err := docs.CreateComment(service.WithMemberActor(t.Context(), member), f.ws, d.ID, service.Actor{Type: "member", ID: member}, service.CreateDocCommentInput{ParentID: &root.ID, Body: "Participating"}); err != nil {
			t.Fatal(err)
		}
	}
	c, err := docs.CreateComment(ctx, f.ws, d.ID, f.actor, service.CreateDocCommentInput{ParentID: &root.ID, Body: fmt.Sprintf("[A](mention://member/%s)", a)})
	if err != nil {
		t.Fatal(err)
	}
	for member, want := range map[uuid.UUID]string{a: "doc_mentioned", b: "doc_comment", f.owner: ""} {
		list, e := inbox.List(ctx, f.ws, member, "inbox", 20)
		if e != nil {
			t.Fatal(e)
		}
		var kinds []string
		for _, item := range list.Items {
			if strings.Contains(string(item.Details), c.ID.String()) {
				kinds = append(kinds, item.Kind)
			}
		}
		if strings.Join(kinds, ",") != want {
			t.Fatalf("member %s got %v, want %s", member, kinds, want)
		}
	}
}
