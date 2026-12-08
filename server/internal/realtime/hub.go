package realtime

import (
	"errors"
	"math"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

var (
	ErrConnectionLimit = errors.New("realtime connection limit exceeded")
	ErrClosed          = errors.New("realtime hub is closed")
)

const connectionLimit = 20
const queueSize = 256

type Hub struct {
	pingInterval time.Duration
	mu           sync.Mutex
	closed       bool
	nextSeq      uint64
	workspaces   map[uuid.UUID]map[uuid.UUID]map[*Connection]struct{}
	running      sync.WaitGroup
}

// CurrentSeq returns the current monotonic connection epoch so asynchronous
// event dispatch only delivers to sockets that existed before the event.
func (h *Hub) CurrentSeq() uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.nextSeq
}

func NewHub() *Hub {
	return &Hub{pingInterval: pingInterval, workspaces: make(map[uuid.UUID]map[uuid.UUID]map[*Connection]struct{})}
}

// Reserve counts pending upgrades toward the cap, including concurrent handshakes.
func (h *Hub) Reserve(workspaceID, userID uuid.UUID) (*Connection, error) {
	return h.reserve(workspaceID, userID, false)
}

// ReserveRestricted reserves a connection that receives only targeted frames
// and PublishRestricted frames until SetRestricted(false) lifts the limit.
func (h *Hub) ReserveRestricted(workspaceID, userID uuid.UUID) (*Connection, error) {
	return h.reserve(workspaceID, userID, true)
}

func (h *Hub) reserve(workspaceID, userID uuid.UUID, restricted bool) (*Connection, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, ErrClosed
	}
	users := h.workspaces[workspaceID]
	if users == nil {
		users = make(map[uuid.UUID]map[*Connection]struct{})
		h.workspaces[workspaceID] = users
	}
	connections := users[userID]
	if len(connections) >= connectionLimit {
		return nil, ErrConnectionLimit
	}
	if connections == nil {
		connections = make(map[*Connection]struct{})
		users[userID] = connections
	}
	h.nextSeq++
	c := &Connection{hub: h, workspaceID: workspaceID, userID: userID, restricted: restricted, connectedSeq: h.nextSeq, send: make(chan []byte, queueSize), done: make(chan struct{})}
	connections[c] = struct{}{}
	return c, nil
}

// ConnectedUserIDs returns a snapshot of user IDs currently connected to workspaceID.
func (h *Hub) ConnectedUserIDs(workspaceID uuid.UUID) []uuid.UUID {
	return h.ConnectedUserIDsUpTo(workspaceID, math.MaxUint64)
}

// ConnectedUserIDsUpTo returns user IDs with a connection opened at or before maxSeq.
func (h *Hub) ConnectedUserIDsUpTo(workspaceID uuid.UUID, maxSeq uint64) []uuid.UUID {
	h.mu.Lock()
	defer h.mu.Unlock()
	users := h.workspaces[workspaceID]
	if len(users) == 0 {
		return nil
	}
	out := make([]uuid.UUID, 0, len(users))
	for id, connections := range users {
		for c := range connections {
			if c.connectedSeq <= maxSeq {
				out = append(out, id)
				break
			}
		}
	}
	return out
}

// Publish shares an immutable frame and does no socket I/O. A frame without
// a user skips restricted connections; see PublishRestricted.
func (h *Hub) Publish(workspaceID uuid.UUID, userID *uuid.UUID, frame []byte) {
	h.PublishUpTo(workspaceID, userID, math.MaxUint64, frame)
}

// PublishUpTo delivers frame only to connections opened at or before maxSeq.
func (h *Hub) PublishUpTo(workspaceID uuid.UUID, userID *uuid.UUID, maxSeq uint64, frame []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, connections := range h.workspaces[workspaceID] {
		if userID != nil && id != *userID {
			continue
		}
		for c := range connections {
			if c.connectedSeq > maxSeq {
				continue
			}
			if userID == nil && c.restricted {
				continue
			}
			c.enqueue(frame)
		}
	}
}

// PublishUser delivers account events even when the user is viewing a different workspace.
func (h *Hub) PublishUser(userID uuid.UUID, frame []byte) {
	h.PublishUserUpTo(userID, math.MaxUint64, frame)
}

// PublishUserUpTo delivers account events only to connections opened at or before maxSeq.
func (h *Hub) PublishUserUpTo(userID uuid.UUID, maxSeq uint64, frame []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, users := range h.workspaces {
		for c := range users[userID] {
			if c.connectedSeq <= maxSeq {
				c.enqueue(frame)
			}
		}
	}
}

// RestrictedUserIDs returns the users with a restricted connection to workspaceID.
func (h *Hub) RestrictedUserIDs(workspaceID uuid.UUID) []uuid.UUID {
	return h.RestrictedUserIDsUpTo(workspaceID, math.MaxUint64)
}

// RestrictedUserIDsUpTo returns users with a restricted connection opened at or before maxSeq.
func (h *Hub) RestrictedUserIDsUpTo(workspaceID uuid.UUID, maxSeq uint64) []uuid.UUID {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []uuid.UUID
	for id, connections := range h.workspaces[workspaceID] {
		for c := range connections {
			if c.restricted && c.connectedSeq <= maxSeq {
				out = append(out, id)
				break
			}
		}
	}
	return out
}

// PublishRestricted shares a workspace-wide frame with restricted connections only.
func (h *Hub) PublishRestricted(workspaceID uuid.UUID, frame []byte) {
	h.PublishRestrictedUpTo(workspaceID, math.MaxUint64, frame)
}

// PublishRestrictedUpTo delivers frame to restricted connections opened at or before maxSeq.
func (h *Hub) PublishRestrictedUpTo(workspaceID uuid.UUID, maxSeq uint64, frame []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, connections := range h.workspaces[workspaceID] {
		for c := range connections {
			if c.restricted && c.connectedSeq <= maxSeq {
				c.enqueue(frame)
			}
		}
	}
}

func (h *Hub) DisconnectUser(userID uuid.UUID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, users := range h.workspaces {
		for c := range users[userID] {
			h.remove(c, sessionExpired)
		}
	}
}

func (h *Hub) DisconnectWorkspace(workspaceID uuid.UUID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, connections := range h.workspaces[workspaceID] {
		for c := range connections {
			h.remove(c, sessionExpired)
		}
	}
}

func (h *Hub) DisconnectWorkspaceUser(workspaceID, userID uuid.UUID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.workspaces[workspaceID][userID] {
		h.remove(c, sessionExpired)
	}
}

func (h *Hub) remove(c *Connection, code int) {
	users := h.workspaces[c.workspaceID]
	connections := users[c.userID]
	if _, ok := connections[c]; !ok {
		return
	}
	delete(connections, c)
	c.stop(code)
	if len(connections) == 0 {
		delete(users, c.userID)
	}
	if len(users) == 0 {
		delete(h.workspaces, c.workspaceID)
	}
}

func (h *Hub) Count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, users := range h.workspaces {
		for _, connections := range users {
			n += len(connections)
		}
	}
	return n
}

func (h *Hub) Close() {
	h.mu.Lock()
	h.closed = true
	for _, users := range h.workspaces {
		for _, connections := range users {
			for c := range connections {
				h.remove(c, websocket.CloseGoingAway)
			}
		}
	}
	h.mu.Unlock()
	h.running.Wait()
}
