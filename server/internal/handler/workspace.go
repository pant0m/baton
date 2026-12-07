package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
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
			ID:                   workspace.ID,
			Name:                 workspace.Name,
			Slug:                 workspace.Slug,
			IssuePrefix:          workspace.IssuePrefix,
			Role:                 service.RoleOwner,
			AgentIssueCompletion: service.NormalizeAgentIssueCompletion(workspace.AgentIssueCompletion),
		})
	}
}

func (h *Handler) getWorkspace(w http.ResponseWriter, r *http.Request) {
	workspace, member, _ := middleware.WorkspaceFrom(r.Context())
	_, role := actorUserAndRole(r.Context(), member)
	writeJSON(w, http.StatusOK, workspaceResponse{
		ID:                   workspace.ID,
		Name:                 workspace.Name,
		Slug:                 workspace.Slug,
		IssuePrefix:          workspace.IssuePrefix,
		Role:                 role,
		AgentIssueCompletion: service.NormalizeAgentIssueCompletion(workspace.AgentIssueCompletion),
	})
}

func (h *Handler) deleteWorkspace(w http.ResponseWriter, r *http.Request) {
	workspace, member, _ := middleware.WorkspaceFrom(r.Context())
	if member.Role != service.RoleOwner {
		writeError(w, http.StatusForbidden, "forbidden", "forbidden")
		return
	}
	const field = "confirm_slug"
	if r.ContentLength == 0 {
		writeValidationError(w, field, "confirm_slug is required")
		return
	}
	var fields map[string]json.RawMessage
	if !h.readJSON(w, r, &fields, func() {
		writeValidationError(w, field, "expected a JSON object with confirm_slug")
	}) {
		return
	}
	for key := range fields {
		if key != field {
			writeValidationError(w, key, "unknown workspace field")
			return
		}
	}
	var confirmSlug string
	if json.Unmarshal(fields[field], &confirmSlug) != nil || confirmSlug == "" || confirmSlug != workspace.Slug {
		writeValidationError(w, field, "confirm_slug must match the workspace slug")
		return
	}
	if err := h.workspaces.Delete(r.Context(), workspace.ID, member.UserID); err != nil {
		h.writeServiceError(w, "delete workspace", err,
			serviceError{service.ErrForbidden, http.StatusForbidden, "forbidden", "forbidden"},
			forbiddenError(service.ErrRunForbidden), notFoundError(service.ErrWorkspaceNotFound))
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Deleted bool `json:"deleted"`
	}{Deleted: true})
}

func (h *Handler) updateWorkspace(w http.ResponseWriter, r *http.Request) {
	var fields map[string]json.RawMessage
	if !h.readJSON(w, r, &fields, func() {
		writeValidationError(w, "name", "expected a JSON object with name or agent_issue_completion")
	}) {
		return
	}
	var input service.UpdateWorkspaceInput
	for field, raw := range fields {
		var ok bool
		switch field {
		case "name":
			if input.Name, ok = readIssueValue[string](w, field, raw); !ok {
				return
			}
		case "agent_issue_completion":
			if input.AgentIssueCompletion, ok = readIssueValue[string](w, field, raw); !ok {
				return
			}
		default:
			writeValidationError(w, field, "unknown workspace field")
			return
		}
	}
	if input.Name == nil && input.AgentIssueCompletion == nil {
		writeValidationError(w, "name", "name or agent_issue_completion is required")
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "update workspace", err)
		return
	}
	current, member, _ := middleware.WorkspaceFrom(r.Context())
	workspace, err := h.workspaces.Update(r.Context(), current.ID, actor, input)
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
			ID:                   workspace.ID,
			Name:                 workspace.Name,
			Slug:                 workspace.Slug,
			IssuePrefix:          workspace.IssuePrefix,
			Role:                 member.Role,
			AgentIssueCompletion: service.NormalizeAgentIssueCompletion(workspace.AgentIssueCompletion),
		})
	}
}

type memberResponse struct {
	UserID    uuid.UUID `json:"user_id"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	Avatar    string    `json:"avatar"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"created_at"`
	// ProjectCount is how many projects a guest may open; other roles omit it.
	ProjectCount *int64 `json:"project_count,omitempty"`
}

func toMemberResponse(row db.ListWorkspaceMembersRow) memberResponse {
	out := memberResponse{UserID: row.UserID, Name: row.Name, Email: row.Email, Avatar: row.Avatar, Role: row.Role, CreatedAt: row.CreatedAt}
	if row.Role == service.RoleGuest {
		count := row.ProjectCount
		out.ProjectCount = &count
	}
	return out
}

func (h *Handler) listMembers(w http.ResponseWriter, r *http.Request) {
	workspace, _, _ := middleware.WorkspaceFrom(r.Context())
	query := r.URL.Query()
	rows, truncated, err := h.workspaces.ListMembers(r.Context(), workspace.ID, query.Get("q"), query.Get("group"))
	if err != nil {
		h.writeServiceError(w, "list workspace members", err)
		return
	}
	out := make([]memberResponse, 0, len(rows))
	_, run := middleware.RunPrincipalFrom(r.Context())
	for _, row := range rows {
		if run {
			row.Email = ""
		}
		out = append(out, toMemberResponse(row))
	}
	writeTruncatedJSON(w, http.StatusOK, truncated, struct {
		Members []memberResponse `json:"members"`
	}{Members: out})
}

func (h *Handler) getMemberOverview(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "user_id")
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	overview, err := h.workspaces.MemberOverview(r.Context(), ws.ID, id)
	if err != nil {
		h.writeServiceError(w, "get member overview", err, notFoundError(service.ErrMemberNotFound), forbiddenError(service.ErrMemberForbidden))
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, overview)
}

func (h *Handler) updateWorkspaceMember(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "user_id")
	if !ok {
		return
	}
	var input struct {
		Role string `json:"role"`
	}
	if !h.readCollaborationJSON(w, r, &input, 64<<10) {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	result, err := h.workspaces.UpdateMemberRole(r.Context(), ws.ID, member.UserID, id, input.Role)
	if err != nil {
		h.writeMemberChangeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Member memberResponse `json:"member"`
	}{toMemberResponse(result)})
}

func (h *Handler) memberDepartureImpact(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "user_id")
	if !ok {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	impact, err := h.workspaces.DepartureImpact(r.Context(), ws.ID, id, service.Viewer{UserID: member.UserID, Role: member.Role})
	if err != nil {
		h.writeMemberChangeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, impact)
}

func (h *Handler) removeWorkspaceMember(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "user_id")
	if !ok {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.workspaces.RemoveMember(r.Context(), ws.ID, member.UserID, id); err != nil {
		h.writeMemberChangeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) signOutWorkspaceMember(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "user_id")
	if !ok {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	workspaces, err := h.workspaces.SignOutMember(r.Context(), ws.ID, member.UserID, id)
	if err != nil {
		h.writeServiceError(w, "sign out workspace member", err, notFoundError(service.ErrMemberNotFound),
			forbiddenError(service.ErrMemberForbidden),
			serviceError{service.ErrSignOutSelf, http.StatusForbidden, "sign_out_self", ""},
			serviceError{service.ErrMemberOutranksActor, http.StatusForbidden, "member_outranks_actor", ""},
			serviceError{service.ErrMemberInUnmanagedWorkspace, http.StatusForbidden, "member_in_unmanaged_workspace", ""})
		return
	}
	h.deps.Logger.Info("member signed out everywhere", "actor_id", member.UserID, "user_id", id, "workspace_count", len(workspaces))
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) writeMemberChangeError(w http.ResponseWriter, err error) {
	h.writeServiceError(w, "change workspace member", err, notFoundError(service.ErrMemberNotFound),
		forbiddenError(service.ErrMemberForbidden), conflictError(service.ErrLastOwner, "last_owner"),
		conflictError(service.ErrMemberNotGuest, "member_not_guest"))
}

type guestProjectsResponse struct {
	ProjectIDs []uuid.UUID `json:"project_ids"`
}

func (h *Handler) getGuestProjects(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "user_id")
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	ids, err := h.workspaces.GuestProjects(r.Context(), ws.ID, id)
	if err != nil {
		h.writeMemberChangeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, guestProjectsResponse{ProjectIDs: ids})
}

func (h *Handler) setGuestProjects(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "user_id")
	if !ok {
		return
	}
	var input struct {
		ProjectIDs *[]uuid.UUID `json:"project_ids"`
	}
	if !h.readCollaborationJSON(w, r, &input, 64<<10) {
		return
	}
	if input.ProjectIDs == nil {
		writeValidationError(w, "project_ids", "project_ids is required")
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	ids, err := h.workspaces.SetGuestProjects(r.Context(), ws.ID, member.UserID, id, *input.ProjectIDs)
	if err != nil {
		h.writeMemberChangeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, guestProjectsResponse{ProjectIDs: ids})
}

func (h *Handler) getWorkspaceCodeSettings(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	settings, err := h.workspaces.GetCodeSettings(r.Context(), ws.ID)
	if err != nil {
		h.writeServiceError(w, "get workspace code settings", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		CodeSettings service.WorkspaceCodeSettings `json:"code_settings"`
	}{CodeSettings: settings})
}

func (h *Handler) updateWorkspaceCodeSettings(w http.ResponseWriter, r *http.Request) {
	var in service.UpdateWorkspaceCodeSettingsInput
	if !h.readCollaborationJSON(w, r, &in, 64<<10) {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "update workspace code settings", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	settings, err := h.workspaces.UpdateCodeSettings(r.Context(), ws.ID, actor, in)
	if err != nil {
		h.writeServiceError(w, "update workspace code settings", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		CodeSettings service.WorkspaceCodeSettings `json:"code_settings"`
	}{CodeSettings: settings})
}
