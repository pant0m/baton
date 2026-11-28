package handler

import (
	"errors"
	"net/http"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

func (h *Handler) getUsageSummary(w http.ResponseWriter, r *http.Request) {
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	query := r.URL.Query()
	summary, err := h.usage.Summary(r.Context(), ws.ID, member.UserID, query.Get("range"), query.Get("scope"))
	var validation service.ErrValidation
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, summary)
	case errors.As(err, &validation):
		writeValidationError(w, validation.Field, validation.Message)
	default:
		h.internalError(w, "usage summary", err)
	}
}
