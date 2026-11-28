package handler

import (
	"encoding/json"
	"errors"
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
)

type issueResponse struct {
	ID                  uuid.UUID              `json:"id"`
	Number              int32                  `json:"number"`
	Identifier          string                 `json:"identifier"`
	Title               string                 `json:"title"`
	Description         string                 `json:"description"`
	StatusKey           string                 `json:"status_key"`
	Priority            string                 `json:"priority"`
	Assignee            *projectPerson         `json:"assignee"`
	Creator             projectPerson          `json:"creator"`
	ProjectID           *uuid.UUID             `json:"project_id"`
	ParentID            *uuid.UUID             `json:"parent_id"`
	StartDate           *string                `json:"start_date"`
	DueDate             *string                `json:"due_date"`
	Position            float64                `json:"position"`
	Revision            int32                  `json:"revision"`
	CreatedAt           time.Time              `json:"created_at"`
	UpdatedAt           time.Time              `json:"updated_at"`
	SubIssueCount       int64                  `json:"sub_issue_count"`
	SubIssueDoneCount   int64                  `json:"sub_issue_done_count"`
	WaitingCount        int64                  `json:"waiting_count"`
	HasCancelledBlocker bool                   `json:"has_cancelled_blocker"`
	Labels              []labelSummaryResponse `json:"labels"`
}

type issueDetailResponse struct {
	issueResponse
	AcceptanceCriteria string               `json:"acceptance_criteria,omitempty"`
	WaitReason         string               `json:"wait_reason,omitempty"`
	Attachments        []attachmentResponse `json:"attachments"`
}

func toIssueDetailResponse(row service.Issue) issueDetailResponse {
	out := issueDetailResponse{issueResponse: toIssueResponse(row), AcceptanceCriteria: row.AcceptanceCriteria, Attachments: toAttachmentResponses(row.Attachments)}
	if row.DependencyStartHeld {
		out.WaitReason = "prerequisites"
	}
	return out
}

func toIssueResponse(row service.Issue) issueResponse {
	out := issueResponse{
		ID: row.ID, Number: row.Number, Identifier: row.Identifier, Title: row.Title, Description: row.Description,
		StatusKey: row.StatusKey, Priority: row.Priority, Creator: projectPerson{Type: row.CreatorType, ID: row.CreatorID},
		ProjectID: issueUUIDPointer(row.ProjectID), ParentID: issueUUIDPointer(row.ParentID),
		StartDate: projectDateString(row.StartDate), DueDate: projectDateString(row.DueDate), Position: row.Position,
		Revision: row.Revision, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
		SubIssueCount: row.SubIssueCount, SubIssueDoneCount: row.SubIssueDoneCount,
		WaitingCount: row.WaitingCount, HasCancelledBlocker: row.HasCancelledBlocker,
		Labels: toLabelSummaryResponses(row.Labels),
	}
	if row.AssigneeType.Valid && row.AssigneeID.Valid {
		out.Assignee = &projectPerson{Type: row.AssigneeType.String, ID: row.AssigneeID.Bytes}
	}
	return out
}

func issueUUIDPointer(value pgtype.UUID) *uuid.UUID {
	if !value.Valid {
		return nil
	}
	return new(uuid.UUID(value.Bytes))
}

func (h *Handler) readIssueInput(w http.ResponseWriter, r *http.Request) (service.IssueInput, bool) {
	var fields map[string]json.RawMessage
	if !h.readJSONLimit(w, r, &fields, 2<<20, func() {
		writeValidationError(w, "", "expected a JSON object with issue fields")
	}) {
		return service.IssueInput{}, false
	}
	if fields == nil {
		writeValidationError(w, "", "expected a JSON object with issue fields")
		return service.IssueInput{}, false
	}
	if !allowRunFields(w, r, fields, "title", "description", "priority", "status_key", "parent_id") {
		return service.IssueInput{}, false
	}
	var in service.IssueInput
	for field, raw := range fields {
		var ok bool
		switch field {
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
				in.ReviewDelivery.CommentID = issueUUIDPointer(*value)
			}
		case "description_attachment_ids":
			in.DescriptionAttachmentIDs, ok = readAttachmentIDs(w, field, raw)
		case "label_ids":
			in.LabelIDs, ok = readLabelIDs(w, field, raw)
			in.SetLabels = ok
		case "status_key":
			in.StatusKey, ok = readIssueValue[string](w, field, raw)
		case "priority":
			in.Priority, ok = readIssueValue[string](w, field, raw)
		case "revision":
			in.Revision, ok = readIssueValue[int32](w, field, raw)
		case "project_id":
			in.ProjectID, ok = readIssueUUID(w, field, raw)
		case "parent_id":
			in.ParentID, ok = readIssueUUID(w, field, raw)
		case "start_date":
			in.StartDate, ok = readProjectDate(w, field, raw)
		case "due_date":
			in.DueDate, ok = readProjectDate(w, field, raw)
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

func allowRunFields(w http.ResponseWriter, r *http.Request, fields map[string]json.RawMessage, allowed ...string) bool {
	if _, run := middleware.RunPrincipalFrom(r.Context()); run {
		for field := range fields {
			if !slices.Contains(allowed, field) {
				writeError(w, http.StatusForbidden, "forbidden", "forbidden")
				return false
			}
		}
	}
	return true
}

func readIssueValue[T any](w http.ResponseWriter, field string, raw json.RawMessage) (*T, bool) {
	var value *T
	if err := json.Unmarshal(raw, &value); err != nil || value == nil {
		writeValidationError(w, field, "invalid value for "+field)
		return nil, false
	}
	return value, true
}

func readIssueUUID(w http.ResponseWriter, field string, raw json.RawMessage) (*pgtype.UUID, bool) {
	var id *uuid.UUID
	if err := json.Unmarshal(raw, &id); err != nil {
		writeValidationError(w, field, "expected a UUID or null")
		return nil, false
	}
	if id == nil {
		return &pgtype.UUID{}, true
	}
	return &pgtype.UUID{Bytes: *id, Valid: true}, true
}

func readIssueList(w http.ResponseWriter, r *http.Request) (service.IssueListInput, bool) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeValidationError(w, "", "invalid query string")
		return service.IssueListInput{}, false
	}
	var in service.IssueListInput
	for key, entries := range values {
		if key == "status_key" {
			in.StatusKeys = entries
			continue
		}
		value := entries[0]
		if len(entries) != 1 || (value == "" && key != "q") {
			writeValidationError(w, key, "expected one value for "+key)
			return service.IssueListInput{}, false
		}
		var id *pgtype.UUID
		switch key {
		case "project_id":
			in.WithoutProject = value == "none"
			if !in.WithoutProject {
				id = &in.ProjectID
			}
		case "assignee":
			in.WithoutAssignee = value == "none"
			if !in.WithoutAssignee {
				var ok bool
				in.AssigneeType, value, ok = strings.Cut(value, ":")
				if !ok || (in.AssigneeType != "member" && in.AssigneeType != "agent" && in.AssigneeType != "squad") {
					writeValidationError(w, key, "expected member:<id>, agent:<id>, squad:<id>, or none")
					return service.IssueListInput{}, false
				}
				id = &in.AssigneeID
			}
		case "creator":
			var ok bool
			in.CreatorType, value, ok = strings.Cut(value, ":")
			if !ok || (in.CreatorType != "member" && in.CreatorType != "agent") {
				writeValidationError(w, key, "expected member:<id> or agent:<id>")
				return service.IssueListInput{}, false
			}
			id = &in.CreatorID
		case "label_id":
			id = &in.LabelID
		case "parent_id":
			id = &in.ParentID
		case "priority":
			in.Priority = value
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
			*id = pgtype.UUID{Bytes: parsed, Valid: true}
		}
	}
	return in, true
}

func (h *Handler) createIssue(w http.ResponseWriter, r *http.Request) {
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

func (h *Handler) getIssue(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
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
	issue, err := h.issues.Update(r.Context(), ws.ID, chi.URLParam(r, "issue"), in)
	if err != nil {
		h.writeIssueError(w, "update issue", err)
		return
	}
	if in.DescriptionAttachmentIDs != nil {
		h.attachments.Kick()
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
	if !h.readJSON(w, r, &fields, func() {
		writeValidationError(w, "", "expected a JSON object with move fields")
	}) {
		return
	}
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
		case "before_id", "after_id":
			id, ok := readIssueUUID(w, field, raw)
			if !ok {
				return
			}
			if field == "before_id" {
				in.BeforeID = issueUUIDPointer(*id)
			} else {
				in.AfterID = issueUUIDPointer(*id)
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
			in.Delivery.CommentID = issueUUIDPointer(*value)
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
		Rebalanced bool `json:"rebalanced"`
	}{issueResponse: toIssueResponse(result.Issue), Rebalanced: result.Rebalanced})
}

func (h *Handler) listIssueChildren(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	children, truncated, err := h.issues.Children(r.Context(), ws.ID, chi.URLParam(r, "issue"))
	if err != nil {
		h.writeIssueError(w, "list issue children", err)
		return
	}
	if truncated {
		w.Header().Set("X-Baton-Truncated", "true")
	}
	out := make([]issueResponse, 0, len(children))
	for _, row := range children {
		out = append(out, toIssueResponse(row))
	}
	writeJSON(w, http.StatusOK, struct {
		Issues []issueResponse `json:"issues"`
	}{Issues: out})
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
	if truncated {
		w.Header().Set("X-Baton-Truncated", "true")
	}
	out := make([]issueActivityResponse, 0, len(rows))
	for _, row := range rows {
		out = append(out, issueActivityResponse{
			ID: row.PublicID, IssueID: row.IssueID, Actor: projectPerson{Type: row.ActorType, ID: row.ActorID},
			Action: row.Action, Details: row.Details, CreatedAt: row.CreatedAt,
		})
	}
	writeJSON(w, http.StatusOK, struct {
		Activities []issueActivityResponse `json:"activities"`
	}{Activities: out})
}

func (h *Handler) writeIssueError(w http.ResponseWriter, action string, err error) {
	var validation service.ErrValidation
	var stale service.ErrStaleRevision
	switch {
	case errors.Is(err, service.ErrReviewRequired):
		writeError(w, http.StatusConflict, "review_required", err.Error())
	case errors.Is(err, service.ErrReviewConflict):
		writeError(w, http.StatusConflict, "review_conflict", err.Error())
	case errors.Is(err, service.ErrReviewForbidden):
		writeError(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.As(err, &validation):
		writeValidationError(w, validation.Field, validation.Message)
	case errors.Is(err, service.ErrIssueNotFound), errors.Is(err, service.ErrDependencyNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, service.ErrRunTokenRevoked):
		writeError(w, http.StatusUnauthorized, "unauthorized", "unauthorized")
	case errors.Is(err, service.ErrIssueDeleteForbidden), errors.Is(err, service.ErrRunForbidden):
		writeError(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, service.ErrWorkflowStepMoved):
		writeError(w, http.StatusConflict, "workflow_step_moved", err.Error())
	case errors.Is(err, service.ErrStatusNotInWorkflow):
		writeError(w, http.StatusConflict, "status_not_in_workflow", err.Error())
	case errors.Is(err, service.ErrStaleNeighbours):
		writeError(w, http.StatusConflict, "stale_neighbours", err.Error())
	case errors.Is(err, service.ErrDependencyCycle):
		writeError(w, http.StatusConflict, "dependency_cycle", err.Error())
	case errors.Is(err, service.ErrDependencyExists):
		writeError(w, http.StatusConflict, "dependency_exists", err.Error())
	case errors.Is(err, service.ErrParentCycle):
		writeError(w, http.StatusConflict, "parent_cycle", err.Error())
	case errors.As(err, &stale):
		type currentIssueText struct {
			Title       string `json:"title"`
			Description string `json:"description"`
			Revision    int32  `json:"revision"`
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
			Current: currentIssueText{Title: stale.Title, Description: stale.Description, Revision: stale.Revision},
		}})
	default:
		h.internalError(w, action, err)
	}
}
