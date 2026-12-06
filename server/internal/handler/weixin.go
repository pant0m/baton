package handler

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

func (h *Handler) messagingRoutes(scoped chi.Router) {
	personal := scoped.With(middleware.RequireSession("messaging identities and drafts require a signed-in session"))
	personal.Get("/api/me/messaging-bindings", h.listMessagingBindings)
	personal.Post("/api/me/messaging-bindings", h.bindMessagingSender)
	// Reading a one-use code stays out of URLs and request logs, so it is a POST.
	personal.Post("/api/me/messaging-bindings/preview", h.previewMessagingBinding)
	personal.Delete("/api/me/messaging-bindings/{id}", h.removeMessagingBinding)
	personal.Get("/api/message-drafts/{id}", h.getMessageIssueDraft)
	personal.Post("/api/message-drafts/{id}/confirm", h.confirmMessageIssueDraft)
	personal.Post("/api/message-drafts/{id}/discard", h.discardMessageIssueDraft)
	scoped.Get("/api/messaging-channels", h.listMessagingChannels)
	scoped.Delete("/api/messaging-channels/{id}", h.deleteMessagingChannel)
	scoped.With(h.requireVisibleAgent).Get("/api/agents/{id}/messaging-channels", h.listAgentMessagingChannels)
	scoped.With(h.requireVisibleAgent).Put("/api/agents/{id}/messaging-channels/{provider}", h.upsertAgentMessagingChannel)
	scoped.With(h.requireVisibleAgent).Post("/api/agents/{id}/weixin/qr", h.startAgentWeixinQR)
	scoped.With(h.requireVisibleAgent).Get("/api/agents/{id}/weixin/qr/{sessionId}", h.pollAgentWeixinQR)
}

func (h *Handler) listMessagingChannels(w http.ResponseWriter, r *http.Request) {
	var agentID *uuid.UUID
	if raw := r.URL.Query().Get("agent_id"); raw != "" {
		parsed, err := uuid.Parse(raw)
		if err != nil || parsed == uuid.Nil {
			writeValidationError(w, "agent_id", "agent_id must be a valid UUID")
			return
		}
		agentID = &parsed
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	channels, err := h.weixin.ListChannelsForViewer(r.Context(), ws.ID, agentID, member.UserID, member.Role)
	if err != nil {
		h.writeWeixinError(w, "list messaging channels", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Channels []service.MessagingChannelView `json:"channels"`
	}{Channels: channels})
}

func (h *Handler) startAgentWeixinQR(w http.ResponseWriter, r *http.Request) {
	agentID, ok := readResourceIDWith(w, r, "id", service.ErrAgentNotFound)
	if !ok {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	res, err := h.weixin.StartQRLogin(r.Context(), ws.ID, agentID, member.UserID)
	if err != nil {
		h.writeWeixinError(w, "start weixin qr login", err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, res)
}

func (h *Handler) pollAgentWeixinQR(w http.ResponseWriter, r *http.Request) {
	agentID, ok := readResourceIDWith(w, r, "id", service.ErrAgentNotFound)
	if !ok {
		return
	}
	sessionID := chi.URLParam(r, "sessionId")
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	res, err := h.weixin.PollQRLogin(r.Context(), ws.ID, agentID, member.UserID, sessionID)
	if err != nil {
		h.writeWeixinError(w, "poll weixin qr login", err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, res)
}

func (h *Handler) deleteMessagingChannel(w http.ResponseWriter, r *http.Request) {
	channelID, ok := readResourceIDWith(w, r, "id", service.ErrMessagingChannelNotFound)
	if !ok {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.weixin.DeleteChannel(r.Context(), ws.ID, channelID, member.UserID, member.Role); err != nil {
		h.writeWeixinError(w, "delete messaging channel", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) writeWeixinError(w http.ResponseWriter, action string, err error) {
	h.writeServiceError(w, action, err,
		notFoundError(service.ErrAgentNotFound),
		notFoundError(service.ErrMessagingChannelNotFound),
		forbiddenError(service.ErrMessagingChannelForbidden),
		conflictError(service.ErrAgentAlreadyArchived, "agent_already_archived"),
		serviceError{service.ErrWeixinUpstream, http.StatusBadGateway, "weixin_upstream_error", "WeChat iLink service unavailable"},
	)
}
