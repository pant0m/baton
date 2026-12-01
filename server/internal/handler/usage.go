package handler

import (
	"encoding/json"
	"errors"
	"net/http"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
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

func (h *Handler) listModelPricing(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	rows, err := h.usage.ListModelPricing(r.Context(), ws.ID)
	if err != nil {
		h.internalError(w, "list model pricing", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Pricings []db.RuntimeModelPricing `json:"pricings"`
	}{Pricings: rows})
}

func (h *Handler) upsertModelPricing(w http.ResponseWriter, r *http.Request) {
	var in service.UpsertModelPricingInput
	if !h.readCollaborationJSON(w, r, &in, 8<<10) {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	row, err := h.usage.UpsertModelPricing(r.Context(), ws.ID, member.UserID, in)
	if err != nil {
		h.writeServiceError(w, "upsert model pricing", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Pricing db.RuntimeModelPricing `json:"pricing"`
	}{Pricing: row})
}

func (h *Handler) deleteModelPricing(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrModelPricingNotFound)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.usage.DeleteModelPricing(r.Context(), ws.ID, id); err != nil {
		h.writeServiceError(w, "delete model pricing", err, notFoundError(service.ErrModelPricingNotFound))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
