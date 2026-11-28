package handler

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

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
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "runtime not found")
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
