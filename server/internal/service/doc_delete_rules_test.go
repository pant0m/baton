package service_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
)

func TestDocAndFolderDeletePermissionRules(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	docs := service.NewDocService(f.pool, f.q, nil, nil, statusClock)
	agents := service.NewAgentService(f.pool, f.q, statusClock)

	adminID := createWorkspaceUser(t, f.q, "doc-del-admin@example.test")
	memberAID := createWorkspaceUser(t, f.q, "doc-del-a@example.test")
	memberBID := createWorkspaceUser(t, f.q, "doc-del-b@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, adminID, service.RoleAdmin)
	testutil.AddWorkspaceMember(t, f.pool, f.ws, memberAID, service.RoleMember)
	testutil.AddWorkspaceMember(t, f.pool, f.ws, memberBID, service.RoleMember)

	ownerCtx := service.WithMemberActor(t.Context(), f.owner)
	adminCtx := service.WithMemberActor(t.Context(), adminID)
	memberACtx := service.WithMemberActor(t.Context(), memberAID)
	memberBCtx := service.WithMemberActor(t.Context(), memberBID)
	adminActor := service.Actor{Type: service.ActorMember, ID: adminID}
	memberAActor := service.Actor{Type: service.ActorMember, ID: memberAID}
	memberBActor := service.Actor{Type: service.ActorMember, ID: memberBID}

	agentA, err := agents.Create(memberACtx, f.ws, memberAID, service.AgentInput{Name: new("Agent A")})
	if err != nil {
		t.Fatalf("create agent A: %v", err)
	}
	agentB, err := agents.Create(memberBCtx, f.ws, memberBID, service.AgentInput{Name: new("Agent B")})
	if err != nil {
		t.Fatalf("create agent B: %v", err)
	}
	agentAActor := service.Actor{Type: service.ActorAgent, ID: agentA.ID}
	agentBActor := service.Actor{Type: service.ActorAgent, ID: agentB.ID}
	issueA := f.createRunIssue(t, "backlog")
	issueB := f.createRunIssue(t, "backlog")
	agentACtx := seedActiveDocRunCtx(t, f.pool, t.Context(), service.RunPrincipal{
		WorkspaceID:   f.ws,
		AgentID:       agentA.ID,
		TriggerUserID: memberAID,
		IssueID:       issueA.ID,
	})
	agentBCtx := seedActiveDocRunCtx(t, f.pool, t.Context(), service.RunPrincipal{
		WorkspaceID:   f.ws,
		AgentID:       agentB.ID,
		TriggerUserID: memberBID,
		IssueID:       issueB.ID,
	})

	// 1. Member-authored doc: other member is forbidden; creator succeeds.
	docByA, err := docs.Create(memberACtx, f.ws, memberAActor, service.CreateDocInput{Title: "By A"})
	if err != nil {
		t.Fatal(err)
	}
	if err := docs.Delete(memberBCtx, f.ws, docByA.ID, memberBActor, service.RoleMember); !errors.Is(err, service.ErrDocDeleteForbidden) {
		t.Fatalf("member B deleting member A doc = %v, want ErrDocDeleteForbidden", err)
	}
	if err := docs.Delete(memberACtx, f.ws, docByA.ID, memberAActor, service.RoleMember); err != nil {
		t.Fatalf("member A deleting own doc: %v", err)
	}

	// 2. Member-authored doc: admin and owner can delete.
	docByA2, err := docs.Create(memberACtx, f.ws, memberAActor, service.CreateDocInput{Title: "By A 2"})
	if err != nil {
		t.Fatal(err)
	}
	if err := docs.Delete(adminCtx, f.ws, docByA2.ID, adminActor, service.RoleAdmin); err != nil {
		t.Fatalf("admin deleting member A doc: %v", err)
	}
	docByA3, err := docs.Create(memberACtx, f.ws, memberAActor, service.CreateDocInput{Title: "By A 3"})
	if err != nil {
		t.Fatal(err)
	}
	if err := docs.Delete(ownerCtx, f.ws, docByA3.ID, f.actor, service.RoleOwner); err != nil {
		t.Fatalf("owner deleting member A doc: %v", err)
	}

	// 3. Agent-authored doc: other member is forbidden; agent's creator succeeds; admin succeeds.
	docByAgentA, err := docs.Create(agentACtx, f.ws, agentAActor, service.CreateDocInput{Title: "By Agent A"})
	if err != nil {
		t.Fatal(err)
	}
	if err := docs.Delete(memberBCtx, f.ws, docByAgentA.ID, memberBActor, service.RoleMember); !errors.Is(err, service.ErrDocDeleteForbidden) {
		t.Fatalf("member B deleting agent A doc = %v, want ErrDocDeleteForbidden", err)
	}
	if err := docs.Delete(memberACtx, f.ws, docByAgentA.ID, memberAActor, service.RoleMember); err != nil {
		t.Fatalf("member A deleting agent A doc: %v", err)
	}

	docByAgentB, err := docs.Create(agentBCtx, f.ws, agentBActor, service.CreateDocInput{Title: "By Agent B"})
	if err != nil {
		t.Fatal(err)
	}
	if err := docs.Delete(adminCtx, f.ws, docByAgentB.ID, adminActor, service.RoleAdmin); err != nil {
		t.Fatalf("admin deleting agent B doc: %v", err)
	}

	// 4. Folder delete rules match doc delete rules (creator, creator of authoring agent, admin/owner).
	folderByA, err := docs.CreateFolder(memberACtx, f.ws, memberAActor, service.CreateDocFolderInput{Name: "Folder A"})
	if err != nil {
		t.Fatal(err)
	}
	if err := docs.DeleteFolder(memberBCtx, f.ws, folderByA.ID, memberBActor, service.RoleMember); !errors.Is(err, service.ErrDocDeleteForbidden) {
		t.Fatalf("member B deleting member A folder = %v, want ErrDocDeleteForbidden", err)
	}
	if err := docs.DeleteFolder(memberACtx, f.ws, folderByA.ID, memberAActor, service.RoleMember); err != nil {
		t.Fatalf("member A deleting own folder: %v", err)
	}

	folderByAgentA, err := docs.CreateFolder(agentACtx, f.ws, agentAActor, service.CreateDocFolderInput{Name: "Agent Folder"})
	if err != nil {
		t.Fatal(err)
	}
	if err := docs.DeleteFolder(memberBCtx, f.ws, folderByAgentA.ID, memberBActor, service.RoleMember); !errors.Is(err, service.ErrDocDeleteForbidden) {
		t.Fatalf("member B deleting agent A folder = %v, want ErrDocDeleteForbidden", err)
	}
	if err := docs.DeleteFolder(memberACtx, f.ws, folderByAgentA.ID, memberAActor, service.RoleMember); err != nil {
		t.Fatalf("member A deleting agent A folder: %v", err)
	}

	folderByAgentB, err := docs.CreateFolder(agentBCtx, f.ws, agentBActor, service.CreateDocFolderInput{Name: "Agent B Folder"})
	if err != nil {
		t.Fatal(err)
	}
	if err := docs.DeleteFolder(ownerCtx, f.ws, folderByAgentB.ID, f.actor, service.RoleOwner); err != nil {
		t.Fatalf("owner deleting agent B folder: %v", err)
	}
}

func TestDocAndCommentDeleteCancelsActiveDiscussionRuns(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	chats := service.NewChatService(f.pool, f.q, statusClock, f.runs)
	inbox := service.NewInboxService(f.pool, f.q, statusClock)
	f.runs.Inbox = inbox
	docs := service.NewDocService(f.pool, f.q, chats, inbox, statusClock)

	var notified []uuid.UUID
	f.runs.OnRunCancelled = func(_, _ uuid.UUID, runID uuid.UUID) {
		notified = append(notified, runID)
	}

	d, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "Spec", Content: "Section one\n\nSection two"})
	if err != nil {
		t.Fatal(err)
	}

	// Thread 1: running run + queued follow-up run + human reply.
	root1, err := docs.CreateComment(ctx, f.ws, d.ID, f.actor, service.CreateDocCommentInput{
		Body:           "Check section one",
		MentionAgentID: &f.agent,
	})
	if err != nil || root1.RunID == nil {
		t.Fatalf("create root1: %+v %v", root1, err)
	}
	claimed1 := f.claimCollaborationRun(t)
	if claimed1.Run.ID != *root1.RunID {
		t.Fatalf("claimed run = %s, want %s", claimed1.Run.ID, *root1.RunID)
	}
	f.startSteerable(t, claimed1.Run.ID)

	reply1, err := docs.CreateComment(ctx, f.ws, d.ID, f.actor, service.CreateDocCommentInput{
		ParentID: &root1.ID,
		Body:     "Follow-up question",
	})
	if err != nil || reply1.RunID == nil {
		t.Fatalf("create reply1: %+v %v", reply1, err)
	}

	// Deleting a reply must NOT cancel the thread's active runs.
	if err := docs.DeleteComment(ctx, f.ws, d.ID, reply1.ID, f.actor, service.RoleOwner); err != nil {
		t.Fatalf("delete reply1: %v", err)
	}
	run1AfterReply, err := f.q.GetRunInternal(ctx, db.GetRunInternalParams{WorkspaceID: f.ws, ID: *root1.RunID})
	if err != nil || run1AfterReply.Status != "running" {
		t.Fatalf("run1 status after reply delete = %q (%v), want running", run1AfterReply.Status, err)
	}
	queuedAfterReply, err := f.q.GetRunInternal(ctx, db.GetRunInternalParams{WorkspaceID: f.ws, ID: *reply1.RunID})
	if err != nil || queuedAfterReply.Status != "queued" {
		t.Fatalf("queued run status after reply delete = %q (%v), want queued", queuedAfterReply.Status, err)
	}

	// Deleting the root comment cancels both the running run and queued follow-up, and notifies runtime for the running run.
	if err := docs.DeleteComment(ctx, f.ws, d.ID, root1.ID, f.actor, service.RoleOwner); err != nil {
		t.Fatalf("delete root1: %v", err)
	}
	for _, runID := range []uuid.UUID{*root1.RunID, *reply1.RunID} {
		row, err := f.q.GetRunInternal(ctx, db.GetRunInternalParams{WorkspaceID: f.ws, ID: runID})
		if err != nil || row.Status != "cancelled" {
			t.Fatalf("run %s after root delete = %q (%v), want cancelled", runID, row.Status, err)
		}
	}
	if !slices.Contains(notified, *root1.RunID) {
		t.Fatalf("OnRunCancelled = %v, want to contain running run %s", notified, *root1.RunID)
	}
	if slices.Contains(notified, *reply1.RunID) {
		t.Fatalf("OnRunCancelled = %v, should not notify unclaimed queued run %s", notified, *reply1.RunID)
	}

	// Thread 2: claimed run cancelled when the whole document is deleted.
	notified = nil
	root2, err := docs.CreateComment(ctx, f.ws, d.ID, f.actor, service.CreateDocCommentInput{
		Body:           "Check section two",
		MentionAgentID: &f.agent,
	})
	if err != nil || root2.RunID == nil {
		t.Fatalf("create root2: %+v %v", root2, err)
	}
	claimed2 := f.claimCollaborationRun(t)
	if claimed2.Run.ID != *root2.RunID {
		t.Fatalf("claimed2 = %s, want %s", claimed2.Run.ID, *root2.RunID)
	}
	if err := docs.Delete(ctx, f.ws, d.ID, f.actor, service.RoleOwner); err != nil {
		t.Fatalf("delete doc with active discussion run: %v", err)
	}
	run2AfterDocDelete, err := f.q.GetRunInternal(ctx, db.GetRunInternalParams{WorkspaceID: f.ws, ID: *root2.RunID})
	if err != nil || run2AfterDocDelete.Status != "cancelled" {
		t.Fatalf("run2 status after doc delete = %q (%v), want cancelled", run2AfterDocDelete.Status, err)
	}
	if !slices.Contains(notified, *root2.RunID) {
		t.Fatalf("OnRunCancelled = %v, want to contain claimed run %s", notified, *root2.RunID)
	}
}
