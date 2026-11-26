package handler

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

type statusResponse struct {
	Key       string `json:"key"`
	Name      string `json:"name"`
	Category  string `json:"category"`
	Color     string `json:"color"`
	Position  int32  `json:"position"`
	IsBuiltin bool   `json:"is_builtin"`
}

func toStatusResponse(s service.Status) statusResponse {
	return statusResponse{
		Key: s.Key, Name: s.Name, Category: s.Category, Color: s.Color,
		Position: s.Position, IsBuiltin: s.IsBuiltin,
	}
}

func requireStatusWriter(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, member, _ := middleware.WorkspaceFrom(r.Context())
		if member.Role != "owner" && member.Role != "admin" {
			writeError(w, http.StatusForbidden, "forbidden", "forbidden")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (h *Handler) listStatuses(w http.ResponseWriter, r *http.Request) {
	workspace, _, _ := middleware.WorkspaceFrom(r.Context())
	statuses, err := h.statuses.List(r.Context(), workspace.ID)
	if err != nil {
		h.internalError(w, "list statuses", err)
		return
	}
	response := struct {
		Statuses []statusResponse `json:"statuses"`
	}{Statuses: make([]statusResponse, 0, len(statuses))}
	for _, status := range statuses {
		response.Statuses = append(response.Statuses, toStatusResponse(status))
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *Handler) createStatus(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Name     string  `json:"name"`
		Category string  `json:"category"`
		Color    *string `json:"color"`
	}
	if !readJSON(w, r, &input, func() {
		writeValidationError(w, "name", "expected a JSON object with a name and category")
	}) {
		return
	}
	create := service.CreateStatusInput{Name: input.Name, Category: input.Category}
	if input.Color != nil {
		create.Color = *input.Color
		if create.Color == "" {
			writeValidationError(w, "color", "color must be #RRGGBB")
			return
		}
	}
	workspace, _, _ := middleware.WorkspaceFrom(r.Context())
	status, err := h.statuses.Create(r.Context(), workspace.ID, create)
	if err != nil {
		h.writeStatusError(w, "create status", err)
		return
	}
	writeJSON(w, http.StatusCreated, toStatusResponse(status))
}

func (h *Handler) updateStatus(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Name  *string `json:"name"`
		Color *string `json:"color"`
	}
	if !readJSON(w, r, &input, func() {
		writeValidationError(w, "name", "expected a JSON object with a name or color")
	}) {
		return
	}
	workspace, _, _ := middleware.WorkspaceFrom(r.Context())
	status, err := h.statuses.Update(r.Context(), workspace.ID, chi.URLParam(r, "key"), input.Name, input.Color)
	if err != nil {
		h.writeStatusError(w, "update status", err)
		return
	}
	writeJSON(w, http.StatusOK, toStatusResponse(status))
}

func (h *Handler) reorderStatuses(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Category string   `json:"category"`
		Keys     []string `json:"keys"`
	}
	if !readJSON(w, r, &input, func() {
		writeValidationError(w, "keys", "expected a JSON object with a category and keys")
	}) {
		return
	}
	workspace, _, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.statuses.Reorder(r.Context(), workspace.ID, input.Category, input.Keys); err != nil {
		h.writeStatusError(w, "reorder statuses", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) archiveStatus(w http.ResponseWriter, r *http.Request) {
	workspace, _, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.statuses.Archive(r.Context(), workspace.ID, chi.URLParam(r, "key")); err != nil {
		h.writeStatusError(w, "archive status", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) writeStatusError(w http.ResponseWriter, action string, err error) {
	var validation service.ErrValidation
	switch {
	case errors.As(err, &validation):
		writeValidationError(w, validation.Field, validation.Message)
	case errors.Is(err, service.ErrStatusNotFound):
		writeError(w, http.StatusNotFound, "not_found", service.ErrStatusNotFound.Error())
	case errors.Is(err, service.ErrBuiltinStatus):
		writeError(w, http.StatusConflict, "builtin_status", service.ErrBuiltinStatus.Error())
	case errors.Is(err, service.ErrStatusInUse):
		writeError(w, http.StatusConflict, "status_in_use", service.ErrStatusInUse.Error())
	default:
		h.internalError(w, action, err)
	}
}
