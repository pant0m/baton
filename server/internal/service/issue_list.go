package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

const maxIssueFilterRules = 20

type IssueFilterRule struct {
	Field string `json:"field"`
	Op    string `json:"op"`
	Value string `json:"value"`
}

type IssueFilterRules struct {
	Op         string            `json:"op"`
	Conditions []IssueFilterRule `json:"conditions"`
}

type IssueListInput struct {
	PropertyValues                       json.RawMessage
	ProjectID, AssigneeID, ParentID      pgtype.UUID
	ProjectIDs                           []uuid.UUID
	AssigneeType                         string
	AssigneeRefs                         []string
	AssigneeTypeFilter                   string
	CreatorID, LabelID                   pgtype.UUID
	CreatorType                          string
	CreatorRefs                          []string
	LabelIDs                             []uuid.UUID
	WithoutProject, WithoutAssignee      bool
	StatusKeys                           []string
	Priority, Query, Sort, Order, Cursor string
	Priorities                           []string
	TypeKey                              string
	CreatedWindow, UpdatedWindow         string
	CreatedAfter, UpdatedAfter           pgtype.Timestamptz
	AgentStatus                          string
	ReadState                            string
	Subscribed                           string
	SelfCompleted                        string
	Relation                             string
	ProjectStatuses                      []string
	Due                                  string
	ExcludeSubtasks                      bool
	FilterRules                          *IssueFilterRules
	Limit                                int32
}

type issueCursor struct {
	Version   int       `json:"v"`
	Workspace uuid.UUID `json:"workspace_id"`
	Sort      string    `json:"sort"`
	Direction int32     `json:"direction"`
	Primary   float64   `json:"primary"`
	Value     int64     `json:"value"`
	Position  float64   `json:"position"`
	ID        uuid.UUID `json:"id"`
}

func ValidProjectStatus(status string) bool {
	switch status {
	case "planned", "in_progress", "paused", "completed", "cancelled":
		return true
	default:
		return false
	}
}

func ValidAssigneeTypeFilter(value string) bool {
	switch value {
	case ActorMember, ActorAgent, ActorSquad, "unassigned":
		return true
	default:
		return false
	}
}

func ValidAgentStatusFilter(value string) bool {
	switch value {
	case "running", "waiting", "failed", "idle":
		return true
	default:
		return false
	}
}

func ValidReadStateFilter(value string) bool {
	return value == "unread" || value == "read"
}

func ValidRelationFilter(value string) bool {
	switch value {
	case "blocking", "blocked", "has_subtasks", "duplicate":
		return true
	default:
		return false
	}
}

func ValidDueFilter(value string) bool {
	switch value {
	case "overdue", "today", "week", "none":
		return true
	default:
		return false
	}
}

func ValidateIssueFilterRules(field string, rules *IssueFilterRules) error {
	if rules == nil {
		return nil
	}
	if rules.Op != "and" && rules.Op != "or" {
		return ErrValidation{Field: field, Message: "filter_rules.op must be and or or"}
	}
	if len(rules.Conditions) > maxIssueFilterRules {
		return ErrValidation{Field: field, Message: fmt.Sprintf("filter_rules can have at most %d conditions", maxIssueFilterRules)}
	}
	for _, cond := range rules.Conditions {
		if cond.Op != "is" && cond.Op != "is_not" {
			return ErrValidation{Field: field, Message: "condition op must be is or is_not"}
		}
		if !utf8.ValidString(cond.Value) || strings.ContainsRune(cond.Value, 0) {
			return ErrValidation{Field: field, Message: "condition value must be valid text"}
		}
		switch cond.Field {
		case "status_key":
			if cond.Value == "" || len(cond.Value) > maxStatusKeyLength || !issueViewStatusKeyPattern.MatchString(cond.Value) {
				return ErrValidation{Field: field, Message: "invalid status_key in filter_rules"}
			}
		case "priority":
			if !ValidPriority(cond.Value) {
				return ErrValidation{Field: field, Message: "invalid priority in filter_rules"}
			}
		case "type_key":
			if !validIssueTypeKey(cond.Value) {
				return ErrValidation{Field: field, Message: "invalid type_key in filter_rules"}
			}
		case "project_id":
			if cond.Value != "none" {
				if _, ok := parseIssueViewID(cond.Value); !ok {
					return ErrValidation{Field: field, Message: "invalid project_id in filter_rules"}
				}
			}
		case "project_status":
			if !ValidProjectStatus(cond.Value) {
				return ErrValidation{Field: field, Message: "invalid project_status in filter_rules"}
			}
		case "assignee":
			if cond.Value != "none" {
				kind, ref, ok := strings.Cut(cond.Value, ":")
				if !ok || !ValidAssigneeActorType(kind) {
					return ErrValidation{Field: field, Message: "invalid assignee in filter_rules"}
				}
				if _, valid := parseIssueViewID(ref); !valid {
					return ErrValidation{Field: field, Message: "invalid assignee in filter_rules"}
				}
			}
		case "assignee_type":
			if !ValidAssigneeTypeFilter(cond.Value) {
				return ErrValidation{Field: field, Message: "invalid assignee_type in filter_rules"}
			}
		case "creator":
			kind, ref, ok := strings.Cut(cond.Value, ":")
			if !ok || !ValidActorType(kind) {
				return ErrValidation{Field: field, Message: "invalid creator in filter_rules"}
			}
			if _, valid := parseIssueViewID(ref); !valid {
				return ErrValidation{Field: field, Message: "invalid creator in filter_rules"}
			}
		case "label_id":
			if _, ok := parseIssueViewID(cond.Value); !ok {
				return ErrValidation{Field: field, Message: "invalid label_id in filter_rules"}
			}
		case "agent_status":
			if !ValidAgentStatusFilter(cond.Value) {
				return ErrValidation{Field: field, Message: "invalid agent_status in filter_rules"}
			}
		case "read_state":
			if !ValidReadStateFilter(cond.Value) {
				return ErrValidation{Field: field, Message: "invalid read_state in filter_rules"}
			}
		case "subscribed":
			if cond.Value != "true" && cond.Value != "false" {
				return ErrValidation{Field: field, Message: "invalid subscribed in filter_rules"}
			}
		case "self_completed":
			if cond.Value != "true" && cond.Value != "false" {
				return ErrValidation{Field: field, Message: "invalid self_completed in filter_rules"}
			}
		case "relation":
			if !ValidRelationFilter(cond.Value) {
				return ErrValidation{Field: field, Message: "invalid relation in filter_rules"}
			}
		case "due":
			if !ValidDueFilter(cond.Value) {
				return ErrValidation{Field: field, Message: "invalid due in filter_rules"}
			}
		case "q":
			if utf8.RuneCountInString(cond.Value) > maxIssueViewQueryRunes {
				return ErrValidation{Field: field, Message: "q condition is too long"}
			}
		default:
			return ErrValidation{Field: field, Message: "unknown field in filter_rules"}
		}
	}
	return nil
}

type issueFilterParams struct {
	propertyValues     []byte
	filterViewer       bool
	viewerUserID       uuid.UUID
	currentUserID      pgtype.UUID
	projectIDs         []uuid.UUID
	withoutProject     bool
	statusKeys         []string
	assigneeRefs       []string
	withoutAssignee    bool
	assigneeTypeFilter string
	priorities         []string
	typeKey            string
	parentID           pgtype.UUID
	excludeSubtasks    bool
	pattern            string
	creatorRefs        []string
	labelIDs           []uuid.UUID
	createdAfter       pgtype.Timestamptz
	updatedAfter       pgtype.Timestamptz
	agentStatus        string
	readState           string
	subscribedFilter    string
	selfCompletedFilter string
	relation            string
	projectStatuses    []string
	dueFilter          string
	todayDate          pgtype.Date
	weekEndDate        pgtype.Date
	filterRulesOp      string
	filterRules        []byte
}

func buildIssueFilterParams(ctx context.Context, now time.Time, in IssueListInput) (issueFilterParams, error) {
	priorities := slices.Clone(in.Priorities)
	if in.Priority != "" && !slices.Contains(priorities, in.Priority) {
		priorities = append(priorities, in.Priority)
	}
	for _, p := range priorities {
		if !ValidPriority(p) {
			return issueFilterParams{}, ErrValidation{Field: "priority", Message: "invalid issue priority"}
		}
	}
	if in.TypeKey != "" && !validIssueTypeKey(in.TypeKey) {
		return issueFilterParams{}, ErrValidation{Field: "type_key", Message: "invalid issue type key"}
	}
	if in.AssigneeTypeFilter != "" && !ValidAssigneeTypeFilter(in.AssigneeTypeFilter) {
		return issueFilterParams{}, ErrValidation{Field: "assignee_type", Message: "assignee_type must be member, agent, squad, or unassigned"}
	}
	if in.AgentStatus != "" && !ValidAgentStatusFilter(in.AgentStatus) {
		return issueFilterParams{}, ErrValidation{Field: "agent_status", Message: "agent_status must be running, waiting, failed, or idle"}
	}
	if in.ReadState != "" && !ValidReadStateFilter(in.ReadState) {
		return issueFilterParams{}, ErrValidation{Field: "read_state", Message: "read_state must be unread or read"}
	}
	if in.Subscribed != "" && in.Subscribed != "true" && in.Subscribed != "false" {
		return issueFilterParams{}, ErrValidation{Field: "subscribed", Message: "subscribed must be true or false"}
	}
	if in.SelfCompleted != "" && in.SelfCompleted != "true" && in.SelfCompleted != "false" {
		return issueFilterParams{}, ErrValidation{Field: "self_completed", Message: "self_completed must be true or false"}
	}
	if in.Relation != "" && !ValidRelationFilter(in.Relation) {
		return issueFilterParams{}, ErrValidation{Field: "relation", Message: "relation must be blocking, blocked, has_subtasks, or duplicate"}
	}
	for _, ps := range in.ProjectStatuses {
		if !ValidProjectStatus(ps) {
			return issueFilterParams{}, ErrValidation{Field: "project_status", Message: "invalid project status"}
		}
	}
	if in.Due != "" && !ValidDueFilter(in.Due) {
		return issueFilterParams{}, ErrValidation{Field: "due", Message: "due must be overdue, today, week, or none"}
	}
	if err := ValidateIssueFilterRules("filter_rules", in.FilterRules); err != nil {
		return issueFilterParams{}, err
	}
	createdAfter, err := resolveIssueTimeCutoff(now, "created_window", in.CreatedWindow, in.CreatedAfter)
	if err != nil {
		return issueFilterParams{}, err
	}
	updatedAfter, err := resolveIssueTimeCutoff(now, "updated_window", in.UpdatedWindow, in.UpdatedAfter)
	if err != nil {
		return issueFilterParams{}, err
	}
	if !utf8.ValidString(in.Query) || strings.ContainsRune(in.Query, 0) {
		return issueFilterParams{}, ErrValidation{Field: "q", Message: "query must be valid text without null characters"}
	}

	projectIDs := slices.Clone(in.ProjectIDs)
	if in.ProjectID.Valid && !slices.Contains(projectIDs, in.ProjectID.Bytes) {
		projectIDs = append(projectIDs, in.ProjectID.Bytes)
	}
	labelIDs := slices.Clone(in.LabelIDs)
	if in.LabelID.Valid && !slices.Contains(labelIDs, in.LabelID.Bytes) {
		labelIDs = append(labelIDs, in.LabelID.Bytes)
	}
	assigneeRefs := slices.Clone(in.AssigneeRefs)
	if in.AssigneeID.Valid {
		if !ValidAssigneeActorType(in.AssigneeType) {
			return issueFilterParams{}, ErrValidation{Field: "assignee", Message: "expected member:<id>, agent:<id>, squad:<id>, or none"}
		}
		ref := in.AssigneeType + ":" + uuid.UUID(in.AssigneeID.Bytes).String()
		if !slices.Contains(assigneeRefs, ref) {
			assigneeRefs = append(assigneeRefs, ref)
		}
	}
	creatorRefs := slices.Clone(in.CreatorRefs)
	if in.CreatorID.Valid {
		if !ValidActorType(in.CreatorType) {
			return issueFilterParams{}, ErrValidation{Field: "creator", Message: "creator type must be member or agent"}
		}
		ref := in.CreatorType + ":" + uuid.UUID(in.CreatorID.Bytes).String()
		if !slices.Contains(creatorRefs, ref) {
			creatorRefs = append(creatorRefs, ref)
		}
	}

	filterViewer, viewerUserID := viewerProjectFilter(ctx)
	var currentUserID pgtype.UUID
	if actor, err := ActorFromContext(ctx); err == nil && actor.Type == ActorMember && actor.ID != uuid.Nil {
		currentUserID = pgconv.UUID(actor.ID)
	}

	var pattern string
	if in.Query != "" {
		escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(in.Query)
		pattern = "%" + escaped + "%"
	}

	todayUTC := time.Date(now.UTC().Year(), now.UTC().Month(), now.UTC().Day(), 0, 0, 0, 0, time.UTC)
	weekEndUTC := todayUTC.AddDate(0, 0, 7)

	filterRulesOp := ""
	filterRulesJSON := []byte("[]")
	if in.FilterRules != nil && len(in.FilterRules.Conditions) > 0 {
		filterRulesOp = in.FilterRules.Op
		raw, err := json.Marshal(in.FilterRules.Conditions)
		if err != nil {
			return issueFilterParams{}, fmt.Errorf("encode filter rules: %w", err)
		}
		filterRulesJSON = raw
	}

	properties, err := normalizePropertyFilter(in.PropertyValues)
	if err != nil {
		return issueFilterParams{}, err
	}
	return issueFilterParams{
		propertyValues:     properties,
		filterViewer:       filterViewer,
		viewerUserID:       viewerUserID,
		currentUserID:      currentUserID,
		projectIDs:         projectIDs,
		withoutProject:     in.WithoutProject,
		statusKeys:         in.StatusKeys,
		assigneeRefs:       assigneeRefs,
		withoutAssignee:    in.WithoutAssignee,
		assigneeTypeFilter: in.AssigneeTypeFilter,
		priorities:         priorities,
		typeKey:            in.TypeKey,
		parentID:           in.ParentID,
		excludeSubtasks:    in.ExcludeSubtasks,
		pattern:            pattern,
		creatorRefs:        creatorRefs,
		labelIDs:           labelIDs,
		createdAfter:       createdAfter,
		updatedAfter:       updatedAfter,
		agentStatus:        in.AgentStatus,
		readState:           in.ReadState,
		subscribedFilter:    in.Subscribed,
		selfCompletedFilter: in.SelfCompleted,
		relation:            in.Relation,
		projectStatuses:    in.ProjectStatuses,
		dueFilter:          in.Due,
		todayDate:          pgtype.Date{Time: todayUTC, Valid: true},
		weekEndDate:        pgtype.Date{Time: weekEndUTC, Valid: true},
		filterRulesOp:      filterRulesOp,
		filterRules:        filterRulesJSON,
	}, nil
}

func (s *IssueService) List(ctx context.Context, wsID uuid.UUID, in IssueListInput) ([]Issue, *string, error) {
	sortKey, direction, err := issueListOrder(in.Sort, in.Order)
	if err != nil {
		return nil, nil, err
	}
	if in.Limit == 0 {
		in.Limit = 50
	}
	if in.Limit < 1 || in.Limit > 200 {
		return nil, nil, ErrValidation{Field: "limit", Message: "limit must be 1 to 200"}
	}
	now := time.Now()
	if s.now != nil {
		now = s.now()
	}
	fp, err := buildIssueFilterParams(ctx, now, in)
	if err != nil {
		return nil, nil, err
	}
	params := db.ListIssuesParams{
		WorkspaceID:        wsID,
		PropertyValues:     fp.propertyValues,
		FilterViewer:       fp.filterViewer,
		ViewerUserID:       fp.viewerUserID,
		CurrentUserID:      fp.currentUserID,
		ProjectIds:         fp.projectIDs,
		WithoutProject:     fp.withoutProject,
		StatusKeys:         fp.statusKeys,
		AssigneeRefs:       fp.assigneeRefs,
		WithoutAssignee:    fp.withoutAssignee,
		AssigneeTypeFilter: fp.assigneeTypeFilter,
		Priorities:         fp.priorities,
		TypeKey:            fp.typeKey,
		ParentID:           fp.parentID,
		ExcludeSubtasks:    fp.excludeSubtasks,
		Pattern:            fp.pattern,
		CreatorRefs:        fp.creatorRefs,
		LabelIds:           fp.labelIDs,
		CreatedAfter:       fp.createdAfter,
		UpdatedAfter:       fp.updatedAfter,
		AgentStatus:        fp.agentStatus,
		ReadState:           fp.readState,
		SubscribedFilter:    fp.subscribedFilter,
		SelfCompletedFilter: fp.selfCompletedFilter,
		Relation:            fp.relation,
		ProjectStatuses:    fp.projectStatuses,
		DueFilter:          fp.dueFilter,
		TodayDate:          fp.todayDate,
		WeekEndDate:        fp.weekEndDate,
		FilterRulesOp:      fp.filterRulesOp,
		FilterRules:        fp.filterRules,
		SortKey:            sortKey,
		Direction:          direction,
		PageSize:           in.Limit + 1,
	}
	if in.Cursor != "" {
		var cursor issueCursor
		raw, err := base64.RawURLEncoding.DecodeString(in.Cursor)
		if err != nil || json.Unmarshal(raw, &cursor) != nil || cursor.Version != 1 || cursor.Workspace != wsID ||
			cursor.Sort != sortKey || cursor.Direction != direction || cursor.ID == uuid.Nil {
			return nil, nil, ErrValidation{Field: "cursor", Message: "invalid issue cursor for this workspace and sort"}
		}
		params.HasCursor, params.AfterID = true, cursor.ID
		params.AfterPrimary, params.AfterValue, params.AfterPosition = cursor.Primary, cursor.Value, cursor.Position
	}
	var rows []db.ListIssuesRow
	var out []Issue
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		workspace, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		params.ExactNumber, _ = parseIssueIdentifier(workspace.IssuePrefix, strings.TrimSpace(in.Query))
		if len(in.StatusKeys) > 0 {
			statuses, err := q.ListIssueStatuses(ctx, wsID)
			if err != nil {
				return fmt.Errorf("list active issue statuses: %w", err)
			}
			for _, key := range in.StatusKeys {
				if !slices.ContainsFunc(statuses, func(status db.IssueStatus) bool { return status.Key == key }) {
					return ErrValidation{Field: "status_key", Message: "status must be active in this workspace"}
				}
			}
		}
		rows, err = q.ListIssues(ctx, params)
		if err != nil {
			return fmt.Errorf("list issues: %w", err)
		}
		page := rows[:min(len(rows), int(in.Limit))]
		out = make([]Issue, 0, len(page))
		for _, row := range page {
			out = append(out, issueDetails(workspace.IssuePrefix, row.Issue, row.SubIssueCount, row.SubIssueDoneCount))
		}
		if err := attachIssueDependencyCounts(ctx, q, wsID, out); err != nil {
			return err
		}
		if err := attachIssueLabels(ctx, q, wsID, out); err != nil {
			return err
		}
		if err := attachIssueTriageMeta(ctx, q, wsID, workspace.IssuePrefix, out); err != nil {
			return err
		}
		return attachIssueCardMeta(ctx, q, wsID, out)
	})
	if err != nil {
		return nil, nil, err
	}
	var next *string
	if len(rows) > int(in.Limit) {
		rows = rows[:in.Limit]
		last := rows[len(rows)-1]
		raw, err := json.Marshal(issueCursor{
			Version: 1, Workspace: wsID, Sort: sortKey, Direction: direction, ID: last.Issue.ID,
			Primary: last.SortPrimary, Value: last.SortValue, Position: last.SortPosition,
		})
		if err != nil {
			return nil, nil, fmt.Errorf("encode issue cursor: %w", err)
		}
		next = new(base64.RawURLEncoding.EncodeToString(raw))
	}
	return out, next, nil
}

func attachIssueCardMeta(ctx context.Context, q *db.Queries, wsID uuid.UUID, issues []Issue) error {
	if len(issues) == 0 {
		return nil
	}
	issueIDs := make([]uuid.UUID, 0, len(issues))
	for i := range issues {
		issueIDs = append(issueIDs, issues[i].ID)
	}
	activeRuns, err := q.ListActiveIssueRuns(ctx, db.ListActiveIssueRunsParams{
		WorkspaceID: wsID,
		IssueIds:    issueIDs,
	})
	if err != nil {
		return fmt.Errorf("list active issue runs: %w", err)
	}
	runByIssue := make(map[uuid.UUID]db.ListActiveIssueRunsRow, len(activeRuns))
	for _, r := range activeRuns {
		if r.IssueID.Valid {
			runByIssue[r.IssueID.Bytes] = r
		}
	}
	prRows, err := q.ListIssuePullRequestSummaries(ctx, db.ListIssuePullRequestSummariesParams{
		WorkspaceID: wsID,
		IssueIds:    issueIDs,
	})
	if err != nil {
		return fmt.Errorf("list issue pull request summaries: %w", err)
	}
	prByIssue := make(map[uuid.UUID]db.ListIssuePullRequestSummariesRow, len(prRows))
	for _, r := range prRows {
		prByIssue[r.IssueID] = r
	}
	for i := range issues {
		if r, ok := runByIssue[issues[i].ID]; ok {
			issues[i].ActiveRunStatus = r.Status
			issues[i].ActiveAgentName = r.AgentName
		}
		if pr, ok := prByIssue[issues[i].ID]; ok && pr.PrCount > 0 {
			issues[i].PRCount = pr.PrCount
			issues[i].PRState = pr.PrState
		}
	}
	return nil
}

func aggregateIssuesWithTx(ctx context.Context, q *db.Queries, wsID uuid.UUID, prefix string, now time.Time, in IssueListInput, group string) (IssueAggregate, error) {
	fp, err := buildIssueFilterParams(ctx, now, in)
	if err != nil {
		return IssueAggregate{}, err
	}
	exactNumber, _ := parseIssueIdentifier(prefix, strings.TrimSpace(in.Query))
	propertyID := ""
	if id, ok := strings.CutPrefix(group, "property:"); ok {
		group = "property"
		propertyID = strings.ToLower(id)
	}
	rows, err := q.AggregateIssues(ctx, db.AggregateIssuesParams{
		GroupBy: group, PropertyID: propertyID,
		WorkspaceID:        wsID,
		PropertyValues:     fp.propertyValues,
		FilterViewer:       fp.filterViewer,
		ViewerUserID:       fp.viewerUserID,
		CurrentUserID:      fp.currentUserID,
		ProjectIds:         fp.projectIDs,
		WithoutProject:     fp.withoutProject,
		StatusKeys:         fp.statusKeys,
		AssigneeRefs:       fp.assigneeRefs,
		WithoutAssignee:    fp.withoutAssignee,
		AssigneeTypeFilter: fp.assigneeTypeFilter,
		Priorities:         fp.priorities,
		TypeKey:            fp.typeKey,
		ParentID:           fp.parentID,
		ExcludeSubtasks:    fp.excludeSubtasks,
		ExactNumber:        exactNumber,
		Pattern:            fp.pattern,
		CreatorRefs:        fp.creatorRefs,
		LabelIds:           fp.labelIDs,
		CreatedAfter:       fp.createdAfter,
		UpdatedAfter:       fp.updatedAfter,
		AgentStatus:        fp.agentStatus,
		ReadState:           fp.readState,
		SubscribedFilter:    fp.subscribedFilter,
		SelfCompletedFilter: fp.selfCompletedFilter,
		Relation:            fp.relation,
		ProjectStatuses:    fp.projectStatuses,
		DueFilter:          fp.dueFilter,
		TodayDate:          fp.todayDate,
		WeekEndDate:        fp.weekEndDate,
		FilterRulesOp:      fp.filterRulesOp,
		FilterRules:        fp.filterRules,
	})
	if err != nil {
		return IssueAggregate{}, fmt.Errorf("aggregate issues: %w", err)
	}
	out := IssueAggregate{Groups: []IssueGroupCount{}}
	for _, row := range rows {
		if row.IsTotal {
			out.Total = row.Count
		} else {
			out.Groups = append(out.Groups, IssueGroupCount{Key: row.Key, Count: row.Count})
		}
	}
	return out, nil
}

func countIssuesWithTx(ctx context.Context, q *db.Queries, wsID uuid.UUID, prefix string, now time.Time, in IssueListInput) (int64, error) {
	result, err := aggregateIssuesWithTx(ctx, q, wsID, prefix, now, in, "")
	return result.Total, err
}

func issueListOrder(sortKey, order string) (string, int32, error) {
	if sortKey == "" {
		sortKey = "position"
	}
	if order != "" && order != "asc" && order != "desc" {
		return "", 0, ErrValidation{Field: "order", Message: "order must be asc or desc"}
	}
	switch sortKey {
	case "position":
		if order != "" {
			return "", 0, ErrValidation{Field: "order", Message: "position has a fixed sort order"}
		}
	case "updated", "created":
		if order == "" {
			order = "desc"
		}
	case "number", "priority":
	default:
		return "", 0, ErrValidation{Field: "sort", Message: "invalid issue sort"}
	}
	if order == "desc" {
		return sortKey, -1, nil
	}
	return sortKey, 1, nil
}

func resolveIssueTimeCutoff(now time.Time, field, window string, explicit pgtype.Timestamptz) (pgtype.Timestamptz, error) {
	cutoff := explicit
	if window != "" {
		d, ok := IssueTimeWindowDuration(window)
		if !ok {
			return pgtype.Timestamptz{}, ErrValidation{Field: field, Message: issueTimeWindowValidationMessage}
		}
		windowCutoff := now.Add(-d)
		if !cutoff.Valid || windowCutoff.After(cutoff.Time) {
			cutoff = pgconv.Timestamptz(windowCutoff)
		}
	}
	return cutoff, nil
}
