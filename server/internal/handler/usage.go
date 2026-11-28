package handler

import (
	"encoding/json"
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

func (h *Handler) getUsageBudget(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	budget, err := h.usage.GetBudget(r.Context(), ws.ID)
	if err != nil {
		h.internalError(w, "usage budget", err)
		return
	}
	writeJSON(w, http.StatusOK, budget)
}

func (h *Handler) updateUsageBudget(w http.ResponseWriter, r *http.Request) {
	var in service.UsageBudgetInput
	if !h.decodeJSONLimit(w, r, &in, 4<<10, func(err error) {
		field := ""
		var typeErr *json.UnmarshalTypeError
		if errors.As(err, &typeErr) {
			switch typeErr.Field {
			case "period", "token_limit", "cost_usd_limit":
				field = typeErr.Field
			}
		}
		writeValidationError(w, field, "expected a usage budget")
	}) {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	budget, err := h.usage.UpdateBudget(r.Context(), ws.ID, in)
	var validation service.ErrValidation
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, budget)
	case errors.As(err, &validation):
		writeValidationError(w, validation.Field, validation.Message)
	default:
		h.internalError(w, "update usage budget", err)
	}
}
