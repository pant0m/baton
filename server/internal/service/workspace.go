package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	db "baton/server/pkg/db/generated"
)

var ErrSlugTaken = errors.New("workspace slug is already taken")
var ErrNotMember = errors.New("user is not a member of the workspace")

type CreateWorkspaceInput struct {
	Name        string
	Slug        string
	IssuePrefix string
}

type WorkspaceService struct {
	eventSource
	pool            *pgxpool.Pool
	queries         *db.Queries
	statuses        *StatusService
	OnMemberRemoved func(workspaceID, userID uuid.UUID)
}

func NewWorkspaceService(pool *pgxpool.Pool, queries *db.Queries, now func() time.Time) *WorkspaceService {
	return &WorkspaceService{pool: pool, queries: queries, statuses: NewStatusService(pool, queries, now, StatusUsage{})}
}

func (s *WorkspaceService) Create(ctx context.Context, userID uuid.UUID, in CreateWorkspaceInput) (db.Workspace, error) {
	name, err := validateDisplayName(in.Name)
	if err != nil {
		return db.Workspace{}, err
	}
	if !ValidSlug(in.Slug) {
		return db.Workspace{}, ErrValidation{Field: "slug", Message: "invalid workspace slug"}
	}
	prefix := in.IssuePrefix
	if prefix == "" {
		prefix = DeriveIssuePrefix(in.Slug)
	} else if !ValidIssuePrefix(prefix) {
		return db.Workspace{}, ErrValidation{Field: "issue_prefix", Message: "invalid issue prefix"}
	}

	var workspace db.Workspace
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		created, err := q.CreateWorkspace(ctx, db.CreateWorkspaceParams{
			Name: name, Slug: in.Slug, IssuePrefix: prefix,
		})
		var pgErr *pgconn.PgError
		switch {
		case errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "workspaces_slug_key":
			return ErrSlugTaken
		case err != nil:
			return fmt.Errorf("insert workspace: %w", err)
		}
		if _, err := q.CreateMember(ctx, db.CreateMemberParams{
			WorkspaceID: created.ID, UserID: userID, Role: RoleOwner,
		}); err != nil {
			return fmt.Errorf("insert owner membership: %w", err)
		}
		if err := s.statuses.SeedBuiltins(ctx, tx, created.ID); err != nil {
			return err
		}
		if err := seedDefaultWorkflow(ctx, q, created.ID, userID, s.statuses.now()); err != nil {
			return err
		}
		if _, err := q.CreateChiefOfStaffAgent(ctx, db.CreateChiefOfStaffAgentParams{
			WorkspaceID:  created.ID,
			Name:         ChiefOfStaffDefaultName,
			Description:  ChiefOfStaffDefaultDescription,
			Instructions: "",
			CreatedBy:    userID,
			CreatedAt:    s.statuses.now(),
		}); err != nil {
			return fmt.Errorf("seed chief of staff agent: %w", err)
		}
		workspace = created
		return nil
	})
	if errors.Is(err, ErrSlugTaken) {
		return db.Workspace{}, ErrSlugTaken
	}
	if err != nil {
		return db.Workspace{}, fmt.Errorf("create workspace: %w", err)
	}
	return workspace, nil
}

func (s *WorkspaceService) GetForMember(ctx context.Context, workspaceID, userID uuid.UUID) (db.Workspace, db.Member, error) {
	member, err := s.queries.GetMember(ctx, db.GetMemberParams{WorkspaceID: workspaceID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.Workspace{}, db.Member{}, ErrNotMember
	}
	if err != nil {
		return db.Workspace{}, db.Member{}, fmt.Errorf("load workspace membership: %w", err)
	}
	workspace, err := s.queries.GetWorkspaceByID(ctx, workspaceID)
	if err != nil {
		return db.Workspace{}, db.Member{}, fmt.Errorf("load workspace: %w", err)
	}
	return workspace, member, nil
}

func (s *WorkspaceService) GetForRun(ctx context.Context, principal RunPrincipal) (db.Workspace, error) {
	workspace, err := s.queries.GetWorkspaceByID(ctx, principal.WorkspaceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return db.Workspace{}, ErrNotMember
	}
	return workspace, err
}

// UpdateName renames the workspace. The single-row update takes the workspace lock (1) itself.
func (s *WorkspaceService) UpdateName(ctx context.Context, wsID uuid.UUID, actor Actor, name string) (db.Workspace, error) {
	name, err := validateDisplayName(name)
	if err != nil {
		return db.Workspace{}, err
	}
	workspace, err := s.queries.UpdateWorkspaceName(ctx, db.UpdateWorkspaceNameParams{ID: wsID, Name: name})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.Workspace{}, ErrNotMember
	}
	if err != nil {
		return db.Workspace{}, fmt.Errorf("update workspace name: %w", err)
	}
	s.publish(wsID, actor, EventWorkspaceChanged, wsID)
	return workspace, nil
}

// workspaceMembersLimit caps ListMembers; the query reads one extra row to
// tell the caller the list was truncated.
const workspaceMembersLimit = 1000

func (s *WorkspaceService) ListMembers(ctx context.Context, workspaceID uuid.UUID) ([]db.ListWorkspaceMembersRow, bool, error) {
	rows, err := s.queries.ListWorkspaceMembers(ctx, db.ListWorkspaceMembersParams{WorkspaceID: workspaceID, LimitRows: workspaceMembersLimit + 1})
	if err != nil {
		return nil, false, fmt.Errorf("list workspace members: %w", err)
	}
	if len(rows) > workspaceMembersLimit {
		return rows[:workspaceMembersLimit], true, nil
	}
	return rows, false, nil
}
