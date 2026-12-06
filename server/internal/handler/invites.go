package handler

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"baton/server/internal/config"
	"baton/server/internal/mailer"
	"baton/server/internal/middleware"
	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
)

func (h *Handler) inviteBaseURL(r *http.Request) string {
	if origin, err := parseInstallBaseURL(r.Header.Get("Origin")); err == nil && h.realtimeOriginAllowed(r) {
		return origin
	}
	if h.deps.Config.AppURL.Host != "" {
		return config.Origin(h.deps.Config.AppURL)
	}
	return h.deriveInstallBaseURL(r)
}

func (h *Handler) createWorkspaceInvite(w http.ResponseWriter, r *http.Request) {
	var input service.CreateWorkspaceInviteInput
	if !h.readCollaborationJSON(w, r, &input, 64<<10) {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	invite, token, err := h.workspaces.CreateInvite(r.Context(), ws.ID, member.UserID, input)
	if err != nil {
		h.writeServiceError(w, "create workspace invite", err, forbiddenError(service.ErrMemberForbidden), notFoundError(service.ErrInviteNotFound),
			conflictError(service.ErrInviteAlreadyMember, "already_member"), conflictError(service.ErrInviteAlreadyPending, "invite_already_pending"))
		return
	}
	inviteURL := h.inviteBaseURL(r) + "/invite/" + token
	emailSent := false
	if invite.Email != "" && !mailer.IsNoop(h.deps.Mailer) {
		err := h.deps.Mailer.SendWorkspaceInvite(r.Context(), invite.Email, ws.Name, invite.InviterName, invite.Role, inviteURL)
		emailSent = err == nil
		if err != nil {
			h.deps.Logger.WarnContext(r.Context(), "send workspace invite email failed", "invite_id", invite.ID)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, struct {
		Invite    db.ListWorkspaceInvitesRow `json:"invite"`
		InviteURL string                     `json:"invite_url"`
		EmailSent bool                       `json:"email_sent"`
	}{invite, inviteURL, emailSent})
}

func (h *Handler) listWorkspaceInvites(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	invites, truncated, err := h.workspaces.ListInvites(r.Context(), ws.ID)
	if err != nil {
		h.internalError(w, "list workspace invites", err)
		return
	}
	writeTruncatedJSON(w, http.StatusOK, truncated, struct {
		Invites []db.ListWorkspaceInvitesRow `json:"invites"`
	}{invites})
}

func (h *Handler) revokeWorkspaceInvite(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.workspaces.RevokeInvite(r.Context(), ws.ID, member.UserID, id); err != nil {
		h.writeServiceError(w, "revoke workspace invite", err, notFoundError(service.ErrInviteNotFound), forbiddenError(service.ErrMemberForbidden))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) getWorkspaceInvite(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	invite, err := h.workspaces.GetInvite(r.Context(), chi.URLParam(r, "token"))
	if err != nil {
		h.writeServiceError(w, "get workspace invite", err, notFoundError(service.ErrInviteNotFound))
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Invite service.PublicWorkspaceInvite `json:"invite"`
	}{invite})
}

func (h *Handler) acceptWorkspaceInvite(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength != 0 && !h.readCollaborationJSON(w, r, &struct{}{}, 8<<10) {
		return
	}
	user, _ := middleware.UserFrom(r.Context())
	ws, member, err := h.workspaces.AcceptInvite(r.Context(), chi.URLParam(r, "token"), user)
	h.writeInviteAcceptance(w, ws, member, err)
}

func (h *Handler) listPersonalInvites(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserFrom(r.Context())
	invites, err := h.workspaces.ListPersonalInvites(r.Context(), user)
	if err != nil {
		h.internalError(w, "list personal invites", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, struct {
		Invites []db.ListPersonalInvitesRow `json:"invites"`
	}{invites})
}

func (h *Handler) acceptPersonalInvite(w http.ResponseWriter, r *http.Request) {
	id, ok := readValidatedID(w, r, "id", "invite ID must be a UUID")
	if !ok {
		return
	}
	if r.ContentLength != 0 && !h.readCollaborationJSON(w, r, &struct{}{}, 8<<10) {
		return
	}
	user, _ := middleware.UserFrom(r.Context())
	ws, member, err := h.workspaces.AcceptPersonalInvite(r.Context(), id, user)
	h.writeInviteAcceptance(w, ws, member, err)
}

func (h *Handler) writeInviteResponseError(w http.ResponseWriter, operation string, err error) {
	h.writeServiceError(w, operation, err, notFoundError(service.ErrInviteNotFound),
		conflictError(service.ErrInviteUnavailable, "invite_unavailable"), forbiddenError(service.ErrInviteEmailMismatch))
}

func (h *Handler) writeInviteAcceptance(w http.ResponseWriter, ws db.Workspace, member db.Member, err error) {
	if err != nil {
		h.writeInviteResponseError(w, "accept workspace invite", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Workspace workspaceResponse `json:"workspace"`
	}{workspaceResponse{
		ID:                   ws.ID,
		Name:                 ws.Name,
		Slug:                 ws.Slug,
		IssuePrefix:          ws.IssuePrefix,
		Role:                 member.Role,
		AgentIssueCompletion: service.NormalizeAgentIssueCompletion(ws.AgentIssueCompletion),
	}})
}

func (h *Handler) declineWorkspaceInvite(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength != 0 && !h.readCollaborationJSON(w, r, &struct{}{}, 8<<10) {
		return
	}
	user, _ := middleware.UserFrom(r.Context())
	if err := h.workspaces.DeclineInvite(r.Context(), chi.URLParam(r, "token"), user); err != nil {
		h.writeInviteResponseError(w, "decline workspace invite", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) declinePersonalInvite(w http.ResponseWriter, r *http.Request) {
	id, ok := readValidatedID(w, r, "id", "invite ID must be a UUID")
	if !ok {
		return
	}
	if r.ContentLength != 0 && !h.readCollaborationJSON(w, r, &struct{}{}, 8<<10) {
		return
	}
	user, _ := middleware.UserFrom(r.Context())
	if err := h.workspaces.DeclinePersonalInvite(r.Context(), id, user); err != nil {
		h.writeInviteResponseError(w, "decline personal invite", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
