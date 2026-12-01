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
	// A revoke during the first auth check can precede reservation.
	// After reservation, DisconnectUser can find the connection.
	if token, bearer := middleware.AccessTokenFrom(r.Context()); bearer {
		if _, err := h.tokens.GetUsable(r.Context(), token.TokenHash, h.deps.Now()); err != nil {
			if errors.Is(err, service.ErrAccessTokenNotFound) {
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
	hub      *realtime.Hub
	webhooks *service.WebhookService
	logger   *slog.Logger
}

func (p realtimePublisher) Publish(event service.Event) {
	// Defense in depth: realtimePayload checks every assertion, but a response
	// converter bug must not take down the publishing goroutine.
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
	if p.webhooks != nil && wire.UserID == nil && !event.Shared {
		p.webhooks.Enqueue(event)
	}
}

// realtimePayload builds the wire payload of a service event. It never
// panics on a mismatched Value: every assertion is checked and reported as an
// error, so Publish logs and drops the event instead of recovering.
func realtimePayload(event service.Event) (any, error) {
	chatScoped, err := isChatRealtimeEvent(event)
	if err != nil {
		return nil, err
	}
	if chatScoped && event.UserID == nil && !event.Shared {
		return nil, fmt.Errorf("realtime event %q: missing chat audience", event.Type)
	}
	switch event.Type {
	case service.EventIssueCreated, service.EventIssueUpdated:
		return mapRealtimeValue(event, toIssueDetailResponse)
	case service.EventCommentCreated, service.EventCommentUpdated:
		return mapRealtimeValue(event, toCommentResponse)
	case service.EventProjectCreated, service.EventProjectUpdated:
		return mapRealtimeValue(event, toProjectResponse)
	case service.EventIssueDeleted, service.EventProjectDeleted, service.EventRuntimeChanged, service.EventRuntimeProfileChanged, service.EventAgentChanged, service.EventSkillChanged, service.EventMCPChanged, service.EventSquadChanged, service.EventChatDeleted, service.EventLabelChanged, service.EventIssueTypeChanged, service.EventWorkspaceChanged, service.EventMemberChanged, service.EventInviteChanged, service.EventIssueViewChanged, service.EventDocChanged, service.EventDocDeleted:
		return mapRealtimeValue(event, func(id uuid.UUID) map[string]uuid.UUID { return map[string]uuid.UUID{"id": id} })
	case service.EventDocCommentChanged:
		return mapRealtimeValue(event, func(row service.DocCommentChanged) service.DocCommentChanged { return row })
	case service.EventIssueDeliverableChanged:
		return mapRealtimeValue(event, func(row service.IssueDeliverableChanged) service.IssueDeliverableChanged { return row })
	case service.EventChatChanged:
		return mapRealtimeValue(event, func(row db.Chat) map[string]uuid.UUID { return map[string]uuid.UUID{"id": row.ID} })
	case service.EventChatMessageChanged:
		return mapRealtimeValue(event, func(row db.ChatMessage) map[string]uuid.UUID {
			return map[string]uuid.UUID{"id": row.ID, "chat_id": row.ChatID}
		})
	case service.EventRunInputChanged:
		return mapRealtimeValue(event, func(row service.RunInputChanged) any {
			return struct {
				runInputResponse
				Scope   string     `json:"scope"`
				IssueID *uuid.UUID `json:"issue_id"`
				ChatID  *uuid.UUID `json:"chat_id"`
			}{toRunInputResponse(row.RunInput), row.Scope, row.IssueID, row.ChatID}
		})
	case service.EventRunEventCreated:
		return mapRealtimeValue(event, func(row service.RunEventCreated) any {
			return struct {
				RunID  uuid.UUID  `json:"run_id"`
				ChatID *uuid.UUID `json:"chat_id,omitempty"`
				Seq    int64      `json:"seq"`
			}{row.RunID, row.ChatID, row.Seq}
		})
	case service.EventRunChanged:
		return mapRealtimeValue(event, func(row service.RunChanged) service.RunChanged { return row })
	case service.EventCommentDeleted:
		return mapRealtimeValue(event, func(row service.CommentDeletion) any {
			return struct {
				ID          uuid.UUID `json:"id"`
				IssueID     uuid.UUID `json:"issue_id"`
				Placeholder bool      `json:"placeholder"`
			}{row.ID, row.IssueID, row.Placeholder}
		})
	case service.EventActivityCreated, service.EventIssueAttachmentsChanged, service.EventIssuePRChanged, service.EventIssueEnvironmentChanged:
		return mapRealtimeValue(event, func(id uuid.UUID) map[string]uuid.UUID { return map[string]uuid.UUID{"issue_id": id} })
	case service.EventProjectResourceChanged:
		return mapRealtimeValue(event, func(id uuid.UUID) map[string]uuid.UUID { return map[string]uuid.UUID{"project_id": id} })
	case service.EventIssuePositionsChanged:
		return mapRealtimeValue(event, func(key string) map[string]string { return map[string]string{"status_key": key} })
	case service.EventStatusChanged, service.EventWorkflowChanged, service.EventPinChanged, service.EventInboxChanged:
		// These only tell clients to refetch; any Value is ignored.
		return struct{}{}, nil
	default:
		return nil, fmt.Errorf("unknown realtime event type %q", event.Type)
	}
}

// realtimeValue returns event.Value as T, or an error naming the event and
// both types when the service attached something else.
func realtimeValue[T any](event service.Event) (T, error) {
	value, ok := event.Value.(T)
	if !ok {
		return value, fmt.Errorf("realtime event %q: value is %T, want %T", event.Type, event.Value, value)
	}
	return value, nil
}

func mapRealtimeValue[T, R any](event service.Event, convert func(T) R) (any, error) {
	value, err := realtimeValue[T](event)
	if err != nil {
		return nil, err
	}
	return convert(value), nil
}

// isChatRealtimeEvent reports whether an event requires an explicit chat audience.
func isChatRealtimeEvent(event service.Event) (bool, error) {
	switch event.Type {
	case service.EventChatChanged, service.EventChatDeleted, service.EventChatMessageChanged:
		return true, nil
	case service.EventRunChanged:
		run, err := realtimeValue[service.RunChanged](event)
		return err == nil && (run.Scope == "chat" || run.ChatID != nil), err
	case service.EventRunEventCreated:
		row, err := realtimeValue[service.RunEventCreated](event)
		return err == nil && row.ChatID != nil, err
	case service.EventRunInputChanged:
		input, err := realtimeValue[service.RunInputChanged](event)
		return err == nil && (input.Scope == "chat" || input.ChatID != nil || input.SourceChatMessageID.Valid || input.Kind == "steer_chat"), err
	default:
		return false, nil
	}
}
