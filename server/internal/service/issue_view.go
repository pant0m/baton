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
	PropertyValues json.RawMessage `json:"property_values,omitempty"`
	Query          string          `json:"q,omitempty"`
	// ProjectID is a project UUID or "none". Project page views never carry it.
	ProjectID string `json:"project_id,omitempty"`
	// Assignee is "none" or "<member|agent|squad>:<uuid>".
	Assignee        string            `json:"assignee,omitempty"`
	Priority        string            `json:"priority,omitempty"`
	TypeKey         string            `json:"type_key,omitempty"`
	LabelID         string            `json:"label_id,omitempty"`
	CreatedWindow   string            `json:"created_window,omitempty"`
	UpdatedWindow   string            `json:"updated_window,omitempty"`
	StatusKeys      []string          `json:"status_keys"`
	HiddenColumns   []string          `json:"hidden_columns"`
	AssigneeType    string            `json:"assignee_type,omitempty"`
	AgentStatus     string            `json:"agent_status,omitempty"`
	ReadState       string            `json:"read_state,omitempty"`
	Subscribed      *bool             `json:"subscribed,omitempty"`
	SelfCompleted   *bool             `json:"self_completed,omitempty"`
	Relation        string            `json:"relation,omitempty"`
	ProjectStatus   string            `json:"project_status,omitempty"`
	Due             string            `json:"due,omitempty"`
	Creator         string            `json:"creator,omitempty"`
	Priorities      []string          `json:"priorities,omitempty"`
	LabelIDs        []string          `json:"label_ids,omitempty"`
	ProjectIDs      []string          `json:"project_ids,omitempty"`
	Assignees       []string          `json:"assignees,omitempty"`
	Creators        []string          `json:"creators,omitempty"`
	FilterRules     *IssueFilterRules `json:"filter_rules,omitempty"`
	GroupBy         string            `json:"group_by,omitempty"`
	SwimlaneBy      string            `json:"swimlane_by,omitempty"`
	SortBy          string            `json:"sort_by,omitempty"`
	SortDir         string            `json:"sort_dir,omitempty"`
	IncludeSubtasks *bool             `json:"include_subtasks,omitempty"`
	CardProperties  *[]string         `json:"card_properties,omitempty"`
	CardUpdatedAt   *bool             `json:"card_updated_at,omitempty"`
	Pinned          *bool             `json:"pinned,omitempty"`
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
	IssueCount  *int64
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

// AllowedIssueViewFilters lists every key a saved view's filters object takes.
var AllowedIssueViewFilters = []string{
	"q", "project_id", "assignee", "priority", "label_id", "type_key", "created_window", "updated_window",
	"status_keys", "hidden_columns", "assignee_type", "agent_status", "read_state", "relation", "project_status",
	"due", "creator", "group_by", "swimlane_by", "sort_by", "sort_dir", "subscribed", "self_completed",
	"include_subtasks", "pinned", "card_updated_at", "card_properties", "priorities", "label_ids", "project_ids",
	"assignees", "creators", "property_values", "filter_rules",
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
					return IssueViewFilters{}, InvalidEnumError("filters.priority", *text, AllowedIssuePriorities...)
				}
				out.Priority = *text
			case "type_key":
				if *text != "" && !validIssueTypeKey(*text) {
					return invalid(fmt.Sprintf("invalid type_key %q; expected a lowercase key such as task, bug, or research (run \"baton issue-type list\")", sanitizeErrorValue(*text)))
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
		case "assignee_type", "agent_status", "read_state", "relation", "project_status", "due", "creator", "group_by", "swimlane_by", "sort_by", "sort_dir":
			var text *string
			if err := json.Unmarshal(value, &text); err != nil || text == nil {
				return invalid(key + " must be a string")
			}
			if *text == "" {
				continue
			}
			switch key {
			case "assignee_type":
				if !ValidAssigneeTypeFilter(*text) {
					return invalid("assignee_type must be member, agent, squad, or unassigned")
				}
				out.AssigneeType = *text
			case "agent_status":
				if !ValidAgentStatusFilter(*text) {
					return invalid("agent_status must be running, waiting, failed, or idle")
				}
				out.AgentStatus = *text
			case "read_state":
				if !ValidReadStateFilter(*text) {
					return invalid("read_state must be unread or read")
				}
				out.ReadState = *text
			case "relation":
				if !ValidRelationFilter(*text) {
					return invalid("relation must be blocking, blocked, has_subtasks, or duplicate")
				}
				out.Relation = *text
			case "project_status":
				if !ValidProjectStatus(*text) {
					return IssueViewFilters{}, InvalidEnumError("filters.project_status", *text, AllowedProjectStatuses...)
				}
				out.ProjectStatus = *text
			case "due":
				if !ValidDueFilter(*text) {
					return invalid("due must be overdue, today, week, or none")
				}
				out.Due = *text
			case "creator":
				kind, ref, ok := strings.Cut(*text, ":")
				id, valid := parseIssueViewID(ref)
				if !ok || !valid || !ValidActorType(kind) {
					return invalid("creator must be member:<id> or agent:<id>")
				}
				out.Creator = kind + ":" + id.String()
			case "group_by":
				switch *text {
				case "status", "assignee", "priority", "project", "none":
					out.GroupBy = *text
				default:
					return invalid("group_by must be status, assignee, priority, project, or none")
				}
			case "swimlane_by":
				switch *text {
				case "parent", "assignee", "priority", "project":
					out.SwimlaneBy = *text
				default:
					return invalid("swimlane_by must be parent, assignee, priority, or project")
				}
			case "sort_by":
				switch *text {
				case "position", "updated", "created", "priority", "number":
					out.SortBy = *text
				default:
					return invalid("sort_by must be position, updated, created, priority, or number")
				}
			case "sort_dir":
				if *text != "asc" && *text != "desc" {
					return invalid("sort_dir must be asc or desc")
				}
				out.SortDir = *text
			}
		case "subscribed", "self_completed", "include_subtasks", "pinned", "card_updated_at":
			var flag *bool
			if err := json.Unmarshal(value, &flag); err != nil || flag == nil {
				return invalid(key + " must be a boolean")
			}
			v := *flag
			switch key {
			case "subscribed":
				out.Subscribed = &v
			case "self_completed":
				out.SelfCompleted = &v
			case "include_subtasks":
				out.IncludeSubtasks = &v
			case "pinned":
				out.Pinned = &v
			case "card_updated_at":
				out.CardUpdatedAt = &v
			}
		case "card_properties":
			var props []*string
			if err := json.Unmarshal(value, &props); err != nil || props == nil {
				return invalid("card_properties must be an array of property names")
			}
			allowed := []string{"priority", "description", "assignee", "startDate", "dueDate", "project", "labels", "subtasks", "pr"}
			list := make([]string, 0, len(props))
			for _, item := range props {
				if item == nil {
					return invalid("card_properties must not contain null")
				}
				if !slices.Contains(allowed, *item) {
					return IssueViewFilters{}, InvalidEnumError("filters.card_properties", *item, allowed...)
				}
				if !slices.Contains(list, *item) {
					list = append(list, *item)
				}
			}
			out.CardProperties = &list
		case "priorities", "label_ids", "project_ids", "assignees", "creators":
			var items []*string
			if err := json.Unmarshal(value, &items); err != nil || items == nil {
				return invalid(key + " must be an array of strings")
			}
			if len(items) > maxIssueViewKeys {
				return invalid(fmt.Sprintf("%s can list at most %d items", key, maxIssueViewKeys))
			}
			list := make([]string, 0, len(items))
			for _, item := range items {
				if item == nil || *item == "" {
					return invalid(key + " contains an empty item")
				}
				switch key {
				case "priorities":
					if !ValidPriority(*item) {
						return IssueViewFilters{}, InvalidEnumError("filters.priorities", *item, AllowedIssuePriorities...)
					}
					list = append(list, *item)
				case "label_ids":
					id, ok := parseIssueViewID(*item)
					if !ok {
						return invalid("label_ids must contain UUIDs")
					}
					list = append(list, id.String())
				case "project_ids":
					if projectScoped {
						return invalid("a project view cannot filter by project")
					}
					if *item == "none" {
						list = append(list, "none")
					} else {
						id, ok := parseIssueViewID(*item)
						if !ok {
							return invalid("project_ids must contain UUIDs or none")
						}
						list = append(list, id.String())
					}
				case "assignees":
					if *item == "none" {
						list = append(list, "none")
					} else {
						kind, ref, ok := strings.Cut(*item, ":")
						id, valid := parseIssueViewID(ref)
						if !ok || !valid || !ValidAssigneeActorType(kind) {
							return invalid("assignees must contain member:<id>, agent:<id>, squad:<id>, or none")
						}
						list = append(list, kind+":"+id.String())
					}
				case "creators":
					kind, ref, ok := strings.Cut(*item, ":")
					id, valid := parseIssueViewID(ref)
					if !ok || !valid || !ValidActorType(kind) {
						return invalid("creators must contain member:<id> or agent:<id>")
					}
					list = append(list, kind+":"+id.String())
				}
			}
			slices.Sort(list)
			list = slices.Compact(list)
			switch key {
			case "priorities":
				out.Priorities = list
			case "label_ids":
				out.LabelIDs = list
			case "project_ids":
				out.ProjectIDs = list
			case "assignees":
				out.Assignees = list
			case "creators":
				out.Creators = list
			}
		case "property_values":
			normalized, err := normalizePropertyFilter(value)
			if err != nil {
				return invalid(err.Error())
			}
			out.PropertyValues = normalized
		case "filter_rules":
			var rules *IssueFilterRules
			if err := json.Unmarshal(value, &rules); err != nil {
				return invalid("filter_rules must be a JSON object")
			}
			if rules != nil {
				if err := ValidateIssueFilterRules(field, rules); err != nil {
					return IssueViewFilters{}, err
				}
				out.FilterRules = rules
			}
		default:
			return IssueViewFilters{}, InvalidNamedEnumError(field, "filter", key, AllowedIssueViewFilters...)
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
	return s.ListWithCounts(ctx, wsID, viewerID, projectID, false)
}

// ListWithCounts is like List and optionally computes per-view matching issue counts in a single snapshot.
func (s *IssueViewService) ListWithCounts(ctx context.Context, wsID, viewerID uuid.UUID, projectID *uuid.UUID, includeCounts bool) ([]IssueView, bool, error) {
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
	if err != nil || !includeCounts || len(views) == 0 {
		return views, truncated, err
	}
	now := time.Now()
	if s.now != nil {
		now = s.now()
	}
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		ws, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		for i := range views {
			in := issueListInputFromView(views[i])
			n, err := countIssuesWithTx(ctx, q, wsID, ws.IssuePrefix, now, in)
			if err != nil {
				return fmt.Errorf("count issues for view %s: %w", views[i].ID, err)
			}
			count := n
			views[i].IssueCount = &count
		}
		return nil
	})
	return views, truncated, err
}

func issueListInputFromView(view IssueView) IssueListInput {
	f := view.Filters
	in := IssueListInput{
		PropertyValues:     f.PropertyValues,
		Query:              f.Query,
		StatusKeys:         f.StatusKeys,
		Priority:           f.Priority,
		Priorities:         f.Priorities,
		TypeKey:            f.TypeKey,
		CreatedWindow:      f.CreatedWindow,
		UpdatedWindow:      f.UpdatedWindow,
		AssigneeTypeFilter: f.AssigneeType,
		AgentStatus:        f.AgentStatus,
		ReadState:          f.ReadState,
		Relation:           f.Relation,
		Due:                f.Due,
		FilterRules:        f.FilterRules,
	}
	if f.Subscribed != nil {
		if *f.Subscribed {
			in.Subscribed = "true"
		} else {
			in.Subscribed = "false"
		}
	}
	if f.SelfCompleted != nil {
		if *f.SelfCompleted {
			in.SelfCompleted = "true"
		} else {
			in.SelfCompleted = "false"
		}
	}
	if f.IncludeSubtasks != nil && !*f.IncludeSubtasks {
		in.ExcludeSubtasks = true
	}
	if f.ProjectStatus != "" {
		in.ProjectStatuses = []string{f.ProjectStatus}
	}
	if view.ProjectID.Valid {
		in.ProjectID = view.ProjectID
	} else {
		if f.ProjectID == "none" {
			in.WithoutProject = true
		} else if id, ok := parseIssueViewID(f.ProjectID); ok {
			in.ProjectIDs = append(in.ProjectIDs, id)
		}
		for _, item := range f.ProjectIDs {
			if item == "none" {
				in.WithoutProject = true
			} else if id, ok := parseIssueViewID(item); ok && !slices.Contains(in.ProjectIDs, id) {
				in.ProjectIDs = append(in.ProjectIDs, id)
			}
		}
	}
	if f.Assignee == "none" {
		in.WithoutAssignee = true
	} else if f.Assignee != "" {
		in.AssigneeRefs = append(in.AssigneeRefs, f.Assignee)
	}
	for _, item := range f.Assignees {
		if item == "none" {
			in.WithoutAssignee = true
		} else if item != "" && !slices.Contains(in.AssigneeRefs, item) {
			in.AssigneeRefs = append(in.AssigneeRefs, item)
		}
	}
	if f.Creator != "" {
		in.CreatorRefs = append(in.CreatorRefs, f.Creator)
	}
	for _, item := range f.Creators {
		if item != "" && !slices.Contains(in.CreatorRefs, item) {
			in.CreatorRefs = append(in.CreatorRefs, item)
		}
	}
	if id, ok := parseIssueViewID(f.LabelID); ok {
		in.LabelIDs = append(in.LabelIDs, id)
	}
	for _, item := range f.LabelIDs {
		if id, ok := parseIssueViewID(item); ok && !slices.Contains(in.LabelIDs, id) {
			in.LabelIDs = append(in.LabelIDs, id)
		}
	}
	return in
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
		if err := lockActiveMember(ctx, q, wsID, userID); err != nil {
			return err
		}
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
	if layout != "board" && layout != "swimlane" && layout != "list" && layout != "table" && layout != "gantt" {
		return ErrValidation{Field: "layout", Message: "layout must be board, swimlane, list, table, or gantt"}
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
