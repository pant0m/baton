package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
	"baton/server/pkg/db/pgconv"
)

type commentResponse struct {
	ID          uuid.UUID                        `json:"id"`
	IssueID     uuid.UUID                        `json:"issue_id"`
	RootID      *uuid.UUID                       `json:"root_id"`
	ReplyToID   *uuid.UUID                       `json:"reply_to_id"`
	SourceRunID *uuid.UUID                       `json:"source_run_id,omitempty"`
	Author      projectPerson                    `json:"author"`
	Body        string                           `json:"body"`
	IsNote      bool                             `json:"is_note"`
	Mentions    []projectPerson                  `json:"mentions"`
	Revision    int32                            `json:"revision"`
	Deleted     bool                             `json:"deleted"`
	ResolvedAt  *time.Time                       `json:"resolved_at"`
	ResolvedBy  *uuid.UUID                       `json:"resolved_by"`
	PinnedAt    *time.Time                       `json:"pinned_at"`
	PinnedBy    *projectPerson                   `json:"pinned_by"`
	Reactions   []service.CommentReactionSummary `json:"reactions"`
	Steering    []service.CommentSteerReceipt    `json:"steering,omitempty"`
	CreatedAt   time.Time                        `json:"created_at"`
	UpdatedAt   time.Time                        `json:"updated_at"`
	Attachments []attachmentResponse             `json:"attachments"`
}

func toCommentResponse(row service.Comment) commentResponse {
	mentions := make([]projectPerson, 0, len(row.Mentions))
	for _, mention := range row.Mentions {
		mentions = append(mentions, projectPerson{Type: mention.Type, ID: mention.ID})
	}
	reactions := row.Reactions
	if reactions == nil {
		reactions = []service.CommentReactionSummary{}
	}
	var pinnedBy *projectPerson
	if row.PinnedByType.Valid && row.PinnedByID.Valid {
		pinnedBy = &projectPerson{Type: row.PinnedByType.String, ID: row.PinnedByID.Bytes}
	}
	return commentResponse{
		ID: row.ID, IssueID: row.IssueID, RootID: pgconv.PtrUUID(row.RootID), ReplyToID: pgconv.PtrUUID(row.ReplyToID),
		SourceRunID: pgconv.PtrUUID(row.SourceRunID),
		Author:      projectPerson{Type: row.AuthorType, ID: row.AuthorID}, Body: service.NeutralDocMentions(row.Body), IsNote: row.IsNote,
		Mentions: mentions, Revision: row.Revision, Deleted: row.DeletedAt.Valid,
		ResolvedAt: pgconv.PtrTimestamptz(row.ResolvedAt), ResolvedBy: pgconv.PtrUUID(row.ResolvedBy),
		PinnedAt: pgconv.PtrTimestamptz(row.PinnedAt), PinnedBy: pinnedBy,
		Reactions: reactions, Steering: row.Steering, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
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
	out := make([]commentResponse, 0, len(rows))
	for _, row := range rows {
		out = append(out, toCommentResponse(row))
	}
	writeTruncatedJSON(w, http.StatusOK, truncated, struct {
		Comments []commentResponse `json:"comments"`
	}{Comments: out})
}

func (h *Handler) createComment(w http.ResponseWriter, r *http.Request) {
	var fields map[string]json.RawMessage
	if !h.readCollaborationJSON(w, r, &fields, 2<<20) {
		return
	}
	dropUnknownJSONFields(r, fields, "body", "reply_to_id", "attachment_ids", "client_op_id", "busy_actions", "steer_agent_id", "is_note", "top_level")
	if !allowRunFields(w, r, fields, "body", "reply_to_id", "attachment_ids", "client_op_id", "busy_actions", "steer_agent_id", "is_note", "top_level") {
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
				message = attachmentIDsDecodeMessage(field, raw)
			}
			writeValidationError(w, field, message)
			return
		}
	}
	for field, dst := range map[string]*bool{"is_note": &in.IsNote, "top_level": &in.TopLevel} {
		if raw, present := fields[field]; present {
			value, ok := readIssueValue[bool](w, field, raw)
			if !ok {
				return
			}
			*dst = *value
		}
	}
	if _, supplied := fields["client_op_id"]; supplied && in.ClientOpID == "" {
		writeValidationError(w, "client_op_id", "expected a nonempty string")
		return
	}
	if _, supplied := fields["busy_actions"]; supplied && in.BusyActions == nil {
		writeValidationError(w, "busy_actions", "expected an object")
		return
	}
	if raw, supplied := fields["steer_agent_id"]; supplied {
		ref, ok := readIssueValue[string](w, "steer_agent_id", raw)
		if !ok {
			return
		}
		in.SteerAgent = ref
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
		Delivery      string               `json:"delivery,omitempty"`
	}{toCommentResponse(out.Comment), runs, toRunInputResponses(out.RunInputs), out.Delivery})
}

func (h *Handler) editComment(w http.ResponseWriter, r *http.Request) {
	id, ok := readValidatedID(w, r, "id", "expected a UUID")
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
	id, ok := readValidatedID(w, r, "id", "expected a UUID")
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

func (h *Handler) resolveComment(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrCommentNotFound)
	if !ok {
		return
	}
	var data struct {
		Resolved *bool `json:"resolved"`
	}
	if !h.readCollaborationJSON(w, r, &data, 8<<10) {
		return
	}
	if data.Resolved == nil {
		writeValidationError(w, "resolved", "resolved is required")
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "resolve comment", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	row, err := h.comments.Resolve(r.Context(), ws.ID, chi.URLParam(r, "issue"), id, actor, *data.Resolved)
	if err != nil {
		h.writeCommentError(w, "resolve comment", err)
		return
	}
	writeJSON(w, http.StatusOK, toCommentResponse(row))
}

func (h *Handler) pinComment(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrCommentNotFound)
	if !ok {
		return
	}
	var data struct {
		Pinned *bool `json:"pinned"`
	}
	if !h.readCollaborationJSON(w, r, &data, 8<<10) {
		return
	}
	if data.Pinned == nil {
		writeValidationError(w, "pinned", "pinned is required")
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "pin comment", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	row, err := h.comments.Pin(r.Context(), ws.ID, chi.URLParam(r, "issue"), id, actor, *data.Pinned)
	if err != nil {
		h.writeCommentError(w, "pin comment", err)
		return
	}
	writeJSON(w, http.StatusOK, toCommentResponse(row))
}

func (h *Handler) toggleCommentReaction(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrCommentNotFound)
	if !ok {
		return
	}
	var data struct {
		Emoji string `json:"emoji"`
	}
	if !h.readCollaborationJSON(w, r, &data, 8<<10) {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	reactions, err := h.comments.ToggleReaction(r.Context(), ws.ID, chi.URLParam(r, "issue"), id, member.UserID, data.Emoji)
	if err != nil {
		h.writeCommentError(w, "toggle comment reaction", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Reactions []service.CommentReactionSummary `json:"reactions"`
	}{Reactions: reactions})
}

func (h *Handler) deleteCommentReaction(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrCommentNotFound)
	if !ok {
		return
	}
	rawEmoji := chi.URLParam(r, "emoji")
	if rawEmoji != "" {
		if unescaped, err := url.PathUnescape(rawEmoji); err == nil {
			rawEmoji = unescaped
		}
	} else {
		rawEmoji = r.URL.Query().Get("emoji")
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	reactions, err := h.comments.RemoveReaction(r.Context(), ws.ID, chi.URLParam(r, "issue"), id, member.UserID, rawEmoji)
	if err != nil {
		h.writeCommentError(w, "remove comment reaction", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Reactions []service.CommentReactionSummary `json:"reactions"`
	}{Reactions: reactions})
}

func attachmentIDsDecodeMessage(field string, raw json.RawMessage) string {
	var rawStrings []string
	if json.Unmarshal(raw, &rawStrings) == nil && rawStrings != nil {
		for _, item := range rawStrings {
			if _, err := uuid.Parse(item); err != nil {
				return service.AttachmentRawIDError(field, item).Message
			}
		}
	}
	return service.AttachmentIDsError(field).Message
}

func (h *Handler) readCommentJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	return h.decodeJSONLimit(w, r, dst, 2<<20, func(err error) {
		writeJSONDecodeError(w, err, "", "expected a JSON object with comment fields")
	})
}

func (h *Handler) writeCommentError(w http.ResponseWriter, action string, err error) {
	var stale service.ErrStaleCommentRevision
	if errors.As(err, &stale) {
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
		return
	}
	h.writeServiceError(w, action, err,
		notFoundError(service.ErrCommentNotFound),
		notFoundError(service.ErrIssueNotFound),
		forbiddenError(service.ErrCommentForbidden),
		forbiddenError(service.ErrRunForbidden),
		conflictError(service.ErrCommentDeleted, "comment_deleted"),
		conflictError(service.ErrPinnedCommentLimit, "pinned_comment_limit"),
	)
}

func (h *Handler) previewCommentRouting(w http.ResponseWriter, r *http.Request) {
	var fields map[string]json.RawMessage
	if !h.readCollaborationJSON(w, r, &fields, 2<<20) {
		return
	}
	body, ok := readIssueValue[string](w, "body", fields["body"])
	if !ok {
		return
	}
	in := service.CommentPreviewInput{Body: *body}
	for field, raw := range fields {
		switch field {
		case "body":
		case "reply_to_id":
			var id uuid.UUID
			if err := json.Unmarshal(raw, &id); err != nil || id == uuid.Nil {
				writeValidationError(w, field, "expected a UUID")
				return
			}
			in.ReplyToID = &id
		default:
			writeValidationError(w, field, "unknown comment preview field")
			return
		}
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "preview comment routing", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	recipients, err := h.comments.PreviewRouting(r.Context(), ws.ID, chi.URLParam(r, "issue"), actor, in)
	if err != nil {
		h.writeCommentError(w, "preview comment routing", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Recipients []service.CommentPreviewRecipient `json:"recipients"`
	}{recipients})
}
