package handler

import (
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"baton/server/internal/config"
	"baton/server/internal/middleware"
	"baton/server/internal/service"
	"baton/server/pkg/db/pgconv"
)

type webhookResponse struct {
	ID                 uuid.UUID  `json:"id"`
	WorkspaceID        uuid.UUID  `json:"workspace_id"`
	Name               string     `json:"name"`
	Kind               string     `json:"kind"`
	TargetURL          string     `json:"target_url"`
	Events             []string   `json:"events"`
	Enabled            bool       `json:"enabled"`
	InboundTokenPrefix string     `json:"inbound_token_prefix"`
	InboundPath        string     `json:"inbound_path"`
	LastDeliveryStatus *int       `json:"last_delivery_status"`
	LastDeliveryError  string     `json:"last_delivery_error"`
	LastTriggeredAt    *time.Time `json:"last_triggered_at"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
}

type createWebhookResponse struct {
	Webhook      webhookResponse `json:"webhook"`
	Secret       string          `json:"secret"`
	InboundToken string          `json:"inbound_token"`
	InboundURL   string          `json:"inbound_url"`
}

func toWebhookResponse(w service.Webhook) webhookResponse {
	var status *int
	if w.LastDeliveryStatus.Valid {
		v := int(w.LastDeliveryStatus.Int32)
		status = &v
	}
	events := w.EventsList
	if events == nil {
		events = []string{}
	}
	return webhookResponse{
		ID:                 w.ID,
		WorkspaceID:        w.WorkspaceID,
		Name:               w.Name,
		Kind:               w.Kind,
		TargetURL:          w.TargetUrl,
		Events:             events,
		Enabled:            w.Enabled,
		InboundTokenPrefix: w.InboundTokenPrefix,
		InboundPath:        "/api/hooks/inbound/" + w.InboundTokenPrefix + "...",
		LastDeliveryStatus: status,
		LastDeliveryError:  w.LastDeliveryError,
		LastTriggeredAt:    pgconv.PtrTimestamptz(w.LastTriggeredAt),
		CreatedAt:          w.CreatedAt,
		UpdatedAt:          w.UpdatedAt,
	}
}

func (h *Handler) webhookRoutes(scoped, writes chi.Router) {
	scoped.Get("/api/webhooks", h.listWebhooks)
	writes.Post("/api/webhooks", h.createWebhook)
	writes.Patch("/api/webhooks/{id}", h.updateWebhook)
	writes.Delete("/api/webhooks/{id}", h.deleteWebhook)
	writes.Post("/api/webhooks/{id}/test", h.testWebhook)
}

func (h *Handler) writeWebhookError(w http.ResponseWriter, action string, err error) {
	h.writeServiceError(w, action, err,
		notFoundError(service.ErrWebhookNotFound),
		notFoundError(service.ErrIssueNotFound),
		forbiddenError(service.ErrReviewForbidden),
		conflictError(service.ErrReviewConflict, "review_conflict"),
		conflictError(service.ErrReviewRequired, "review_required"),
		serviceError{service.ErrInvalidWebhookToken, http.StatusUnauthorized, "unauthorized", service.ErrInvalidWebhookToken.Error()},
	)
}

func (h *Handler) listWebhooks(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	rows, err := h.webhooks.List(r.Context(), ws.ID)
	if err != nil {
		h.writeWebhookError(w, "list webhooks", err)
		return
	}
	out := make([]webhookResponse, 0, len(rows))
	for _, row := range rows {
		out = append(out, toWebhookResponse(row))
	}
	writeJSON(w, http.StatusOK, struct {
		Webhooks []webhookResponse `json:"webhooks"`
	}{Webhooks: out})
}

func (h *Handler) createWebhook(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name      string   `json:"name"`
		Kind      string   `json:"kind"`
		TargetURL string   `json:"target_url"`
		Events    []string `json:"events"`
		Enabled   *bool    `json:"enabled"`
	}
	if !h.readCollaborationJSON(w, r, &in, 64<<10) {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	created, err := h.webhooks.Create(r.Context(), ws.ID, member.UserID, service.CreateWebhookInput{
		Name:      in.Name,
		Kind:      in.Kind,
		TargetURL: in.TargetURL,
		Events:    in.Events,
		Enabled:   in.Enabled,
	})
	if err != nil {
		h.writeWebhookError(w, "create webhook", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	inboundURL := config.Origin(h.deps.Config.AppURL) + "/api/hooks/inbound/" + created.InboundToken
	writeJSON(w, http.StatusCreated, createWebhookResponse{
		Webhook:      toWebhookResponse(created.Webhook),
		Secret:       created.Secret,
		InboundToken: created.InboundToken,
		InboundURL:   inboundURL,
	})
}

func (h *Handler) updateWebhook(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrWebhookNotFound)
	if !ok {
		return
	}
	var in struct {
		Name      *string   `json:"name"`
		TargetURL *string   `json:"target_url"`
		Events    *[]string `json:"events"`
		Enabled   *bool     `json:"enabled"`
	}
	if !h.readCollaborationJSON(w, r, &in, 64<<10) {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	updated, err := h.webhooks.Update(r.Context(), ws.ID, id, service.UpdateWebhookInput{
		Name:      in.Name,
		TargetURL: in.TargetURL,
		Events:    in.Events,
		Enabled:   in.Enabled,
	})
	if err != nil {
		h.writeWebhookError(w, "update webhook", err)
		return
	}
	writeJSON(w, http.StatusOK, toWebhookResponse(updated))
}

func (h *Handler) deleteWebhook(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrWebhookNotFound)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.webhooks.Delete(r.Context(), ws.ID, id); err != nil {
		h.writeWebhookError(w, "delete webhook", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) testWebhook(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrWebhookNotFound)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	updated, err := h.webhooks.Test(r.Context(), ws.ID, id)
	if err != nil {
		h.writeWebhookError(w, "test webhook", err)
		return
	}
	writeJSON(w, http.StatusOK, toWebhookResponse(updated))
}

func (h *Handler) handleInboundWebhook(w http.ResponseWriter, r *http.Request) {
	rawToken := chi.URLParam(r, "token")
	var in service.InboundWebhookInput
	if !h.readCollaborationJSON(w, r, &in, 64<<10) {
		return
	}
	out, err := h.webhooks.ExecuteInbound(r.Context(), rawToken, in)
	if err != nil {
		if errors.Is(err, service.ErrInvalidWebhookToken) {
			writeError(w, http.StatusUnauthorized, "unauthorized", err.Error())
			return
		}
		h.writeWebhookError(w, "execute inbound webhook", err)
		return
	}
	status := http.StatusOK
	if out.Action == "create_issue" {
		status = http.StatusCreated
	}
	writeJSON(w, status, out)
}
