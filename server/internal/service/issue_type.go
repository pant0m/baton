package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

const DefaultIssueTypeKey = "task"

var (
	ErrIssueTypeNotFound     = errors.New("issue type not found")
	issueTypeFieldKeyPattern = regexp.MustCompile(`^[a-z0-9_]{1,48}$`)
	issueTypeKeySeparator    = regexp.MustCompile(`[^a-z0-9]+`)
)

type IssueTypeField struct {
	Key         string   `json:"key"`
	Name        string   `json:"name"`
	Kind        string   `json:"kind"`
	Required    bool     `json:"required"`
	Placeholder string   `json:"placeholder"`
	Options     []string `json:"options"`
}

type IssueType struct {
	ID                 uuid.UUID        `json:"id"`
	Key                string           `json:"key"`
	Name               string           `json:"name"`
	Color              string           `json:"color"`
	Icon               string           `json:"icon"`
	Description        string           `json:"description"`
	DefaultAssignee    *Actor           `json:"default_assignee"`
	WorkflowID         *uuid.UUID       `json:"workflow_id"`
	AcceptanceTemplate string           `json:"acceptance_template"`
	Fields             []IssueTypeField `json:"fields"`
	IsBuiltin          bool             `json:"is_builtin"`
	Position           int32            `json:"position"`
	CreatedAt          time.Time        `json:"created_at"`
	UpdatedAt          time.Time        `json:"updated_at"`
}

type IssueTypeInput struct {
	Key, Name, Color, Icon, Description, AcceptanceTemplate *string
	DefaultAssignee                                         *Actor
	SetDefaultAssignee                                      bool
	WorkflowID                                              *pgtype.UUID
	Fields                                                  *[]IssueTypeField
	Position                                                *int32
	Remap                                                   map[string]string
}

func seedIssueTypes(ctx context.Context, q *db.Queries, wsID uuid.UUID, now time.Time) error {
	if err := q.SeedIssueTypes(ctx, db.SeedIssueTypesParams{WorkspaceID: wsID, Now: now}); err != nil {
		return fmt.Errorf("seed issue types: %w", err)
	}
	return nil
}

func presentIssueType(row db.IssueType) (IssueType, error) {
	out := IssueType{
		ID: row.ID, Key: row.Key, Name: row.Name, Color: row.Color, Icon: row.Icon,
		Description: row.Description, WorkflowID: pgconv.PtrUUID(row.WorkflowID),
		AcceptanceTemplate: row.AcceptanceTemplate, IsBuiltin: row.IsBuiltin, Position: row.Position,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
	if row.DefaultAssigneeType.Valid && row.DefaultAssigneeID.Valid {
		out.DefaultAssignee = &Actor{Type: row.DefaultAssigneeType.String, ID: row.DefaultAssigneeID.Bytes}
	}
	if err := json.Unmarshal(row.Fields, &out.Fields); err != nil {
		return IssueType{}, fmt.Errorf("decode issue type fields: %w", err)
	}
	return out, nil
}

func (s *IssueService) ListTypes(ctx context.Context, wsID uuid.UUID) ([]IssueType, error) {
	if err := seedIssueTypes(ctx, s.queries, wsID, s.now()); err != nil {
		return nil, err
	}
	rows, err := s.queries.ListIssueTypes(ctx, wsID)
	if err != nil {
		return nil, fmt.Errorf("list issue types: %w", err)
	}
	out := make([]IssueType, 0, len(rows))
	for _, row := range rows {
		item, err := presentIssueType(row)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, nil
}

func (s *IssueService) CreateType(ctx context.Context, wsID uuid.UUID, in IssueTypeInput) (IssueType, error) {
	var out IssueType
	if in.Name == nil {
		return out, ErrValidation{Field: "name", Message: "name is required"}
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := lockIssueWorkspace(ctx, q, wsID); err != nil {
			return err
		}
		if err := seedIssueTypes(ctx, q, wsID, s.now()); err != nil {
			return err
		}
		rows, err := q.ListIssueTypes(ctx, wsID)
		if err != nil {
			return fmt.Errorf("read issue type keys: %w", err)
		}
		next := db.IssueType{WorkspaceID: wsID, Color: "#64748b", Icon: DefaultIssueTypeKey, Fields: []byte("[]")}
		for _, row := range rows {
			if row.Position < 1<<31-1 {
				next.Position = max(next.Position, row.Position+1)
			} else {
				next.Position = row.Position
			}
		}
		if err := applyIssueTypeInput(ctx, q, &next, in); err != nil {
			return err
		}
		if err := validateIssueTypeAssignee(ctx, q, wsID, in); err != nil {
			return err
		}
		if in.Key == nil {
			next.Key = newIssueTypeKey(next.Name, rows)
		}
		row, err := q.CreateIssueType(ctx, db.CreateIssueTypeParams{
			WorkspaceID: wsID, Key: next.Key, Name: next.Name, Color: next.Color,
			Icon: next.Icon, Description: next.Description, DefaultAssigneeType: next.DefaultAssigneeType,
			DefaultAssigneeID: next.DefaultAssigneeID, WorkflowID: next.WorkflowID,
			AcceptanceTemplate: next.AcceptanceTemplate, Fields: next.Fields, Position: next.Position, CreatedAt: s.now(),
		})
		if err != nil {
			return issueTypeWriteError("create issue type", err)
		}
		out, err = presentIssueType(row)
		return err
	})
	if err != nil {
		return out, err
	}
	s.publishByContext(ctx, wsID, EventIssueTypeChanged, out.ID)
	return out, nil
}

func newIssueTypeKey(name string, rows []db.IssueType) string {
	base := strings.Trim(issueTypeKeySeparator.ReplaceAllString(strings.ToLower(name), "_"), "_")
	if base == "" {
		base = "type"
	}
	used := make(map[string]bool, len(rows))
	for _, row := range rows {
		used[row.Key] = true
	}
	key := base[:min(len(base), 48)]
	for n := 2; used[key]; n++ {
		suffix := "_" + strconv.Itoa(n)
		key = base[:min(len(base), 48-len(suffix))] + suffix
	}
	return key
}

func (s *IssueService) UpdateType(ctx context.Context, wsID, id uuid.UUID, in IssueTypeInput) (IssueType, error) {
	var out IssueType
	var moves workflowIssueMoves
	var updatedIDs []uuid.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := lockIssueWorkspace(ctx, q, wsID); err != nil {
			return err
		}
		before, err := q.GetIssueType(ctx, db.GetIssueTypeParams{WorkspaceID: wsID, ID: id})
		if err != nil {
			return issueTypeWriteError("read issue type", err)
		}
		row := before
		if err := applyIssueTypeInput(ctx, q, &row, in); err != nil {
			return err
		}
		moves, updatedIDs, err = s.changeIssueTypeIssues(ctx, tx, q, before, row, in.Remap)
		if err != nil {
			return err
		}
		if err := validateIssueTypeAssignee(ctx, q, wsID, in); err != nil {
			return err
		}
		row, err = q.UpdateIssueType(ctx, db.UpdateIssueTypeParams{
			WorkspaceID: wsID, ID: id, Key: row.Key, Name: row.Name, Color: row.Color,
			Icon: row.Icon, Description: row.Description, SetDefaultAssignee: in.SetDefaultAssignee,
			DefaultAssigneeType: row.DefaultAssigneeType, DefaultAssigneeID: row.DefaultAssigneeID, WorkflowID: row.WorkflowID,
			AcceptanceTemplate: row.AcceptanceTemplate, Fields: row.Fields, Position: row.Position, UpdatedAt: s.now(),
		})
		if err != nil {
			return issueTypeWriteError("update issue type", err)
		}
		if before.Key != row.Key {
			if err := changeIssueTypeViewReferences(ctx, q, wsID, before.Key, row.Key); err != nil {
				return err
			}
		}
		out, err = presentIssueType(row)
		return err
	})
	if err != nil {
		return out, err
	}
	s.publishTypeChange(ctx, wsID, id, moves, updatedIDs)
	return out, nil
}

func (s *IssueService) DeleteType(ctx context.Context, wsID, id uuid.UUID, remap ...map[string]string) error {
	var mapping map[string]string
	if len(remap) > 0 {
		mapping = remap[0]
	}
	var moves workflowIssueMoves
	var updatedIDs []uuid.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := lockIssueWorkspace(ctx, q, wsID); err != nil {
			return err
		}
		row, err := q.GetIssueType(ctx, db.GetIssueTypeParams{WorkspaceID: wsID, ID: id})
		if err != nil {
			return issueTypeWriteError("read issue type", err)
		}
		if row.IsBuiltin {
			return ErrValidation{Field: "key", Message: "built-in issue types cannot be deleted"}
		}
		if err := seedIssueTypes(ctx, q, wsID, s.now()); err != nil {
			return err
		}
		task, err := q.GetIssueTypeByKey(ctx, db.GetIssueTypeByKeyParams{WorkspaceID: wsID, Key: DefaultIssueTypeKey})
		if err != nil {
			return fmt.Errorf("read default issue type: %w", err)
		}
		moves, updatedIDs, err = s.changeIssueTypeIssues(ctx, tx, q, row, task, mapping)
		if err != nil {
			return err
		}
		if err := q.DeleteIssueType(ctx, db.DeleteIssueTypeParams{WorkspaceID: wsID, ID: id}); err != nil {
			return issueTypeWriteError("delete issue type", err)
		}
		return changeIssueTypeViewReferences(ctx, q, wsID, row.Key, "")
	})
	if err == nil {
		s.publishTypeChange(ctx, wsID, id, moves, updatedIDs)
	}
	return err
}

func changeIssueTypeViewReferences(ctx context.Context, q *db.Queries, wsID uuid.UUID, oldKey, newKey string) error {
	if err := q.ChangeIssueViewTypeKey(ctx, db.ChangeIssueViewTypeKeyParams{WorkspaceID: wsID, OldKey: oldKey, NewKey: newKey}); err != nil {
		return fmt.Errorf("change issue type on saved views: %w", err)
	}
	return nil
}

func (s *IssueService) publishTypeChange(ctx context.Context, wsID, id uuid.UUID, moves workflowIssueMoves, updatedIDs []uuid.UUID) {
	actor, _ := ActorFromContext(ctx)
	s.publish(wsID, actor, EventIssueTypeChanged, id)
	ids := sortUUIDs(append(updatedIDs, moves.ids...))
	s.publishBulkIssues(wsID, actor, moves.positions, nil)
	for batch := range slices.Chunk(slices.Compact(ids), maxIndividualIssueEvents) {
		s.publishBulkIssues(wsID, actor, nil, s.readIssueEventSnapshots(ctx, s.pool, s.queries, wsID, batch))
	}
	s.Runs.checkChangedIssueDependencies(ctx, wsID, actor, moves.ids)
	moves.reconcileParents(ctx, s.Runs, wsID, actor)
}

func issueTypeWriteError(action string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrIssueTypeNotFound
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.ConstraintName == "issue_types_workspace_key_idx" && pgErr.Code == "23505" {
		return ErrValidation{Field: "key", Message: "issue type key is already in use"}
	}
	return fmt.Errorf("%s: %w", action, err)
}

func applyIssueTypeInput(ctx context.Context, q *db.Queries, row *db.IssueType, in IssueTypeInput) error {
	if in.Key != nil {
		if !validIssueTypeKey(*in.Key) {
			return ErrValidation{Field: "key", Message: "key must contain text without null characters"}
		}
		if row.IsBuiltin && row.Key != *in.Key {
			return ErrValidation{Field: "key", Message: "built-in issue type keys cannot be changed"}
		}
		row.Key = *in.Key
	}
	if in.Name != nil {
		row.Name = strings.TrimSpace(*in.Name)
		if row.Name == "" || strings.ContainsRune(row.Name, 0) {
			return ErrValidation{Field: "name", Message: "name must contain text without null characters"}
		}
	}
	for _, change := range []struct {
		field       string
		dest, value *string
	}{
		{"color", &row.Color, in.Color},
		{"icon", &row.Icon, in.Icon},
		{"description", &row.Description, in.Description},
		{"acceptance_template", &row.AcceptanceTemplate, in.AcceptanceTemplate},
	} {
		if change.value != nil {
			if strings.ContainsRune(*change.value, 0) {
				return ErrValidation{Field: change.field, Message: "must not contain null characters"}
			}
			*change.dest = *change.value
		}
	}
	if in.Position != nil {
		row.Position = *in.Position
	}
	if in.SetDefaultAssignee {
		row.DefaultAssigneeType, row.DefaultAssigneeID = pgtype.Text{}, pgtype.UUID{}
		if assignee := in.DefaultAssignee; assignee != nil {
			row.DefaultAssigneeType, row.DefaultAssigneeID = pgconv.Text(assignee.Type), pgconv.UUID(assignee.ID)
		}
	}
	if in.WorkflowID != nil {
		if in.WorkflowID.Valid {
			rows, err := q.ListWorkflows(ctx, db.ListWorkflowsParams{WorkspaceID: row.WorkspaceID, WorkflowID: *in.WorkflowID})
			if err != nil {
				return fmt.Errorf("validate issue type workflow: %w", err)
			}
			if len(rows) == 0 {
				return ErrValidation{Field: "workflow_id", Message: "workflow must exist in this workspace"}
			}
		}
		row.WorkflowID = *in.WorkflowID
	}
	if in.Fields != nil {
		fields := append([]IssueTypeField{}, (*in.Fields)...)
		seen := make(map[string]bool, len(fields))
		for i := range fields {
			f := &fields[i]
			if !issueTypeFieldKeyPattern.MatchString(f.Key) || seen[f.Key] {
				return ErrValidation{Field: "fields", Message: "field keys must be unique and contain 1 to 48 lowercase letters, digits or underscores"}
			}
			seen[f.Key] = true
			f.Name = strings.TrimSpace(f.Name)
			if f.Name == "" || strings.ContainsRune(f.Name, 0) || strings.ContainsRune(f.Placeholder, 0) {
				return ErrValidation{Field: "fields", Message: "field names must contain text and field text cannot contain null characters"}
			}
			if f.Kind != "text" && f.Kind != "textarea" && f.Kind != "select" {
				return ErrValidation{Field: "fields", Message: "field kind must be text, textarea or select"}
			}
			if f.Kind == "select" && len(f.Options) == 0 {
				return ErrValidation{Field: "fields", Message: "select fields require options"}
			}
			for _, option := range f.Options {
				if strings.TrimSpace(option) == "" || strings.ContainsRune(option, 0) {
					return ErrValidation{Field: "fields", Message: "options must contain text without null characters"}
				}
			}
			if f.Options == nil {
				f.Options = []string{}
			}
		}
		var err error
		row.Fields, err = json.Marshal(fields)
		if err != nil {
			return fmt.Errorf("encode issue type fields: %w", err)
		}
	}
	return nil
}

// The workspace lock stabilizes membership while actor locks stabilize agent and squad activity.
func validateIssueTypeAssignee(ctx context.Context, q *db.Queries, wsID uuid.UUID, in IssueTypeInput) error {
	if !in.SetDefaultAssignee || in.DefaultAssignee == nil {
		return nil
	}
	assignee := *in.DefaultAssignee
	var found bool
	var err error
	switch assignee.Type {
	case ActorMember:
		found, err = isIssueMember(ctx, q, wsID, assignee.ID)
	case ActorAgent, ActorSquad:
		agentID := assignee.ID
		if assignee.Type == ActorSquad {
			var squads []db.Squad
			squads, err = q.LockActiveSquadsForUse(ctx, db.LockActiveSquadsForUseParams{WorkspaceID: wsID, Ids: []uuid.UUID{assignee.ID}})
			if err != nil {
				return fmt.Errorf("validate issue type squad: %w", err)
			}
			if len(squads) == 0 {
				break
			}
			agentID = squads[0].LeaderAgentID
		}
		var agents []uuid.UUID
		agents, err = q.LockActiveWorkspaceAgents(ctx, db.LockActiveWorkspaceAgentsParams{WorkspaceID: wsID, Ids: []uuid.UUID{agentID}})
		found = len(agents) > 0
	}
	if err != nil {
		return fmt.Errorf("validate issue type assignee: %w", err)
	}
	if !found {
		return ErrValidation{Field: "default_assignee", Message: "assignee must be an active member, agent or squad in this workspace"}
	}
	return nil
}

func validIssueTypeKey(key string) bool {
	return strings.TrimSpace(key) != "" && utf8.ValidString(key) && !strings.ContainsRune(key, 0)
}

func issueTypeKey(key string) string {
	if key == "" {
		return DefaultIssueTypeKey
	}
	return key
}

func applyIssueOwner(ctx context.Context, q *db.Queries, row *db.Issue, owner *pgtype.UUID) error {
	if owner == nil {
		return nil
	}
	if owner.Valid {
		found, err := isIssueMember(ctx, q, row.WorkspaceID, owner.Bytes)
		if err != nil {
			return fmt.Errorf("validate issue owner: %w", err)
		}
		if !found {
			return ErrValidation{Field: "owner_id", Message: "owner must be a member of this workspace"}
		}
	}
	row.OwnerID = *owner
	return nil
}

func (s *IssueService) applyIssueTypeFields(ctx context.Context, q *db.Queries, row *db.Issue, in IssueInput, creating bool) error {
	key := issueTypeKey(row.IssueTypeKey)
	if in.IssueTypeKey != nil {
		key = *in.IssueTypeKey
	}
	requireFields := creating || key != row.IssueTypeKey
	if !requireFields && in.IssueTypeKey == nil && in.CustomFields == nil {
		return nil
	}
	if err := seedIssueTypes(ctx, q, row.WorkspaceID, s.now()); err != nil {
		return err
	}
	if !validIssueTypeKey(key) {
		return invalidWorkspaceIssueTypeError(ctx, q, row.WorkspaceID, "issue_type_key", key)
	}
	t, err := q.GetIssueTypeByKey(ctx, db.GetIssueTypeByKeyParams{WorkspaceID: row.WorkspaceID, Key: key})
	if errors.Is(err, pgx.ErrNoRows) {
		return invalidWorkspaceIssueTypeError(ctx, q, row.WorkspaceID, "issue_type_key", key)
	}
	if err != nil {
		return fmt.Errorf("read issue type: %w", err)
	}
	row.IssueTypeKey = key
	if !requireFields && in.CustomFields == nil {
		return nil
	}
	var fields []IssueTypeField
	if err := json.Unmarshal(t.Fields, &fields); err != nil {
		return fmt.Errorf("decode issue type fields: %w", err)
	}
	var previous map[string]string
	if len(row.CustomFields) != 0 {
		if err := json.Unmarshal(row.CustomFields, &previous); err != nil {
			return fmt.Errorf("decode issue custom fields: %w", err)
		}
	}
	input := in.CustomFields
	if input == nil {
		input = previous
	}
	values, err := validateIssueCustomFields(fields, input, previous, in.CustomFields != nil, requireFields)
	if err != nil {
		return err
	}
	if row.CustomFields == nil || !maps.Equal(values, previous) {
		row.CustomFields, err = json.Marshal(values)
		if err != nil {
			return fmt.Errorf("encode issue custom fields: %w", err)
		}
	}
	return nil
}

func validateIssueCustomFields(fields []IssueTypeField, input, previous map[string]string, explicit, requireFields bool) (map[string]string, error) {
	allowed := make(map[string]IssueTypeField, len(fields))
	for _, f := range fields {
		allowed[f.Key] = f
	}
	values := make(map[string]string, len(input))
	for key, value := range input {
		f, ok := allowed[key]
		if !ok {
			if explicit {
				return nil, ErrValidation{Field: "custom_fields." + key, Message: "field is not defined on this issue type"}
			}
			continue
		}
		if value == "" {
			continue
		}
		if strings.ContainsRune(value, 0) {
			return nil, ErrValidation{Field: "custom_fields." + key, Message: "custom field value must not contain null characters"}
		}
		if f.Kind == "select" && !slices.Contains(f.Options, value) {
			return nil, InvalidEnumError("custom_fields."+key, value, f.Options...)
		}
		values[key] = value
	}
	for _, f := range fields {
		_, touched := input[f.Key]
		if f.Required && (requireFields || explicit && (previous[f.Key] != "" || touched)) && strings.TrimSpace(values[f.Key]) == "" {
			return nil, ErrValidation{Field: "custom_fields." + f.Key, Message: "field is required"}
		}
	}
	return values, nil
}
