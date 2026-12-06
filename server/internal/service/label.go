package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	db "baton/server/pkg/db/generated"
)

var (
	ErrLabelNotFound  = errors.New("label not found")
	ErrLabelNameTaken = errors.New("a label with this name already exists")
)

const (
	maxLabelNameRunes        = 48
	maxLabelDescriptionRunes = 200
	maxIssueLabels           = 20
	// LabelListLimit bounds the unpaged label list.
	LabelListLimit = 500
)

var labelColorPattern = regexp.MustCompile(`^#[0-9a-f]{6}$`)

type LabelSummary struct {
	ID    uuid.UUID
	Name  string
	Color string
}

type CreateLabelInput struct {
	Name, Color, Description string
}

type UpdateLabelInput struct {
	Name, Color, Description *string
}

type LabelService struct {
	eventSource
	pool    *pgxpool.Pool
	queries *db.Queries
	now     func() time.Time
}

func NewLabelService(pool *pgxpool.Pool, queries *db.Queries, now func() time.Time) *LabelService {
	return &LabelService{pool: pool, queries: queries, now: now}
}

// List returns at most LabelListLimit labels and reports whether more exist.
func (s *LabelService) List(ctx context.Context, wsID uuid.UUID) ([]db.Label, bool, error) {
	rows, err := s.queries.ListLabels(ctx, db.ListLabelsParams{WorkspaceID: wsID, PageSize: LabelListLimit + 1})
	if err != nil {
		return nil, false, fmt.Errorf("list labels: %w", err)
	}
	if len(rows) > LabelListLimit {
		return rows[:LabelListLimit], true, nil
	}
	return rows, false, nil
}

func (s *LabelService) Create(ctx context.Context, wsID uuid.UUID, actor Actor, in CreateLabelInput) (db.Label, error) {
	name, err := validateLabelName(in.Name)
	if err != nil {
		return db.Label{}, err
	}
	color, err := validateLabelColor(in.Color)
	if err != nil {
		return db.Label{}, err
	}
	description, err := validateLabelDescription(in.Description)
	if err != nil {
		return db.Label{}, err
	}
	label, err := s.queries.CreateLabel(ctx, db.CreateLabelParams{
		WorkspaceID: wsID, Name: name, Color: color, Description: description, CreatedAt: s.now(),
	})
	if err != nil {
		return db.Label{}, labelWriteError("create label", err)
	}
	s.publish(wsID, actor, EventLabelChanged, label.ID)
	return label, nil
}

func (s *LabelService) Update(ctx context.Context, wsID uuid.UUID, actor Actor, id uuid.UUID, in UpdateLabelInput) (db.Label, error) {
	var name, color, description string
	var err error
	if in.Name != nil {
		if name, err = validateLabelName(*in.Name); err != nil {
			return db.Label{}, err
		}
	}
	if in.Color != nil {
		if color, err = validateLabelColor(*in.Color); err != nil {
			return db.Label{}, err
		}
	}
	if in.Description != nil {
		if description, err = validateLabelDescription(*in.Description); err != nil {
			return db.Label{}, err
		}
	}
	var label db.Label
	var changed bool
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		current, err := q.LockLabelForUpdate(ctx, db.LockLabelForUpdateParams{WorkspaceID: wsID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrLabelNotFound
		}
		if err != nil {
			return fmt.Errorf("lock label: %w", err)
		}
		next := current
		if in.Name != nil {
			next.Name = name
		}
		if in.Color != nil {
			next.Color = color
		}
		if in.Description != nil {
			next.Description = description
		}
		if next == current {
			label = current
			return nil
		}
		changed = true
		label, err = q.UpdateLabel(ctx, db.UpdateLabelParams{
			WorkspaceID: wsID, ID: id, Name: next.Name, Color: next.Color,
			Description: next.Description, UpdatedAt: s.now(),
		})
		return labelWriteError("update label", err)
	})
	if err != nil {
		return db.Label{}, err
	}
	if changed {
		s.publish(wsID, actor, EventLabelChanged, label.ID)
	}
	return label, nil
}

// Delete removes the label and detaches it from every issue in one transaction.
// The label row is locked first so concurrent issue writes that share-lock it either finish
// before the detach or see the label as missing.
func (s *LabelService) Delete(ctx context.Context, wsID uuid.UUID, actor Actor, id uuid.UUID) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		deleted, err := q.DeleteLabel(ctx, db.DeleteLabelParams{WorkspaceID: wsID, ID: id})
		if err != nil {
			return fmt.Errorf("delete label: %w", err)
		}
		if deleted == 0 {
			return ErrLabelNotFound
		}
		if err := q.DeleteIssueLabelsByLabel(ctx, db.DeleteIssueLabelsByLabelParams{WorkspaceID: wsID, LabelID: id}); err != nil {
			return fmt.Errorf("detach deleted label from issues: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.publish(wsID, actor, EventLabelChanged, id)
	return nil
}

func validateLabelName(name string) (string, error) {
	return validateName(name, "name", maxLabelNameRunes)
}

func validateLabelColor(color string) (string, error) {
	color = strings.ToLower(strings.TrimSpace(color))
	if !labelColorPattern.MatchString(color) {
		return "", ErrValidation{Field: "color", Message: "color must be #RRGGBB"}
	}
	return color, nil
}

func validateLabelDescription(description string) (string, error) {
	if strings.ContainsRune(description, 0) {
		return "", ErrValidation{Field: "description", Message: "description must not contain null characters"}
	}
	description = strings.TrimSpace(description)
	if utf8.RuneCountInString(description) > maxLabelDescriptionRunes {
		return "", ErrValidation{Field: "description", Message: fmt.Sprintf("description must be at most %d characters", maxLabelDescriptionRunes)}
	}
	return description, nil
}

func labelWriteError(action string, err error) error {
	var pgErr *pgconn.PgError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "labels_workspace_lower_name_idx":
		return ErrLabelNameTaken
	default:
		return fmt.Errorf("%s: %w", action, err)
	}
}

// normalizeIssueLabelIDs deduplicates and sorts the requested set so lock order is stable.
func normalizeIssueLabelIDs(ids []uuid.UUID) ([]uuid.UUID, error) {
	out := slices.Clone(ids)
	slices.SortFunc(out, compareUUID)
	out = slices.Compact(out)
	if len(out) > maxIssueLabels {
		return nil, ErrValidation{Field: "label_ids", Message: fmt.Sprintf("an issue can have at most %d labels", maxIssueLabels)}
	}
	if slices.Contains(out, uuid.Nil) {
		return nil, ErrValidation{Field: "label_ids", Message: fmt.Sprintf("invalid label_ids entry %q; expected non-nil label UUIDs (run \"baton label list\")", uuid.Nil)}
	}
	if out == nil {
		out = []uuid.UUID{}
	}
	return out, nil
}

// lockIssueLabels share-locks the requested labels after the issue lock. A concurrent label delete
// then waits for this transaction, and its detach sees the rows written here.
func lockIssueLabels(ctx context.Context, q *db.Queries, wsID uuid.UUID, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	locked, err := q.LockLabelsForShare(ctx, db.LockLabelsForShareParams{WorkspaceID: wsID, Ids: ids})
	if err != nil {
		return fmt.Errorf("lock issue labels: %w", err)
	}
	if len(locked) != len(ids) {
		return invalidWorkspaceLabelError(ctx, q, wsID, "label_ids", ids, locked)
	}
	return nil
}

// replaceIssueLabels requires the issue to be locked or newly created and the labels share-locked.
func replaceIssueLabels(ctx context.Context, q *db.Queries, wsID, issueID uuid.UUID, ids []uuid.UUID, now time.Time) (bool, error) {
	current, err := q.ListIssueLabelIDs(ctx, db.ListIssueLabelIDsParams{WorkspaceID: wsID, IssueID: issueID})
	if err != nil {
		return false, fmt.Errorf("read issue labels: %w", err)
	}
	slices.SortFunc(current, compareUUID)
	if slices.Equal(current, ids) {
		return false, nil
	}
	if len(current) > 0 {
		if err := q.DeleteIssueLabelsByIssue(ctx, db.DeleteIssueLabelsByIssueParams{WorkspaceID: wsID, IssueID: issueID}); err != nil {
			return false, fmt.Errorf("clear issue labels: %w", err)
		}
	}
	if len(ids) > 0 {
		if err := q.InsertIssueLabels(ctx, db.InsertIssueLabelsParams{
			WorkspaceID: wsID, IssueID: issueID, LabelIds: ids, CreatedAt: now,
		}); err != nil {
			return false, fmt.Errorf("attach issue labels: %w", err)
		}
	}
	return true, nil
}

// compareUUID matches PostgreSQL's uuid ordering.
func compareUUID(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) }

// attachIssueLabels loads label summaries for all issues with one query.
func attachIssueLabels(ctx context.Context, q *db.Queries, wsID uuid.UUID, issues []Issue) error {
	if len(issues) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(issues))
	for i := range issues {
		ids[i] = issues[i].ID
		issues[i].Labels = []LabelSummary{}
	}
	rows, err := q.ListLabelsForIssues(ctx, db.ListLabelsForIssuesParams{WorkspaceID: wsID, IssueIds: ids})
	if err != nil {
		return fmt.Errorf("read issue labels: %w", err)
	}
	byIssue := make(map[uuid.UUID][]LabelSummary, len(issues))
	for _, row := range rows {
		byIssue[row.IssueID] = append(byIssue[row.IssueID], LabelSummary{ID: row.ID, Name: row.Name, Color: row.Color})
	}
	for i := range issues {
		if labels := byIssue[issues[i].ID]; labels != nil {
			issues[i].Labels = labels
		}
	}
	return nil
}
