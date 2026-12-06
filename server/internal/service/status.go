package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

const (
	unstartedStatusColor = "#64748B"
	startedStatusColor   = "#2563EB"
	doneStatusColor      = "#15803D"
	closedStatusColor    = "#B91C1C"
)

var (
	ErrStatusNotFound = errors.New("status not found")
	ErrBuiltinStatus  = errors.New("built-in status cannot be edited or archived")
	ErrStatusInUse    = errors.New("status is in use")
)

var statusCategoryColors = map[string]string{
	"unstarted": unstartedStatusColor,
	"started":   startedStatusColor,
	"done":      doneStatusColor,
	"closed":    closedStatusColor,
}

// Keep the seed catalogue in sync with migration 008.
type builtinStatus struct {
	key, name, category string
	position            int32
}

var builtinStatuses = []builtinStatus{
	{"backlog", "Backlog", "unstarted", 0},
	{"todo", "Todo", "unstarted", 1},
	{"in_progress", "In Progress", "started", 0},
	{"in_review", "In Review", "started", 1},
	{"blocked", "Blocked", "started", 2},
	{"done", "Done", "done", 0},
	{"cancelled", "Cancelled", "closed", 0},
}

type Status = db.IssueStatus

type CreateStatusInput struct {
	Name, Category, Color string
}

type StatusWorkflowUsage struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	IsDefault bool      `json:"is_default"`
}

type StatusInUseError struct {
	IssueCount int64                 `json:"issue_count"`
	Workflows  []StatusWorkflowUsage `json:"workflows"`
}

func (*StatusInUseError) Error() string { return ErrStatusInUse.Error() }
func (*StatusInUseError) Unwrap() error { return ErrStatusInUse }

type StatusUsage struct {
	Issues    func(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, key string) (bool, error)
	Workflows func(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, key string) (bool, error)
}

type StatusService struct {
	eventSource
	pool    *pgxpool.Pool
	queries *db.Queries
	now     func() time.Time
	usage   StatusUsage
}

func NewStatusService(pool *pgxpool.Pool, queries *db.Queries, now func() time.Time, usage StatusUsage) *StatusService {
	return &StatusService{pool: pool, queries: queries, now: now, usage: usage}
}

func (s *StatusService) List(ctx context.Context, wsID uuid.UUID) ([]Status, error) {
	rows, err := s.queries.ListIssueStatuses(ctx, wsID)
	if err != nil {
		return nil, fmt.Errorf("list issue statuses: %w", err)
	}
	return rows, nil
}

func (s *StatusService) Create(ctx context.Context, wsID uuid.UUID, in CreateStatusInput) (Status, error) {
	name, err := validateStatusName(in.Name)
	if err != nil {
		return Status{}, err
	}
	defaultColor, err := statusCategoryColor(in.Category)
	if err != nil {
		return Status{}, err
	}
	color := in.Color
	if color == "" {
		color = defaultColor
	}
	if err := validateStatusColor(color); err != nil {
		return Status{}, err
	}

	var status Status
	err = s.withStatusWrite(ctx, wsID, func(_ pgx.Tx, q *db.Queries) error {
		keys, err := q.ListIssueStatusKeys(ctx, wsID)
		if err != nil {
			return fmt.Errorf("list reserved issue status keys: %w", err)
		}
		used := make(map[string]bool, len(keys))
		for _, key := range keys {
			used[key] = true
		}
		taken := func(key string) bool { return used[key] || key == in.Category }
		key := DeriveStatusKey(name, taken)
		if key == "" {
			key = DeriveStatusKey(in.Category, taken)
		}
		position, err := q.NextIssueStatusPosition(ctx, db.NextIssueStatusPositionParams{
			WorkspaceID: wsID, Category: in.Category,
		})
		if err != nil {
			return fmt.Errorf("find next issue status position: %w", err)
		}
		now := s.now()
		status, err = q.CreateIssueStatus(ctx, db.CreateIssueStatusParams{
			WorkspaceID: wsID, Key: key, Name: name, Category: in.Category,
			Color: strings.ToUpper(color), Position: position, CreatedAt: now,
		})
		return statusWriteError("insert issue status", err)
	})
	if err != nil {
		return Status{}, err
	}
	s.publishByContext(ctx, wsID, EventStatusChanged, nil)
	return status, nil
}

func (s *StatusService) Rename(ctx context.Context, wsID uuid.UUID, key, name string) (Status, error) {
	return s.Update(ctx, wsID, key, &name, nil)
}

func (s *StatusService) Recolor(ctx context.Context, wsID uuid.UUID, key, color string) (Status, error) {
	return s.Update(ctx, wsID, key, nil, &color)
}

func (s *StatusService) Update(ctx context.Context, wsID uuid.UUID, key string, name, color *string) (Status, error) {
	var status Status
	var changed bool
	err := s.withStatusWrite(ctx, wsID, func(_ pgx.Tx, q *db.Queries) error {
		current, err := lockActiveStatus(ctx, q, wsID, key)
		if err != nil {
			return err
		}
		before := current
		if name != nil {
			current.Name, err = validateDisplayName(*name)
			if err != nil {
				return err
			}
		}
		if color != nil {
			if err := validateStatusColor(*color); err != nil {
				return err
			}
			current.Color = strings.ToUpper(*color)
		}
		changed = current != before
		if !changed {
			status = before
			return nil
		}
		if before.IsBuiltin {
			return ErrBuiltinStatus
		}
		status, err = q.UpdateIssueStatus(ctx, db.UpdateIssueStatusParams{
			WorkspaceID: wsID, Key: key, Name: current.Name, Color: current.Color, UpdatedAt: s.now(),
		})
		return statusWriteError("update issue status", err)
	})
	if err != nil {
		return Status{}, err
	}
	if changed {
		s.publishByContext(ctx, wsID, EventStatusChanged, nil)
	}
	return status, nil
}

func (s *StatusService) Reorder(ctx context.Context, wsID uuid.UUID, category string, keys []string) error {
	if _, err := statusCategoryColor(category); err != nil {
		return err
	}
	var changed bool
	err := s.withStatusWrite(ctx, wsID, func(_ pgx.Tx, q *db.Queries) error {
		active, err := q.LockActiveIssueStatusKeysByCategory(ctx, db.LockActiveIssueStatusKeysByCategoryParams{
			WorkspaceID: wsID, Category: category,
		})
		if err != nil {
			return fmt.Errorf("list active issue status keys: %w", err)
		}
		invalid := ErrValidation{Field: "keys", Message: "keys must include every active status in the category exactly once"}
		if len(active) != len(keys) {
			return invalid
		}
		remaining := make(map[string]bool, len(active))
		for _, row := range active {
			remaining[row.Key] = true
		}
		for _, key := range keys {
			if !remaining[key] {
				return invalid
			}
			delete(remaining, key)
		}
		slices.SortFunc(active, func(a, b db.LockActiveIssueStatusKeysByCategoryRow) int {
			if order := cmp.Compare(a.Position, b.Position); order != 0 {
				return order
			}
			return strings.Compare(a.Key, b.Key)
		})
		if slices.EqualFunc(active, keys, func(row db.LockActiveIssueStatusKeysByCategoryRow, key string) bool {
			return row.Key == key
		}) {
			return nil
		}
		now := s.now()
		n, err := q.ReorderIssueStatuses(ctx, db.ReorderIssueStatusesParams{
			WorkspaceID: wsID, Category: category, Keys: keys, UpdatedAt: now,
		})
		if err != nil {
			return fmt.Errorf("reorder issue statuses: %w", err)
		}
		changed = n > 0
		return nil
	})
	if err == nil && changed {
		s.publishByContext(ctx, wsID, EventStatusChanged, nil)
	}
	return err
}

func (s *StatusService) Archive(ctx context.Context, wsID uuid.UUID, key string) error {
	err := s.withStatusWrite(ctx, wsID, func(tx pgx.Tx, q *db.Queries) error {
		current, err := lockActiveStatus(ctx, q, wsID, key)
		if err != nil {
			return err
		}
		if current.IsBuiltin {
			return ErrBuiltinStatus
		}
		count, err := q.CountIssuesUsingStatus(ctx, db.CountIssuesUsingStatusParams{WorkspaceID: wsID, StatusKey: key})
		if err != nil {
			return fmt.Errorf("count issues using status: %w", err)
		}
		rows, err := q.ListWorkflowsUsingStatus(ctx, db.ListWorkflowsUsingStatusParams{WorkspaceID: wsID, StatusKey: key})
		if err != nil {
			return fmt.Errorf("list workflows using status: %w", err)
		}
		blocked := count > 0 || len(rows) > 0
		for _, check := range []func(context.Context, pgx.Tx, uuid.UUID, string) (bool, error){s.usage.Issues, s.usage.Workflows} {
			if check == nil {
				continue
			}
			inUse, err := check(ctx, tx, wsID, key)
			if err != nil {
				return fmt.Errorf("check issue status usage: %w", err)
			}
			blocked = blocked || inUse
		}
		if blocked {
			workflows := make([]StatusWorkflowUsage, len(rows))
			for i, row := range rows {
				workflows[i] = StatusWorkflowUsage{ID: row.ID, Name: row.Name, IsDefault: row.IsDefault}
			}
			return &StatusInUseError{IssueCount: count, Workflows: workflows}
		}
		now := s.now()
		if err := q.ArchiveIssueStatus(ctx, db.ArchiveIssueStatusParams{
			WorkspaceID: wsID, Key: key, UpdatedAt: pgconv.Timestamptz(now),
		}); err != nil {
			return fmt.Errorf("archive issue status: %w", err)
		}
		return nil
	})
	if err == nil {
		s.publishByContext(ctx, wsID, EventStatusChanged, nil)
	}
	return err
}

// LockForUse holds an active status for the caller's reference write until tx ends.
func (s *StatusService) LockForUse(ctx context.Context, tx pgx.Tx, wsID uuid.UUID, key string) (Status, error) {
	status, err := s.queries.WithTx(tx).LockActiveIssueStatusForUse(ctx, db.LockActiveIssueStatusForUseParams{
		WorkspaceID: wsID, Key: key,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Status{}, ErrStatusNotFound
	}
	if err != nil {
		return Status{}, fmt.Errorf("lock issue status for use: %w", err)
	}
	return status, nil
}

func (s *StatusService) SeedBuiltins(ctx context.Context, tx pgx.Tx, wsID uuid.UUID) error {
	q := s.queries.WithTx(tx)
	now := s.now()
	ordered := slices.Clone(builtinStatuses)
	slices.SortFunc(ordered, func(a, b builtinStatus) int { return strings.Compare(a.key, b.key) })
	for _, builtin := range ordered {
		_, err := q.CreateIssueStatus(ctx, db.CreateIssueStatusParams{
			WorkspaceID: wsID, Key: builtin.key, Name: builtin.name, Category: builtin.category,
			Color: statusCategoryColors[builtin.category], Position: builtin.position, IsBuiltin: true, CreatedAt: now,
		})
		if err != nil {
			return fmt.Errorf("seed issue status %q: %w", builtin.key, err)
		}
	}
	return nil
}

func (s *StatusService) withStatusWrite(ctx context.Context, wsID uuid.UUID, write func(pgx.Tx, *db.Queries) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		// Membership of the active set and its order must stay stable until the write commits.
		if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrStatusNotFound
			}
			return fmt.Errorf("lock workspace for issue status write: %w", err)
		}
		return write(tx, q)
	})
}

func lockActiveStatus(ctx context.Context, q *db.Queries, wsID uuid.UUID, key string) (Status, error) {
	status, err := q.LockActiveIssueStatusForUpdate(ctx, db.LockActiveIssueStatusForUpdateParams{WorkspaceID: wsID, Key: key})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Status{}, ErrStatusNotFound
	case err != nil:
		return Status{}, fmt.Errorf("get active issue status: %w", err)
	default:
		return status, nil
	}
}

func validateStatusName(name string) (string, error) {
	name, err := validateDisplayName(name)
	if err != nil {
		return "", err
	}
	key := statusKeyBase(name)
	_, isCategory := statusCategoryColors[key]
	if isCategory {
		return "", ErrValidation{Field: "name", Message: "name derives a reserved status key"}
	}
	for _, builtin := range builtinStatuses {
		if key == builtin.key {
			return "", ErrValidation{Field: "name", Message: "name derives a reserved status key"}
		}
	}
	return name, nil
}

func statusCategoryColor(category string) (string, error) {
	color, ok := statusCategoryColors[category]
	if !ok {
		return "", ErrValidation{Field: "category", Message: "category must be unstarted, started, done, or closed"}
	}
	return color, nil
}

var statusColorPattern = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

func validateStatusColor(color string) error {
	if !statusColorPattern.MatchString(color) {
		return ErrValidation{Field: "color", Message: "color must be #RRGGBB"}
	}
	return nil
}

func statusWriteError(action string, err error) error {
	if err == nil {
		return nil
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		switch pgErr.ConstraintName {
		case "issue_statuses_workspace_active_name", "issue_statuses_workspace_key":
			return ErrValidation{Field: "name", Message: "status name is already in use"}
		}
	}
	return fmt.Errorf("%s: %w", action, err)
}
