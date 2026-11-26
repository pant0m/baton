package handler

import (
	"errors"
	"net/http"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

type createWorkspaceRequest struct {
	Name        string `json:"name"`
	Slug        string `json:"slug"`
	IssuePrefix string `json:"issue_prefix"`
}

func (h *Handler) createWorkspace(w http.ResponseWriter, r *http.Request) {
	var input createWorkspaceRequest
	if !readJSON(w, r, &input, func() {
		writeValidationError(w, "name", "expected a JSON object with a name and slug")
	}) {
		return
	}

	user, _ := middleware.UserFrom(r.Context())
	workspace, err := h.workspaces.Create(r.Context(), user.ID, service.CreateWorkspaceInput(input))
	var validation service.ErrValidation
	switch {
	case errors.As(err, &validation):
		writeValidationError(w, validation.Field, validation.Message)
	case errors.Is(err, service.ErrSlugTaken):
		writeError(w, http.StatusConflict, "slug_taken", service.ErrSlugTaken.Error())
	case err != nil:
		h.internalError(w, "create workspace", err)
	default:
		writeJSON(w, http.StatusCreated, workspaceResponse{
			ID: workspace.ID, Name: workspace.Name, Slug: workspace.Slug, IssuePrefix: workspace.IssuePrefix, Role: "owner",
		})
	}
}

func (h *Handler) getWorkspace(w http.ResponseWriter, r *http.Request) {
	workspace, member, _ := middleware.WorkspaceFrom(r.Context())
	writeJSON(w, http.StatusOK, workspaceResponse{
		ID: workspace.ID, Name: workspace.Name, Slug: workspace.Slug, IssuePrefix: workspace.IssuePrefix, Role: member.Role,
	})
}
