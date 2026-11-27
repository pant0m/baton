// Package daemonws manages authenticated execution daemon connections.
package daemonws

import (
	"encoding/json"
	"sync"

	"github.com/google/uuid"

	"baton/server/pkg/protocol"
)

type Target struct {
	WorkspaceID uuid.UUID
	OwnerUserID uuid.UUID
	RuntimeID   uuid.UUID
	Generation  int64
}

type Hub struct {
	mu      sync.Mutex
	current map[uuid.UUID]*Connection
	closed  bool
}

func NewHub() *Hub {
	return &Hub{current: make(map[uuid.UUID]*Connection)}
}

func (h *Hub) Register(target Target, tokenID uuid.UUID) *Connection {
	h.mu.Lock()
	defer h.mu.Unlock()
	old := h.current[target.RuntimeID]
	if h.closed || old != nil && (old.target.Generation > target.Generation ||
		old.target.WorkspaceID != target.WorkspaceID || old.target.OwnerUserID != target.OwnerUserID) {
		return nil
	}
	c := &Connection{
		id: uuid.New(), target: target, tokenID: tokenID, hub: h,
		send: make(chan protocol.Envelope, 32), done: make(chan struct{}),
	}
	h.current[target.RuntimeID] = c
	if old != nil {
		old.stop()
	}
	return c
}

func (h *Hub) Unregister(runtimeID, connID uuid.UUID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if c := h.current[runtimeID]; c != nil && c.id == connID {
		delete(h.current, runtimeID)
		c.stop()
	}
}

func (h *Hub) DisconnectRuntime(runtimeID uuid.UUID, throughGeneration int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if c := h.current[runtimeID]; c != nil && c.target.Generation <= throughGeneration {
		delete(h.current, runtimeID)
		c.stop()
	}
}

func (h *Hub) DisconnectSuperseded(runtimeID uuid.UUID, generation int64) {
	h.DisconnectRuntime(runtimeID, generation-1)
}

func (h *Hub) DisconnectByUser(userID uuid.UUID) {
	h.disconnect(func(c *Connection) bool { return c.target.OwnerUserID == userID })
}

func (h *Hub) DisconnectToken(userID, tokenID uuid.UUID) {
	h.disconnect(func(c *Connection) bool { return c.target.OwnerUserID == userID && c.tokenID == tokenID })
}

func (h *Hub) disconnect(match func(*Connection) bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, c := range h.current {
		if match(c) {
			delete(h.current, id)
			c.stop()
		}
	}
}

func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for _, c := range h.current {
		c.stop()
	}
	clear(h.current)
}

func (h *Hub) NotifyTaskAvailable(wsID, runtimeID uuid.UUID) {
	h.notify(wsID, runtimeID, protocol.TypeTaskAvailable, protocol.TaskAvailablePayload{WorkspaceID: wsID, RuntimeID: runtimeID})
}

func (h *Hub) NotifyCancelRun(wsID, runtimeID, runID uuid.UUID, reason string) {
	h.notify(wsID, runtimeID, protocol.TypeCancelRun, protocol.CancelRunPayload{RunID: runID, Reason: reason})
}

func (h *Hub) notify(wsID, runtimeID uuid.UUID, kind string, payload any) {
	h.mu.Lock()
	c := h.current[runtimeID]
	h.mu.Unlock()
	if c != nil && c.target.WorkspaceID == wsID {
		c.enqueue(message(kind, payload))
	}
}

func message(kind string, payload any) protocol.Envelope {
	// All callers pass protocol payloads containing JSON-compatible fields.
	raw, _ := json.Marshal(payload)
	return protocol.Envelope{Type: kind, Payload: raw}
}
