package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

type issueResponse struct {
	ID                    uuid.UUID              `json:"id"`
	Number                int32                  `json:"number"`
	Identifier            string                 `json:"identifier"`
	Title                 string                 `json:"title"`
	Description           string                 `json:"description"`
	StatusKey             string                 `json:"status_key"`
	Priority              string                 `json:"priority"`
	Assignee              *projectPerson         `json:"assignee"`
	Creator               projectPerson          `json:"creator"`
	ProjectID             *uuid.UUID             `json:"project_id"`
	ParentID              *uuid.UUID             `json:"parent_id"`
	StartDate             *string                `json:"start_date"`
	DueDate               *string                `json:"due_date"`
	DuplicateOfID         *uuid.UUID             `json:"duplicate_of_id"`
	DuplicateOfIdentifier *string                `json:"duplicate_of_identifier"`
	Unread                bool                   `json:"unread"`
	Subscribed            bool                   `json:"subscribed"`
	SubscriberIDs         []uuid.UUID            `json:"subscriber_ids"`
	SubscribedByAgent     bool                   `json:"subscribed_by_agent,omitempty"`
	OnBehalfOfUserID      *uuid.UUID             `json:"on_behalf_of_user_id,omitempty"`
	Position              float64                `json:"position"`
	Revision              int32                  `json:"revision"`
	TitleRevision         int32                  `json:"title_revision"`
	DescriptionRevision   int32                  `json:"description_revision"`
	CreatedAt             time.Time              `json:"created_at"`
	UpdatedAt             time.Time              `json:"updated_at"`
	SubIssueCount         int64                  `json:"sub_issue_count"`
	SubIssueDoneCount     int64                  `json:"sub_issue_done_count"`
	WaitingCount          int64                  `json:"waiting_count"`
	StartDeferred         bool                   `json:"start_deferred,omitempty"`
	SelfCompleted         bool                   `json:"self_completed,omitempty"`
	HasCancelledBlocker   bool                   `json:"has_cancelled_blocker"`
	HasPendingWakeup      bool                   `json:"has_pending_wakeup,omitempty"`
	Labels                []labelSummaryResponse `json:"labels"`
	IssueTypeKey          string                 `json:"issue_type_key,omitempty"`
	CustomFields          map[string]string      `json:"custom_fields,omitempty"`
	PropertyValues        map[string]any         `json:"property_values"`
	OwnerID               *uuid.UUID             `json:"owner_id,omitempty"`
	ActiveRunStatus       string                 `json:"active_run_status,omitempty"`
	ActiveAgentName       string                 `json:"active_agent_name,omitempty"`
	PRCount               int64                  `json:"pr_count,omitempty"`
	PRState               string                 `json:"pr_state,omitempty"`
}

type issueDetailResponse struct {
	issueResponse
	AcceptanceCriteria string                          `json:"acceptance_criteria,omitempty"`
	WaitReason         string                          `json:"wait_reason,omitempty"`
	Attachments        []attachmentResponse            `json:"attachments"`
	Reactions          []service.IssueReactionSummary  `json:"reactions"`
	Duplicates         []service.IssueDuplicateSummary `json:"duplicates"`
	DoneChecks         []service.IssueDoneCheckStatus  `json:"done_checks"`
	CompletionReview   *service.CompletionReviewOutcome `json:"completion_review,omitempty"`
}

func toIssueDetailResponse(row service.Issue) issueDetailResponse {
	reactions := row.Reactions
	if reactions == nil {
		reactions = []service.IssueReactionSummary{}
	}
	duplicates := row.Duplicates
	if duplicates == nil {
		duplicates = []service.IssueDuplicateSummary{}
	}
	out := issueDetailResponse{
		issueResponse:      toIssueResponse(row),
		AcceptanceCriteria: row.AcceptanceCriteria,
		Attachments:        toAttachmentResponses(row.Attachments),
		Reactions:          reactions,
		Duplicates:         duplicates,
		DoneChecks:         row.DoneCheckStatuses,
		CompletionReview:   row.CompletionReview,
	}
	if out.DoneChecks == nil {
		out.DoneChecks = service.IssueDoneCheckDefinitions(row.Issue)
	}
	if row.DependencyStartHeld {
		out.WaitReason = "prerequisites"
	}
	return out
}

func toIssueResponse(row service.Issue) issueResponse {
	subscriberIDs := row.SubscriberIDs
	if subscriberIDs == nil {
		subscriberIDs = []uuid.UUID{}
	}
	dupID := row.DuplicateOfID
	if dupID == nil {
		dupID = pgconv.PtrUUID(row.Issue.DuplicateOfID)
	}
	out := issueResponse{
		ID: row.ID, Number: row.Number, Identifier: row.Identifier, Title: row.Title, Description: service.NeutralDocMentions(row.Description),
		StatusKey: row.StatusKey, Priority: row.Priority, Creator: projectPerson{Type: row.CreatorType, ID: row.CreatorID},
		ProjectID: pgconv.PtrUUID(row.ProjectID), ParentID: pgconv.PtrUUID(row.ParentID),
		StartDate: projectDateString(row.StartDate), DueDate: projectDateString(row.DueDate),
		DuplicateOfID: dupID, DuplicateOfIdentifier: row.DuplicateOfIdentifier,
		Unread: row.Unread, Subscribed: row.Subscribed, SubscriberIDs: subscriberIDs,
		SubscribedByAgent: row.SubscribedByAgent, OnBehalfOfUserID: pgconv.PtrUUID(row.OnBehalfOfUserID),
		Position: row.Position, Revision: row.Revision, TitleRevision: row.TitleRevision, DescriptionRevision: row.DescriptionRevision,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
		SubIssueCount: row.SubIssueCount, SubIssueDoneCount: row.SubIssueDoneCount,
		WaitingCount: row.WaitingCount, HasCancelledBlocker: row.HasCancelledBlocker, HasPendingWakeup: row.HasPendingWakeup, StartDeferred: row.StartDeferred, SelfCompleted: row.SelfCompleted,
		Labels: toLabelSummaryResponses(row.Labels), PropertyValues: propertyValuesResponse(row.PropertyValues),
	}
	if row.IssueTypeKey != "" && row.IssueTypeKey != service.DefaultIssueTypeKey {
		out.IssueTypeKey = row.IssueTypeKey
	}
	if len(row.CustomFields) != 0 {
		_ = json.Unmarshal(row.CustomFields, &out.CustomFields)
	}
	out.OwnerID = pgconv.PtrUUID(row.OwnerID)
	out.ActiveRunStatus = row.ActiveRunStatus
	out.ActiveAgentName = row.ActiveAgentName
	out.PRCount = row.PRCount
	out.PRState = row.PRState
	if row.AssigneeType.Valid && row.AssigneeID.Valid {
		out.Assignee = &projectPerson{Type: row.AssigneeType.String, ID: row.AssigneeID.Bytes}
	}
	return out
}

// issueInputFields lists every field readIssueInput knows: the fields it
// decodes plus position, which it knows and refuses (moves set it). Keep it in
// step with the switch below: CLI-facing routes drop fields outside this list.
var issueInputFields = []string{
	"depends_on", "title", "description", "acceptance_criteria", "review_summary", "review_comment_id",
	"description_attachment_ids", "attachment_ids", "label_ids", "status_key", "priority", "revision", "title_revision", "description_revision", "project_id",
	"parent_id", "start_date", "due_date", "assignee", "position", "issue_type_key", "custom_fields", "owner_id", "defer_start",
	"done_checks",
}

func (h *Handler) readIssueInput(w http.ResponseWriter, r *http.Request) (service.IssueInput, bool) {
	var fields map[string]json.RawMessage
	if !h.decodeJSONLimit(w, r, &fields, 2<<20, func(err error) {
		writeJSONDecodeError(w, err, "", "expected a JSON object with issue fields")
	}) {
		return service.IssueInput{}, false
	}
	if fields == nil {
		writeValidationError(w, "", "expected a JSON object with issue fields")
		return service.IssueInput{}, false
	}
	allowedRunFields := []string{"title", "description", "description_attachment_ids", "priority", "status_key", "parent_id", "issue_type_key", "custom_fields"}
	principal, run := middleware.RunPrincipalFrom(r.Context())
	if !principal.IssueCreation {
		dropUnknownJSONFields(r, fields, issueInputFields...)
	}
	if r.Method == http.MethodPost && principal.IssueCreation {
		allowedRunFields = []string{"title", "description", "description_attachment_ids", "priority", "status_key", "project_id", "issue_type_key", "custom_fields"}
	}
	// A new issue is never the one the run works on, so a run may give it done checks.
	if r.Method == http.MethodPost {
		allowedRunFields = append(allowedRunFields, "done_checks")
	}
	if r.Method == http.MethodPost && run && principal.IsSquadLeader && !principal.IsGuest {
		allowedRunFields = append(allowedRunFields, "assignee", "project_id", "depends_on")
	}
	if r.Method == http.MethodPost && run && principal.Scope == "chat" && principal.IsChiefOfStaff {
		allowedRunFields = append(allowedRunFields, "attachment_ids")
	}
	// The service scopes text edits, squad reassignments, and Chief of Staff updates to their permitted issues.
	if r.Method == http.MethodPatch && run {
		patchTextFields := []string{"title", "description", "description_attachment_ids", "revision", "title_revision", "description_revision"}
		switch {
		case principal.IsChiefOfStaff && !principal.IssueCreation:
			allowedRunFields = []string{
				"title", "description", "description_attachment_ids", "acceptance_criteria", "revision", "title_revision", "description_revision",
				"assignee", "priority", "project_id", "label_ids", "parent_id",
				"due_date", "start_date", "custom_fields", "issue_type_key",
				"status_key", "owner_id", "review_summary", "review_comment_id", "done_checks",
			}
		case fields["title"] != nil || fields["description"] != nil || fields["description_attachment_ids"] != nil:
			allowedRunFields = patchTextFields
		case len(fields) == 1 && fields["assignee"] != nil && principal.Scope == "issue" && principal.IsSquadLeader && !principal.IsGuest:
			allowedRunFields = []string{"assignee"}
		default:
			allowed := patchTextFields
			if principal.Scope == "issue" && principal.IsSquadLeader && !principal.IsGuest {
				allowed = append(slices.Clone(allowed), "assignee")
			}
			keys := slices.Sorted(maps.Keys(fields))
			if len(keys) == 0 {
				writeError(w, http.StatusForbidden, "forbidden", fmt.Sprintf("run token must provide at least one allowed field on PATCH; allowed fields: %s", strings.Join(allowed, ", ")))
				return service.IssueInput{}, false
			}
			writeRunFieldForbidden(w, keys[0], allowed)
			return service.IssueInput{}, false
		}
		for _, field := range slices.Sorted(maps.Keys(fields)) {
			if !slices.Contains(allowedRunFields, field) {
				writeRunFieldForbidden(w, field, allowedRunFields)
				return service.IssueInput{}, false
			}
		}
	}
	if !allowRunFields(w, r, fields, allowedRunFields...) {
		return service.IssueInput{}, false
	}
	var in service.IssueInput
	for field, raw := range fields {
		var ok bool
		switch field {
		case "defer_start":
			if r.Method != http.MethodPatch {
				writeValidationError(w, field, "defer_start requires updating an existing issue")
				return service.IssueInput{}, false
			}
			var value *bool
			value, ok = readIssueValue[bool](w, field, raw)
			if ok {
				in.DeferStart = *value
			}
		case "depends_on":
			var refs *[]string
			refs, ok = readIssueValue[[]string](w, field, raw)
			if ok {
				in.DependsOn = *refs
			}
		case "title":
			in.Title, ok = readIssueValue[string](w, field, raw)
		case "description":
			in.Description, ok = readIssueValue[string](w, field, raw)
		case "acceptance_criteria":
			in.AcceptanceCriteria, ok = readIssueValue[string](w, field, raw)
		case "done_checks":
			in.DoneChecks, ok = readIssueDoneChecks(w, raw)
		case "review_summary":
			var value *string
			value, ok = readIssueValue[string](w, field, raw)
			if ok {
				in.ReviewDelivery.Summary = *value
			}
		case "review_comment_id":
			var value *pgtype.UUID
			value, ok = readIssueUUID(w, field, raw)
			if ok {
				in.ReviewDelivery.CommentID = pgconv.PtrUUID(*value)
			}
		case "description_attachment_ids":
			in.DescriptionAttachmentIDs, ok = readAttachmentIDs(w, field, raw)
		case "attachment_ids":
			in.ChatAttachmentIDs, ok = readAttachmentIDs(w, field, raw)
		case "label_ids":
			in.LabelIDs, ok = readLabelIDs(w, field, raw)
			in.SetLabels = ok
		case "status_key":
			in.StatusKey, ok = readIssueValue[string](w, field, raw)
		case "priority":
			in.Priority, ok = readIssueValue[string](w, field, raw)
		case "revision":
			in.Revision, ok = readIssueValue[int32](w, field, raw)
		case "title_revision":
			in.TitleRevision, ok = readIssueValue[int32](w, field, raw)
		case "description_revision":
			in.DescriptionRevision, ok = readIssueValue[int32](w, field, raw)
		case "project_id":
			in.ProjectID, ok = readIssueUUID(w, field, raw)
		case "parent_id":
			in.ParentID, ok = readIssueUUID(w, field, raw)
		case "start_date":
			in.StartDate, ok = readIssueDate(w, field, raw)
		case "due_date":
			in.DueDate, ok = readIssueDate(w, field, raw)
		case "issue_type_key":
			in.IssueTypeKey, ok = readIssueValue[string](w, field, raw)
		case "custom_fields":
			values, valid := readIssueValue[map[string]*string](w, field, raw)
			if !valid {
				return service.IssueInput{}, false
			}
			in.CustomFields = make(map[string]string, len(*values))
			for key, value := range *values {
				if value == nil {
					writeValidationError(w, "custom_fields."+key, "custom field values must be strings")
					return service.IssueInput{}, false
				}
				in.CustomFields[key] = *value
			}
			ok = true
		case "owner_id":
			in.OwnerID, ok = readIssueUUID(w, field, raw)
		case "assignee":
			var person *projectPerson
			if err := json.Unmarshal(raw, &person); err != nil {
				writeProjectJSONError(w, err, field, "expected an assignee type and ID, or null")
				return service.IssueInput{}, false
			}
			in.SetAssignee, ok = true, true
			if person != nil {
				in.Assignee = &service.Actor{Type: person.Type, ID: person.ID}
			}
		default:
			writeValidationError(w, field, "unknown issue field")
			return service.IssueInput{}, false
		}
		if !ok {
			return service.IssueInput{}, false
		}
	}
	return in, true
}

func writeRunFieldForbidden(w http.ResponseWriter, field string, allowed []string) {
	hint := ""
	if field == "status_key" && !slices.Contains(allowed, "status_key") {
		hint = " (use \"baton issue status <issue> <status>\" to change status)"
	}
	writeError(w, http.StatusForbidden, "forbidden", fmt.Sprintf("run token cannot set field %q on this request; allowed fields: %s%s", field, strings.Join(allowed, ", "), hint))
}

func allowRunFields(w http.ResponseWriter, r *http.Request, fields map[string]json.RawMessage, allowed ...string) bool {
	if principal, run := middleware.RunPrincipalFrom(r.Context()); run && !principal.IsChiefOfStaff {
		for _, field := range slices.Sorted(maps.Keys(fields)) {
			if !slices.Contains(allowed, field) {
				writeRunFieldForbidden(w, field, allowed)
				return false
			}
		}
	}
	return true
}

func readIssueValue[T any](w http.ResponseWriter, field string, raw json.RawMessage) (*T, bool) {
	return readTypedFieldValue[T](w, field, raw)
}

type issueDoneCheckInput struct {
	Name           string `json:"name"`
	Command        string `json:"command"`
	TimeoutSeconds *int   `json:"timeout_seconds"`
}

func readIssueDoneChecks(w http.ResponseWriter, raw json.RawMessage) (*[]protocol.VerificationCheck, bool) {
	var items []issueDoneCheckInput
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&items); err != nil || items == nil {
		writeValidationError(w, "done_checks", "expected a list of done checks with name, command and timeout_seconds")
		return nil, false
	}
	checks := make([]protocol.VerificationCheck, 0, len(items))
	for _, item := range items {
		check := protocol.VerificationCheck{Name: item.Name, Command: item.Command}
		// An omitted timeout takes the default; a stated one must be in range, so 0 is refused.
		if item.TimeoutSeconds != nil {
			if *item.TimeoutSeconds < service.MinCheckTimeoutSeconds || *item.TimeoutSeconds > service.MaxCheckTimeoutSeconds {
				writeValidationError(w, "done_checks", service.CheckTimeoutRangeMessage)
				return nil, false
			}
			check.TimeoutSeconds = *item.TimeoutSeconds
		}
		checks = append(checks, check)
	}
	return &checks, true
}

func readIssueUUID(w http.ResponseWriter, field string, raw json.RawMessage) (*pgtype.UUID, bool) {
	var id *uuid.UUID
	if err := json.Unmarshal(raw, &id); err != nil {
		writeValidationError(w, field, "expected a UUID or null")
		return nil, false
	}
	value := pgconv.UUIDPtr(id)
	return &value, true
}

func readIssueDate(w http.ResponseWriter, field string, raw json.RawMessage) (*pgtype.Date, bool) {
	if raw == nil {
		return nil, true
	}
	var value *string
	if err := json.Unmarshal(raw, &value); err == nil {
		if value == nil || strings.TrimSpace(*value) == "" {
			return &pgtype.Date{}, true
		}
		parsed, err := time.Parse(time.DateOnly, *value)
		if err == nil && parsed.Year() > 0 && parsed.Format(time.DateOnly) == *value {
			return &pgtype.Date{Time: parsed, Valid: true}, true
		}
	}
	writeValidationError(w, field, "expected a YYYY-MM-DD date or null")
	return nil, false
}

func readIssueList(w http.ResponseWriter, r *http.Request) (service.IssueListInput, bool) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeValidationError(w, "", "invalid query string")
		return service.IssueListInput{}, false
	}
	var in service.IssueListInput
	for key, entries := range values {
		switch key {
		case "status_key":
			in.StatusKeys = entries
			continue
		case "priority":
			for _, value := range entries {
				if value == "" {
					writeValidationError(w, key, "expected non-empty priority")
					return service.IssueListInput{}, false
				}
				in.Priorities = append(in.Priorities, value)
			}
			continue
		case "project_status":
			for _, value := range entries {
				if value == "" {
					writeValidationError(w, key, "expected non-empty project_status")
					return service.IssueListInput{}, false
				}
				in.ProjectStatuses = append(in.ProjectStatuses, value)
			}
			continue
		case "project_id":
			for _, value := range entries {
				if value == "" {
					writeValidationError(w, key, "expected a UUID or none")
					return service.IssueListInput{}, false
				}
				if value == "none" {
					in.WithoutProject = true
					continue
				}
				parsed, err := uuid.Parse(value)
				if err != nil {
					writeValidationError(w, key, "expected a UUID")
					return service.IssueListInput{}, false
				}
				in.ProjectIDs = append(in.ProjectIDs, parsed)
			}
			continue
		case "label_id":
			for _, value := range entries {
				parsed, err := uuid.Parse(value)
				if err != nil {
					writeValidationError(w, key, "expected a UUID")
					return service.IssueListInput{}, false
				}
				in.LabelIDs = append(in.LabelIDs, parsed)
			}
			continue
		case "assignee":
			for _, value := range entries {
				if value == "" {
					writeValidationError(w, key, "expected member:<id>, agent:<id>, squad:<id>, or none")
					return service.IssueListInput{}, false
				}
				if value == "none" {
					in.WithoutAssignee = true
					continue
				}
				kind, rawID, ok := strings.Cut(value, ":")
				if !ok || !service.ValidAssigneeActorType(kind) {
					writeValidationError(w, key, "expected member:<id>, agent:<id>, squad:<id>, or none")
					return service.IssueListInput{}, false
				}
				parsed, err := uuid.Parse(rawID)
				if err != nil {
					writeValidationError(w, key, "expected a UUID")
					return service.IssueListInput{}, false
				}
				in.AssigneeRefs = append(in.AssigneeRefs, kind+":"+parsed.String())
			}
			continue
		case "creator":
			for _, value := range entries {
				kind, rawID, ok := strings.Cut(value, ":")
				if !ok || !service.ValidActorType(kind) {
					writeValidationError(w, key, "expected member:<id> or agent:<id>")
					return service.IssueListInput{}, false
				}
				parsed, err := uuid.Parse(rawID)
				if err != nil {
					writeValidationError(w, key, "expected a UUID")
					return service.IssueListInput{}, false
				}
				in.CreatorRefs = append(in.CreatorRefs, kind+":"+parsed.String())
			}
			continue
		}
		value := entries[0]
		if len(entries) != 1 || (value == "" && !allowsEmptyIssueListParam(key)) {
			writeValidationError(w, key, "expected one value for "+key)
			return service.IssueListInput{}, false
		}
		var id *pgtype.UUID
		switch key {
		case "type_key":
			in.TypeKey = value
		case "created_window":
			in.CreatedWindow = value
		case "updated_window":
			in.UpdatedWindow = value
		case "created_after":
			after, ok := parseIssueListTimestamp(w, key, value)
			if !ok {
				return service.IssueListInput{}, false
			}
			in.CreatedAfter = after
		case "updated_after":
			after, ok := parseIssueListTimestamp(w, key, value)
			if !ok {
				return service.IssueListInput{}, false
			}
			in.UpdatedAfter = after
		case "assignee_type":
			in.AssigneeTypeFilter = value
		case "agent_status":
			in.AgentStatus = value
		case "read_state":
			in.ReadState = value
		case "subscribed":
			in.Subscribed = value
		case "self_completed":
			in.SelfCompleted = value
		case "relation":
			in.Relation = value
		case "due":
			in.Due = value
		case "include_subtasks":
			switch value {
			case "", "true":
				in.ExcludeSubtasks = false
			case "false":
				in.ExcludeSubtasks = true
			default:
				writeValidationError(w, key, "include_subtasks must be true or false")
				return service.IssueListInput{}, false
			}
		case "property_values":
			in.PropertyValues = json.RawMessage(value)
		case "filter_rules":
			if value != "" {
				var rules service.IssueFilterRules
				if err := json.Unmarshal([]byte(value), &rules); err != nil {
					writeValidationError(w, key, "filter_rules must be valid JSON")
					return service.IssueListInput{}, false
				}
				in.FilterRules = &rules
			}
		case "parent_id":
			id = &in.ParentID
		case "q":
			in.Query = value
		case "sort":
			in.Sort = value
		case "order":
			in.Order = value
		case "cursor":
			in.Cursor = value
		case "limit":
			n, err := strconv.ParseInt(value, 10, 32)
			if err != nil || n <= 0 || n > 200 {
				writeValidationError(w, key, "limit must be 1 to 200")
				return service.IssueListInput{}, false
			}
			in.Limit = int32(n)
		default:
			writeValidationError(w, key, "unknown issue list parameter")
			return service.IssueListInput{}, false
		}
		if id != nil {
			parsed, err := uuid.Parse(value)
			if err != nil {
				writeValidationError(w, key, "expected a UUID")
				return service.IssueListInput{}, false
			}
			*id = pgconv.UUID(parsed)
		}
	}
	return in, true
}

func allowsEmptyIssueListParam(key string) bool {
	switch key {
	case "q", "type_key", "created_window", "updated_window", "created_after", "updated_after",
		"assignee_type", "agent_status", "read_state", "subscribed", "self_completed", "relation", "due", "include_subtasks", "filter_rules":
		return true
	default:
		return false
	}
}

func parseIssueListTimestamp(w http.ResponseWriter, field, value string) (pgtype.Timestamptz, bool) {
	if value == "" {
		return pgtype.Timestamptz{}, true
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		parsed, err = time.Parse(time.RFC3339, value)
	}
	if err != nil {
		writeValidationError(w, field, field+" must be a valid RFC3339 timestamp")
		return pgtype.Timestamptz{}, false
	}
	return pgconv.Timestamptz(parsed), true
}

func (h *Handler) createIssue(w http.ResponseWriter, r *http.Request) {
	if err := service.CheckIssueCreationPrincipal(r.Context()); err != nil {
		h.writeIssueError(w, "create issue", err)
		return
	}
	in, ok := h.readIssueInput(w, r)
	if !ok {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "create issue", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	issue, err := h.issues.Create(r.Context(), ws.ID, actor, in)
	if err != nil {
		h.writeIssueError(w, "create issue", err)
		return
	}
	writeJSON(w, http.StatusCreated, toIssueDetailResponse(issue))
}

func (h *Handler) delegateIssueCreation(w http.ResponseWriter, r *http.Request) {
	var data struct {
		AgentID   json.RawMessage `json:"agent_id"`
		ProjectID json.RawMessage `json:"project_id"`
		Prompt    string          `json:"prompt"`
	}
	if !h.readCollaborationJSON(w, r, &data, 128<<10) {
		return
	}
	agent, ok := readIssueUUID(w, "agent_id", data.AgentID)
	if !ok {
		return
	}
	in := service.DelegateIssueCreationInput{AgentID: agent.Bytes, Prompt: data.Prompt}
	if data.ProjectID != nil {
		project, ok := readIssueUUID(w, "project_id", data.ProjectID)
		if !ok {
			return
		}
		in.ProjectID = pgconv.PtrUUID(*project)
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	result, err := h.chats.DelegateIssueCreation(r.Context(), ws.ID, member.UserID, in)
	if err != nil {
		h.writeChatManagementError(w, "delegate issue creation", err)
		return
	}
	writeJSON(w, http.StatusCreated, result)
}

func (h *Handler) getIssue(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.flushLiveIssue(r.Context(), ws.ID, chi.URLParam(r, "issue")); err != nil {
		h.writeIssueError(w, "flush live issue", err)
		return
	}
	issue, err := h.issues.Get(r.Context(), ws.ID, chi.URLParam(r, "issue"))
	if err != nil {
		h.writeIssueError(w, "get issue", err)
		return
	}
	writeJSON(w, http.StatusOK, toIssueDetailResponse(issue))
}

func (h *Handler) updateIssue(w http.ResponseWriter, r *http.Request) {
	in, ok := h.readIssueInput(w, r)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	update := func() (service.Issue, error) {
		return h.issues.Update(r.Context(), ws.ID, chi.URLParam(r, "issue"), in)
	}
	var issue service.Issue
	var err error
	if in.Description != nil || in.DescriptionAttachmentIDs != nil {
		issue, err = h.liveIssueWrite(r.Context(), ws.ID, chi.URLParam(r, "issue"), update)
	} else {
		issue, err = update()
	}
	if err != nil {
		h.writeIssueError(w, "update issue", err)
		return
	}
	if in.DescriptionAttachmentIDs != nil {
		h.attachments.Kick()
	}
	writeJSON(w, http.StatusOK, toIssueDetailResponse(issue))
}

func (h *Handler) editIssueDescription(w http.ResponseWriter, r *http.Request) {
	var fields map[string]json.RawMessage
	if !h.decodeJSONLimit(w, r, &fields, 2<<20, func(err error) {
		writeJSONDecodeError(w, err, "", "expected a JSON object with old_text and new_text")
	}) {
		return
	}
	if fields == nil {
		writeValidationError(w, "", "expected a JSON object with old_text and new_text")
		return
	}
	dropUnknownJSONFields(r, fields, "old_text", "new_text", "revision", "description_revision")
	for field := range fields {
		if field != "old_text" && field != "new_text" && field != "revision" && field != "description_revision" {
			writeValidationError(w, field, "unknown description edit field")
			return
		}
	}
	oldRaw, hasOld := fields["old_text"]
	if !hasOld {
		writeValidationError(w, "old_text", "old_text is required")
		return
	}
	oldText, ok := readIssueValue[string](w, "old_text", oldRaw)
	if !ok {
		return
	}
	newRaw, hasNew := fields["new_text"]
	if !hasNew {
		writeValidationError(w, "new_text", "new_text is required")
		return
	}
	newText, ok := readIssueValue[string](w, "new_text", newRaw)
	if !ok {
		return
	}
	in := service.IssueDescriptionEditInput{OldText: *oldText, NewText: *newText}
	if revRaw, hasRev := fields["revision"]; hasRev {
		rev, ok := readIssueValue[int32](w, "revision", revRaw)
		if !ok {
			return
		}
		in.Revision = rev
	}
	if revRaw, hasRev := fields["description_revision"]; hasRev {
		rev, ok := readIssueValue[int32](w, "description_revision", revRaw)
		if !ok {
			return
		}
		in.DescriptionRevision = rev
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	issue, err := h.liveIssueWrite(r.Context(), ws.ID, chi.URLParam(r, "issue"), func() (service.Issue, error) {
		return h.issues.EditDescription(r.Context(), ws.ID, chi.URLParam(r, "issue"), in)
	})
	if err != nil {
		h.writeIssueError(w, "edit issue description", err)
		return
	}
	writeJSON(w, http.StatusOK, toIssueDetailResponse(issue))
}

func (h *Handler) deleteIssue(w http.ResponseWriter, r *http.Request) {
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "delete issue", err)
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.issues.Delete(r.Context(), ws.ID, chi.URLParam(r, "issue"), actor, member.Role); err != nil {
		h.writeIssueError(w, "delete issue", err)
		return
	}
	h.attachments.Kick()
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) listIssues(w http.ResponseWriter, r *http.Request) {
	in, ok := readIssueList(w, r)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	issues, next, err := h.issues.List(r.Context(), ws.ID, in)
	if err != nil {
		h.writeIssueError(w, "list issues", err)
		return
	}
	out := make([]issueResponse, 0, len(issues))
	for _, row := range issues {
		out = append(out, toIssueResponse(row))
	}
	writeJSON(w, http.StatusOK, struct {
		Issues     []issueResponse `json:"issues"`
		NextCursor *string         `json:"next_cursor"`
	}{Issues: out, NextCursor: next})
}

func (h *Handler) moveIssue(w http.ResponseWriter, r *http.Request) {
	var fields map[string]json.RawMessage
	if !h.decodeJSONLimit(w, r, &fields, 64<<10, func(err error) {
		writeJSONDecodeError(w, err, "", "expected a JSON object with move fields")
	}) {
		return
	}
	// position is known and refused: a move places the issue between neighbours.
	dropUnknownJSONFields(r, fields, "status_key", "before_id", "after_id", "review_summary", "review_comment_id", "position", "defer_start")
	if !allowRunFields(w, r, fields, "status_key", "review_comment_id") {
		return
	}
	var in service.IssueMoveInput
	status, ok := readIssueValue[string](w, "status_key", fields["status_key"])
	if !ok {
		return
	}
	in.StatusKey = *status
	for field, raw := range fields {
		switch field {
		case "status_key":
		case "defer_start":
			value, ok := readIssueValue[bool](w, field, raw)
			if !ok {
				return
			}
			in.DeferStart = *value
		case "before_id", "after_id":
			id, ok := readIssueUUID(w, field, raw)
			if !ok {
				return
			}
			if field == "before_id" {
				in.BeforeID = pgconv.PtrUUID(*id)
			} else {
				in.AfterID = pgconv.PtrUUID(*id)
			}
		case "review_summary":
			value, ok := readIssueValue[string](w, field, raw)
			if !ok {
				return
			}
			in.Delivery.Summary = *value
		case "review_comment_id":
			value, ok := readIssueUUID(w, field, raw)
			if !ok {
				return
			}
			in.Delivery.CommentID = pgconv.PtrUUID(*value)
		default:
			writeValidationError(w, field, "unknown move field")
			return
		}
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	result, err := h.issues.Move(r.Context(), ws.ID, chi.URLParam(r, "issue"), in)
	if err != nil {
		h.writeIssueError(w, "move issue", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		issueResponse
		Rebalanced       bool                             `json:"rebalanced"`
		CompletionReview *service.CompletionReviewOutcome `json:"completion_review,omitempty"`
	}{issueResponse: toIssueResponse(result.Issue), Rebalanced: result.Rebalanced, CompletionReview: result.CompletionReview})
}

func (h *Handler) startDeferredIssue(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength != 0 && !h.readCollaborationJSON(w, r, &struct{}{}, 8<<10) {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	issue, err := h.issues.StartDeferred(r.Context(), ws.ID, chi.URLParam(r, "issue"))
	if err != nil {
		h.writeIssueError(w, "start deferred issue", err)
		return
	}
	writeJSON(w, http.StatusOK, toIssueDetailResponse(issue))
}

func (h *Handler) listIssueChildren(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	children, truncated, err := h.issues.Children(r.Context(), ws.ID, chi.URLParam(r, "issue"))
	if err != nil {
		h.writeIssueError(w, "list issue children", err)
		return
	}
	out := make([]issueResponse, 0, len(children))
	for _, row := range children {
		out = append(out, toIssueResponse(row))
	}
	writeTruncatedJSON(w, http.StatusOK, truncated, struct {
		Issues []issueResponse `json:"issues"`
	}{Issues: out})
}

func (h *Handler) getIssueSubtaskGraph(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	graph, err := h.issues.SubtaskGraph(r.Context(), ws.ID, chi.URLParam(r, "issue"))
	if err != nil {
		h.writeIssueError(w, "get issue subtask graph", err)
		return
	}
	writeJSON(w, http.StatusOK, graph)
}

type issueActivityResponse struct {
	ID        uuid.UUID       `json:"id"`
	IssueID   uuid.UUID       `json:"issue_id"`
	Actor     projectPerson   `json:"actor"`
	Action    string          `json:"action"`
	Details   json.RawMessage `json:"details"`
	CreatedAt time.Time       `json:"created_at"`
}

func (h *Handler) listIssueActivities(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	rows, truncated, err := h.issues.Activities(r.Context(), ws.ID, chi.URLParam(r, "issue"))
	if err != nil {
		h.writeIssueError(w, "list issue activities", err)
		return
	}
	out := make([]issueActivityResponse, 0, len(rows))
	for _, row := range rows {
		out = append(out, issueActivityResponse{
			ID: row.PublicID, IssueID: row.IssueID, Actor: projectPerson{Type: row.ActorType, ID: row.ActorID},
			Action: row.Action, Details: row.Details, CreatedAt: row.CreatedAt,
		})
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeTruncatedJSON(w, http.StatusOK, truncated, struct {
		Activities []issueActivityResponse `json:"activities"`
	}{Activities: out})
}

func (h *Handler) reportIssueCIStatus(w http.ResponseWriter, r *http.Request) {
	var in service.ReportIssueCIInput
	if !h.decodeJSONLimit(w, r, &in, 256<<10, func(err error) {
		writeJSONDecodeError(w, err, "", "expected a JSON object with CI status fields")
	}) {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "report issue CI status", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	result, err := h.issues.ReportCIStatus(r.Context(), ws.ID, chi.URLParam(r, "issue"), actor, in)
	if err != nil {
		h.writeIssueError(w, "report issue CI status", err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *Handler) subscribeIssue(w http.ResponseWriter, r *http.Request) {
	var data struct {
		Subscribed *bool `json:"subscribed"`
	}
	if !h.readCollaborationJSON(w, r, &data, 8<<10) {
		return
	}
	if data.Subscribed == nil {
		writeValidationError(w, "subscribed", "subscribed is required")
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	res, err := h.issues.SetSubscribed(r.Context(), ws.ID, chi.URLParam(r, "issue"), member.UserID, *data.Subscribed)
	if err != nil {
		h.writeIssueError(w, "subscribe issue", err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (h *Handler) addIssueSubscriber(w http.ResponseWriter, r *http.Request) {
	h.manageIssueSubscriber(w, r, true)
}

func (h *Handler) removeIssueSubscriber(w http.ResponseWriter, r *http.Request) {
	h.manageIssueSubscriber(w, r, false)
}

func (h *Handler) manageIssueSubscriber(w http.ResponseWriter, r *http.Request, subscribed bool) {
	if r.ContentLength != 0 && !h.readCollaborationJSON(w, r, &struct{}{}, 8<<10) {
		return
	}
	targetUserID, ok := readValidatedID(w, r, "user_id", "expected a UUID")
	if !ok {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	callerUserID, ok := requireOriginatorUserID(w, r, member, "manage issue subscribers")
	if !ok {
		return
	}
	_, callerRole := actorUserAndRole(r.Context(), member)
	res, err := h.issues.ManageSubscriber(r.Context(), ws.ID, chi.URLParam(r, "issue"), callerUserID, callerRole, targetUserID, subscribed)
	if err != nil {
		h.writeIssueError(w, "manage issue subscriber", err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (h *Handler) markIssueRead(w http.ResponseWriter, r *http.Request) {
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	res, err := h.issues.MarkRead(r.Context(), ws.ID, chi.URLParam(r, "issue"), member.UserID)
	if err != nil {
		h.writeIssueError(w, "mark issue read", err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (h *Handler) toggleIssueReaction(w http.ResponseWriter, r *http.Request) {
	var data struct {
		Emoji string `json:"emoji"`
	}
	if !h.readCollaborationJSON(w, r, &data, 8<<10) {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	reactions, err := h.issues.ToggleReaction(r.Context(), ws.ID, chi.URLParam(r, "issue"), data.Emoji)
	if err != nil {
		h.writeIssueError(w, "toggle issue reaction", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Reactions []service.IssueReactionSummary `json:"reactions"`
	}{Reactions: reactions})
}

func (h *Handler) deleteIssueReaction(w http.ResponseWriter, r *http.Request) {
	rawEmoji := chi.URLParam(r, "emoji")
	if rawEmoji != "" {
		if unescaped, err := url.PathUnescape(rawEmoji); err == nil {
			rawEmoji = unescaped
		}
	} else {
		rawEmoji = r.URL.Query().Get("emoji")
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	reactions, err := h.issues.RemoveReaction(r.Context(), ws.ID, chi.URLParam(r, "issue"), rawEmoji)
	if err != nil {
		h.writeIssueError(w, "remove issue reaction", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Reactions []service.IssueReactionSummary `json:"reactions"`
	}{Reactions: reactions})
}

func (h *Handler) markIssueDuplicate(w http.ResponseWriter, r *http.Request) {
	var fields map[string]json.RawMessage
	if !h.readCollaborationJSON(w, r, &fields, 16<<10) {
		return
	}
	raw, present := fields["duplicate_of"]
	if !present || len(fields) != 1 {
		for k := range fields {
			if k != "duplicate_of" {
				writeValidationError(w, k, "unknown duplicate field")
				return
			}
		}
		writeValidationError(w, "duplicate_of", "duplicate_of is required")
		return
	}
	var duplicateOf *string
	if err := json.Unmarshal(raw, &duplicateOf); err != nil {
		writeValidationError(w, "duplicate_of", "expected an issue identifier, UUID, or null")
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	issue, err := h.issues.MarkDuplicate(r.Context(), ws.ID, chi.URLParam(r, "issue"), duplicateOf)
	if err != nil {
		h.writeIssueError(w, "mark issue duplicate", err)
		return
	}
	writeJSON(w, http.StatusOK, toIssueDetailResponse(issue))
}

func (h *Handler) batchIssues(w http.ResponseWriter, r *http.Request) {
	var in service.BatchIssuesInput
	if !h.readCollaborationJSON(w, r, &in, 256<<10) {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "batch issues", err)
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	_, role := actorUserAndRole(r.Context(), member)
	res, err := h.issues.Batch(r.Context(), ws.ID, actor, role, in)
	if err != nil {
		h.writeIssueError(w, "batch issues", err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (h *Handler) writeIssueError(w http.ResponseWriter, action string, err error) {
	var stale service.ErrStaleRevision
	if errors.As(err, &stale) {
		type currentIssueText struct {
			Title               string `json:"title"`
			Description         string `json:"description"`
			Revision            int32  `json:"revision"`
			TitleRevision       int32  `json:"title_revision"`
			DescriptionRevision int32  `json:"description_revision"`
		}
		type detail struct {
			Code    string           `json:"code"`
			Message string           `json:"message"`
			Current currentIssueText `json:"current"`
		}
		writeJSON(w, http.StatusConflict, struct {
			Error detail `json:"error"`
		}{Error: detail{
			Code: "stale_revision", Message: stale.Error(),
			Current: currentIssueText{
				Title: stale.Title, Description: stale.Description, Revision: stale.Revision,
				TitleRevision: stale.TitleRevision, DescriptionRevision: stale.DescriptionRevision,
			},
		}})
		return
	}
	var live service.ErrLiveIssueConflict
	if errors.As(err, &live) {
		writeError(w, http.StatusConflict, live.Code, live.Error())
		return
	}
	h.writeServiceError(w, action, err,
		conflictError(service.ErrDeliveryRunning, "delivery_running"),
		conflictError(service.ErrPullRequestReady, "pr_ready_failed"),
		conflictError(service.ErrRuntimeOffline, "runtime_offline"),
		conflictError(service.ErrRPCTimeout, "rpc_timeout"),
		forbiddenError(service.ErrDeliveryRequired),
		conflictError(service.ErrAgentCompletionReviewRequired, "review_required"),
		conflictError(service.ErrReviewRequired, "review_required"),
		conflictError(service.ErrReviewConflict, "review_conflict"),
		forbiddenError(service.ErrReviewForbidden),
		notFoundError(service.ErrReviewLineCommentNotFound),
		forbiddenError(service.ErrReviewLineCommentForbidden),
		notFoundError(service.ErrIssueNotFound),
		notFoundError(service.ErrDependencyNotFound),
		forbiddenError(service.ErrIssueDeleteForbidden),
		forbiddenError(service.ErrIssueSubscriberForbidden),
		forbiddenError(service.ErrRunForbidden),
		forbiddenError(service.ErrGuestDoneChecksForbidden),
		forbiddenError(service.ErrOwnDoneChecksForbidden),
		conflictError(service.ErrWorkflowStepMoved, "workflow_step_moved"),
		conflictError(service.ErrStatusNotInWorkflow, "status_not_in_workflow"),
		conflictError(service.ErrStaleNeighbours, "stale_neighbours"),
		conflictError(service.ErrDependencyCycle, "dependency_cycle"),
		conflictError(service.ErrDependencyExists, "dependency_exists"),
		conflictError(service.ErrParentCycle, "parent_cycle"),
		conflictError(service.ErrProjectArchived, "project_archived"),
	)
}

func (h *Handler) aggregateIssues(w http.ResponseWriter, r *http.Request) {
	values, ok := readCollaborationQuery(w, r, "filters", "project_id", "group_by")
	if !ok {
		return
	}
	project, ok := pluginPageProjectID(w, values.Get("project_id"))
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	result, err := h.issues.Aggregate(r.Context(), ws.ID, json.RawMessage(values.Get("filters")), project, values.Get("group_by"))
	if err != nil {
		h.writeIssueError(w, "aggregate issues", err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
