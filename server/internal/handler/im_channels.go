package handler

import (
	"errors"
	"io"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

func (h *Handler) listAgentMessagingChannels(w http.ResponseWriter, r *http.Request) {
	agentID, ok := readResourceIDWith(w, r, "id", service.ErrAgentNotFound)
	if !ok {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	channels, err := h.imChannels.ListAgentChannels(r.Context(), ws.ID, agentID, member.UserID, member.Role)
	if err != nil {
		h.writeIMChannelError(w, "list agent messaging channels", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Channels []service.MessagingChannelView `json:"channels"`
	}{Channels: channels})
}

func (h *Handler) upsertAgentMessagingChannel(w http.ResponseWriter, r *http.Request) {
	agentID, ok := readResourceIDWith(w, r, "id", service.ErrAgentNotFound)
	if !ok {
		return
	}
	provider := chi.URLParam(r, "provider")
	var payload struct {
		ExternalBotID      *string `json:"external_bot_id"`
		AppID              *string `json:"app_id"`
		BotToken           *string `json:"bot_token"`
		SigningSecret      *string `json:"signing_secret"`
		BaseURL            *string `json:"base_url"`
		RotateWebhookToken *bool   `json:"rotate_webhook_token"`
	}
	if !h.readCollaborationJSON(w, r, &payload, 64<<10) {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	view, err := h.imChannels.UpsertChannel(r.Context(), ws.ID, agentID, member.UserID, member.Role, provider, service.UpsertIMChannelInput{
		ExternalBotID:      payload.ExternalBotID,
		AppID:              payload.AppID,
		BotToken:           payload.BotToken,
		SigningSecret:      payload.SigningSecret,
		BaseURL:            payload.BaseURL,
		RotateWebhookToken: payload.RotateWebhookToken,
	})
	if err != nil {
		h.writeIMChannelError(w, "upsert agent messaging channel", err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, view)
}

func (h *Handler) handleIMInbound(w http.ResponseWriter, r *http.Request) {
	provider := chi.URLParam(r, "provider")
	token := chi.URLParam(r, "token")

	const maxBody = 256 << 10
	var raw []byte
	if r.Body != nil {
		var err error
		raw, err = io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "IM webhook payload exceeds 256 KiB limit")
				return
			}
			writeValidationError(w, "body", "failed to read request body")
			return
		}
	}

	res, err := h.imChannels.HandleInbound(r.Context(), service.IMInboundRequest{
		Method:   r.Method,
		Provider: provider,
		Token:    token,
		Headers:  r.Header,
		Query:    r.URL.Query(),
		RawBody:  raw,
	})
	if err != nil {
		h.writeIMChannelError(w, "handle IM inbound webhook", err)
		return
	}

	if res.PlainText != nil {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, *res.PlainText)
		return
	}
	if res.Challenge != nil {
		writeJSON(w, http.StatusOK, struct {
			Challenge string `json:"challenge"`
		}{Challenge: *res.Challenge})
		return
	}
	if res.Duplicate {
		writeJSON(w, http.StatusOK, struct {
			OK        bool `json:"ok"`
			Duplicate bool `json:"duplicate"`
		}{OK: true, Duplicate: true})
		return
	}
	if res.Ignored {
		writeJSON(w, http.StatusOK, struct {
			OK      bool `json:"ok"`
			Ignored bool `json:"ignored"`
		}{OK: true, Ignored: true})
		return
	}
	writeJSON(w, http.StatusOK, struct {
		OK     bool       `json:"ok"`
		ChatID *uuid.UUID `json:"chat_id,omitempty"`
		RunID  *uuid.UUID `json:"run_id,omitempty"`
	}{
		OK:     true,
		ChatID: res.ChatID,
		RunID:  res.RunID,
	})
}

func (h *Handler) writeIMChannelError(w http.ResponseWriter, action string, err error) {
	if errors.Is(err, service.ErrIMPayloadInvalid) {
		writeValidationError(w, "body", err.Error())
		return
	}
	h.writeServiceError(w, action, err,
		notFoundError(service.ErrIMBindingNotFound),
		notFoundError(service.ErrAgentNotFound),
		notFoundError(service.ErrMessagingChannelNotFound),
		forbiddenError(service.ErrMessagingChannelForbidden),
		conflictError(service.ErrAgentAlreadyArchived, "agent_already_archived"),
		serviceError{service.ErrIMSignatureInvalid, http.StatusUnauthorized, "unauthorized", service.ErrIMSignatureInvalid.Error()},
	)
}
