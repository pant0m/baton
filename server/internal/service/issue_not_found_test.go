package service_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

func TestLoadIssueNotFoundRepeatsReferenceAndPrefix(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	missingUUID := uuid.NewString()

	// Create a private project owned by f.owner, and check that another regular member
	// gets the exact same not-found message as for a nonexistent issue number.
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	priv, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{
		Name:       new("Secret Project"),
		Visibility: new(service.ProjectVisibilityPrivate),
	})
	if err != nil {
		t.Fatal(err)
	}
	secretIssue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title:     new("Hidden task"),
		ProjectID: new(pgconv.UUID(priv.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	prefix, _, _ := strings.Cut(secretIssue.Identifier, "-")
	peer := createWorkspaceUser(t, f.q, "peer-notfound@example.com")
	if _, err := f.q.CreateMember(ctx, db.CreateMemberParams{WorkspaceID: f.ws, UserID: peer, Role: service.RoleMember}); err != nil {
		t.Fatal(err)
	}
	peerCtx := service.WithViewer(service.WithMemberActor(t.Context(), peer), peer, service.RoleMember)

	cases := []struct {
		name     string
		callCtx  func() error
		mustHave []string
	}{
		{
			name: "missing number in workspace",
			callCtx: func() error {
				_, err := f.issues.Get(ctx, f.ws, prefix+"-999")
				return err
			},
			mustHave: []string{prefix + "-999", prefix + "-1", "UUID"},
		},
		{
			name: "wrong prefix identifier",
			callCtx: func() error {
				_, err := f.issues.Get(ctx, f.ws, "WRONG-42")
				return err
			},
			mustHave: []string{"WRONG-42", prefix + "-1", "UUID"},
		},
		{
			name: "missing UUID",
			callCtx: func() error {
				_, err := f.issues.Get(ctx, f.ws, missingUUID)
				return err
			},
			mustHave: []string{missingUUID, prefix + "-1"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.callCtx()
			if !errors.Is(err, service.ErrIssueNotFound) {
				t.Fatalf("err = %v, want errors.Is(_, ErrIssueNotFound)", err)
			}
			msg := err.Error()
			for _, want := range tc.mustHave {
				if !strings.Contains(msg, want) {
					t.Errorf("err = %q, missing %q", msg, want)
				}
			}
		})
	}

	// Private issue must not reveal its existence compared to a missing issue with the same ref shape.
	_, hiddenErr := f.issues.Get(peerCtx, f.ws, secretIssue.Identifier)
	if !errors.Is(hiddenErr, service.ErrIssueNotFound) {
		t.Fatalf("hidden issue err = %v, want ErrIssueNotFound", hiddenErr)
	}
	if strings.Contains(hiddenErr.Error(), "Hidden task") || strings.Contains(hiddenErr.Error(), "Secret Project") {
		t.Fatalf("hidden issue error leaked private details: %q", hiddenErr.Error())
	}
}
