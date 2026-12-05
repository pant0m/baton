package realtime

import (
	"errors"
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
	workspaces   map[uuid.UUID]map[uuid.UUID]map[*Connection]struct{}
	running      sync.WaitGroup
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
	c := &Connection{hub: h, workspaceID: workspaceID, userID: userID, restricted: restricted, send: make(chan []byte, queueSize), done: make(chan struct{})}
	connections[c] = struct{}{}
	return c, nil
}

// ConnectedUserIDs returns a snapshot of user IDs currently connected to workspaceID.
func (h *Hub) ConnectedUserIDs(workspaceID uuid.UUID) []uuid.UUID {
	h.mu.Lock()
	defer h.mu.Unlock()
	users := h.workspaces[workspaceID]
	if len(users) == 0 {
		return nil
	}
	out := make([]uuid.UUID, 0, len(users))
	for id, connections := range users {
		if len(connections) > 0 {
			out = append(out, id)
		}
	}
	return out
}

// Publish shares an immutable frame and does no socket I/O. A frame without
// a user skips restricted connections; see PublishRestricted.
func (h *Hub) Publish(workspaceID uuid.UUID, userID *uuid.UUID, frame []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, connections := range h.workspaces[workspaceID] {
		if userID != nil && id != *userID {
			continue
		}
		for c := range connections {
			if userID == nil && c.restricted {
				continue
			}
			c.enqueue(frame)
		}
	}
}

// PublishUser delivers account events even when the user is viewing a different workspace.
func (h *Hub) PublishUser(userID uuid.UUID, frame []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, users := range h.workspaces {
		for c := range users[userID] {
			c.enqueue(frame)
		}
	}
}

// RestrictedUserIDs returns the users with a restricted connection to workspaceID.
func (h *Hub) RestrictedUserIDs(workspaceID uuid.UUID) []uuid.UUID {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []uuid.UUID
	for id, connections := range h.workspaces[workspaceID] {
		for c := range connections {
			if c.restricted {
				out = append(out, id)
				break
			}
		}
	}
	return out
}

// PublishRestricted shares a workspace-wide frame with restricted connections only.
func (h *Hub) PublishRestricted(workspaceID uuid.UUID, frame []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, connections := range h.workspaces[workspaceID] {
		for c := range connections {
			if c.restricted {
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
