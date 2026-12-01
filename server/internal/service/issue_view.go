package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

var (
	ErrIssueViewNotFound  = errors.New("not found")
	ErrIssueViewForbidden = errors.New("only the owner can change this view")
	ErrIssueViewNameTaken = errors.New("you already have a view with this name on this page")
	ErrIssueViewLimit     = errors.New("view limit reached")
)

const (
	maxIssueViewNameRunes            = 60
	maxIssueViewQueryRunes           = 200
	maxIssueViewKeys                 = 100
	issueViewLimit                   = 50
	issueTimeWindowValidationMessage = "must be one of 24h, 7d, 30d, 90d"
	// IssueViewListLimit bounds the unpaged view list.
	IssueViewListLimit = 500
)

var issueViewStatusKeyPattern = regexp.MustCompile(`^[a-z0-9_]+$`)

// IssueTimeWindowDuration returns the rolling lookback duration for a non-empty window token.
func IssueTimeWindowDuration(window string) (time.Duration, bool) {
	switch window {
	case "24h":
		return 24 * time.Hour, true
	case "7d":
		return 7 * 24 * time.Hour, true
	case "30d":
		return 30 * 24 * time.Hour, true
	case "90d":
		return 90 * 24 * time.Hour, true
	default:
		return 0, false
	}
}

// IssueViewFilters mirrors what the issue toolbar can express. A view stores these conditions, never results.
type IssueViewFilters struct {
	Query string `json:"q,omitempty"`
	// ProjectID is a project UUID or "none". Project page views never carry it.
	ProjectID string `json:"project_id,omitempty"`
	// Assignee is "none" or "<member|agent|squad>:<uuid>".
	Assignee      string   `json:"assignee,omitempty"`
	Priority      string   `json:"priority,omitempty"`
	TypeKey       string   `json:"type_key,omitempty"`
	LabelID       string   `json:"label_id,omitempty"`
	CreatedWindow string   `json:"created_window,omitempty"`
	UpdatedWindow string   `json:"updated_window,omitempty"`
	StatusKeys    []string `json:"status_keys"`
	HiddenColumns []string `json:"hidden_columns"`
}

type IssueView struct {
	ID          uuid.UUID
	Name        string
	ProjectID   pgtype.UUID
	Layout      string
	Filters     IssueViewFilters
	Unavailable []string
	Shared      bool
	OwnerID     uuid.UUID
	OwnerName   string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

type CreateIssueViewInput struct {
	Name      string
	ProjectID *uuid.UUID
	Layout    string
	Filters   json.RawMessage
	Shared    bool
}

// UpdateIssueViewInput leaves a field unchanged when it is nil.
type UpdateIssueViewInput struct {
	Name    *string
	Layout  *string
	Filters json.RawMessage
	Shared  *bool
}

type IssueViewService struct {
	eventSource
	pool    *pgxpool.Pool
	queries *db.Queries
	now     func() time.Time
}

func NewIssueViewService(pool *pgxpool.Pool, queries *db.Queries, now func() time.Time) *IssueViewService {
	return &IssueViewService{pool: pool, queries: queries, now: now}
}

// ParseIssueViewFilters validates the shape of a filters object and returns its canonical form.
// It does not check that the referenced records exist.
func ParseIssueViewFilters(raw json.RawMessage, projectScoped bool) (IssueViewFilters, error) {
	var fields map[string]json.RawMessage
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if err := decoder.Decode(&fields); err != nil || fields == nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
		return IssueViewFilters{}, ErrValidation{Field: "filters", Message: "filters must be a JSON object"}
	}
	out := IssueViewFilters{StatusKeys: []string{}, HiddenColumns: []string{}}
	for key, value := range fields {
		field := "filters." + key
		invalid := func(message string) (IssueViewFilters, error) {
			return IssueViewFilters{}, ErrValidation{Field: field, Message: message}
		}
		switch key {
		case "q", "project_id", "assignee", "priority", "label_id", "type_key":
			var text *string
			if err := json.Unmarshal(value, &text); err != nil || text == nil {
				return invalid(key + " must be a string")
			}
			switch key {
			case "q":
				if strings.ContainsFunc(*text, unicode.IsControl) {
					return invalid("q must not contain control characters")
				}
				out.Query = strings.TrimSpace(*text)
				if utf8.RuneCountInString(out.Query) > maxIssueViewQueryRunes {
					return invalid(fmt.Sprintf("q must be at most %d characters", maxIssueViewQueryRunes))
				}
			case "project_id":
				if projectScoped {
					return invalid("a project view cannot filter by project")
				}
				if out.ProjectID = *text; out.ProjectID != "none" {
					id, ok := parseIssueViewID(*text)
					if !ok {
						return invalid("project_id must be a UUID or none")
					}
					out.ProjectID = id.String()
				}
			case "assignee":
				if out.Assignee = *text; out.Assignee != "none" {
					kind, ref, _ := strings.Cut(*text, ":")
					id, ok := parseIssueViewID(ref)
					if !ok || !ValidAssigneeActorType(kind) {
						return invalid("assignee must be member:<id>, agent:<id>, squad:<id>, or none")
					}
					out.Assignee = kind + ":" + id.String()
				}
			case "priority":
				if !ValidPriority(*text) {
					return invalid("invalid issue priority")
				}
				out.Priority = *text
			case "type_key":
				if *text != "" && !validIssueTypeKey(*text) {
					return invalid("invalid issue type key")
				}
				out.TypeKey = *text
			case "label_id":
				id, ok := parseIssueViewID(*text)
				if !ok {
					return invalid("label_id must be a UUID")
				}
				out.LabelID = id.String()
			}
		case "created_window", "updated_window":
			var text *string
			if err := json.Unmarshal(value, &text); err != nil || text == nil {
				return invalid(issueTimeWindowValidationMessage)
			}
			if *text != "" {
				if _, ok := IssueTimeWindowDuration(*text); !ok {
					return invalid(issueTimeWindowValidationMessage)
				}
			}
			if key == "created_window" {
				out.CreatedWindow = *text
			} else {
				out.UpdatedWindow = *text
			}
		case "status_keys", "hidden_columns":
			var keys []*string
			if err := json.Unmarshal(value, &keys); err != nil || keys == nil {
				return invalid(key + " must be an array of status keys")
			}
			if len(keys) > maxIssueViewKeys {
				return invalid(fmt.Sprintf("%s can list at most %d status keys", key, maxIssueViewKeys))
			}
			list := make([]string, 0, len(keys))
			for _, item := range keys {
				if item == nil || len(*item) > maxStatusKeyLength || !issueViewStatusKeyPattern.MatchString(*item) {
					return invalid(key + " must be an array of status keys")
				}
				list = append(list, *item)
			}
			slices.Sort(list)
			list = slices.Compact(list)
			if key == "status_keys" {
				out.StatusKeys = list
			} else {
				out.HiddenColumns = list
			}
		default:
			return invalid("unknown filter")
		}
	}
	return out, nil
}

func parseIssueViewID(text string) (uuid.UUID, bool) {
	id, err := uuid.Parse(text)
	return id, err == nil && id != uuid.Nil && len(text) == 36
}

// issueViewReferences collects every record the filters point at, so one query can tell which still exist.
type issueViewReferences struct {
	params db.ListExistingIssueViewReferencesParams
}

func (r *issueViewReferences) add(filters IssueViewFilters) {
	if id, ok := parseIssueViewID(filters.ProjectID); ok {
		r.params.ProjectIds = append(r.params.ProjectIds, id)
	}
	if id, ok := parseIssueViewID(filters.LabelID); ok {
		r.params.LabelIds = append(r.params.LabelIds, id)
	}
	if kind, ref, found := strings.Cut(filters.Assignee, ":"); found {
		if id, ok := parseIssueViewID(ref); ok {
			switch kind {
			case ActorMember:
				r.params.MemberIds = append(r.params.MemberIds, id)
			case ActorAgent:
				r.params.AgentIds = append(r.params.AgentIds, id)
			case ActorSquad:
				r.params.SquadIds = append(r.params.SquadIds, id)
			}
		}
	}
	r.params.StatusKeys = append(r.params.StatusKeys, filters.StatusKeys...)
	if filters.TypeKey != "" {
		r.params.TypeKeys = append(r.params.TypeKeys, filters.TypeKey)
	}
}

// existing maps "<kind>:<ref>" to true for every reference that is still present in the workspace.
func (r *issueViewReferences) existing(ctx context.Context, q *db.Queries, wsID uuid.UUID) (map[string]bool, error) {
	params := r.params
	params.WorkspaceID = wsID
	if len(params.ProjectIds)+len(params.LabelIds)+len(params.MemberIds)+len(params.AgentIds)+len(params.SquadIds)+len(params.StatusKeys)+len(params.TypeKeys) == 0 {
		return nil, nil
	}
	rows, err := q.ListExistingIssueViewReferences(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("check issue view references: %w", err)
	}
	found := make(map[string]bool, len(rows))
	for _, row := range rows {
		found[row.Kind+":"+row.Ref] = true
	}
	return found, nil
}

// pruneIssueViewFilters removes conditions whose target is gone and names the affected filters,
// so a stale view still opens. Hidden columns stay as stored: hiding a missing column has no effect.
func pruneIssueViewFilters(filters IssueViewFilters, found map[string]bool) (IssueViewFilters, []string) {
	unavailable := []string{}
	if filters.ProjectID != "" && filters.ProjectID != "none" && !found["project:"+filters.ProjectID] {
		filters.ProjectID = ""
		unavailable = append(unavailable, "project_id")
	}
	if filters.Assignee != "" && filters.Assignee != "none" && !found[filters.Assignee] {
		filters.Assignee = ""
		unavailable = append(unavailable, "assignee")
	}
	if filters.LabelID != "" && !found["label:"+filters.LabelID] {
		filters.LabelID = ""
		unavailable = append(unavailable, "label_id")
	}
	if filters.TypeKey != "" && !found["type:"+filters.TypeKey] {
		filters.TypeKey = ""
		unavailable = append(unavailable, "type_key")
	}
	statusKeys := slices.DeleteFunc(slices.Clone(filters.StatusKeys), func(key string) bool { return !found["status:"+key] })
	if len(statusKeys) != len(filters.StatusKeys) {
		unavailable = append(unavailable, "status_keys")
	}
	filters.StatusKeys = statusKeys
	return filters, unavailable
}

func (s *IssueViewService) present(ctx context.Context, wsID uuid.UUID, rows []db.IssueView, ownerNames []string) ([]IssueView, error) {
	views := make([]IssueView, 0, len(rows))
	var references issueViewReferences
	for i, row := range rows {
		view := IssueView{
			ID: row.ID, Name: row.Name, ProjectID: row.ProjectID, Layout: row.Layout, Shared: row.Shared,
			OwnerID: row.OwnerID, OwnerName: ownerNames[i], CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
		}
		if err := json.Unmarshal(row.Filters, &view.Filters); err != nil {
			return nil, fmt.Errorf("decode filters of issue view %s: %w", row.ID, err)
		}
		references.add(view.Filters)
		views = append(views, view)
	}
	found, err := references.existing(ctx, s.queries, wsID)
	if err != nil {
		return nil, err
	}
	for i := range views {
		views[i].Filters, views[i].Unavailable = pruneIssueViewFilters(views[i].Filters, found)
	}
	return views, nil
}

// List returns the viewer's own views of one page followed by the views other members share there.
// A nil projectID selects the workspace issues page.
func (s *IssueViewService) List(ctx context.Context, wsID, viewerID uuid.UUID, projectID *uuid.UUID) ([]IssueView, bool, error) {
	rows, err := s.queries.ListVisibleIssueViews(ctx, db.ListVisibleIssueViewsParams{
		WorkspaceID: wsID, ViewerID: viewerID, ProjectID: pgconv.UUIDPtr(projectID), PageSize: IssueViewListLimit + 1,
	})
	if err != nil {
		return nil, false, fmt.Errorf("list issue views: %w", err)
	}
	truncated := len(rows) > IssueViewListLimit
	if truncated {
		rows = rows[:IssueViewListLimit]
	}
	records, names := make([]db.IssueView, len(rows)), make([]string, len(rows))
	for i, row := range rows {
		records[i], names[i] = row.IssueView, row.OwnerName
	}
	views, err := s.present(ctx, wsID, records, names)
	return views, truncated, err
}

// Get returns a view the viewer owns or one that is shared by a current member.
func (s *IssueViewService) Get(ctx context.Context, wsID, viewerID, id uuid.UUID) (IssueView, error) {
	row, err := s.queries.GetVisibleIssueView(ctx, db.GetVisibleIssueViewParams{WorkspaceID: wsID, ViewerID: viewerID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return IssueView{}, ErrIssueViewNotFound
	}
	if err != nil {
		return IssueView{}, fmt.Errorf("get issue view: %w", err)
	}
	views, err := s.present(ctx, wsID, []db.IssueView{row.IssueView}, []string{row.OwnerName})
	if err != nil {
		return IssueView{}, err
	}
	return views[0], nil
}

func (s *IssueViewService) Create(ctx context.Context, wsID, ownerID uuid.UUID, in CreateIssueViewInput) (IssueView, error) {
	name, err := validateName(in.Name, "name", maxIssueViewNameRunes)
	if err != nil {
		return IssueView{}, err
	}
	if err := validateIssueViewLayout(in.Layout); err != nil {
		return IssueView{}, err
	}
	filters, typeKey, err := s.writableFilters(ctx, wsID, in.Filters, in.ProjectID != nil)
	if err != nil {
		return IssueView{}, err
	}
	var row db.IssueView
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		// The owner's member row serializes that member's creates so the limit holds under concurrency.
		_, err := q.LockIssueViewOwner(ctx, db.LockIssueViewOwnerParams{WorkspaceID: wsID, UserID: ownerID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotMember
		}
		if err != nil {
			return fmt.Errorf("lock issue view owner: %w", err)
		}
		if in.ProjectID != nil {
			// A concurrent project delete either finishes first or waits and then removes this view.
			_, err := q.LockIssueViewProject(ctx, db.LockIssueViewProjectParams{WorkspaceID: wsID, ID: *in.ProjectID})
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrValidation{Field: "project_id", Message: "project does not exist in this workspace"}
			}
			if err != nil {
				return fmt.Errorf("lock issue view project: %w", err)
			}
		}
		if err := lockIssueViewType(ctx, q, wsID, typeKey); err != nil {
			return err
		}
		count, err := q.CountIssueViewsByOwner(ctx, db.CountIssueViewsByOwnerParams{WorkspaceID: wsID, OwnerID: ownerID})
		if err != nil {
			return fmt.Errorf("count issue views: %w", err)
		}
		if count >= issueViewLimit {
			return ErrIssueViewLimit
		}
		row, err = q.CreateIssueView(ctx, db.CreateIssueViewParams{
			WorkspaceID: wsID, OwnerID: ownerID, Name: name, ProjectID: pgconv.UUIDPtr(in.ProjectID),
			Layout: in.Layout, Filters: filters, Shared: in.Shared, CreatedAt: s.now(),
		})
		return issueViewWriteError("create issue view", err)
	})
	if err != nil {
		return IssueView{}, err
	}
	s.publishView(wsID, ownerID, row.ID, row.Shared)
	return s.Get(ctx, wsID, ownerID, row.ID)
}

func (s *IssueViewService) Update(ctx context.Context, wsID, userID, id uuid.UUID, in UpdateIssueViewInput) (IssueView, error) {
	var name string
	var err error
	if in.Name != nil {
		if name, err = validateName(*in.Name, "name", maxIssueViewNameRunes); err != nil {
			return IssueView{}, err
		}
	}
	if in.Layout != nil {
		if err := validateIssueViewLayout(*in.Layout); err != nil {
			return IssueView{}, err
		}
	}
	current, err := s.owned(ctx, wsID, userID, id)
	if err != nil {
		return IssueView{}, err
	}
	var filters []byte
	var typeKey string
	if in.Filters != nil {
		if filters, typeKey, err = s.writableFilters(ctx, wsID, in.Filters, current.ProjectID.Valid); err != nil {
			return IssueView{}, err
		}
	}
	var shared bool
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := lockIssueViewType(ctx, q, wsID, typeKey); err != nil {
			return err
		}
		row, err := q.LockIssueViewForUpdate(ctx, db.LockIssueViewForUpdateParams{WorkspaceID: wsID, ID: id, OwnerID: userID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrIssueViewNotFound
		}
		if err != nil {
			return fmt.Errorf("lock issue view: %w", err)
		}
		shared = row.Shared
		next := db.UpdateIssueViewParams{
			WorkspaceID: wsID, ID: id, Name: row.Name, Layout: row.Layout, Filters: row.Filters, Shared: row.Shared,
			UpdatedAt: s.now(),
		}
		if in.Name != nil {
			next.Name = name
		}
		if in.Layout != nil {
			next.Layout = *in.Layout
		}
		if in.Filters != nil {
			next.Filters = filters
		}
		if in.Shared != nil {
			next.Shared = *in.Shared
		}
		row, err = q.UpdateIssueView(ctx, next)
		if err != nil {
			return issueViewWriteError("update issue view", err)
		}
		// Unsharing must still reach the members who had the view open.
		shared = shared || row.Shared
		return nil
	})
	if err != nil {
		return IssueView{}, err
	}
	s.publishView(wsID, userID, id, shared)
	return s.Get(ctx, wsID, userID, id)
}

func (s *IssueViewService) Delete(ctx context.Context, wsID, userID, id uuid.UUID) error {
	current, err := s.owned(ctx, wsID, userID, id)
	if err != nil {
		return err
	}
	deleted, err := s.queries.DeleteIssueView(ctx, db.DeleteIssueViewParams{WorkspaceID: wsID, ID: id, OwnerID: userID})
	if err != nil {
		return fmt.Errorf("delete issue view: %w", err)
	}
	if deleted == 0 {
		return ErrIssueViewNotFound
	}
	s.publishView(wsID, userID, id, current.Shared)
	return nil
}

// owned resolves a view for writing: invisible views do not exist, visible views of others are read-only.
func (s *IssueViewService) owned(ctx context.Context, wsID, userID, id uuid.UUID) (db.IssueView, error) {
	row, err := s.queries.GetVisibleIssueView(ctx, db.GetVisibleIssueViewParams{WorkspaceID: wsID, ViewerID: userID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.IssueView{}, ErrIssueViewNotFound
	}
	if err != nil {
		return db.IssueView{}, fmt.Errorf("get issue view: %w", err)
	}
	if row.IssueView.OwnerID != userID {
		return db.IssueView{}, ErrIssueViewForbidden
	}
	return row.IssueView, nil
}

// writableFilters validates new filters and requires every reference to exist, so a view never starts out stale.
func (s *IssueViewService) writableFilters(ctx context.Context, wsID uuid.UUID, raw json.RawMessage, projectScoped bool) ([]byte, string, error) {
	filters, err := ParseIssueViewFilters(raw, projectScoped)
	if err != nil {
		return nil, "", err
	}
	if filters.TypeKey != "" {
		if err := seedIssueTypes(ctx, s.queries, wsID, s.now()); err != nil {
			return nil, "", err
		}
	}
	var references issueViewReferences
	references.add(filters)
	found, err := references.existing(ctx, s.queries, wsID)
	if err != nil {
		return nil, "", err
	}
	if _, unavailable := pruneIssueViewFilters(filters, found); len(unavailable) > 0 {
		field := unavailable[0]
		return nil, "", ErrValidation{Field: "filters." + field, Message: field + " refers to something that does not exist in this workspace"}
	}
	encoded, err := json.Marshal(filters)
	if err != nil {
		return nil, "", fmt.Errorf("encode issue view filters: %w", err)
	}
	return encoded, filters.TypeKey, nil
}

// Hold the type stable until this view's new filters commit.
func lockIssueViewType(ctx context.Context, q *db.Queries, wsID uuid.UUID, key string) error {
	if key == "" {
		return nil
	}
	_, err := q.LockIssueViewType(ctx, db.LockIssueViewTypeParams{WorkspaceID: wsID, Key: key})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrValidation{Field: "filters.type_key", Message: "type_key refers to something that does not exist in this workspace"}
	}
	if err != nil {
		return fmt.Errorf("lock issue view type: %w", err)
	}
	return nil
}

// OnProjectDeleted removes the views of a deleted project page inside the delete transaction.
func (s *IssueViewService) OnProjectDeleted(ctx context.Context, tx pgx.Tx, wsID, projectID uuid.UUID) error {
	return s.queries.WithTx(tx).DeleteIssueViewsByProject(ctx, db.DeleteIssueViewsByProjectParams{
		WorkspaceID: wsID, ProjectID: pgconv.UUID(projectID),
	})
}

// publishView tells the owner, and the whole workspace when the view is or was shared, to reload views.
func (s *IssueViewService) publishView(wsID, ownerID, id uuid.UUID, shared bool) {
	var audience *uuid.UUID
	if !shared {
		audience = &ownerID
	}
	s.publishScoped(wsID, Actor{Type: ActorMember, ID: ownerID}, audience, EventIssueViewChanged, id)
}

func validateIssueViewLayout(layout string) error {
	if layout != "board" && layout != "swimlane" && layout != "list" && layout != "gantt" {
		return ErrValidation{Field: "layout", Message: "layout must be board, swimlane, list, or gantt"}
	}
	return nil
}

func issueViewWriteError(action string, err error) error {
	var pgErr *pgconn.PgError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "issue_views_owner_scope_name_idx":
		return ErrIssueViewNameTaken
	default:
		return fmt.Errorf("%s: %w", action, err)
	}
}
