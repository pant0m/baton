package service_test

import (
	"errors"
	"testing"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
)

func TestDocCommentDeleteIsLimitedToAuthorAndAdmins(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	docs := service.NewDocService(f.pool, f.q, nil, nil, statusClock)

	adminID := createWorkspaceUser(t, f.q, "doc-comment-admin@example.test")
	memberAID := createWorkspaceUser(t, f.q, "doc-comment-a@example.test")
	memberBID := createWorkspaceUser(t, f.q, "doc-comment-b@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, adminID, service.RoleAdmin)
	testutil.AddWorkspaceMember(t, f.pool, f.ws, memberAID, service.RoleMember)
	testutil.AddWorkspaceMember(t, f.pool, f.ws, memberBID, service.RoleMember)
	adminCtx := service.WithMemberActor(t.Context(), adminID)
	memberACtx := service.WithMemberActor(t.Context(), memberAID)
	memberBCtx := service.WithMemberActor(t.Context(), memberBID)
	admin := service.Actor{Type: service.ActorMember, ID: adminID}
	memberA := service.Actor{Type: service.ActorMember, ID: memberAID}
	memberB := service.Actor{Type: service.ActorMember, ID: memberBID}

	doc, err := docs.Create(memberACtx, f.ws, memberA, service.CreateDocInput{Title: "Comment rules"})
	if err != nil {
		t.Fatal(err)
	}
	root, err := docs.CreateComment(memberACtx, f.ws, doc.ID, memberA, service.CreateDocCommentInput{Body: "Root by A"})
	if err != nil {
		t.Fatal(err)
	}
	replyByB, err := docs.CreateComment(memberBCtx, f.ws, doc.ID, memberB, service.CreateDocCommentInput{ParentID: &root.ID, Body: "Reply by B"})
	if err != nil {
		t.Fatal(err)
	}
	secondByB, err := docs.CreateComment(memberBCtx, f.ws, doc.ID, memberB, service.CreateDocCommentInput{ParentID: &root.ID, Body: "Second by B"})
	if err != nil {
		t.Fatal(err)
	}

	if err := docs.DeleteComment(memberACtx, f.ws, doc.ID, replyByB.ID, memberA, service.RoleMember); !errors.Is(err, service.ErrDocCommentForbidden) {
		t.Fatalf("member A deleting member B's reply = %v, want ErrDocCommentForbidden", err)
	}
	if err := docs.DeleteComment(memberBCtx, f.ws, doc.ID, root.ID, memberB, service.RoleMember); !errors.Is(err, service.ErrDocCommentForbidden) {
		t.Fatalf("member B deleting member A's root = %v, want ErrDocCommentForbidden", err)
	}
	if err := docs.DeleteComment(memberBCtx, f.ws, doc.ID, replyByB.ID, memberB, service.RoleMember); err != nil {
		t.Fatalf("member B deleting own reply: %v", err)
	}
	if err := docs.DeleteComment(adminCtx, f.ws, doc.ID, secondByB.ID, admin, service.RoleAdmin); err != nil {
		t.Fatalf("admin deleting member B's reply: %v", err)
	}

	left, err := docs.ListComments(memberACtx, f.ws, doc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 1 || left[0].ID != root.ID {
		t.Fatalf("comments after deletes = %+v, want only the root", left)
	}
}
