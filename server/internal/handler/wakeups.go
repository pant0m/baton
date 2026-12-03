package handler

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

func (h *Handler) wakeupRoutes(actor chi.Router) {
	actor.Get("/api/issues/{issue}/wakeups", h.listIssueWakeups)
	actor.With(allowUnknownWakeupCLIFields).Post("/api/issues/{issue}/wakeups", h.createIssueWakeup)
	actor.Get("/api/chats/{id}/wakeups", h.listChatWakeups)
	actor.With(allowUnknownWakeupCLIFields).Post("/api/chats/{id}/wakeups", h.createChatWakeup)
	actor.With(allowUnknownWakeupCLIFields).Patch("/api/wakeups/{id}", h.updateWakeup)
	actor.With(allowUnknownWakeupCLIFields).Post("/api/wakeups/{id}/checkin", h.checkinWakeup)
	actor.Delete("/api/wakeups/{id}", h.deleteWakeup)
}

// The CLI and server upgrade independently. Browser requests decode strictly so
// a misspelled condition cannot silently create a time wakeup.
func allowUnknownWakeupCLIFields(next http.Handler) http.Handler {
	cli := allowUnknownJSONFields(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, fromPAT := middleware.AccessTokenFrom(r.Context())
		_, fromRun := middleware.RunPrincipalFrom(r.Context())
		if fromPAT || fromRun {
			cli.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (h *Handler) writeWakeupError(w http.ResponseWriter, action string, err error) {
	if writeCollaborationError(w, err) {
		return
	}
	h.writeServiceError(w, action, err,
		notFoundError(service.ErrWakeupNotFound),
		notFoundError(service.ErrIssueNotFound),
		notFoundError(service.ErrChatNotFound),
		forbiddenError(service.ErrRunForbidden),
		forbiddenError(service.ErrRunTokenRevoked),
		conflictError(service.ErrWakeupNotPending, "wakeup_not_pending"),
		conflictError(service.ErrWakeupUnavailable, "wakeup_unavailable"),
		conflictError(service.ErrChatArchived, "chat_archived"),
		conflictError(service.ErrAgentAlreadyArchived, "agent_already_archived"),
	)
}

func (h *Handler) listIssueWakeups(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	rows, err := h.wakeups.ListForIssue(r.Context(), ws.ID, chi.URLParam(r, "issue"))
	if err != nil {
		h.writeWakeupError(w, "list issue wakeups", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Wakeups []service.Wakeup `json:"wakeups"`
	}{Wakeups: rows})
}

func (h *Handler) createIssueWakeup(w http.ResponseWriter, r *http.Request) {
	var in service.CreateIssueWakeupInput
	if !h.readCollaborationJSON(w, r, &in, 64<<10) {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "create issue wakeup", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	row, err := h.wakeups.CreateForIssue(r.Context(), ws.ID, chi.URLParam(r, "issue"), actor, in)
	if err != nil {
		h.writeWakeupError(w, "create issue wakeup", err)
		return
	}
	writeJSON(w, http.StatusCreated, row)
}

func (h *Handler) listChatWakeups(w http.ResponseWriter, r *http.Request) {
	chatID, ok := readResourceIDWith(w, r, "id", service.ErrChatNotFound)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	rows, err := h.wakeups.ListForChat(r.Context(), ws.ID, chatID)
	if err != nil {
		h.writeWakeupError(w, "list chat wakeups", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Wakeups []service.Wakeup `json:"wakeups"`
	}{Wakeups: rows})
}

func (h *Handler) createChatWakeup(w http.ResponseWriter, r *http.Request) {
	chatID, ok := readResourceIDWith(w, r, "id", service.ErrChatNotFound)
	if !ok {
		return
	}
	var in service.CreateChatWakeupInput
	if !h.readCollaborationJSON(w, r, &in, 64<<10) {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "create chat wakeup", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	row, err := h.wakeups.CreateForChat(r.Context(), ws.ID, chatID, actor, in)
	if err != nil {
		h.writeWakeupError(w, "create chat wakeup", err)
		return
	}
	writeJSON(w, http.StatusCreated, row)
}

func (h *Handler) updateWakeup(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrWakeupNotFound)
	if !ok {
		return
	}
	var in service.UpdateWakeupInput
	if !h.readCollaborationJSON(w, r, &in, 64<<10) {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "update wakeup", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	row, err := h.wakeups.Update(r.Context(), ws.ID, id, actor, in)
	if err != nil {
		h.writeWakeupError(w, "update wakeup", err)
		return
	}
	writeJSON(w, http.StatusOK, row)
}

func (h *Handler) checkinWakeup(w http.ResponseWriter, r *http.Request) {
	rawID := chi.URLParam(r, "id")
	var wakeupID uuid.UUID
	if rawID != "current" {
		var ok bool
		wakeupID, ok = readResourceIDWith(w, r, "id", service.ErrWakeupNotFound)
		if !ok {
			return
		}
	}
	var in struct {
		Note string `json:"note"`
	}
	if r.ContentLength != 0 {
		if !h.readCollaborationJSON(w, r, &in, 16<<10) {
			return
		}
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	res, err := h.wakeups.Checkin(r.Context(), ws.ID, wakeupID, in.Note)
	if err != nil {
		h.writeWakeupError(w, "checkin wakeup", err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (h *Handler) deleteWakeup(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrWakeupNotFound)
	if !ok {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "delete wakeup", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.wakeups.Delete(r.Context(), ws.ID, id, actor); err != nil {
		h.writeWakeupError(w, "delete wakeup", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Deleted bool `json:"deleted"`
	}{Deleted: true})
}
