package realtime

import (
	"errors"
	"sync"

	"github.com/google/uuid"
)

var (
	ErrConnectionLimit = errors.New("realtime connection limit exceeded")
	ErrClosed          = errors.New("realtime hub is closed")
)

const connectionLimit = 20
const queueSize = 64

type Hub struct {
	mu         sync.Mutex
	closed     bool
	workspaces map[uuid.UUID]map[uuid.UUID]map[*Connection]struct{}
	running    sync.WaitGroup
}

func NewHub() *Hub {
	return &Hub{workspaces: make(map[uuid.UUID]map[uuid.UUID]map[*Connection]struct{})}
}

// Reserve counts pending upgrades toward the cap, including concurrent handshakes.
func (h *Hub) Reserve(workspaceID, userID uuid.UUID) (*Connection, error) {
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
	c := &Connection{hub: h, workspaceID: workspaceID, userID: userID, send: make(chan []byte, queueSize), done: make(chan struct{})}
	connections[c] = struct{}{}
	return c, nil
}

// Publish shares an immutable frame and does no socket I/O.
func (h *Hub) Publish(workspaceID uuid.UUID, userID *uuid.UUID, frame []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, connections := range h.workspaces[workspaceID] {
		if userID != nil && id != *userID {
			continue
		}
		for c := range connections {
			if c.stopping {
				continue
			}
			select {
			case c.send <- frame:
			default:
				// Keep the reservation until the socket is closed so the cap
				// still counts a dropped connection with a write in progress.
				c.stop()
			}
		}
	}
}

func (h *Hub) remove(c *Connection) {
	users := h.workspaces[c.workspaceID]
	connections := users[c.userID]
	if _, ok := connections[c]; !ok {
		return
	}
	delete(connections, c)
	c.stop()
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
				h.remove(c)
			}
		}
	}
	h.mu.Unlock()
	h.running.Wait()
}
