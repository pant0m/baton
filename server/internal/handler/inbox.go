package handler

import (
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

func (h *Handler) inboxRoutes(scoped chi.Router) {
	scoped.Get("/api/inbox", h.listInbox)
	scoped.Get("/api/inbox/count", h.getInboxCount)
	scoped.Post("/api/inbox/read-all", h.markAllInboxRead)
	scoped.Post("/api/inbox/archive-all", h.archiveAllInbox)
	scoped.Post("/api/inbox/{id}/read", h.markInboxRead)
	scoped.Post("/api/inbox/{id}/unread", h.markInboxUnread)
	scoped.Post("/api/inbox/{id}/archive", h.archiveInboxItem)
	scoped.Post("/api/inbox/{id}/unarchive", h.unarchiveInboxItem)
	scoped.Post("/api/inbox/{id}/snooze", h.snoozeInboxItem)
	scoped.Post("/api/inbox/{id}/unsnooze", h.unsnoozeInboxItem)
}

func (h *Handler) getInboxCount(w http.ResponseWriter, r *http.Request) {
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	userID, ok := requireOriginatorUserID(w, r, member, "access a member inbox")
	if !ok {
		return
	}
	count, err := h.inbox.Count(r.Context(), ws.ID, userID)
	if err != nil {
		h.writeInboxError(w, "count unread inbox", err)
		return
	}
	writeJSON(w, http.StatusOK, count)
}

func (h *Handler) writeInboxError(w http.ResponseWriter, action string, err error) {
	h.writeServiceError(w, action, err,
		notFoundError(service.ErrInboxItemNotFound),
		notFoundError(service.ErrIssueNotFound),
		forbiddenError(service.ErrRunForbidden),
	)
}

func (h *Handler) listInbox(w http.ResponseWriter, r *http.Request) {
	values, ok := readCollaborationQuery(w, r, "tab", "limit")
	if !ok {
		return
	}
	tab := values.Get("tab")
	var limit int32 = 50
	if raw := values.Get("limit"); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 32)
		if err != nil || parsed < 1 || parsed > 200 {
			writeValidationError(w, "limit", "limit must be 1 to 200")
			return
		}
		limit = int32(parsed)
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	userID, ok := requireOriginatorUserID(w, r, member, "access a member inbox")
	if !ok {
		return
	}
	res, err := h.inbox.List(r.Context(), ws.ID, userID, tab, limit)
	if err != nil {
		h.writeInboxError(w, "list inbox", err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (h *Handler) markInboxRead(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrInboxItemNotFound)
	if !ok {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	userID, ok := requireOriginatorUserID(w, r, member, "access a member inbox")
	if !ok {
		return
	}
	item, err := h.inbox.MarkRead(r.Context(), ws.ID, userID, id)
	if err != nil {
		h.writeInboxError(w, "mark inbox item read", err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (h *Handler) markInboxUnread(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrInboxItemNotFound)
	if !ok {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	userID, ok := requireOriginatorUserID(w, r, member, "access a member inbox")
	if !ok {
		return
	}
	item, err := h.inbox.MarkUnread(r.Context(), ws.ID, userID, id)
	if err != nil {
		h.writeInboxError(w, "mark inbox item unread", err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (h *Handler) archiveInboxItem(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrInboxItemNotFound)
	if !ok {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	userID, ok := requireOriginatorUserID(w, r, member, "access a member inbox")
	if !ok {
		return
	}
	item, err := h.inbox.Archive(r.Context(), ws.ID, userID, id)
	if err != nil {
		h.writeInboxError(w, "archive inbox item", err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (h *Handler) unarchiveInboxItem(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrInboxItemNotFound)
	if !ok {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	userID, ok := requireOriginatorUserID(w, r, member, "access a member inbox")
	if !ok {
		return
	}
	item, err := h.inbox.Unarchive(r.Context(), ws.ID, userID, id)
	if err != nil {
		h.writeInboxError(w, "unarchive inbox item", err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (h *Handler) snoozeInboxItem(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrInboxItemNotFound)
	if !ok {
		return
	}
	var in struct {
		Until string `json:"until"`
	}
	if !h.readCollaborationJSON(w, r, &in, 8<<10) {
		return
	}
	until, err := time.Parse(time.RFC3339, in.Until)
	if err != nil {
		writeValidationError(w, "until", "until must be a valid RFC3339 timestamp")
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	userID, ok := requireOriginatorUserID(w, r, member, "access a member inbox")
	if !ok {
		return
	}
	item, err := h.inbox.Snooze(r.Context(), ws.ID, userID, id, until)
	if err != nil {
		h.writeInboxError(w, "snooze inbox item", err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (h *Handler) unsnoozeInboxItem(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrInboxItemNotFound)
	if !ok {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	userID, ok := requireOriginatorUserID(w, r, member, "access a member inbox")
	if !ok {
		return
	}
	item, err := h.inbox.Unsnooze(r.Context(), ws.ID, userID, id)
	if err != nil {
		h.writeInboxError(w, "unsnooze inbox item", err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (h *Handler) markAllInboxRead(w http.ResponseWriter, r *http.Request) {
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	userID, ok := requireOriginatorUserID(w, r, member, "access a member inbox")
	if !ok {
		return
	}
	marked, err := h.inbox.MarkAllRead(r.Context(), ws.ID, userID)
	if err != nil {
		h.writeInboxError(w, "mark all inbox read", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Marked int64 `json:"marked"`
	}{Marked: marked})
}

func (h *Handler) archiveAllInbox(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Tab string   `json:"tab"`
		IDs []string `json:"ids"`
	}
	if !h.readCollaborationJSON(w, r, &in, 64<<10) {
		return
	}
	ids := make([]uuid.UUID, 0, len(in.IDs))
	for _, raw := range in.IDs {
		id, err := uuid.Parse(raw)
		if err != nil {
			writeValidationError(w, "ids", "ids must be inbox item ids")
			return
		}
		ids = append(ids, id)
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	userID, ok := requireOriginatorUserID(w, r, member, "access a member inbox")
	if !ok {
		return
	}
	archived, err := h.inbox.ArchiveAll(r.Context(), ws.ID, userID, in.Tab, ids)
	if err != nil {
		h.writeInboxError(w, "archive all inbox", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Archived int64 `json:"archived"`
	}{Archived: archived})
}

type snoozeIssueRequest struct {
	Until string `json:"until"`
}

func (h *Handler) snoozeIssue(w http.ResponseWriter, r *http.Request) {
	in, ok := readStrictJSONObject[snoozeIssueRequest](h, w, r, 8<<10)
	if !ok {
		return
	}
	until, err := time.Parse(time.RFC3339, in.Until)
	if err != nil {
		writeValidationError(w, "until", "until must be a valid RFC3339 timestamp")
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	userID, ok := requireOriginatorUserID(w, r, member, "snooze an issue")
	if !ok {
		return
	}
	res, err := h.inbox.SnoozeIssue(r.Context(), ws.ID, userID, chi.URLParam(r, "issue"), until)
	if err != nil {
		h.writeInboxError(w, "snooze issue", err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (h *Handler) unsnoozeIssue(w http.ResponseWriter, r *http.Request) {
	if !h.readEmptyJSONObject(w, r) {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	userID, ok := requireOriginatorUserID(w, r, member, "unsnooze an issue")
	if !ok {
		return
	}
	res, err := h.inbox.UnsnoozeIssue(r.Context(), ws.ID, userID, chi.URLParam(r, "issue"))
	if err != nil {
		h.writeInboxError(w, "unsnooze issue", err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
