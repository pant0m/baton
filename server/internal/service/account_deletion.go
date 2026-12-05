package service

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"baton/server/internal/auth"
	"baton/server/internal/mailer"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

var (
	ErrAccountDeletionBlocked = errors.New("the account is the only owner of a workspace that has other members")
	ErrAccountDeletionChanged = errors.New("the workspaces deleted with the account changed; review them and confirm again")
)

const (
	AccountDeletionBlockerSoleOwner = "sole_owner"
	accountDeletionMaxAttempts      = 5
	deletedUserName                 = "Deleted User"
)

type AccountDeletionWorkspace struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Slug        string    `json:"slug"`
	Role        string    `json:"role"`
	MemberCount int       `json:"member_count"`
}

type AccountDeletionBlocker struct {
	Kind      string                   `json:"kind"`
	Workspace AccountDeletionWorkspace `json:"workspace"`
}

// AccountDeletionPlan is what deleting an account would do to each active
// workspace it belongs to.
type AccountDeletionPlan struct {
	Email     string                   `json:"email"`
	CanDelete bool                     `json:"can_delete"`
	Blockers  []AccountDeletionBlocker `json:"blockers"`
	// WorkspacesToDelete have no other member and are deleted with the account.
	WorkspacesToDelete []AccountDeletionWorkspace `json:"workspaces_to_delete"`
	// WorkspacesToLeave keep what the account wrote, attributed to its tombstone.
	WorkspacesToLeave []AccountDeletionWorkspace `json:"workspaces_to_leave"`
}

func planAccountDeletion(email string, rows []db.ListAccountDeletionWorkspacesRow) AccountDeletionPlan {
	plan := AccountDeletionPlan{
		Email:              email,
		Blockers:           []AccountDeletionBlocker{},
		WorkspacesToDelete: []AccountDeletionWorkspace{},
		WorkspacesToLeave:  []AccountDeletionWorkspace{},
	}
	for _, row := range rows {
		workspace := AccountDeletionWorkspace{ID: row.ID, Name: row.Name, Slug: row.Slug, Role: row.Role, MemberCount: int(row.MemberCount)}
		switch {
		case row.MemberCount <= 1:
			plan.WorkspacesToDelete = append(plan.WorkspacesToDelete, workspace)
		case row.Role == RoleOwner && row.OwnerCount <= 1:
			plan.Blockers = append(plan.Blockers, AccountDeletionBlocker{Kind: AccountDeletionBlockerSoleOwner, Workspace: workspace})
		default:
			plan.WorkspacesToLeave = append(plan.WorkspacesToLeave, workspace)
		}
	}
	plan.CanDelete = len(plan.Blockers) == 0
	return plan
}

func accountDeletionWorkspaceIDs(workspaces []AccountDeletionWorkspace) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(workspaces))
	for _, workspace := range workspaces {
		ids = append(ids, workspace.ID)
	}
	return sortedUniqueIDs(ids)
}

func sortedUniqueIDs(ids []uuid.UUID) []uuid.UUID {
	return slices.Compact(sortUUIDs(slices.Clone(ids)))
}

func accountEmailMatches(account, typed string) bool {
	return strings.EqualFold(strings.TrimSpace(typed), account)
}

var errAccountDeletionEmail = ErrValidation{Field: "email", Message: "email must match the signed-in account"}

func (s *AccountService) AccountDeletionPreflight(ctx context.Context, userID uuid.UUID) (AccountDeletionPlan, error) {
	user, err := s.GetUserByID(ctx, userID)
	if err != nil {
		return AccountDeletionPlan{}, err
	}
	rows, err := s.queries.ListAccountDeletionWorkspaces(ctx, userID)
	if err != nil {
		return AccountDeletionPlan{}, fmt.Errorf("list account deletion workspaces: %w", err)
	}
	return planAccountDeletion(user.Email, rows), nil
}

// lockLiveUser takes the account row lock that serializes deletion codes and the
// deletion itself.
func lockLiveUser(ctx context.Context, q *db.Queries, userID uuid.UUID) (db.User, error) {
	user, err := q.LockUserForAccountDeletion(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && user.DeletedAt.Valid) {
		return db.User{}, ErrUserNotFound
	}
	if err != nil {
		return db.User{}, fmt.Errorf("lock account: %w", err)
	}
	return user, nil
}

// SendAccountDeletionCode stores a new deletion code for the account and emails
// it. It returns the fixed development code when one is configured.
func (s *AccountService) SendAccountDeletionCode(ctx context.Context, userID uuid.UUID, email, requestLanguage string) (string, error) {
	plan, err := s.AccountDeletionPreflight(ctx, userID)
	if err != nil {
		return "", err
	}
	if !accountEmailMatches(plan.Email, email) {
		return "", errAccountDeletionEmail
	}
	if !plan.CanDelete {
		return "", ErrAccountDeletionBlocked
	}
	devCode := s.config.DevVerificationCode
	code := devCode
	if code == "" {
		if code, err = auth.NewCode(); err != nil {
			return "", err
		}
	}
	var user db.User
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		var err error
		if user, err = lockLiveUser(ctx, q, userID); err != nil {
			return err
		}
		now := s.now()
		pending, err := q.GetAccountDeletionCode(ctx, userID)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
		case err != nil:
			return fmt.Errorf("load account deletion code: %w", err)
		default:
			if retry := pending.SentAt.Add(codeCooldown).Sub(now); retry > 0 {
				return ErrRateLimited{RetryAfter: ((retry-1)/time.Second + 1) * time.Second}
			}
		}
		if err := q.UpsertAccountDeletionCode(ctx, db.UpsertAccountDeletionCodeParams{
			UserID: userID, CodeHash: auth.HashAccountDeletionCode(s.config.JWTSecret, userID, code),
			SentAt: now, ExpiresAt: now.Add(CodeTTL),
		}); err != nil {
			return fmt.Errorf("store account deletion code: %w", err)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if devCode != "" {
		return devCode, nil
	}
	language := user.InterfaceLanguage
	if language == "" {
		language = requestLanguage
	}
	if mailer.IsNoop(s.mailer) {
		s.logger.Info("account deletion verification code", "email", user.Email, "code", code)
		return "", nil
	}
	if err := s.mailer.SendAccountDeletionCode(ctx, user.Email, code, language); err != nil {
		return "", fmt.Errorf("deliver account deletion code email: %w", err)
	}
	return "", nil
}

type DeleteAccountInput struct {
	Email string
	Code  string
	// WorkspaceIDsToDelete are the workspaces the person confirmed will be
	// deleted with the account. Any other plan is refused.
	WorkspaceIDsToDelete []uuid.UUID
}

// accountDeletion is what the deletion transaction changed, for the events
// that follow its commit.
type accountDeletion struct {
	userID           uuid.UUID
	deleted          []uuid.UUID
	departures       []memberDeparture
	sharedViews      []db.DeleteIssueViewsForDepartingUserRow
	pausedAutopilots []db.PauseAutopilotsForDepartingUserRow
}

// DeleteAccount verifies the deletion code and, in one transaction, deletes the
// workspaces nobody else belongs to, leaves the others, turns the account into
// a tombstone and removes every credential. A wrong code still counts as an
// attempt; any other refusal leaves the code usable.
func (s *AccountService) DeleteAccount(ctx context.Context, userID uuid.UUID, input DeleteAccountInput) error {
	if s.Workspaces == nil {
		return errors.New("account deletion requires the workspace service")
	}
	confirmed := sortedUniqueIDs(input.WorkspaceIDsToDelete)
	out := accountDeletion{userID: userID}
	var codeRejected bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		user, err := lockLiveUser(ctx, q, userID)
		if err != nil {
			return err
		}
		if !accountEmailMatches(user.Email, input.Email) {
			return errAccountDeletionEmail
		}
		now := s.now()
		redeemed, err := s.redeemAccountDeletionCode(ctx, q, userID, input.Code, now)
		if err != nil {
			return err
		}
		if !redeemed {
			// Commit the counted attempt before refusing.
			codeRejected = true
			return nil
		}

		held, err := q.LockAccountDeletionMemberships(ctx, userID)
		if err != nil {
			return fmt.Errorf("lock account memberships: %w", err)
		}
		locked, err := q.LockAccountDeletionWorkspaces(ctx, sortedUniqueIDs(held))
		if err != nil {
			return fmt.Errorf("lock account workspaces: %w", err)
		}
		rows, err := q.ListAccountDeletionWorkspaces(ctx, userID)
		if err != nil {
			return fmt.Errorf("list account deletion workspaces: %w", err)
		}
		// A membership committed after the members lock is not held; leave it out.
		rows = slices.DeleteFunc(rows, func(row db.ListAccountDeletionWorkspacesRow) bool {
			return !slices.Contains(locked, row.ID)
		})
		plan := planAccountDeletion(user.Email, rows)
		if !plan.CanDelete {
			return ErrAccountDeletionBlocked
		}
		out.deleted = accountDeletionWorkspaceIDs(plan.WorkspacesToDelete)
		if !slices.Equal(out.deleted, confirmed) {
			return ErrAccountDeletionChanged
		}
		for _, wsID := range out.deleted {
			if err := q.SoftDeleteWorkspace(ctx, db.SoftDeleteWorkspaceParams{WorkspaceID: wsID, Now: pgconv.Timestamptz(now)}); err != nil {
				return fmt.Errorf("soft-delete workspace: %w", err)
			}
		}
		if leave := accountDeletionWorkspaceIDs(plan.WorkspacesToLeave); len(leave) > 0 {
			if err := s.clearPersonalWorkspaceState(ctx, q, &out, leave, now); err != nil {
				return err
			}
			if out.departures, err = departWorkspacesTx(ctx, q, userID, leave, now); err != nil {
				return fmt.Errorf("leave workspaces: %w", err)
			}
		}
		return tombstoneAccount(ctx, q, userID, now)
	})
	if err != nil {
		return err
	}
	if codeRejected {
		return ErrValidation{Field: "code", Message: "code is invalid or has expired"}
	}
	// The account is gone: finish notifying even if the request is cancelled.
	s.Workspaces.afterAccountDeletion(context.WithoutCancel(ctx), out)
	return nil
}

// redeemAccountDeletionCode reports whether code is the account's pending
// deletion code. A wrong guess counts against the code, which stops matching
// after accountDeletionMaxAttempts wrong guesses or once it expires.
func (s *AccountService) redeemAccountDeletionCode(ctx context.Context, q *db.Queries, userID uuid.UUID, code string, now time.Time) (bool, error) {
	pending, err := q.GetAccountDeletionCode(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("load account deletion code: %w", err)
	}
	if pending.Attempts >= accountDeletionMaxAttempts || !now.Before(pending.ExpiresAt) {
		return false, nil
	}
	digest := auth.HashAccountDeletionCode(s.config.JWTSecret, userID, strings.TrimSpace(code))
	if subtle.ConstantTimeCompare([]byte(pending.CodeHash), []byte(digest)) == 1 {
		return true, nil
	}
	if err := q.IncrementAccountDeletionCodeAttempts(ctx, userID); err != nil {
		return false, fmt.Errorf("count account deletion code attempt: %w", err)
	}
	return false, nil
}

// clearPersonalWorkspaceState removes what only the departing account used in
// the workspaces it leaves, and pauses the autopilots it created there.
func (s *AccountService) clearPersonalWorkspaceState(ctx context.Context, q *db.Queries, out *accountDeletion, leave []uuid.UUID, now time.Time) error {
	userID := out.userID
	if err := q.DeletePinsForDepartingUser(ctx, db.DeletePinsForDepartingUserParams{WorkspaceIds: leave, UserID: userID}); err != nil {
		return fmt.Errorf("delete departing account pins: %w", err)
	}
	views, err := q.DeleteIssueViewsForDepartingUser(ctx, db.DeleteIssueViewsForDepartingUserParams{WorkspaceIds: leave, OwnerID: userID})
	if err != nil {
		return fmt.Errorf("delete departing account saved views: %w", err)
	}
	out.sharedViews = slices.DeleteFunc(views, func(view db.DeleteIssueViewsForDepartingUserRow) bool { return !view.Shared })
	if err := q.DeletePrivateQuickActionsForDepartingUser(ctx, db.DeletePrivateQuickActionsForDepartingUserParams{
		WorkspaceIds: leave, CreatedBy: userID,
	}); err != nil {
		return fmt.Errorf("delete departing account private quick actions: %w", err)
	}
	out.pausedAutopilots, err = q.PauseAutopilotsForDepartingUser(ctx, db.PauseAutopilotsForDepartingUserParams{
		WorkspaceIds: leave, CreatedBy: userID, UpdatedAt: now,
	})
	if err != nil {
		return fmt.Errorf("pause departing account autopilots: %w", err)
	}
	return nil
}

// tombstoneAccount keeps the account row as the author of what it wrote, frees
// its email address and removes every way to sign in as it.
func tombstoneAccount(ctx context.Context, q *db.Queries, userID uuid.UUID, now time.Time) error {
	changed, err := q.TombstoneUser(ctx, db.TombstoneUserParams{
		ID: userID, DeletedAt: pgconv.Timestamptz(now),
		Email: "deleted+" + userID.String() + "@deleted.invalid", Name: deletedUserName,
	})
	if err != nil {
		return fmt.Errorf("tombstone account: %w", err)
	}
	if changed != 1 {
		return ErrUserNotFound
	}
	if err := q.DeleteUserSessionsForUser(ctx, userID); err != nil {
		return fmt.Errorf("delete account sessions: %w", err)
	}
	if err := q.DeleteAccessTokensForUser(ctx, userID); err != nil {
		return fmt.Errorf("delete account access tokens: %w", err)
	}
	if err := q.DeleteOAuthIdentitiesForUser(ctx, userID); err != nil {
		return fmt.Errorf("delete account sign-in identities: %w", err)
	}
	if err := q.DeleteAccountDeletionCode(ctx, userID); err != nil {
		return fmt.Errorf("delete account deletion code: %w", err)
	}
	return nil
}

func (s *WorkspaceService) afterAccountDeletion(ctx context.Context, out accountDeletion) {
	actor := Actor{Type: ActorMember, ID: out.userID}
	for _, wsID := range out.deleted {
		if s.OnWorkspaceDeleted != nil {
			s.OnWorkspaceDeleted(wsID)
		}
	}
	for _, departure := range out.departures {
		if s.OnMemberRemoved != nil {
			s.OnMemberRemoved(departure.workspaceID, out.userID)
		}
		s.publish(departure.workspaceID, actor, EventMemberChanged, out.userID)
		s.publishDeparture(ctx, actor, departure)
	}
	for _, view := range out.sharedViews {
		s.publish(view.WorkspaceID, actor, EventIssueViewChanged, view.ID)
	}
	for _, autopilot := range out.pausedAutopilots {
		s.publish(autopilot.WorkspaceID, actor, EventAutopilotChanged, autopilot.ID)
	}
}
