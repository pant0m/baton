package handler

import (
	"errors"
	"net/http"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

func (h *Handler) getMessageIssueDraft(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrMessageDraftNotFound)
	if !ok {
		return
	}
	ws, m, _ := middleware.WorkspaceFrom(r.Context())
	d, err := h.imChannels.GetDraft(r.Context(), ws.ID, m.UserID, id)
	if err != nil {
		h.writeDraftError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, d)
}

func (h *Handler) confirmMessageIssueDraft(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrMessageDraftNotFound)
	if !ok {
		return
	}
	in, ok := h.readIssueInput(w, r)
	if !ok {
		return
	}
	ws, m, _ := middleware.WorkspaceFrom(r.Context())
	issue, err := h.imChannels.ConfirmDraft(r.Context(), ws.ID, m.UserID, id, in)
	if err != nil {
		h.writeDraftError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, toIssueDetailResponse(issue))
}

func (h *Handler) discardMessageIssueDraft(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrMessageDraftNotFound)
	if !ok {
		return
	}
	if _, ok := h.readPersonalMessagingFields(w, r); !ok {
		return
	}
	ws, m, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.imChannels.DiscardDraft(r.Context(), ws.ID, m.UserID, id); err != nil {
		h.writeDraftError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) writeDraftError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, service.ErrMessageDraftNotFound):
		writeError(w, http.StatusNotFound, "not_found", service.ErrMessageDraftNotFound.Error())
	case errors.Is(err, service.ErrMessageDraftProcessed):
		writeError(w, http.StatusConflict, "draft_processed", service.ErrMessageDraftProcessed.Error())
	default:
		h.writeIssueError(w, "process message task draft", err)
	}
}
