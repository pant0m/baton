package handler

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

func (h *Handler) listIssueSummons(w http.ResponseWriter, r *http.Request) {
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	out, err := h.issues.ListSummons(r.Context(), ws.ID, member.UserID, chi.URLParam(r, "issue"))
	if err != nil {
		h.writeIssueError(w, "list issue summons", err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, struct {
		Summons []service.IssueSummon `json:"summons"`
	}{out})
}

func (h *Handler) summonIssue(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Target service.Actor `json:"target"`
		Prompt string        `json:"prompt"`
	}
	if !h.readCollaborationJSON(w, r, &in, 2<<20) {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	out, err := h.issues.Summon(r.Context(), h.chats, ws.ID, member.UserID, chi.URLParam(r, "issue"), in.Target, in.Prompt)
	if err != nil {
		h.collaborationError(w, "summon issue", err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}
