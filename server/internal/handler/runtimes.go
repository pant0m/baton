package handler

import (
	"errors"
	"net/http"
	"strconv"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

func (h *Handler) listRuntimes(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	rows, err := h.runtimes.List(r.Context(), ws.ID)
	if err != nil {
		h.internalError(w, "list runtimes", err)
		return
	}
	writeJSON(w, http.StatusOK, service.RegisterRuntimesResult{Runtimes: rows})
}

func (h *Handler) registerRuntimes(w http.ResponseWriter, r *http.Request) {
	var in service.RegisterRuntimesInput
	if !h.readJSON(w, r, &in, func() {
		writeValidationError(w, "", "expected a runtime registration with a UUID boot ID")
	}) {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	result, err := h.runtimes.Register(r.Context(), ws.ID, member.UserID, in)
	var validation service.ErrValidation
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, result)
	case errors.As(err, &validation):
		writeValidationError(w, validation.Field, validation.Message)
	case errors.Is(err, service.ErrRuntimeForbidden):
		writeError(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, service.ErrStaleGeneration):
		writeError(w, http.StatusConflict, "stale_generation", err.Error())
	default:
		h.internalError(w, "register runtimes", err)
	}
}

func (h *Handler) deleteRuntime(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrRuntimeNotFound)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	result, err := h.runtimes.Delete(r.Context(), ws.ID, id)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, result)
	case errors.Is(err, service.ErrRuntimeNotFound):
		writeError(w, http.StatusNotFound, "not_found", "runtime not found")
	case errors.Is(err, service.ErrRuntimeOnline):
		writeError(w, http.StatusConflict, "runtime_online", err.Error())
	case errors.Is(err, service.ErrRuntimeInUse):
		writeError(w, http.StatusConflict, "runtime_in_use", err.Error())
	default:
		h.internalError(w, "delete runtime", err)
	}
}

func (h *Handler) getRuntimeMetrics(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrRuntimeNotFound)
	if !ok {
		return
	}
	values, ok := readCollaborationQuery(w, r, "days", "scope")
	if !ok {
		return
	}
	var days int
	if rawDays := values.Get("days"); rawDays != "" {
		parsed, err := strconv.Atoi(rawDays)
		if err != nil || parsed < 1 || parsed > 365 {
			writeValidationError(w, "days", "days must be between 1 and 365")
			return
		}
		days = parsed
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	metrics, err := h.runtimes.GetMetrics(r.Context(), ws.ID, id, days, values.Get("scope"))
	if err != nil {
		h.writeServiceError(w, "get runtime metrics", err, notFoundError(service.ErrRuntimeNotFound))
		return
	}
	writeJSON(w, http.StatusOK, metrics)
}

func (h *Handler) updateRuntimeRateLimits(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrRuntimeNotFound)
	if !ok {
		return
	}
	var in service.UpdateRuntimeRateLimitsInput
	if !h.readCollaborationJSON(w, r, &in, 16<<10) {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	limits, err := h.runtimes.UpdateRateLimits(r.Context(), ws.ID, id, member.UserID, member.Role, in)
	if err != nil {
		h.writeServiceError(w, "update runtime rate limits", err,
			notFoundError(service.ErrRuntimeNotFound),
			forbiddenError(service.ErrRuntimeRateLimitForbidden),
		)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		RateLimits []service.RuntimeRateLimitWindow `json:"rate_limits"`
	}{RateLimits: limits})
}
