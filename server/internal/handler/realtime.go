package handler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/url"
	"slices"
	"sync"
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
	personal := len(query["scope"]) == 1 && query.Get("scope") == "personal" && !query.Has("workspace_id")
	wsID, parseErr := uuid.Parse(query.Get("workspace_id"))
	if queryErr != nil || (!personal && (query.Has("scope") || parseErr != nil || len(query["workspace_id"]) != 1)) {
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
	// A guest's connection is restricted from the start; members are let through once known.
	con, err := h.deps.Realtime.ReserveRestricted(wsID, user.ID)
	if errors.Is(err, realtime.ErrConnectionLimit) {
		writeError(w, http.StatusTooManyRequests, "rate_limited", "too many realtime connections")
		return
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "realtime unavailable")
		return
	}
	defer con.Release()
	if !personal {
		_, member, err := h.workspaces.GetForMember(r.Context(), wsID, user.ID)
		switch {
		case errors.Is(err, service.ErrNotMember):
			writeError(w, http.StatusForbidden, "forbidden", "forbidden")
			return
		case err != nil:
			h.deps.Logger.Error("load realtime workspace membership", "error", err)
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		if member.Role != service.RoleGuest {
			con.SetRestricted(false)
		}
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

const maxWorkspaceRealtimeQueue = 2048

type dispatchedEvent struct {
	event  service.Event
	maxSeq uint64
}

type workspaceEventQueue struct {
	events  []dispatchedEvent
	running bool
}

// realtimeDispatcher executes realtime fanout and DB visibility checks off the
// HTTP write path while preserving strict per-workspace FIFO ordering and
// causal connection cutoffs (sockets opened after Publish never receive older events).
type realtimeDispatcher struct {
	mu     sync.Mutex
	closed bool
	queues map[uuid.UUID]*workspaceEventQueue
	wg     sync.WaitGroup
	handle func(service.Event, uint64)
	logger *slog.Logger
}

func newRealtimeDispatcher(handle func(service.Event, uint64), logger *slog.Logger) *realtimeDispatcher {
	return &realtimeDispatcher{
		queues: make(map[uuid.UUID]*workspaceEventQueue),
		handle: handle,
		logger: logger,
	}
}

func (d *realtimeDispatcher) Enqueue(event service.Event, maxSeq uint64) {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return
	}
	q := d.queues[event.WorkspaceID]
	if q == nil {
		q = &workspaceEventQueue{}
		d.queues[event.WorkspaceID] = q
	}
	if len(q.events) >= maxWorkspaceRealtimeQueue {
		d.mu.Unlock()
		if d.logger != nil {
			d.logger.Warn("realtime dispatch queue saturated; running synchronously", "workspace_id", event.WorkspaceID, "type", event.Type)
		}
		d.handle(event, maxSeq)
		return
	}
	q.events = append(q.events, dispatchedEvent{event: event, maxSeq: maxSeq})
	if !q.running {
		q.running = true
		d.wg.Add(1)
		go d.runWorkspace(event.WorkspaceID, q)
	}
	d.mu.Unlock()
}

func (d *realtimeDispatcher) runWorkspace(wsID uuid.UUID, q *workspaceEventQueue) {
	defer d.wg.Done()
	for {
		d.mu.Lock()
		if len(q.events) == 0 {
			q.running = false
			delete(d.queues, wsID)
			d.mu.Unlock()
			return
		}
		item := q.events[0]
		q.events[0] = dispatchedEvent{}
		q.events = q.events[1:]
		if len(q.events) == 0 {
			q.events = nil
		}
		d.mu.Unlock()
		d.handle(item.event, item.maxSeq)
	}
}

func (d *realtimeDispatcher) Close() {
	d.mu.Lock()
	d.closed = true
	d.mu.Unlock()
	d.wg.Wait()
}

type realtimePublisher struct {
	runs       *service.RunService
	hub        *realtime.Hub
	webhooks   *service.WebhookService
	docs       *service.DocService
	issues     *service.IssueService
	projects   *service.ProjectService
	comments   *service.CommentService
	logger     *slog.Logger
	dispatcher *realtimeDispatcher
}

func personalizeCommentForUser(row service.Comment, userID uuid.UUID) service.Comment {
	if len(row.Reactions) == 0 {
		return row
	}
	cloned := make([]service.CommentReactionSummary, len(row.Reactions))
	copy(cloned, row.Reactions)
	for i := range cloned {
		cloned[i].ReactedByMe = userID != uuid.Nil && slices.Contains(cloned[i].UserIDs, userID)
	}
	row.Reactions = cloned
	return row
}

func neutralizeCommentForWebhook(row service.Comment) service.Comment {
	cleaned := personalizeCommentForUser(row, uuid.Nil)
	cleaned.SourceRunID.Bytes = [16]byte{}
	cleaned.SourceRunID.Valid = false
	return cleaned
}

func (p realtimePublisher) Publish(event service.Event) {
	if p.dispatcher != nil {
		maxSeq := uint64(math.MaxUint64)
		if p.hub != nil {
			maxSeq = p.hub.CurrentSeq()
		}
		p.dispatcher.Enqueue(event, maxSeq)
		return
	}
	p.publishSync(event, math.MaxUint64)
}

func (p realtimePublisher) publishSync(event service.Event, maxSeq uint64) {
	// Defense in depth: realtimePayload checks every assertion, but a response
	// converter bug must not take down the publishing goroutine.
	defer func() {
		if recovered := recover(); recovered != nil {
			p.logger.Error("encode realtime event", "type", event.Type, "panic", recovered)
		}
	}()
	if p.runs != nil {
		p.runs.CloseParkedSessions(event)
	}
	if event.Type == service.EventDocChanged || event.Type == service.EventDocCommentChanged {
		var docID uuid.UUID
		switch value := event.Value.(type) {
		case uuid.UUID:
			docID = value
		case service.DocCommentChanged:
			docID = value.DocID
		default:
			p.logger.Error("invalid document event", "type", event.Type)
			return
		}
		connected := p.hub.ConnectedUserIDsUpTo(event.WorkspaceID, maxSeq)
		if len(connected) == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		readers, err := p.docs.ConnectedReaders(ctx, event.WorkspaceID, docID, connected)
		if err != nil {
			p.logger.Error("resolve realtime document readers", "error", err)
			return
		}
		for _, reader := range readers {
			event.UserID = &reader
			p.publishWire(event, maxSeq)
		}
		return
	}
	if event.UserID == nil && (event.Type == service.EventIssueCreated || event.Type == service.EventIssueUpdated ||
		event.Type == service.EventCommentCreated || event.Type == service.EventCommentUpdated) {
		// Validate payload shape and JSON encoding once up front, even when no WebSocket clients are connected.
		basePayload, err := realtimePayload(event)
		if err != nil {
			p.logger.Error("encode realtime event", "type", event.Type, "error", err)
			return
		}
		baseWire := realtime.Event{Type: event.Type, WorkspaceID: event.WorkspaceID, Payload: basePayload}
		if event.Actor.Type != "" {
			baseWire.Actor = &realtime.Actor{Type: event.Actor.Type, ID: event.Actor.ID}
		}
		if _, err := baseWire.Encode(); err != nil {
			p.logger.Error("encode realtime event", "type", event.Type, "error", err)
			return
		}
		if p.webhooks != nil && !event.Shared && !event.SkipWebhook {
			neutral := event
			if issue, ok := neutral.Value.(service.Issue); ok {
				issue.Subscribed = false
				issue.SubscribedByAgent = false
				issue.Unread = false
				issue.Reactions = service.PersonalizeIssueReactions(issue.Reactions, uuid.Nil)
				issue.Duplicates = service.FilterPublicIssueDuplicates(issue.Duplicates)
				neutral.Value = issue
			} else if comment, ok := neutral.Value.(service.Comment); ok {
				neutral.Value = neutralizeCommentForWebhook(comment)
			}
			p.webhooks.Enqueue(neutral)
		}
		recipients := p.hub.ConnectedUserIDsUpTo(event.WorkspaceID, maxSeq)
		if len(recipients) == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		var issueID uuid.UUID
		switch value := event.Value.(type) {
		case service.Issue:
			issueID = value.ID
		case service.Comment:
			issueID = value.IssueID
		}
		recipients, err = p.issues.ConnectedReaders(ctx, event.WorkspaceID, issueID, recipients)
		if err != nil {
			p.logger.Error("resolve realtime issue readers", "error", err)
			return
		}
		restrictedSet := make(map[uuid.UUID]struct{})
		if _, isComment := event.Value.(service.Comment); isComment {
			for _, uid := range p.hub.RestrictedUserIDsUpTo(event.WorkspaceID, maxSeq) {
				restrictedSet[uid] = struct{}{}
			}
		}
		var commentSourceRunReaders map[uuid.UUID]bool
		if commentVal, ok := event.Value.(service.Comment); ok && commentVal.SourceRunID.Valid {
			srcIssueID, srcOK := p.comments.ResolveCommentSourceRunIssue(ctx, event.WorkspaceID, commentVal)
			commentSourceRunReaders = make(map[uuid.UUID]bool, len(recipients))
			if srcOK {
				if srcIssueID == commentVal.IssueID {
					for _, uid := range recipients {
						if _, guest := restrictedSet[uid]; !guest {
							commentSourceRunReaders[uid] = true
						}
					}
				} else if p.issues != nil {
					if allowed, rErr := p.issues.ConnectedReaders(ctx, event.WorkspaceID, srcIssueID, recipients); rErr == nil {
						for _, uid := range allowed {
							if _, guest := restrictedSet[uid]; !guest {
								commentSourceRunReaders[uid] = true
							}
						}
					}
				}
			}
		}
		var personalizedIssues map[uuid.UUID]service.Issue
		if issueVal, ok := event.Value.(service.Issue); ok && p.issues != nil && len(recipients) > 0 {
			personalizedIssues = p.issues.PersonalizeIssueForUsers(ctx, event.WorkspaceID, recipients, issueVal)
		}
		for _, recipientID := range recipients {
			userEvent := event
			switch val := event.Value.(type) {
			case service.Issue:
				if personalized, ok := personalizedIssues[recipientID]; ok {
					userEvent.Value = personalized
				} else {
					val.Subscribed = slices.Contains(val.SubscriberIDs, recipientID)
					val.Reactions = service.PersonalizeIssueReactions(val.Reactions, recipientID)
					userEvent.Value = val
				}
			case service.Comment:
				personalized := personalizeCommentForUser(val, recipientID)
				if personalized.SourceRunID.Valid && !commentSourceRunReaders[recipientID] {
					personalized.SourceRunID.Valid = false
				}
				userEvent.Value = personalized
			}
			payload, err := realtimePayload(userEvent)
			if err != nil {
				p.logger.Error("encode personalized realtime event", "type", event.Type, "error", err)
				continue
			}
			target := recipientID
			wire := realtime.Event{Type: event.Type, WorkspaceID: event.WorkspaceID, Payload: payload, UserID: &target}
			if event.Actor.Type != "" {
				wire.Actor = &realtime.Actor{Type: event.Actor.Type, ID: event.Actor.ID}
			}
			frame, err := wire.Encode()
			if err != nil {
				p.logger.Error("encode personalized realtime frame", "type", event.Type, "error", err)
				continue
			}
			p.hub.PublishUpTo(wire.WorkspaceID, &target, maxSeq, frame)
		}
		return
	}
	p.publishWire(event, maxSeq)
}

func (p realtimePublisher) publishWire(event service.Event, maxSeq uint64) {
	payload, err := realtimePayload(event)
	if err != nil {
		p.logger.Error("encode realtime event", "type", event.Type, "error", err)
		return
	}
	wire := realtime.Event{Type: event.Type, WorkspaceID: event.WorkspaceID, Payload: payload, UserID: event.UserID}
	// Released clients refetch the list on a document change with no ID.
	if event.Type == service.EventDocAccessChanged {
		wire.Type = service.EventDocChanged
	}
	if event.Actor.Type != "" {
		wire.Actor = &realtime.Actor{Type: event.Actor.Type, ID: event.Actor.ID}
	}
	frame, err := wire.Encode()
	if err != nil {
		p.logger.Error("encode realtime event", "type", event.Type, "error", err)
		return
	}
	if wire.Type == service.EventPersonalInvitesChanged {
		p.hub.PublishUserUpTo(*wire.UserID, maxSeq, frame)
		return
	}
	if wire.UserID == nil && !event.Shared {
		if projectID, ok := realtimeEventProjectID(event); ok && p.projects != nil {
			p.publishScopedToReaders(event, wire, frame, maxSeq, func(ctx context.Context, users []uuid.UUID) ([]uuid.UUID, error) {
				return p.projects.ConnectedReaders(ctx, wire.WorkspaceID, projectID, users)
			})
			// Guest clients rely on a payload-stripped project:updated hint to refetch
			// their accessible project list when access or project metadata changes.
			if event.Type == service.EventProjectUpdated {
				p.publishToGuests(event, wire, maxSeq)
			}
			if p.webhooks != nil {
				p.webhooks.Enqueue(event)
			}
			return
		}
		if !event.ProjectScoped {
			if issueID, ok := realtimeEventIssueID(event); ok && p.issues != nil {
				p.publishScopedToReaders(event, wire, frame, maxSeq, func(ctx context.Context, users []uuid.UUID) ([]uuid.UUID, error) {
					return p.issues.ConnectedReaders(ctx, wire.WorkspaceID, issueID, users)
				})
				if p.webhooks != nil {
					p.webhooks.Enqueue(event)
				}
				return
			}
		}
	}
	p.hub.PublishUpTo(wire.WorkspaceID, wire.UserID, maxSeq, frame)
	if wire.UserID == nil {
		p.publishToGuests(event, wire, maxSeq)
	}
	if p.webhooks != nil && wire.UserID == nil && !event.Shared {
		p.webhooks.Enqueue(event)
	}
}

func (p realtimePublisher) publishScopedToReaders(
	event service.Event,
	wire realtime.Event,
	frame []byte,
	maxSeq uint64,
	resolve func(ctx context.Context, users []uuid.UUID) ([]uuid.UUID, error),
) {
	connected := p.hub.ConnectedUserIDsUpTo(wire.WorkspaceID, maxSeq)
	if len(connected) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	readers, err := resolve(ctx, connected)
	if err != nil {
		p.logger.Error("resolve realtime scoped readers", "type", event.Type, "error", err)
		return
	}
	if len(readers) == 0 {
		return
	}
	restrictedSet := make(map[uuid.UUID]struct{})
	for _, uid := range p.hub.RestrictedUserIDsUpTo(wire.WorkspaceID, maxSeq) {
		restrictedSet[uid] = struct{}{}
	}
	var guestFrame []byte
	guestAllowed := false
	// ProjectUpdated guest hints are delivered via publishToGuests (payload-stripped)
	// so guests are not notified twice.
	if len(restrictedSet) > 0 && event.Type != service.EventProjectUpdated {
		if gw, ok := guestRealtimeWire(event, wire); ok {
			if encoded, encErr := gw.Encode(); encErr == nil {
				guestFrame = encoded
				guestAllowed = true
			} else {
				p.logger.Error("encode scoped guest realtime event", "type", event.Type, "error", encErr)
			}
		}
	}
	for _, reader := range readers {
		target := reader
		if _, restricted := restrictedSet[target]; restricted {
			if guestAllowed {
				p.hub.PublishUpTo(wire.WorkspaceID, &target, maxSeq, guestFrame)
			}
			continue
		}
		p.hub.PublishUpTo(wire.WorkspaceID, &target, maxSeq, frame)
	}
}

// realtimeEventProjectID returns the project scope of a workspace-wide event when
// delivery must respect private-project membership.
func realtimeEventProjectID(event service.Event) (uuid.UUID, bool) {
	if event.ProjectID != nil && *event.ProjectID != uuid.Nil {
		return *event.ProjectID, true
	}
	switch value := event.Value.(type) {
	case service.Project:
		if event.Type == service.EventProjectCreated || event.Type == service.EventProjectUpdated {
			return value.ID, true
		}
	case uuid.UUID:
		if event.Type == service.EventProjectResourceChanged {
			return value, true
		}
	}
	return uuid.Nil, false
}

// realtimeEventIssueID returns the issue scope of a workspace-wide event whose
// delivery must follow private-project visibility.
func realtimeEventIssueID(event service.Event) (uuid.UUID, bool) {
	switch value := event.Value.(type) {
	case service.RunInputChanged:
		if value.IssueID != nil && *value.IssueID != uuid.Nil {
			return *value.IssueID, true
		}
	case service.RunChanged:
		if value.IssueID != nil && *value.IssueID != uuid.Nil {
			return *value.IssueID, true
		}
	case service.RunEventCreated:
		if value.IssueID != nil && *value.IssueID != uuid.Nil {
			return *value.IssueID, true
		}
	case service.IssueDeliverableChanged:
		if value.IssueID != uuid.Nil {
			return value.IssueID, true
		}
	case service.CommentReactionChanged:
		if value.IssueID != uuid.Nil {
			return value.IssueID, true
		}
	case service.CommentDeletion:
		if value.IssueID != uuid.Nil {
			return value.IssueID, true
		}
	case service.IssueSubscriberChanged:
		if value.IssueID != uuid.Nil {
			return value.IssueID, true
		}
	case service.WakeupChanged:
		if value.IssueID != nil && *value.IssueID != uuid.Nil {
			return *value.IssueID, true
		}
	case service.PeerAskChanged:
		if value.IssueID != uuid.Nil {
			return value.IssueID, true
		}
	case uuid.UUID:
		switch event.Type {
		case service.EventActivityCreated,
			service.EventIssueAttachmentsChanged,
			service.EventIssuePRChanged,
			service.EventIssueEnvironmentChanged,
			service.EventIssueReadChanged:
			return value, true
		}
	}
	return uuid.Nil, false
}

// publishToGuests forwards a workspace-wide event to guest connections when it
// only tells clients what to refetch. Events about chats, agents' inputs,
// runtimes and workspace settings never reach guests, and project events lose
// their payload because a guest may not see the project.
func (p realtimePublisher) publishToGuests(event service.Event, wire realtime.Event, maxSeq uint64) {
	wire, ok := guestRealtimeWire(event, wire)
	if !ok {
		return
	}
	frame, err := wire.Encode()
	if err != nil {
		p.logger.Error("encode guest realtime event", "type", event.Type, "error", err)
		return
	}
	issueID, scoped := guestEventIssue(event)
	if !scoped {
		p.hub.PublishRestrictedUpTo(wire.WorkspaceID, maxSeq, frame)
		return
	}
	// An event about one issue reaches only the guests who may read it.
	guests := p.hub.RestrictedUserIDsUpTo(wire.WorkspaceID, maxSeq)
	if len(guests) == 0 || p.issues == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	readers, err := p.issues.ConnectedReaders(ctx, wire.WorkspaceID, issueID, guests)
	if err != nil {
		p.logger.Error("resolve realtime guest readers", "type", event.Type, "error", err)
		return
	}
	for _, reader := range readers {
		p.hub.PublishUpTo(wire.WorkspaceID, &reader, maxSeq, frame)
	}
}

// guestEventIssue returns the issue a guest-visible event is about, if any.
func guestEventIssue(event service.Event) (uuid.UUID, bool) {
	switch value := event.Value.(type) {
	case service.CommentDeletion:
		return value.IssueID, true
	case service.CommentReactionChanged:
		return value.IssueID, true
	case service.IssueSubscriberChanged:
		return value.IssueID, true
	case service.IssueDeliverableChanged:
		return value.IssueID, true
	case service.RunChanged:
		if value.IssueID != nil {
			return *value.IssueID, true
		}
	case uuid.UUID:
		switch event.Type {
		case service.EventActivityCreated, service.EventIssueAttachmentsChanged, service.EventIssuePRChanged:
			return value, true
		}
	}
	return uuid.Nil, false
}

// guestRealtimeWire returns the frame a guest connection gets for a
// workspace-wide event, or false when guests get none.
func guestRealtimeWire(event service.Event, wire realtime.Event) (realtime.Event, bool) {
	if event.Shared {
		return wire, false
	}
	switch event.Type {
	case service.EventIssueDeleted, service.EventCommentDeleted, service.EventActivityCreated, service.EventIssueAttachmentsChanged,
		service.EventIssuePRChanged, service.EventIssuePositionsChanged, service.EventCommentReactionChanged,
		service.EventIssueSubscriberChanged, service.EventLabelChanged, service.EventIssueTypeChanged, service.EventIssuePropertyChanged,
		service.EventWorkspaceChanged,
		service.EventMemberChanged, service.EventStatusChanged, service.EventWorkflowChanged, service.EventDocAccessChanged,
		service.EventDocFolderChanged, service.EventProjectDeleted, service.EventAgentChanged, service.EventSquadChanged,
		service.EventIssueDeliverableChanged:
	case service.EventProjectCreated, service.EventProjectUpdated:
		project, ok := event.Value.(service.Project)
		if !ok {
			return wire, false
		}
		wire.Payload = map[string]uuid.UUID{"id": project.ID}
	case service.EventRunChanged:
		run, ok := event.Value.(service.RunChanged)
		if !ok || run.Scope == "chat" || run.ChatID != nil {
			return wire, false
		}
		wire.Payload = struct {
			ID      uuid.UUID  `json:"id"`
			Scope   string     `json:"scope"`
			IssueID *uuid.UUID `json:"issue_id"`
			SquadID *uuid.UUID `json:"squad_id"`
			AgentID uuid.UUID  `json:"agent_id"`
			Status  string     `json:"status"`
		}{run.ID, run.Scope, run.IssueID, run.SquadID, run.AgentID, run.Status}
	default:
		return wire, false
	}
	return wire, true
}

// realtimePayload builds the wire payload of a service event. It never
// panics on a mismatched Value: every assertion is checked and reported as an
// error, so Publish logs and drops the event instead of recovering.
func realtimePayload(event service.Event) (any, error) {
	if (event.Type == service.EventChatViewChanged || event.Type == service.EventChatPinnedAgentsChanged) && event.UserID == nil {
		return nil, fmt.Errorf("chat view event %q missing user", event.Type)
	}
	if (event.Type == service.EventDocChanged || event.Type == service.EventDocDeleted || event.Type == service.EventDocCommentChanged) && event.UserID == nil {
		return nil, fmt.Errorf("document event %q missing reader", event.Type)
	}
	chatScoped, err := isChatRealtimeEvent(event)
	if err != nil {
		return nil, err
	}
	if chatScoped && event.UserID == nil && !event.Shared {
		return nil, fmt.Errorf("realtime event %q: missing chat audience", event.Type)
	}
	switch event.Type {
	case service.EventPersonalInvitesChanged:
		if event.UserID == nil {
			return nil, fmt.Errorf("personal invites event missing recipient")
		}
		return struct{}{}, nil
	case service.EventIssueCreated, service.EventIssueUpdated:
		return mapRealtimeValue(event, toIssueDetailResponse)
	case service.EventCommentCreated, service.EventCommentUpdated:
		return mapRealtimeValue(event, toCommentResponse)
	case service.EventProjectCreated, service.EventProjectUpdated:
		return mapRealtimeValue(event, toProjectResponse)
	case service.EventIssueDeleted, service.EventProjectDeleted, service.EventProjectFolderChanged, service.EventQuickActionChanged, service.EventRuntimeChanged, service.EventRuntimeProfileChanged, service.EventAgentChanged, service.EventSkillChanged, service.EventMCPChanged, service.EventSquadChanged, service.EventChatDeleted, service.EventLabelChanged, service.EventIssueTypeChanged, service.EventWorkspaceChanged, service.EventMemberChanged, service.EventInviteChanged, service.EventIssueViewChanged, service.EventDocChanged, service.EventDocDeleted, service.EventDocFolderChanged, service.EventAutopilotChanged:
		return mapRealtimeValue(event, func(id uuid.UUID) map[string]uuid.UUID { return map[string]uuid.UUID{"id": id} })
	case service.EventMessagingChannelChanged:
		return mapRealtimeValue(event, func(row service.MessagingChannelChanged) service.MessagingChannelChanged { return row })
	case service.EventDocCommentChanged:
		return mapRealtimeValue(event, func(row service.DocCommentChanged) service.DocCommentChanged { return row })
	case service.EventIssueDeliverableChanged:
		return mapRealtimeValue(event, func(row service.IssueDeliverableChanged) service.IssueDeliverableChanged { return row })
	case service.EventPeerAskChanged:
		return mapRealtimeValue(event, func(row service.PeerAskChanged) service.PeerAskChanged { return row })
	case service.EventCommentReactionChanged:
		return mapRealtimeValue(event, func(row service.CommentReactionChanged) service.CommentReactionChanged { return row })
	case service.EventWakeupChanged:
		return mapRealtimeValue(event, func(row service.WakeupChanged) service.WakeupChanged { return row })
	case service.EventIssueSubscriberChanged:
		return mapRealtimeValue(event, func(row service.IssueSubscriberChanged) service.IssueSubscriberChanged { return row })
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
	case service.EventActivityCreated, service.EventIssueAttachmentsChanged, service.EventIssuePRChanged, service.EventIssueEnvironmentChanged, service.EventIssueReadChanged:
		return mapRealtimeValue(event, func(id uuid.UUID) map[string]uuid.UUID { return map[string]uuid.UUID{"issue_id": id} })
	case service.EventProjectResourceChanged:
		return mapRealtimeValue(event, func(id uuid.UUID) map[string]uuid.UUID { return map[string]uuid.UUID{"project_id": id} })
	case service.EventIssuePositionsChanged:
		return mapRealtimeValue(event, func(key string) map[string]string { return map[string]string{"status_key": key} })
	case service.EventDocAccessChanged, service.EventStatusChanged, service.EventWorkflowChanged, service.EventPinChanged, service.EventInboxChanged, service.EventChatViewChanged, service.EventChatPinnedAgentsChanged, service.EventIssuePropertyChanged:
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
	case service.EventWakeupChanged:
		wakeup, err := realtimeValue[service.WakeupChanged](event)
		return err == nil && wakeup.ChatID != nil, err
	default:
		return false, nil
	}
}
