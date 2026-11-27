package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

type commentResponse struct {
	ID          uuid.UUID            `json:"id"`
	IssueID     uuid.UUID            `json:"issue_id"`
	RootID      *uuid.UUID           `json:"root_id"`
	ReplyToID   *uuid.UUID           `json:"reply_to_id"`
	Author      projectPerson        `json:"author"`
	Body        string               `json:"body"`
	IsNote      bool                 `json:"is_note"`
	Mentions    []projectPerson      `json:"mentions"`
	Revision    int32                `json:"revision"`
	Deleted     bool                 `json:"deleted"`
	CreatedAt   time.Time            `json:"created_at"`
	UpdatedAt   time.Time            `json:"updated_at"`
	Attachments []attachmentResponse `json:"attachments"`
}

func toCommentResponse(row service.Comment) commentResponse {
	mentions := make([]projectPerson, 0, len(row.Mentions))
	for _, mention := range row.Mentions {
		mentions = append(mentions, projectPerson{Type: mention.Type, ID: mention.ID})
	}
	return commentResponse{
		ID: row.ID, IssueID: row.IssueID, RootID: issueUUIDPointer(row.RootID), ReplyToID: issueUUIDPointer(row.ReplyToID),
		Author: projectPerson{Type: row.AuthorType, ID: row.AuthorID}, Body: row.Body, IsNote: row.IsNote,
		Mentions: mentions, Revision: row.Revision, Deleted: row.DeletedAt.Valid, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
		Attachments: toAttachmentResponses(row.Attachments),
	}
}

func (h *Handler) listComments(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	rows, truncated, err := h.comments.List(r.Context(), ws.ID, chi.URLParam(r, "issue"))
	if err != nil {
		h.writeCommentError(w, "list issue comments", err)
		return
	}
	if truncated {
		w.Header().Set("X-Baton-Truncated", "true")
	}
	out := make([]commentResponse, 0, len(rows))
	for _, row := range rows {
		out = append(out, toCommentResponse(row))
	}
	writeJSON(w, http.StatusOK, struct {
		Comments []commentResponse `json:"comments"`
	}{Comments: out})
}

func (h *Handler) createComment(w http.ResponseWriter, r *http.Request) {
	var fields map[string]json.RawMessage
	if !h.readCollaborationJSON(w, r, &fields, 2<<20) ||
		!allowRunFields(w, r, fields, "body", "reply_to_id", "client_op_id", "busy_actions") {
		return
	}
	var in service.CreateCommentInput
	for field, dst := range map[string]any{
		"body": &in.Body, "reply_to_id": &in.ReplyToID, "attachment_ids": &in.AttachmentIDs,
		"client_op_id": &in.ClientOpID, "busy_actions": &in.BusyActions,
	} {
		if raw, present := fields[field]; present && json.Unmarshal(raw, dst) != nil {
			message := "invalid comment field"
			if field == "attachment_ids" {
				message = service.AttachmentIDsError(field).Message
			}
			writeCollaborationValidation(w, field, message)
			return
		}
	}
	if _, supplied := fields["client_op_id"]; supplied && in.ClientOpID == "" {
		writeCollaborationValidation(w, "client_op_id", "expected a nonempty string")
		return
	}
	if _, supplied := fields["busy_actions"]; supplied && in.BusyActions == nil {
		writeCollaborationValidation(w, "busy_actions", "expected an object")
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "create comment", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	out, err := h.comments.CreateWithRouting(r.Context(), ws.ID, chi.URLParam(r, "issue"), actor, in)
	if err != nil {
		if !writeCollaborationError(w, err) {
			h.writeCommentError(w, "create comment", err)
		}
		return
	}
	status := http.StatusCreated
	if out.Replayed {
		status = http.StatusOK
	}
	runs := make([]runSummaryResponse, 0, len(out.TriggeredRuns))
	for _, run := range out.TriggeredRuns {
		runs = append(runs, toRunSummaryResponse(run))
	}
	writeJSON(w, status, struct {
		Comment       commentResponse      `json:"comment"`
		TriggeredRuns []runSummaryResponse `json:"triggered_runs"`
		RunInputs     []runInputResponse   `json:"run_inputs"`
	}{toCommentResponse(out.Comment), runs, toRunInputResponses(out.RunInputs)})
}

func (h *Handler) editComment(w http.ResponseWriter, r *http.Request) {
	id, ok := readCommentID(w, r)
	if !ok {
		return
	}
	var data struct {
		Body     string `json:"body"`
		Revision *int32 `json:"revision"`
	}
	if !h.readCommentJSON(w, r, &data) {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "edit comment", err)
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	row, err := h.comments.Edit(r.Context(), ws.ID, id, actor, member.Role, service.EditCommentInput(data))
	if err != nil {
		h.writeCommentError(w, "edit comment", err)
		return
	}
	writeJSON(w, http.StatusOK, toCommentResponse(row))
}

func (h *Handler) deleteComment(w http.ResponseWriter, r *http.Request) {
	id, ok := readCommentID(w, r)
	if !ok {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "delete comment", err)
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.comments.Delete(r.Context(), ws.ID, id, actor, member.Role); err != nil {
		h.writeCommentError(w, "delete comment", err)
		return
	}
	h.attachments.Kick()
	w.WriteHeader(http.StatusNoContent)
}

func readCommentID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeValidationError(w, "id", "expected a UUID")
		return uuid.Nil, false
	}
	return id, true
}

func (h *Handler) readCommentJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	return h.decodeJSONLimit(w, r, dst, 2<<20, func(err error) {
		var malformed *json.UnmarshalTypeError
		field := ""
		if errors.As(err, &malformed) {
			field = malformed.Field
		}
		writeValidationError(w, field, "expected a JSON object with comment fields")
	})
}

func (h *Handler) writeCommentError(w http.ResponseWriter, action string, err error) {
	var validation service.ErrValidation
	var stale service.ErrStaleCommentRevision
	switch {
	case errors.As(err, &validation):
		writeValidationError(w, validation.Field, validation.Message)
	case errors.Is(err, service.ErrCommentNotFound), errors.Is(err, service.ErrIssueNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, service.ErrRunTokenRevoked):
		writeError(w, http.StatusUnauthorized, "unauthorized", "unauthorized")
	case errors.Is(err, service.ErrCommentForbidden), errors.Is(err, service.ErrRunForbidden):
		writeError(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, service.ErrCommentDeleted):
		writeError(w, http.StatusConflict, "comment_deleted", err.Error())
	case errors.As(err, &stale):
		type currentComment struct {
			Body     string `json:"body"`
			Revision int32  `json:"revision"`
		}
		type detail struct {
			Code    string         `json:"code"`
			Message string         `json:"message"`
			Current currentComment `json:"current"`
		}
		writeJSON(w, http.StatusConflict, struct {
			Error detail `json:"error"`
		}{Error: detail{
			Code: "stale_revision", Message: stale.Error(),
			Current: currentComment{Body: stale.Body, Revision: stale.Revision},
		}})
	default:
		h.internalError(w, action, err)
	}
}
