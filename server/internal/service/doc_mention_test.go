package service_test

import (
	"baton/server/internal/service"
	"baton/server/internal/testutil"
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
	reader := createWorkspaceUser(t, f.q, "public-chat-reader@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, reader, service.RoleMember)
	hidden := service.WithMemberActor(t.Context(), reader)
	chat, err := chats.Create(ctx, f.ws, f.owner, service.CreateChatInput{Visibility: service.ChatVisibilityWorkspace, AgentID: f.createBoundAgent(t, "Reader").ID})
	if err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf("[Old title](mention://doc/%s)", d.ID)
	sent, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: body})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(sent.Message.Body, "Old title") {
		t.Error("stored mention includes its title")
	}
	if _, err = f.pool.Exec(ctx, "UPDATE chat_messages SET body=$1 WHERE id=$2", body, sent.Message.ID); err != nil {
		t.Fatal(err)
	}
	detail, err := chats.Get(hidden, f.ws, reader, chat.ID, service.ChatGetInput{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(detail.Messages[0].Body, "Old title") {
		t.Error("legacy chat body includes stale title")
	}
	result, err := service.NewSearchService(f.pool, f.q).Search(hidden, f.ws, reader, service.SearchInput{Category: "chat", Query: "Old title"})
	if err != nil || len(result.Results) != 0 {
		t.Fatalf("legacy label matched search: %v, %v", result.Results, err)
	}
	readers, err := docs.ConnectedReaders(ctx, f.ws, d.ID, []uuid.UUID{f.owner, reader})
	if err != nil || len(readers) != 1 || readers[0] != f.owner {
		t.Fatalf("private document recipients: %v, %v", readers, err)
	}
	var extraRuns, notifications int
	if err := f.pool.QueryRow(ctx, "SELECT (SELECT count(*) FROM runs WHERE workspace_id=$1 AND chat_id=$2 AND id<>$3),(SELECT count(*) FROM inbox_items WHERE workspace_id=$1 AND details->>'doc_id'=$4)", f.ws, chat.ID, sent.Run.ID, d.ID.String()).Scan(&extraRuns, &notifications); err != nil || extraRuns != 0 || notifications != 0 {
		t.Fatal(extraRuns, notifications, err)
	}
	b := f.claimByRunID(t, sent.Run.ID)
	if len(b.Chat.ContextItems) != 1 {
		t.Fatal(b.Chat.ContextItems)
	}
	if strings.Contains(b.Chat.TriggerBody, "Old title") {
		t.Error("run prompt includes stored mention label")
	}
	item := b.Chat.ContextItems[0]
	if item.Label != d.Title || item.ID != d.ID.String() || !strings.Contains(item.Summary, "revision 1") || !strings.Contains(item.Summary, "baton doc get") || strings.Contains(item.Summary, d.Content) {
		t.Fatal(item)
	}
	principal, err := f.runs.AuthenticateRunToken(ctx, b.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	edited, err := docs.Edit(service.WithRunPrincipal(ctx, principal, b.RunToken), f.ws, d.ID, service.Actor{Type: "agent", ID: b.Run.AgentID}, service.EditDocInput{Old: "Do not inline", New: "Edited"})
	if err != nil {
		t.Fatal(err)
	}
	rev, err := docs.Revision(ctx, f.ws, d.ID, edited.Revision)
	if err != nil || rev.RunID == nil || *rev.RunID != b.Run.ID || !strings.Contains(string(rev.Source), chat.ID.String()) {
		t.Fatal(rev, err)
	}

	ref, err := docs.Reference(hidden, f.ws, d.ID)
	if err != nil || ref.Status != "forbidden" || ref.Title != "" {
		t.Fatal(ref, err)
	}
	missing, err := docs.Reference(hidden, f.ws, uuid.New())
	if err != nil || missing != ref {
		t.Fatal("hidden and missing references differ", err)
	}
	if sent, err := chats.SendMessage(hidden, f.ws, reader, chat.ID, service.SendChatMessageInput{Body: body, BusyAction: "queue"}); err != nil || sent.Message.Body != service.NeutralDocMentions(body) {
		t.Fatal("chat lost unavailable reference", err)
	}
}

func TestIssueDescriptionAndTriggerCommentReferenceCurrentDocs(t *testing.T) {
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	docs := service.NewDocService(f.pool, f.q, nil, nil, statusClock)
	a, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "Description doc", Content: "never inline"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "Comment doc", Content: "also never inline"})
	if err != nil {
		t.Fatal(err)
	}
	desc := mentionRunTarget("doc", a.ID)
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Read latest"), Description: &desc, StatusKey: new("todo")})
	if err != nil {
		t.Fatal(err)
	}
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	comments.Runs = f.runs
	posted, err := comments.CreateWithRouting(ctx, f.ws, issue.Identifier, f.actor, service.CreateCommentInput{Body: mentionRunTarget("agent", f.agent) + " " + mentionRunTarget("doc", b.ID)})
	if err != nil || len(posted.TriggeredRuns) != 1 {
		t.Fatal(err)
	}
	bundle := f.mustClaim(t, posted.TriggeredRuns[0].ID)
	refs := bundle.Issue.Documents
	if len(refs) != 2 || refs[0].ID != a.ID.String() || refs[1].ID != b.ID.String() {
		t.Fatal(refs)
	}
	for _, r := range refs {
		if !strings.Contains(r.Summary, "baton doc get") || strings.Contains(r.Summary, "never inline") {
			t.Fatal(r)
		}
	}
}

func TestStoredDocumentLabelsRespectMarkdownBoundaries(t *testing.T) {
	href := "](mention://doc/" + uuid.NewString() + ")"
	old := "[Old\\] title" + href
	canonical := "[doc" + href
	body := "before " + old + " " + old + "\n\n`" + old + "`\n\n> ~~~\n> " + old + "\n> ~~~\n\n<!-- " + old + " -->\n" + old
	want := "before " + canonical + " " + canonical + "\n\n`" + old + "`\n\n> ~~~\n> " + old + "\n> ~~~\n\n<!-- " + old + " -->\n" + canonical
	if got := service.NeutralDocMentions(body); got != want {
		t.Fatalf("canonical Markdown: %q", got)
	}
	if got := service.NeutralDocMentions(want); got != want {
		t.Fatal("normalization changed a canonical reference")
	}
}
