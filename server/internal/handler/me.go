package handler

import (
	"errors"
	"net/http"

	"github.com/google/uuid"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

type workspaceResponse struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Slug        string    `json:"slug"`
	IssuePrefix string    `json:"issue_prefix"`
	Role        string    `json:"role"`
}

type meResponse struct {
	User       userResponse        `json:"user"`
	Workspaces []workspaceResponse `json:"workspaces"`
}

func (h *Handler) getMe(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserFrom(r.Context())
	rows, err := h.account.ListWorkspacesForUser(r.Context(), user.ID)
	if err != nil {
		h.internalError(w, "list user workspaces", err)
		return
	}
	workspaces := make([]workspaceResponse, 0, len(rows))
	for _, row := range rows {
		workspaces = append(workspaces, workspaceResponse{
			ID: row.ID, Name: row.Name, Slug: row.Slug, IssuePrefix: row.IssuePrefix, Role: row.Role,
		})
	}
	writeJSON(w, http.StatusOK, meResponse{User: toUserResponse(user), Workspaces: workspaces})
}

type updateMeRequest struct {
	Name    *string `json:"name"`
	AboutMe *string `json:"about_me"`
}

type updateMeResponse struct {
	User userResponse `json:"user"`
}

func (h *Handler) updateMe(w http.ResponseWriter, r *http.Request) {
	var input updateMeRequest
	if !h.readJSON(w, r, &input, func() {
		writeValidationError(w, "name", "expected a JSON object with a name or about_me")
	}) {
		return
	}
	if input.Name == nil && input.AboutMe == nil {
		writeValidationError(w, "name", "expected a name or about_me")
		return
	}
	user, _ := middleware.UserFrom(r.Context())
	updated, err := h.account.UpdateProfile(r.Context(), user.ID, input.Name, input.AboutMe)
	var validation service.ErrValidation
	switch {
	case errors.As(err, &validation):
		writeValidationError(w, validation.Field, validation.Message)
	case err != nil:
		h.internalError(w, "update user profile", err)
	default:
		writeJSON(w, http.StatusOK, updateMeResponse{User: toUserResponse(updated)})
	}
}
