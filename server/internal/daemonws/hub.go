// Package daemonws manages authenticated execution daemon connections.
package daemonws

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/google/uuid"

	"baton/server/pkg/protocol"
)

// Target is the shared daemon RPC routing key.
type Target = protocol.RuntimeTarget

type Hub struct {
	mu      sync.Mutex
	current map[uuid.UUID]*Connection
	pending map[uuid.UUID]*Connection
	closed  bool

	VerifyMembership func(context.Context, uuid.UUID, uuid.UUID) error
}

func NewHub() *Hub {
	return &Hub{current: make(map[uuid.UUID]*Connection), pending: make(map[uuid.UUID]*Connection)}
}

func (h *Hub) IsConnected(target Target) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.current[target.RuntimeID]
	return c != nil && c.target == target && c.ctx.Err() == nil
}

// Reserve makes a candidate visible to disconnects during verification.
func (h *Hub) Reserve(ctx context.Context, target Target, tokenID uuid.UUID) *Connection {
	h.mu.Lock()
	defer h.mu.Unlock()
	id := target.RuntimeID
	if h.closed || !canReplace(h.current[id], target) || !canReplace(h.pending[id], target) {
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	c := &Connection{
		target: target, tokenID: tokenID, hub: h, ctx: ctx, cancel: cancel,
		send: make(chan protocol.Envelope, 32),
	}
	if old := h.pending[id]; old != nil {
		old.cancel()
	}
	h.pending[id] = c
	return c
}

func canReplace(old *Connection, target Target) bool {
	return old == nil || (old.target.Generation <= target.Generation &&
		old.target.WorkspaceID == target.WorkspaceID && old.target.OwnerUserID == target.OwnerUserID)
}

func (c *Connection) Promote(verification context.Context, authExpiry time.Time, now func() time.Time) bool {
	h := c.hub
	if h.VerifyMembership != nil && h.VerifyMembership(verification, c.target.WorkspaceID, c.target.OwnerUserID) != nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	id := c.target.RuntimeID
	if h.pending[id] != c || verification.Err() != nil || c.ctx.Err() != nil ||
		(!authExpiry.IsZero() && !now().Before(authExpiry)) {
		return false
	}
	delete(h.pending, id)
	if old := h.current[id]; old != nil {
		old.cancel()
	}
	h.current[id] = c
	return true
}

func (c *Connection) Release() {
	h := c.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	id := c.target.RuntimeID
	if h.pending[id] == c {
		delete(h.pending, id)
	}
	if h.current[id] == c {
		delete(h.current, id)
	}
	c.cancel()
}

func (h *Hub) DisconnectRuntime(runtimeID uuid.UUID, throughGeneration int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, connections := range []map[uuid.UUID]*Connection{h.current, h.pending} {
		if c := connections[runtimeID]; c != nil && c.target.Generation <= throughGeneration {
			delete(connections, runtimeID)
			c.cancel()
		}
	}
}

func (h *Hub) DisconnectSuperseded(runtimeID uuid.UUID, generation int64) {
	h.DisconnectRuntime(runtimeID, generation-1)
}

func (h *Hub) DisconnectWorkspace(workspaceID uuid.UUID) {
	h.disconnect(func(c *Connection) bool {
		return c.target.WorkspaceID == workspaceID
	})
}

func (h *Hub) DisconnectWorkspaceUser(workspaceID, userID uuid.UUID) {
	h.disconnect(func(c *Connection) bool {
		return c.target.WorkspaceID == workspaceID && c.target.OwnerUserID == userID
	})
}

// DisconnectUser closes every executor connection that authenticated as userID.
func (h *Hub) DisconnectUser(userID uuid.UUID) {
	h.disconnect(func(c *Connection) bool { return c.target.OwnerUserID == userID })
}

func (h *Hub) DisconnectToken(userID, tokenID uuid.UUID) {
	h.disconnect(func(c *Connection) bool { return c.target.OwnerUserID == userID && c.tokenID == tokenID })
}

func (h *Hub) disconnect(match func(*Connection) bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.disconnectLocked(match)
}

func (h *Hub) disconnectLocked(match func(*Connection) bool) {
	for _, connections := range []map[uuid.UUID]*Connection{h.current, h.pending} {
		for id, c := range connections {
			if match(c) {
				delete(connections, id)
				c.cancel()
			}
		}
	}
}

func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	h.disconnectLocked(func(*Connection) bool { return true })
}

func (h *Hub) NotifyCloseSession(wsID, runtimeID uuid.UUID, sessionID string) {
	h.notify(wsID, runtimeID, protocol.TypeCloseSession, sessionID)
}

func (h *Hub) NotifyTaskAvailable(wsID, runtimeID uuid.UUID) {
	h.notify(wsID, runtimeID, protocol.TypeTaskAvailable, protocol.TaskAvailablePayload{WorkspaceID: wsID, RuntimeID: runtimeID})
}

func (h *Hub) NotifyCancelRun(wsID, runtimeID, runID uuid.UUID, reason string) {
	h.notify(wsID, runtimeID, protocol.TypeCancelRun, protocol.CancelRunPayload{RunID: runID, Reason: reason})
}

func (h *Hub) NotifySteerRun(wsID, runtimeID, runID, inputID uuid.UUID, text string) {
	h.notify(wsID, runtimeID, protocol.TypeSteerRun, protocol.SteerRunPayload{RunID: runID, InputID: inputID, Text: text})
}

func (h *Hub) NotifySteerRunForGeneration(wsID, runtimeID uuid.UUID, generation int64, runID, inputID uuid.UUID, text string) {
	h.notifyForGeneration(wsID, runtimeID, generation, protocol.TypeSteerRun, protocol.SteerRunPayload{RunID: runID, InputID: inputID, Text: text})
}

func (h *Hub) notify(wsID, runtimeID uuid.UUID, kind string, payload any) {
	h.mu.Lock()
	c := h.current[runtimeID]
	h.mu.Unlock()
	if c != nil && c.target.WorkspaceID == wsID {
		c.enqueue(message(kind, payload))
	}
}

func (h *Hub) notifyForGeneration(wsID, runtimeID uuid.UUID, generation int64, kind string, payload any) {
	h.mu.Lock()
	c := h.current[runtimeID]
	h.mu.Unlock()
	if c != nil && c.target.WorkspaceID == wsID && c.target.Generation == generation {
		c.enqueue(message(kind, payload))
	}
}

func message(kind string, payload any) protocol.Envelope {
	// All callers pass protocol payloads containing JSON-compatible fields.
	raw, _ := json.Marshal(payload)
	return protocol.Envelope{Type: kind, Payload: raw}
}
