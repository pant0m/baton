package handler

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"baton/server/internal/middleware"
)

func (h *Handler) listIssueDependencies(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	result, err := h.issues.Dependencies(r.Context(), ws.ID, chi.URLParam(r, "issue"))
	if err != nil {
		h.writeIssueError(w, "list issue dependencies", err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *Handler) addIssueDependency(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Blocker string `json:"blocker"`
	}
	if !h.readJSON(w, r, &in, func() {
		writeValidationError(w, "blocker", "expected an issue identifier or ID")
	}) {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.issues.AddDependency(r.Context(), ws.ID, chi.URLParam(r, "issue"), in.Blocker); err != nil {
		h.writeIssueError(w, "add issue dependency", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) removeIssueDependency(w http.ResponseWriter, r *http.Request) {
	blocker, err := uuid.Parse(chi.URLParam(r, "blocker_id"))
	if err != nil {
		writeValidationError(w, "blocker_id", "expected a UUID")
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.issues.RemoveDependency(r.Context(), ws.ID, chi.URLParam(r, "issue"), blocker); err != nil {
		h.writeIssueError(w, "remove issue dependency", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
