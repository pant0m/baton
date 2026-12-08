package service_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"baton/server/internal/auth"
	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
)

func TestShareInvitePreservesQuotaForNewcomer(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := t.Context()
	q := db.New(f.pool)
	workspaces := service.NewWorkspaceService(f.pool, q, statusClock)
	_, token, err := workspaces.CreateInvite(ctx, f.ws, f.owner, service.CreateWorkspaceInviteInput{Role: service.RoleAdmin})
	if err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{service.RoleOwner, service.RoleAdmin, service.RoleMember} {
		id := createWorkspaceUser(t, q, role+"@example.com")
		testutil.AddWorkspaceMember(t, f.pool, f.ws, id, role)
		user, err := q.GetUserByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		ws, member, err := workspaces.AcceptInvite(ctx, token, user)
		if err != nil || ws.ID != f.ws || member.Role != role {
			t.Fatalf("existing %s: workspace=%v member=%v err=%v", role, ws.ID, member.Role, err)
		}
		invite, err := q.GetWorkspaceInviteByTokenHash(ctx, auth.HashAccessToken(token))
		if err != nil || invite.UseCount != 0 || invite.AcceptedAt.Valid || invite.AcceptedBy.Valid {
			t.Fatalf("after existing %s: uses=%d accepted_at=%v accepted_by=%v err=%v", role, invite.UseCount, invite.AcceptedAt.Valid, invite.AcceptedBy.Valid, err)
		}
	}
	newcomer, err := q.CreateUser(ctx, db.CreateUserParams{Email: "newcomer@example.com", Name: "Newcomer"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := workspaces.AcceptInvite(ctx, token, newcomer); err != nil {
		t.Fatal(err)
	}
	invite, err := q.GetWorkspaceInviteByTokenHash(ctx, auth.HashAccessToken(token))
	if err != nil || invite.UseCount != 1 || !invite.AcceptedAt.Valid || invite.AcceptedBy.Bytes != newcomer.ID {
		t.Fatalf("after newcomer: uses=%d accepted_at=%v accepted_by=%v err=%v", invite.UseCount, invite.AcceptedAt.Valid, invite.AcceptedBy, err)
	}
	if _, member, err := workspaces.AcceptInvite(ctx, token, newcomer); err != nil || member.UserID != newcomer.ID {
		t.Fatalf("share link replay: member=%v err=%v", member.UserID, err)
	}
}

func TestPersonalAcceptSettlesLegacyDuplicatesOnlyInJoinedWorkspace(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := t.Context()
	q := db.New(f.pool)
	workspaces := service.NewWorkspaceService(f.pool, q, statusClock)
	user, err := q.CreateUser(ctx, db.CreateUserParams{Email: "Legacy@example.com", Name: "Legacy recipient"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := workspaces.Create(ctx, f.owner, service.CreateWorkspaceInput{Name: "Other", Slug: "other-team"})
	if err != nil {
		t.Fatal(err)
	}
	input := service.CreateWorkspaceInviteInput{Email: user.Email, Role: service.RoleMember, MaxUses: new(0)}
	primary, token, err := workspaces.CreateInvite(ctx, f.ws, f.owner, input)
	if err != nil {
		t.Fatal(err)
	}
	outside, _, err := workspaces.CreateInvite(ctx, other.ID, f.owner, input)
	if err != nil {
		t.Fatal(err)
	}
	var duplicate uuid.UUID
	err = f.pool.QueryRow(ctx, `INSERT INTO workspace_invites
		(workspace_id, email, role, token_hash, token_prefix, invited_by, expires_at)
		SELECT workspace_id, upper(email), role, gen_random_uuid()::text, 'bati_legacy', invited_by, expires_at
		FROM workspace_invites WHERE workspace_id=$1 AND id=$2 RETURNING id`, f.ws, primary.ID).Scan(&duplicate)
	if err != nil {
		t.Fatal(err)
	}
	publisher := &testutil.RecordingPublisher{}
	workspaces.SetPublisher(publisher)
	if _, _, err := workspaces.AcceptPersonalInvite(ctx, primary.ID, user); err != nil {
		t.Fatal(err)
	}
	accepted, err := workspaces.GetInvite(ctx, token)
	if err != nil || accepted.Status != "accepted" || accepted.UseCount != 1 {
		t.Fatalf("addressed invite = %+v err=%v", accepted, err)
	}
	rows, err := workspaces.ListPersonalInvites(ctx, user)
	if err != nil || len(rows) != 1 || rows[0].ID != outside.ID {
		t.Fatalf("remaining invites = %v err=%v", rows, err)
	}
	adminRows, _, err := workspaces.ListInvites(ctx, f.ws)
	if err != nil || !slices.ContainsFunc(adminRows, func(row db.ListWorkspaceInvitesRow) bool {
		return row.ID == duplicate && row.RevokedAt.Valid && row.UseCount == 0
	}) {
		t.Fatalf("legacy duplicate not settled: err=%v", err)
	}
	events := publisher.Drain()
	for _, id := range []uuid.UUID{primary.ID, duplicate} {
		if !slices.ContainsFunc(events, func(e service.Event) bool {
			return e.Type == service.EventInviteChanged && e.Value == id && e.WorkspaceID == f.ws
		}) {
			t.Errorf("missing workspace event for %s", id)
		}
	}
}

func TestConcurrentEmailInviteCreation(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	workspaces := service.NewWorkspaceService(f.pool, db.New(f.pool), statusClock)
	result := make(chan error, 2)
	start := make(chan struct{})
	for _, email := range []string{"concurrent@example.com", "CONCURRENT@example.com"} {
		go func() {
			<-start
			_, _, err := workspaces.CreateInvite(t.Context(), f.ws, f.owner, service.CreateWorkspaceInviteInput{Email: email, Role: service.RoleMember})
			result <- err
		}()
	}
	close(start)
	first, second := <-result, <-result
	if first != nil {
		first, second = second, first
	}
	if first != nil || !errors.Is(second, service.ErrInviteAlreadyPending) {
		t.Fatalf("concurrent create errors = %v, %v", first, second)
	}
}

func TestConcurrentPersonalInviteAcceptAndDecline(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := t.Context()
	q := db.New(f.pool)
	workspaces := service.NewWorkspaceService(f.pool, q, statusClock)
	user, err := q.CreateUser(ctx, db.CreateUserParams{Email: "response@example.com", Name: "Recipient"})
	if err != nil {
		t.Fatal(err)
	}
	invite, token, err := workspaces.CreateInvite(ctx, f.ws, f.owner, service.CreateWorkspaceInviteInput{Email: user.Email, Role: service.RoleMember})
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	accepted, declined := make(chan error, 1), make(chan error, 1)
	go func() {
		<-start
		_, _, err := workspaces.AcceptPersonalInvite(ctx, invite.ID, user)
		accepted <- err
	}()
	go func() {
		<-start
		declined <- workspaces.DeclineInvite(ctx, token, user)
	}()
	close(start)
	acceptErr, declineErr := <-accepted, <-declined
	final, err := workspaces.GetInvite(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	member, memberErr := q.GetMember(ctx, db.GetMemberParams{WorkspaceID: f.ws, UserID: user.ID})
	if acceptErr == nil {
		if !errors.Is(declineErr, service.ErrInviteUnavailable) || final.Status != "accepted" || final.UseCount != 1 || memberErr != nil || member.Role != service.RoleMember {
			t.Fatalf("accepted: decline=%v status=%s uses=%d member=%s err=%v", declineErr, final.Status, final.UseCount, member.Role, memberErr)
		}
	} else if declineErr != nil || !errors.Is(acceptErr, service.ErrInviteUnavailable) || final.Status != "declined" || final.UseCount != 0 || !errors.Is(memberErr, pgx.ErrNoRows) {
		t.Fatalf("declined: accept=%v decline=%v status=%s uses=%d member err=%v", acceptErr, declineErr, final.Status, final.UseCount, memberErr)
	}
}

func TestPersonalInviteListShowsOnlyActiveWorkspacesAndEligibleRoles(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := t.Context()
	q := db.New(f.pool)
	s := service.NewWorkspaceService(f.pool, q, statusClock)
	recipient, err := q.CreateUser(ctx, db.CreateUserParams{Email: "guest@example.com", Name: "Guest"})
	if err != nil {
		t.Fatal(err)
	}
	var guestInvite uuid.UUID
	for _, name := range []string{"guest", "full", "deleted", "expired", "exhausted"} {
		ws, err := s.Create(ctx, f.owner, service.CreateWorkspaceInput{Name: name, Slug: name + "-team"})
		if err != nil {
			t.Fatal(err)
		}
		invite, _, err := s.CreateInvite(ctx, ws.ID, f.owner, service.CreateWorkspaceInviteInput{Email: recipient.Email, Role: service.RoleMember})
		if err != nil {
			t.Fatal(err)
		}
		switch name {
		case "guest":
			guestInvite = invite.ID
			testutil.AddWorkspaceMember(t, f.pool, ws.ID, recipient.ID, service.RoleGuest)
		case "full":
			testutil.AddWorkspaceMember(t, f.pool, ws.ID, recipient.ID, service.RoleMember)
		case "deleted":
			_, err = f.pool.Exec(ctx, "UPDATE workspaces SET deleted_at=$2 WHERE id=$1", ws.ID, statusClock())
		case "expired":
			_, err = f.pool.Exec(ctx, "UPDATE workspace_invites SET expires_at=$3 WHERE workspace_id=$1 AND id=$2", ws.ID, invite.ID, statusClock())
		case "exhausted":
			_, err = f.pool.Exec(ctx, "UPDATE workspace_invites SET use_count=max_uses WHERE workspace_id=$1 AND id=$2", ws.ID, invite.ID)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.ListPersonalInvites(ctx, recipient)
	if err != nil || len(rows) != 1 || rows[0].ID != guestInvite {
		t.Fatalf("eligible invites=%v err=%v", rows, err)
	}
}

func TestInviteLocksConcurrentlyAddedGuestBeforeWorkspace(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	workspaces := service.NewWorkspaceService(f.pool, q, statusClock)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	guest, err := q.CreateUser(ctx, db.CreateUserParams{Email: "joining@example.com", Name: "Joining guest"})
	if err != nil {
		t.Fatal(err)
	}
	_, token, err := workspaces.CreateInvite(ctx, f.ws, f.owner, service.CreateWorkspaceInviteInput{Role: service.RoleMember})
	if err != nil {
		t.Fatal(err)
	}
	joining, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer joining.Rollback(context.Background())
	if _, err := q.WithTx(joining).LockWorkspaceMembersForUpdate(ctx, f.ws); err != nil {
		t.Fatal(err)
	}
	if _, err := q.WithTx(joining).CreateMember(ctx, db.CreateMemberParams{WorkspaceID: f.ws, UserID: guest.ID, Role: service.RoleGuest}); err != nil {
		t.Fatal(err)
	}
	workspaceLock, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer workspaceLock.Rollback(context.Background())
	if _, err := workspaceLock.Exec(ctx, "SELECT id FROM workspaces WHERE id=$1 FOR UPDATE", f.ws); err != nil {
		t.Fatal(err)
	}
	accepted := make(chan error, 1)
	go func() {
		_, _, err := workspaces.AcceptInvite(ctx, token, guest)
		accepted <- err
	}()
	waitBehind := func(holder pgx.Tx) {
		waitForCondition(t, 5*time.Second, func() bool {
			var blocked bool
			err := f.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
				WHERE datname=current_database() AND $1::integer = ANY(pg_blocking_pids(pid)))`, holder.Conn().PgConn().PID()).Scan(&blocked)
			if err != nil {
				t.Fatal(err)
			}
			return blocked
		})
	}
	waitBehind(joining)
	if err := joining.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	waitBehind(workspaceLock)
	_, err = f.pool.Exec(ctx, "SELECT id FROM members WHERE workspace_id=$1 AND user_id=$2 FOR UPDATE NOWAIT", f.ws, guest.ID)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "55P03" {
		t.Errorf("new guest row is unlocked while acceptance waits for workspace: %v", err)
	}
	if err := workspaceLock.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-accepted; err != nil {
		t.Fatal(err)
	}
}

func TestInvitePromotesGuestAndSettlesPendingEmail(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := t.Context()
	q := db.New(f.pool)
	workspaces := service.NewWorkspaceService(f.pool, q, statusClock)
	for _, role := range []string{service.RoleMember, service.RoleAdmin} {
		t.Run(role, func(t *testing.T) {
			guest, err := q.CreateUser(ctx, db.CreateUserParams{Email: role + "@example.com", Name: "Guest"})
			if err != nil {
				t.Fatal(err)
			}
			testutil.AddWorkspaceMember(t, f.pool, f.ws, guest.ID, service.RoleGuest)
			accessChanged := false
			workspaces.OnMemberAccessChanged = func(wsID, userID uuid.UUID) {
				updated, err := q.GetMember(ctx, db.GetMemberParams{WorkspaceID: wsID, UserID: userID})
				accessChanged = err == nil && updated.Role == role && wsID == f.ws && userID == guest.ID
			}
			_, emailToken, err := workspaces.CreateInvite(ctx, f.ws, f.owner, service.CreateWorkspaceInviteInput{Email: strings.ToUpper(guest.Email), Role: role})
			if err != nil {
				t.Fatal(err)
			}
			_, shareToken, err := workspaces.CreateInvite(ctx, f.ws, f.owner, service.CreateWorkspaceInviteInput{Role: role})
			if err != nil {
				t.Fatal(err)
			}
			_, member, err := workspaces.AcceptInvite(ctx, shareToken, guest)
			if err != nil || member.Role != role || !accessChanged {
				t.Errorf("accepted role=%q access changed=%v err=%v, want %s", member.Role, accessChanged, err, role)
			}
			if invite, err := workspaces.GetInvite(ctx, emailToken); err != nil || invite.Status != "revoked" {
				t.Errorf("other email invitation status=%q err=%v, want revoked", invite.Status, err)
			}
		})
	}
}
