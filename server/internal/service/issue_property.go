package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

// Issue property kinds, stored in issue_properties.kind.
const (
	IssuePropertyText        = "text"
	IssuePropertyNumber      = "number"
	IssuePropertySelect      = "select"
	IssuePropertyMultiSelect = "multi_select"
	IssuePropertyDate        = "date"
	IssuePropertyCheckbox    = "checkbox"
	IssuePropertyURL         = "url"
	IssuePropertyActor       = "actor"
	IssuePropertyMultiActor  = "multi_actor"
)

var issuePropertyKinds = []string{
	IssuePropertyText, IssuePropertyNumber, IssuePropertySelect, IssuePropertyMultiSelect, IssuePropertyDate,
	IssuePropertyCheckbox, IssuePropertyURL, IssuePropertyActor, IssuePropertyMultiActor,
}

const (
	// MaxActiveIssueProperties caps the definitions a workspace can use at once.
	MaxActiveIssueProperties = 20
	// IssuePropertyListLimit bounds the unpaged definition list. Active definitions sort first.
	IssuePropertyListLimit           = 500
	maxIssuePropertyNameRunes        = 32
	maxIssuePropertyDescriptionRunes = 500
	maxIssuePropertyOptions          = 200
	maxIssuePropertyOptionRunes      = 100
)

var (
	ErrIssuePropertyNotFound  = errors.New("issue property not found")
	ErrIssuePropertyNameTaken = errors.New("an active issue property with this name already exists")
	ErrIssuePropertyLimit     = fmt.Errorf("a workspace can have at most %d active issue properties", MaxActiveIssueProperties)
)

type IssueProperty struct {
	ID          uuid.UUID
	Name        string
	Description string
	Kind        string
	// Options is never nil; only select and multi_select definitions have entries.
	Options    []string
	Position   int32
	ArchivedAt *time.Time
	CreatedBy  uuid.UUID
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// IssuePropertyInput leaves nil fields unchanged. Kind is fixed once a property exists.
type IssuePropertyInput struct {
	Name, Description, Kind *string
	Options                 *[]string
}

// IssuePropertyService manages the workspace's property definitions. Only human
// owners and admins reach it: the routes reject run tokens before it runs.
type IssuePropertyService struct {
	eventSource
	pool    *pgxpool.Pool
	queries *db.Queries
	now     func() time.Time
}

func NewIssuePropertyService(pool *pgxpool.Pool, queries *db.Queries, now func() time.Time) *IssuePropertyService {
	return &IssuePropertyService{pool: pool, queries: queries, now: now}
}

func presentIssueProperty(row db.IssueProperty) (IssueProperty, error) {
	out := IssueProperty{
		ID: row.ID, Name: row.Name, Description: row.Description, Kind: row.Kind, Position: row.Position,
		ArchivedAt: pgconv.PtrTimestamptz(row.ArchivedAt), CreatedBy: row.CreatedBy, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
	if err := json.Unmarshal(row.Options, &out.Options); err != nil {
		return IssueProperty{}, fmt.Errorf("decode issue property options: %w", err)
	}
	if out.Options == nil {
		out.Options = []string{}
	}
	return out, nil
}

func presentIssueProperties(rows []db.IssueProperty) ([]IssueProperty, error) {
	out := make([]IssueProperty, 0, len(rows))
	for _, row := range rows {
		property, err := presentIssueProperty(row)
		if err != nil {
			return nil, err
		}
		out = append(out, property)
	}
	return out, nil
}

// List returns at most IssuePropertyListLimit definitions, active ones first in
// position order, and reports whether archived ones were left out.
func (s *IssuePropertyService) List(ctx context.Context, wsID uuid.UUID) ([]IssueProperty, bool, error) {
	rows, err := s.queries.ListIssueProperties(ctx, db.ListIssuePropertiesParams{WorkspaceID: wsID, PageSize: IssuePropertyListLimit + 1})
	if err != nil {
		return nil, false, fmt.Errorf("list issue properties: %w", err)
	}
	truncated := len(rows) > IssuePropertyListLimit
	if truncated {
		rows = rows[:IssuePropertyListLimit]
	}
	out, err := presentIssueProperties(rows)
	return out, truncated, err
}

func (s *IssuePropertyService) Create(ctx context.Context, wsID uuid.UUID, actor Actor, in IssuePropertyInput) (IssueProperty, error) {
	if in.Name == nil {
		return IssueProperty{}, ErrValidation{Field: "name", Message: "name is required"}
	}
	if in.Kind == nil {
		return IssueProperty{}, ErrValidation{Field: "kind", Message: "kind is required; allowed kinds: " + strings.Join(issuePropertyKinds, ", ")}
	}
	kind, err := validateIssuePropertyKind(*in.Kind)
	if err != nil {
		return IssueProperty{}, err
	}
	name, err := validateName(*in.Name, "name", maxIssuePropertyNameRunes)
	if err != nil {
		return IssueProperty{}, err
	}
	var description string
	if in.Description != nil {
		if description, err = validateIssuePropertyDescription(*in.Description); err != nil {
			return IssueProperty{}, err
		}
	}
	var options []string
	if in.Options != nil {
		options = *in.Options
	}
	encoded, err := encodeIssuePropertyOptions(kind, options)
	if err != nil {
		return IssueProperty{}, err
	}
	var out IssueProperty
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := lockIssuePropertyWorkspace(ctx, q, wsID); err != nil {
			return err
		}
		stats, err := q.ActiveIssuePropertyStats(ctx, wsID)
		if err != nil {
			return fmt.Errorf("count active issue properties: %w", err)
		}
		if stats.Active >= MaxActiveIssueProperties {
			return ErrIssuePropertyLimit
		}
		row, err := q.CreateIssueProperty(ctx, db.CreateIssuePropertyParams{
			WorkspaceID: wsID, Name: name, Description: description, Kind: kind, Options: encoded,
			Position: stats.NextPosition, CreatedBy: actor.ID, CreatedAt: s.now(),
		})
		if err != nil {
			return issuePropertyWriteError("create issue property", err)
		}
		out, err = presentIssueProperty(row)
		return err
	})
	if err != nil {
		return IssueProperty{}, err
	}
	s.publish(wsID, actor, EventIssuePropertyChanged, nil)
	return out, nil
}

func (s *IssuePropertyService) Update(ctx context.Context, wsID uuid.UUID, actor Actor, id uuid.UUID, in IssuePropertyInput) (IssueProperty, error) {
	var name, description string
	var err error
	if in.Name != nil {
		if name, err = validateName(*in.Name, "name", maxIssuePropertyNameRunes); err != nil {
			return IssueProperty{}, err
		}
	}
	if in.Description != nil {
		if description, err = validateIssuePropertyDescription(*in.Description); err != nil {
			return IssueProperty{}, err
		}
	}
	var out IssueProperty
	var changed bool
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := lockIssuePropertyWorkspace(ctx, q, wsID); err != nil {
			return err
		}
		row, err := lockIssuePropertyForUpdate(ctx, q, wsID, id)
		if err != nil {
			return err
		}
		current, err := presentIssueProperty(row)
		if err != nil {
			return err
		}
		if in.Kind != nil && strings.TrimSpace(*in.Kind) != current.Kind {
			return ErrValidation{Field: "kind", Message: "kind cannot change after the property is created"}
		}
		next := db.UpdateIssuePropertyParams{
			WorkspaceID: wsID, ID: id, Name: current.Name, Description: current.Description, Options: row.Options, UpdatedAt: s.now(),
		}
		options := current.Options
		if in.Name != nil {
			next.Name = name
		}
		if in.Description != nil {
			next.Description = description
		}
		if in.Options != nil {
			if next.Options, err = encodeIssuePropertyOptions(current.Kind, *in.Options); err != nil {
				return err
			}
			options = *in.Options
		}
		if next.Name == current.Name && next.Description == current.Description && slices.Equal(normalizeOptionList(options), current.Options) {
			out = current
			return nil
		}
		changed = true
		updated, err := q.UpdateIssueProperty(ctx, next)
		if err != nil {
			return issuePropertyWriteError("update issue property", err)
		}
		out, err = presentIssueProperty(updated)
		return err
	})
	if err != nil {
		return IssueProperty{}, err
	}
	if changed {
		s.publish(wsID, actor, EventIssuePropertyChanged, nil)
	}
	return out, nil
}

// Reorder sets the order of the active definitions; ids must name each of them once.
func (s *IssuePropertyService) Reorder(ctx context.Context, wsID uuid.UUID, actor Actor, ids []uuid.UUID) ([]IssueProperty, error) {
	if ids == nil {
		return nil, ErrValidation{Field: "ids", Message: "ids is required"}
	}
	var out []IssueProperty
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := lockIssuePropertyWorkspace(ctx, q, wsID); err != nil {
			return err
		}
		active, err := q.LockActiveIssueProperties(ctx, wsID)
		if err != nil {
			return fmt.Errorf("lock active issue properties: %w", err)
		}
		listed := make(map[uuid.UUID]bool, len(ids))
		for _, id := range ids {
			listed[id] = true
		}
		if len(listed) != len(ids) || len(ids) != len(active) || slices.ContainsFunc(active, func(row db.IssueProperty) bool { return !listed[row.ID] }) {
			return ErrValidation{Field: "ids", Message: "ids must list every active issue property exactly once"}
		}
		if err := q.SetIssuePropertyPositions(ctx, db.SetIssuePropertyPositionsParams{WorkspaceID: wsID, Ids: ids}); err != nil {
			return fmt.Errorf("reorder issue properties: %w", err)
		}
		rows, err := q.ListIssueProperties(ctx, db.ListIssuePropertiesParams{WorkspaceID: wsID, PageSize: IssuePropertyListLimit})
		if err != nil {
			return fmt.Errorf("list reordered issue properties: %w", err)
		}
		out, err = presentIssueProperties(rows)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.publish(wsID, actor, EventIssuePropertyChanged, nil)
	return out, nil
}

// Archive hides a definition from new values while existing values stay readable.
func (s *IssuePropertyService) Archive(ctx context.Context, wsID uuid.UUID, actor Actor, id uuid.UUID) (IssueProperty, error) {
	return s.setArchived(ctx, wsID, actor, id, true)
}

// Restore returns an archived definition to the end of the active order.
func (s *IssuePropertyService) Restore(ctx context.Context, wsID uuid.UUID, actor Actor, id uuid.UUID) (IssueProperty, error) {
	return s.setArchived(ctx, wsID, actor, id, false)
}

func (s *IssuePropertyService) setArchived(ctx context.Context, wsID uuid.UUID, actor Actor, id uuid.UUID, archive bool) (IssueProperty, error) {
	var out IssueProperty
	var changed bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := lockIssuePropertyWorkspace(ctx, q, wsID); err != nil {
			return err
		}
		row, err := lockIssuePropertyForUpdate(ctx, q, wsID, id)
		if err != nil {
			return err
		}
		if row.ArchivedAt.Valid == archive {
			out, err = presentIssueProperty(row)
			return err
		}
		now := s.now()
		params := db.SetIssuePropertyArchivedAtParams{WorkspaceID: wsID, ID: id, Position: row.Position, UpdatedAt: now}
		if archive {
			params.ArchivedAt = pgconv.Timestamptz(now)
		} else {
			stats, err := q.ActiveIssuePropertyStats(ctx, wsID)
			if err != nil {
				return fmt.Errorf("count active issue properties: %w", err)
			}
			if stats.Active >= MaxActiveIssueProperties {
				return ErrIssuePropertyLimit
			}
			params.Position = stats.NextPosition
		}
		updated, err := q.SetIssuePropertyArchivedAt(ctx, params)
		if err != nil {
			return issuePropertyWriteError("archive issue property", err)
		}
		changed = true
		out, err = presentIssueProperty(updated)
		return err
	})
	if err != nil {
		return IssueProperty{}, err
	}
	if changed {
		s.publish(wsID, actor, EventIssuePropertyChanged, nil)
	}
	return out, nil
}

// lockIssuePropertyWorkspace serializes definition writes so the active cap and
// positions are computed against a stable set.
func lockIssuePropertyWorkspace(ctx context.Context, q *db.Queries, wsID uuid.UUID) error {
	if _, err := q.LockWorkspaceForWrite(ctx, wsID); errors.Is(err, pgx.ErrNoRows) {
		return ErrWorkspaceNotFound
	} else if err != nil {
		return fmt.Errorf("lock issue property workspace: %w", err)
	}
	return nil
}

func lockIssuePropertyForUpdate(ctx context.Context, q *db.Queries, wsID, id uuid.UUID) (db.IssueProperty, error) {
	row, err := q.LockIssuePropertyForUpdate(ctx, db.LockIssuePropertyForUpdateParams{WorkspaceID: wsID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.IssueProperty{}, ErrIssuePropertyNotFound
	}
	if err != nil {
		return db.IssueProperty{}, fmt.Errorf("lock issue property: %w", err)
	}
	return row, nil
}

func issuePropertyWriteError(action string, err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "issue_properties_workspace_active_name_key" {
		return ErrIssuePropertyNameTaken
	}
	return fmt.Errorf("%s: %w", action, err)
}

func validateIssuePropertyKind(kind string) (string, error) {
	kind = strings.TrimSpace(kind)
	if !slices.Contains(issuePropertyKinds, kind) {
		return "", ErrValidation{Field: "kind", Message: "kind must be one of " + strings.Join(issuePropertyKinds, ", ")}
	}
	return kind, nil
}

func validateIssuePropertyDescription(description string) (string, error) {
	if strings.ContainsRune(description, 0) {
		return "", ErrValidation{Field: "description", Message: "description must not contain null characters"}
	}
	description = strings.TrimSpace(description)
	if utf8.RuneCountInString(description) > maxIssuePropertyDescriptionRunes {
		return "", ErrValidation{Field: "description", Message: fmt.Sprintf("description must be at most %d characters", maxIssuePropertyDescriptionRunes)}
	}
	return description, nil
}

func issuePropertyHasOptions(kind string) bool {
	return kind == IssuePropertySelect || kind == IssuePropertyMultiSelect
}

// normalizeOptionList trims each option; validation rejects what trimming cannot fix.
func normalizeOptionList(options []string) []string {
	out := make([]string, len(options))
	for i, option := range options {
		out[i] = strings.TrimSpace(option)
	}
	return out
}

// encodeIssuePropertyOptions validates the options of a definition of kind and
// returns the JSON array to store.
func encodeIssuePropertyOptions(kind string, options []string) ([]byte, error) {
	if !issuePropertyHasOptions(kind) {
		if len(options) > 0 {
			return nil, ErrValidation{Field: "options", Message: "only select and multi_select properties have options"}
		}
		return []byte("[]"), nil
	}
	if len(options) == 0 || len(options) > maxIssuePropertyOptions {
		return nil, ErrValidation{Field: "options", Message: fmt.Sprintf("a %s property needs 1 to %d options", kind, maxIssuePropertyOptions)}
	}
	options = normalizeOptionList(options)
	seen := make(map[string]bool, len(options))
	for i, option := range options {
		if option == "" || utf8.RuneCountInString(option) > maxIssuePropertyOptionRunes || strings.ContainsFunc(option, unicode.IsControl) {
			return nil, ErrValidation{Field: "options", Message: fmt.Sprintf("option %d must be 1 to %d characters without control characters", i+1, maxIssuePropertyOptionRunes)}
		}
		folded := strings.ToLower(option)
		if seen[folded] {
			return nil, ErrValidation{Field: "options", Message: fmt.Sprintf("option %q appears more than once", option)}
		}
		seen[folded] = true
	}
	encoded, err := json.Marshal(options)
	if err != nil {
		return nil, fmt.Errorf("encode issue property options: %w", err)
	}
	return encoded, nil
}
