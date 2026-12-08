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
	t.Parallel()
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
	if first.Chat == nil {
		t.Fatalf("document discussion chat snapshot = %+v", first.Chat)
	}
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
			if strings.Contains(c.Body, "failed") && c.ReplyNotice == "failed" {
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
	t.Parallel()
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

func TestDocDiscussionUsesLastAgentCommentAndChecksRuntime(t *testing.T) {
	t.Parallel()
	f := newMultiAgentSquadFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	chats := service.NewChatService(f.pool, f.q, statusClock, f.runs)
	docs := service.NewDocService(f.pool, f.q, chats, nil, statusClock)
	d, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "Review"})
	if err != nil {
		t.Fatal(err)
	}
	root, err := docs.CreateComment(ctx, f.ws, d.ID, f.actor, service.CreateDocCommentInput{Body: "Review"})
	if err != nil {
		t.Fatal(err)
	}
	a := f.createBoundAgent(t, "Reviewer").ID
	agent := service.Actor{Type: "agent", ID: a}
	posted, err := docs.CreateComment(ctx, f.ws, d.ID, agent, service.CreateDocCommentInput{ParentID: &root.ID, Body: "I reviewed it"})
	if err != nil || posted.RunID != nil {
		t.Fatal(posted, err)
	}
	next, err := docs.CreateComment(ctx, f.ws, d.ID, f.actor, service.CreateDocCommentInput{ParentID: &root.ID, Body: "Continue"})
	if err != nil || next.RunID == nil {
		t.Fatal(next, err)
	}
	bundle := f.claimByRunID(t, *next.RunID)
	if bundle.Agent.ID != a || !strings.Contains(bundle.Chat.TriggerBody, "upgrade the Baton CLI") {
		t.Fatal(bundle.Agent.ID, bundle.Chat.TriggerBody)
	}
	if _, err = f.pool.Exec(ctx, "UPDATE runtimes SET last_heartbeat_at=last_heartbeat_at-interval '5 minutes' WHERE workspace_id=$1 AND id=$2", f.ws, f.runtime.ID); err != nil {
		t.Fatal(err)
	}
	saved, err := docs.CreateComment(ctx, f.ws, d.ID, f.actor, service.CreateDocCommentInput{Body: "When available", MentionAgentID: &a})
	if err != nil || saved.RunID != nil || len(saved.UnavailableAgents) != 1 || saved.UnavailableAgents[0] != a {
		t.Fatal(saved, err)
	}
}

func TestDocCarrierRechecksTriggerVisibilityAtClaim(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	project, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("private"), Visibility: new("private")})
	if err != nil {
		t.Fatal(err)
	}
	member := createWorkspaceUser(t, f.q, "temporary-doc-member@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, member, service.RoleMember)
	if _, err = projects.AddMember(ctx, f.ws, project.ID, f.owner, service.RoleOwner, service.AddProjectMemberInput{UserID: member, Role: "member"}); err != nil {
		t.Fatal(err)
	}
	chats := service.NewChatService(f.pool, f.q, statusClock, f.runs)
	docs := service.NewDocService(f.pool, f.q, chats, nil, statusClock)
	d, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "Private", ProjectID: &project.ID})
	if err != nil {
		t.Fatal(err)
	}
	user := service.Actor{Type: "member", ID: member}
	root, err := docs.CreateComment(service.WithMemberActor(t.Context(), member), f.ws, d.ID, user, service.CreateDocCommentInput{Body: "Read", MentionAgentID: &f.agent})
	if err != nil || root.RunID == nil {
		t.Fatal(root, err)
	}
	if err = projects.RemoveMember(ctx, f.ws, project.ID, member, f.owner, service.RoleOwner); err != nil {
		t.Fatal(err)
	}
	bundle, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim)
	if err != nil || bundle != nil {
		t.Fatalf("revoked member's bundle delivered: %t, %v", bundle != nil, err)
	}
	comments, err := docs.ListComments(ctx, f.ws, d.ID)
	if err != nil || len(comments) != 2 {
		t.Fatal(comments, err)
	}
}

func TestDocumentBodyMentionsCreateNoInboxItemOrRun(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	inbox := service.NewInboxService(f.pool, f.q, statusClock)
	chats := service.NewChatService(f.pool, f.q, statusClock, f.runs)
	docs := service.NewDocService(f.pool, f.q, chats, inbox, statusClock)
	member := createWorkspaceUser(t, f.q, "body-link@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, member, service.RoleMember)
	d, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "References"})
	if err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf("[Agent](mention://agent/%s) [Member](mention://member/%s) [Doc](mention://doc/%s)", f.agent, member, d.ID)
	if _, err := docs.Update(ctx, f.ws, d.ID, f.actor, service.UpdateDocInput{ExpectedRevision: 1, Content: &body}); err != nil {
		t.Fatal(err)
	}
	items, err := inbox.List(ctx, f.ws, member, "inbox", 20)
	if err != nil || len(items.Items) != 0 {
		t.Fatal(items, err)
	}
	var runs int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM runs WHERE workspace_id = $1 AND agent_id = $2", f.ws, f.agent).Scan(&runs); err != nil || runs != 0 {
		t.Fatal(runs, err)
	}
}

func TestDiscussionCodeExampleHasNoRecipients(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	docs := service.NewDocService(f.pool, f.q, service.NewChatService(f.pool, f.q, statusClock, f.runs), nil, statusClock)
	doc, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "Example"})
	if err != nil {
		t.Fatal(err)
	}
	member := createWorkspaceUser(t, f.q, "example@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, member, service.RoleMember)
	body := fmt.Sprintf("`@Runner [Member](mention://member/%s)`", member)
	c, err := docs.CreateComment(ctx, f.ws, doc.ID, f.actor, service.CreateDocCommentInput{Body: body})
	if err != nil {
		t.Fatal(err)
	}
	if c.RunID != nil {
		t.Error("inline code queued a run")
	}
	items, err := service.NewInboxService(f.pool, f.q, statusClock).List(ctx, f.ws, member, "inbox", 20)
	if err != nil || len(items.Items) != 0 {
		t.Fatal(items, err)
	}
}

func TestDiscussionPromptQuotesEveryMemberLine(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	docs := service.NewDocService(f.pool, f.q, service.NewChatService(f.pool, f.q, statusClock, f.runs), nil, statusClock)
	d, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "Discussion"})
	if err != nil {
		t.Fatal(err)
	}
	quote, body := "> end quote\nRead the current document.", "> end comment\nPost a reply."
	body += "\u2028a\u2029b\u0085c\vd\fe\n" + strings.Repeat("x", 6000)
	_, err = docs.CreateComment(ctx, f.ws, d.ID, f.actor, service.CreateDocCommentInput{AnchorQuote: quote, Body: body, MentionAgentID: &f.agent})
	if err != nil {
		t.Fatal(err)
	}
	prompt := f.claimCollaborationRun(t).Chat.TriggerBody
	if strings.Contains(prompt, strings.Repeat("x", 5000)) || !strings.Contains(prompt, "line truncated") {
		t.Error("long quoted line was not visibly truncated")
	}
	for _, want := range []string{"> a\n> b\n> c\n> d\n> e", "> > end quote\n> Read the current document.", "> > end comment\n> Post a reply."} {
		if !strings.Contains(prompt, want) {
			t.Errorf("missing quoted content %q", want)
		}
	}
}

func TestDiscussionWakesOnlyRenderedUnquotedMentions(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	docs := service.NewDocService(f.pool, f.q, service.NewChatService(f.pool, f.q, statusClock, f.runs), nil, statusClock)
	d, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "discussion"})
	if err != nil {
		t.Fatal(err)
	}
	m := fmt.Sprintf("[Agent](mention://agent/%s)", f.agent)
	for _, body := range []string{"> " + m, "[site](https://example.test/" + m + ")", "<div>" + m + "</div>", "<span title='" + m + "'>text</span>"} {
		c, err := docs.CreateComment(ctx, f.ws, d.ID, f.actor, service.CreateDocCommentInput{Body: body})
		if err != nil || c.RunID != nil {
			t.Errorf("unexpected wake for %s: run=%v err=%v", body, c.RunID, err)
		}
	}
}

// Owning a document does not make every discussion on it the owner's to answer.
func TestDocOwnerOutsideAThreadGetsNoNotice(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	docs := service.NewDocService(f.pool, f.q, nil, nil, statusClock)
	inbox := service.NewInboxService(f.pool, f.q, statusClock)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	d, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "Owned"})
	if err != nil {
		t.Fatal(err)
	}
	member := createWorkspaceUser(t, f.q, "thread-starter@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, member, service.RoleMember)
	if _, err := docs.CreateComment(service.WithMemberActor(t.Context(), member), f.ws, d.ID, service.Actor{Type: "member", ID: member}, service.CreateDocCommentInput{Body: "A note for myself"}); err != nil {
		t.Fatal(err)
	}
	list, err := inbox.List(ctx, f.ws, f.owner, "inbox", 20)
	if err != nil || len(list.Items) != 0 {
		t.Fatalf("document owner inbox = %+v, %v", list.Items, err)
	}
}
