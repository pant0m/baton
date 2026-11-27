package daemonws

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/pkg/protocol"
)

func TestHubFencesConnectionReplacement(t *testing.T) {
	h := NewHub()
	defer h.Close()
	target := Target{WorkspaceID: uuid.New(), OwnerUserID: uuid.New(), RuntimeID: uuid.New(), Generation: 1}
	token := uuid.New()
	first := activateTestConnection(t, h, target, token)
	reconnected := activateTestConnection(t, h, target, token)
	if first == reconnected {
		t.Fatal("connection ID reused")
	}
	assertStopped(t, first)
	first.Release()
	target.Generation++
	newer := activateTestConnection(t, h, target, token)
	assertStopped(t, reconnected)
	reconnected.Release()
	old := target
	old.Generation--
	if h.Reserve(t.Context(), old, token) != nil {
		t.Fatal("older generation replaced the active connection")
	}
	h.DisconnectSuperseded(target.RuntimeID, target.Generation)
	h.NotifyTaskAvailable(uuid.New(), target.RuntimeID)
	h.NotifyTaskAvailable(target.WorkspaceID, target.RuntimeID)
	select {
	case wake := <-newer.send:
		var payload protocol.TaskAvailablePayload
		if wake.Type != protocol.TypeTaskAvailable || json.Unmarshal(wake.Payload, &payload) != nil ||
			payload.RuntimeID != target.RuntimeID || payload.WorkspaceID != target.WorkspaceID {
			t.Fatalf("unexpected wake: %+v", wake)
		}
	default:
		t.Fatal("a stale disconnect removed the current connection")
	}
	if len(newer.send) != 0 {
		t.Fatal("cross-workspace notification delivered")
	}
	h.DisconnectToken(target.OwnerUserID, uuid.New())
	select {
	case <-newer.ctx.Done():
		t.Fatal("revoking a different token disconnected this daemon")
	default:
	}
	h.DisconnectToken(target.OwnerUserID, token)
	assertStopped(t, newer)
}

func activateTestConnection(t *testing.T, h *Hub, target Target, token uuid.UUID) *Connection {
	t.Helper()
	c := h.Reserve(t.Context(), target, token)
	if c == nil || !c.Promote(t.Context(), time.Time{}, time.Now) {
		t.Fatal("test connection could not be activated")
	}
	return c
}

func assertStopped(t *testing.T, c *Connection) {
	t.Helper()
	select {
	case <-c.ctx.Done():
	default:
		t.Fatal("connection is still active")
	}
}
