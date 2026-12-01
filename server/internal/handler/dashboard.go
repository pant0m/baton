package handler

import (
	"net/http"

	"github.com/google/uuid"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

func (h *Handler) getDashboardSummary(w http.ResponseWriter, r *http.Request) {
	values, ok := readCollaborationQuery(w, r, "range", "project_id")
	if !ok {
		return
	}
	var projectID *uuid.UUID
	if rawProj := values.Get("project_id"); rawProj != "" {
		parsed, err := uuid.Parse(rawProj)
		if err != nil || parsed == uuid.Nil {
			writeValidationError(w, "project_id", "expected a valid project UUID")
			return
		}
		projectID = &parsed
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	summary, err := h.dashboard.Summary(r.Context(), ws.ID, values.Get("range"), projectID)
	if err != nil {
		h.writeServiceError(w, "dashboard summary", err, notFoundError(service.ErrProjectNotFound))
		return
	}
	writeJSON(w, http.StatusOK, summary)
}
