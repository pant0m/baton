package handler

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/jackc/pgx/v5"

	"baton/server/internal/config"
	"baton/server/internal/middleware"
	"baton/server/internal/realtime"
	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
)

func (h *Handler) upgradeRealtime(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserFrom(r.Context())
	query, queryErr := url.ParseQuery(r.URL.RawQuery)
	wsID, err := uuid.Parse(query.Get("workspace_id"))
	if queryErr != nil || err != nil || len(query["workspace_id"]) != 1 {
		writeError(w, http.StatusForbidden, "forbidden", "forbidden")
		return
	}
	_, _, err = h.workspaces.GetForMember(r.Context(), wsID, user.ID)
	switch {
	case errors.Is(err, service.ErrNotMember):
		writeError(w, http.StatusForbidden, "forbidden", "forbidden")
		return
	case err != nil:
		h.deps.Logger.Error("load realtime workspace membership", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "internal error")
		return
	}
	upgrader := websocket.Upgrader{
		HandshakeTimeout: 5 * time.Second,
		CheckOrigin:      h.realtimeOriginAllowed,
		Error: func(w http.ResponseWriter, _ *http.Request, status int, _ error) {
			writeError(w, status, "invalid_upgrade", "invalid WebSocket upgrade")
		},
	}
	if !upgrader.CheckOrigin(r) {
		writeError(w, http.StatusForbidden, "forbidden", "forbidden")
		return
	}
	con, err := h.deps.Realtime.Reserve(wsID, user.ID)
	if errors.Is(err, realtime.ErrConnectionLimit) {
		writeError(w, http.StatusTooManyRequests, "rate_limited", "too many realtime connections")
		return
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "realtime unavailable")
		return
	}
	defer con.Release()
	// A revoke during the first auth check can precede reservation.
	// After reservation, DisconnectUser can find the connection.
	if token, bearer := middleware.AccessTokenFrom(r.Context()); bearer {
		if _, err := h.tokens.GetUsable(r.Context(), token.TokenHash, h.deps.Now()); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				writeError(w, http.StatusUnauthorized, "unauthorized", "unauthorized")
			} else {
				h.internalError(w, "recheck realtime access token", err)
			}
			return
		}
	}
	socket, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	con.Serve(r.Context(), socket, middleware.AuthExpiryFrom(r.Context()), h.deps.Now)
}

func (h *Handler) realtimeOriginAllowed(r *http.Request) bool {
	origins := r.Header.Values("Origin")
	if len(origins) == 0 {
		_, bearer := middleware.AccessTokenFrom(r.Context())
		return bearer
	}
	if len(origins) != 1 {
		return false
	}
	cfg := h.deps.Config
	app := cfg.AppURL
	if origins[0] == config.Origin(app) || slices.Contains(cfg.AllowedOrigins, origins[0]) {
		return true
	}
	if cfg.Env != "development" {
		return false
	}
	host := app.Hostname()
	switch host {
	case "localhost":
		host = "127.0.0.1"
	case "127.0.0.1":
		host = "localhost"
	default:
		return false
	}
	if port := app.Port(); port != "" {
		host = net.JoinHostPort(host, port)
	}
	app.Host = host
	return origins[0] == config.Origin(app)
}

type realtimePublisher struct {
	hub    *realtime.Hub
	logger *slog.Logger
}

func (p realtimePublisher) Publish(event service.Event) {
	defer func() {
		if recovered := recover(); recovered != nil {
			p.logger.Error("encode realtime event", "type", event.Type, "panic", recovered)
		}
	}()
	payload, err := realtimePayload(event)
	if err != nil {
		p.logger.Error("encode realtime event", "type", event.Type, "error", err)
		return
	}
	wire := realtime.Event{Type: event.Type, WorkspaceID: event.WorkspaceID, Payload: payload, UserID: event.UserID}
	if event.Actor.Type != "" {
		wire.Actor = &realtime.Actor{Type: event.Actor.Type, ID: event.Actor.ID}
	}
	frame, err := wire.Encode()
	if err != nil {
		p.logger.Error("encode realtime event", "type", event.Type, "error", err)
		return
	}
	p.hub.Publish(wire.WorkspaceID, wire.UserID, frame)
}

func realtimePayload(event service.Event) (any, error) {
	if event.UserID == nil && privateRealtimeEvent(event) {
		return nil, fmt.Errorf("missing chat audience")
	}
	switch event.Type {
	case service.EventIssueCreated, service.EventIssueUpdated:
		return toIssueDetailResponse(event.Value.(service.Issue)), nil
	case service.EventCommentCreated, service.EventCommentUpdated:
		return toCommentResponse(event.Value.(service.Comment)), nil
	case service.EventProjectCreated, service.EventProjectUpdated:
		return toProjectResponse(event.Value.(service.Project)), nil
	case service.EventIssueDeleted, service.EventProjectDeleted, service.EventRuntimeChanged, service.EventAgentChanged, service.EventSkillChanged, service.EventMCPChanged, service.EventSquadChanged, service.EventChatDeleted, service.EventLabelChanged, service.EventWorkspaceChanged, service.EventIssueViewChanged:
		return map[string]uuid.UUID{"id": event.Value.(uuid.UUID)}, nil
	case service.EventChatChanged:
		return map[string]uuid.UUID{"id": event.Value.(db.Chat).ID}, nil
	case service.EventChatMessageChanged:
		row := event.Value.(db.ChatMessage)
		return map[string]uuid.UUID{"id": row.ID, "chat_id": row.ChatID}, nil
	case service.EventRunInputChanged:
		row := event.Value.(service.RunInputChanged)
		return struct {
			runInputResponse
			Scope   string     `json:"scope"`
			IssueID *uuid.UUID `json:"issue_id"`
			ChatID  *uuid.UUID `json:"chat_id"`
		}{toRunInputResponse(row.RunInput), row.Scope, row.IssueID, row.ChatID}, nil
	case service.EventRunEventCreated:
		row := event.Value.(service.RunEventCreated)
		return struct {
			RunID  uuid.UUID  `json:"run_id"`
			ChatID *uuid.UUID `json:"chat_id,omitempty"`
			Seq    int64      `json:"seq"`
		}{row.RunID, row.ChatID, row.Seq}, nil
	case service.EventRunChanged:
		return event.Value.(service.RunChanged), nil
	case service.EventCommentDeleted:
		row := event.Value.(service.CommentDeletion)
		return struct {
			ID          uuid.UUID `json:"id"`
			IssueID     uuid.UUID `json:"issue_id"`
			Placeholder bool      `json:"placeholder"`
		}{row.ID, row.IssueID, row.Placeholder}, nil
	case service.EventActivityCreated, service.EventIssueAttachmentsChanged:
		return map[string]uuid.UUID{"issue_id": event.Value.(uuid.UUID)}, nil
	case service.EventProjectResourceChanged:
		return map[string]uuid.UUID{"project_id": event.Value.(uuid.UUID)}, nil
	case service.EventIssuePositionsChanged:
		return map[string]string{"status_key": event.Value.(string)}, nil
	case service.EventStatusChanged, service.EventWorkflowChanged, service.EventPinChanged:
		return struct{}{}, nil
	default:
		return nil, fmt.Errorf("unknown realtime event type %q", event.Type)
	}
}

func privateRealtimeEvent(event service.Event) bool {
	switch event.Type {
	case service.EventChatChanged, service.EventChatDeleted, service.EventChatMessageChanged:
		return true
	case service.EventRunChanged:
		run := event.Value.(service.RunChanged)
		return run.Scope == "chat" || run.ChatID != nil
	case service.EventRunEventCreated:
		return event.Value.(service.RunEventCreated).ChatID != nil
	case service.EventRunInputChanged:
		input := event.Value.(service.RunInputChanged)
		return input.Scope == "chat" || input.ChatID != nil || input.SourceChatMessageID.Valid || input.Kind == "steer_chat"
	default:
		return false
	}
}
