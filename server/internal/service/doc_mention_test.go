package service_test

import (
	"baton/server/internal/service"
	"baton/server/internal/testutil"
	"baton/server/pkg/db/pgconv"
	"fmt"
	"github.com/google/uuid"
	"strings"
	"testing"
	"time"
)

func TestChatDocReferenceContextAndVisibility(t *testing.T) {
	t.Parallel()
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
	if _, err := docs.Edit(service.WithRunPrincipal(ctx, principal, b.RunToken), f.ws, d.ID, service.Actor{Type: "agent", ID: b.Run.AgentID}, service.EditDocInput{Old: "Do not inline", New: "Edited"}); err == nil {
		t.Fatal("expected ordinary non-chief chat run to be forbidden from editing doc")
	}
	chiefPrincipal := principal
	chiefPrincipal.IsChiefOfStaff = true
	edited, err := docs.Edit(service.WithRunPrincipal(ctx, chiefPrincipal, b.RunToken), f.ws, d.ID, service.Actor{Type: "agent", ID: b.Run.AgentID}, service.EditDocInput{Old: "Do not inline", New: "Edited"})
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
	t.Parallel()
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
	t.Parallel()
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

func TestChatPrivateIssueAndProjectReferences(t *testing.T) {
	t.Parallel()
	f := newMultiAgentSquadFixture(t)
	ownerCtx := service.WithViewer(service.WithMemberActor(t.Context(), f.owner), f.owner, service.RoleOwner)
	chats := service.NewChatService(f.pool, f.q, statusClock, f.runs)
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)

	privProj, err := projects.Create(ownerCtx, f.ws, f.owner, service.ProjectInput{
		Name:        new("Secret Project"),
		Description: new("Confidential roadmap details"),
		Visibility:  new("private"),
	})
	if err != nil {
		t.Fatal(err)
	}
	pubProj, err := projects.Create(ownerCtx, f.ws, f.owner, service.ProjectInput{
		Name:        new("Public Project"),
		Description: new("Shared roadmap"),
		Visibility:  new("workspace"),
	})
	if err != nil {
		t.Fatal(err)
	}
	privProjUUID := pgconv.UUID(privProj.ID)
	privIssue, err := f.issues.Create(ownerCtx, f.ws, f.actor, service.IssueInput{
		Title:       new("Secret Task"),
		Description: new("First line\nSecond line\n" + strings.Repeat("描", 3000-23) + "description overflow"),
		Priority:    new("urgent"),
		ProjectID:   &privProjUUID,
	})
	if err != nil {
		t.Fatal(err)
	}
	pubIssue, err := f.issues.Create(ownerCtx, f.ws, f.actor, service.IssueInput{
		Title:       new("Public Task"),
		Description: new("Shared task payload"),
	})
	if err != nil {
		t.Fatal(err)
	}

	for i := range 7 {
		body := fmt.Sprintf("private comment %d \nDetails ", i) + strings.Repeat("評", 1000) + "comment overflow"
		at := statusClock().Add(time.Duration(i) * time.Minute)
		_, err := f.pool.Exec(ownerCtx, `INSERT INTO comments
			(id, workspace_id, issue_id, author_type, author_id, body, created_at, updated_at, deleted_at)
			VALUES ($1, $2, $3, 'member', $4, $5, $6, $6, CASE WHEN $7 THEN $6::timestamptz END)`,
			uuid.New(), f.ws, privIssue.ID, f.owner, body, at, i == 6)
		if err != nil {
			t.Fatal(err)
		}
	}

	outsider := createWorkspaceUser(t, f.q, "chat-ref-outsider@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, outsider, service.RoleMember)
	outsiderCtx := service.WithViewer(service.WithMemberActor(t.Context(), outsider), outsider, service.RoleMember)

	agent := f.createBoundAgent(t, "ChatRefAgent")
	chat, err := chats.Create(outsiderCtx, f.ws, outsider, service.CreateChatInput{
		Visibility: service.ChatVisibilityPrivate,
		AgentID:    agent.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	body := fmt.Sprintf("[x](mention://issue/%s) [y](mention://project/%s) [pubI](mention://issue/%s) [pubP](mention://project/%s)",
		privIssue.ID, privProj.ID, pubIssue.ID, pubProj.ID)
	sent, err := chats.SendMessage(outsiderCtx, f.ws, outsider, chat.ID, service.SendChatMessageInput{
		Body:       body,
		BusyAction: "queue",
	})
	if err != nil {
		t.Fatal(err)
	}
	bundle := f.claimByRunID(t, sent.Run.ID)
	for _, item := range bundle.Chat.ContextItems {
		if item.ID == privIssue.ID.String() || item.ID == privProj.ID.String() {
			t.Errorf("leaked private context item to outsider chat run: %+v", item)
		}
	}
	if len(bundle.Chat.ContextItems) != 2 {
		t.Errorf("got %d context items (%+v), want 2 visible items", len(bundle.Chat.ContextItems), bundle.Chat.ContextItems)
	}

	// Project made private after message send, before claim ("can open it now").
	chat2, err := chats.Create(outsiderCtx, f.ws, outsider, service.CreateChatInput{
		Visibility: service.ChatVisibilityPrivate,
		AgentID:    f.createBoundAgent(t, "ChatRefAgent2").ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	sent2, err := chats.SendMessage(outsiderCtx, f.ws, outsider, chat2.ID, service.SendChatMessageInput{
		Body:             "check context",
		ContextProjectID: &pubProj.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := projects.Update(ownerCtx, f.ws, pubProj.ID, f.owner, service.RoleOwner, service.ProjectInput{
		Visibility: new("private"),
	}); err != nil {
		t.Fatal(err)
	}
	bundle2 := f.claimByRunID(t, sent2.Run.ID)
	if len(bundle2.Chat.ContextItems) != 0 {
		t.Errorf("leaked newly-privatized context_project_id at claim time: %+v", bundle2.Chat.ContextItems)
	}

	// Workspace owner can open private project and issue in their own chat run.
	ownerChat, err := chats.Create(ownerCtx, f.ws, f.owner, service.CreateChatInput{
		Visibility: service.ChatVisibilityPrivate,
		AgentID:    f.createBoundAgent(t, "OwnerRefAgent").ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	issueRefs := []string{fmt.Sprintf("[private](mention://issue/%s)", privIssue.ID), fmt.Sprintf("[public](mention://issue/%s)", pubIssue.ID)}
	var beyondBudget uuid.UUID
	for i := range 2 {
		issue, err := f.issues.Create(ownerCtx, f.ws, f.actor, service.IssueInput{Title: new(fmt.Sprintf("Additional task %d", i))})
		if err != nil {
			t.Fatal(err)
		}
		issueRefs = append(issueRefs, fmt.Sprintf("[extra](mention://issue/%s)", issue.ID))
		beyondBudget = issue.ID
	}
	ownerSent, err := chats.SendMessage(ownerCtx, f.ws, f.owner, ownerChat.ID, service.SendChatMessageInput{
		Body:             strings.Join(issueRefs, " "),
		ContextProjectID: &privProj.ID,
	})
	if err != nil {
		t.Fatalf("owner context_project_id failed: %v", err)
	}
	ownerBundle := f.claimByRunID(t, ownerSent.Run.ID)
	if len(ownerBundle.Chat.ContextItems) != 4 {
		t.Fatalf("owner context items = %d, want one project and three issues", len(ownerBundle.Chat.ContextItems))
	}

	owner, err := f.q.GetUserByID(ownerCtx, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	var foundPrivateIssue bool
	for _, item := range ownerBundle.Chat.ContextItems {
		if item.ID == beyondBudget.String() {
			t.Errorf("fourth issue exceeded the context budget")
		}
		if item.ID != privIssue.ID.String() {
			continue
		}
		foundPrivateIssue = true
		if got := strings.Count(item.Summary, "private comment "); got != 5 {
			t.Errorf("included %d comments, want 5", got)
		}
		for _, expected := range []string{
			"First line\n    Second line", strings.Repeat("描", 3000-23),
			"private comment 1", "private comment 5", "\n    Details ",
			owner.Name + " (" + statusClock().Add(5*time.Minute).Format(time.RFC3339) + ")",
		} {
			if !strings.Contains(item.Summary, expected) {
				t.Errorf("expected content missing from issue context (length %d)", len(expected))
			}
		}
		for _, unexpected := range []string{"description overflow", "comment overflow", "private comment 0 ", "private comment 6 "} {
			if strings.Contains(item.Summary, unexpected) {
				t.Errorf("unexpected issue context: %s", unexpected)
			}
		}
	}

	if !foundPrivateIssue {
		t.Error("the owner did not receive the referenced private issue")
	}

	hiddenChat, err := chats.Create(outsiderCtx, f.ws, outsider, service.CreateChatInput{
		Visibility: service.ChatVisibilityPrivate,
		AgentID:    f.createBoundAgent(t, "HiddenProjAgent").ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	missingID := uuid.New()
	_, missingErr := chats.SendMessage(outsiderCtx, f.ws, outsider, hiddenChat.ID, service.SendChatMessageInput{
		Body:             "hello",
		ContextProjectID: &missingID,
	})
	_, hiddenErr := chats.SendMessage(outsiderCtx, f.ws, outsider, hiddenChat.ID, service.SendChatMessageInput{
		Body:             "hello",
		ContextProjectID: &privProj.ID,
	})
	if missingErr == nil || hiddenErr == nil || missingErr.Error() != hiddenErr.Error() {
		t.Errorf("context_project_id errors differ or succeeded: missing=%v hidden=%v", missingErr, hiddenErr)
	}

	// A run started by an agent or the system works inside private projects
	// too (squad synthesis reading its child tasks), so it is not filtered by
	// a member.
	memberlessCtx := service.WithRunPrincipal(t.Context(), service.RunPrincipal{WorkspaceID: f.ws}, "test")
	if _, err := projects.Get(memberlessCtx, f.ws, privProj.ID); err != nil {
		t.Errorf("run without a trigger member lost its private project: %v", err)
	}
	if _, err := f.issues.Get(memberlessCtx, f.ws, privIssue.ID.String()); err != nil {
		t.Errorf("run without a trigger member lost a private task: %v", err)
	}
}
