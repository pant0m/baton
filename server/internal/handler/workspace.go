package handler

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/google/uuid"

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
	if !h.readJSON(w, r, &input, func() {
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

func (h *Handler) updateWorkspace(w http.ResponseWriter, r *http.Request) {
	var fields map[string]json.RawMessage
	if !h.readJSON(w, r, &fields, func() {
		writeValidationError(w, "name", "expected a JSON object with a name")
	}) {
		return
	}
	var name *string
	for field, raw := range fields {
		if field != "name" {
			writeValidationError(w, field, "unknown workspace field")
			return
		}
		var ok bool
		if name, ok = readIssueValue[string](w, field, raw); !ok {
			return
		}
	}
	if name == nil {
		writeValidationError(w, "name", "name is required")
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "update workspace", err)
		return
	}
	current, member, _ := middleware.WorkspaceFrom(r.Context())
	workspace, err := h.workspaces.UpdateName(r.Context(), current.ID, actor, *name)
	var validation service.ErrValidation
	switch {
	case errors.As(err, &validation):
		writeValidationError(w, validation.Field, validation.Message)
	case errors.Is(err, service.ErrNotMember):
		writeError(w, http.StatusForbidden, "forbidden", "forbidden")
	case err != nil:
		h.internalError(w, "update workspace", err)
	default:
		writeJSON(w, http.StatusOK, workspaceResponse{
			ID: workspace.ID, Name: workspace.Name, Slug: workspace.Slug, IssuePrefix: workspace.IssuePrefix, Role: member.Role,
		})
	}
}

type memberResponse struct {
	UserID uuid.UUID `json:"user_id"`
	Name   string    `json:"name"`
	Email  string    `json:"email"`
	Role   string    `json:"role"`
}

func (h *Handler) listMembers(w http.ResponseWriter, r *http.Request) {
	workspace, _, _ := middleware.WorkspaceFrom(r.Context())
	rows, truncated, err := h.workspaces.ListMembers(r.Context(), workspace.ID)
	if err != nil {
		h.internalError(w, "list workspace members", err)
		return
	}
	if truncated {
		w.Header().Set("X-Baton-Truncated", "true")
	}
	out := make([]memberResponse, 0, len(rows))
	_, run := middleware.RunPrincipalFrom(r.Context())
	for _, row := range rows {
		if run {
			row.Email = ""
		}
		out = append(out, memberResponse(row))
	}
	writeJSON(w, http.StatusOK, struct {
		Members []memberResponse `json:"members"`
	}{Members: out})
}
