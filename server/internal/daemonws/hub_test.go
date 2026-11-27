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

func TestHubNotifySteerRun(t *testing.T) {
	h := NewHub()
	defer h.Close()

	target := Target{WorkspaceID: uuid.New(), OwnerUserID: uuid.New(), RuntimeID: uuid.New(), Generation: 1}
	runID := uuid.New()
	inputID := uuid.New()

	// Pending (unpromoted) connection must not receive steer notifications.
	pending := h.Reserve(t.Context(), target, uuid.New())
	if pending == nil {
		t.Fatal("reserve failed")
	}
	h.NotifySteerRun(target.WorkspaceID, target.RuntimeID, runID, inputID, "too early")
	if len(pending.send) != 0 {
		t.Fatal("steer delivered to unpromoted connection")
	}
	if !pending.Promote(t.Context(), time.Time{}, time.Now) {
		t.Fatal("promote failed")
	}

	// Wrong workspace and wrong runtime must be ignored.
	h.NotifySteerRun(uuid.New(), target.RuntimeID, runID, inputID, "wrong workspace")
	h.NotifySteerRun(target.WorkspaceID, uuid.New(), runID, inputID, "wrong runtime")
	if len(pending.send) != 0 {
		t.Fatal("steer delivered across workspace or runtime boundary")
	}

	// Matching workspace and runtime receives exact payload.
	h.NotifySteerRun(target.WorkspaceID, target.RuntimeID, runID, inputID, "focus on edge cases")
	select {
	case msg := <-pending.send:
		var payload protocol.SteerRunPayload
		if msg.Type != protocol.TypeSteerRun || json.Unmarshal(msg.Payload, &payload) != nil ||
			payload.RunID != runID || payload.InputID != inputID || payload.Text != "focus on edge cases" {
			t.Fatalf("unexpected steer frame: %+v payload=%+v", msg, payload)
		}
	default:
		t.Fatal("steer notification was not delivered")
	}
	if len(pending.send) != 0 {
		t.Fatal("unexpected extra frames")
	}
}

func TestHubNotifySteerRunForGeneration(t *testing.T) {
	h := NewHub()
	defer h.Close()

	wsID := uuid.New()
	ownerID := uuid.New()
	runtimeID := uuid.New()
	runID := uuid.New()
	inputID := uuid.New()

	gen1 := activateTestConnection(t, h, Target{WorkspaceID: wsID, OwnerUserID: ownerID, RuntimeID: runtimeID, Generation: 1}, uuid.New())

	// Wrong generation or wrong workspace must not deliver.
	h.NotifySteerRunForGeneration(wsID, runtimeID, 2, runID, inputID, "future gen")
	h.NotifySteerRunForGeneration(uuid.New(), runtimeID, 1, runID, inputID, "wrong ws")
	if len(gen1.send) != 0 {
		t.Fatal("steer delivered to mismatched generation or workspace")
	}

	// Matching generation 1 delivers cleanly.
	h.NotifySteerRunForGeneration(wsID, runtimeID, 1, runID, inputID, "for gen 1")
	select {
	case msg := <-gen1.send:
		var payload protocol.SteerRunPayload
		if msg.Type != protocol.TypeSteerRun || json.Unmarshal(msg.Payload, &payload) != nil ||
			payload.RunID != runID || payload.InputID != inputID || payload.Text != "for gen 1" {
			t.Fatalf("unexpected gen 1 steer frame: %+v payload=%+v", msg, payload)
		}
	default:
		t.Fatal("gen 1 steer was not delivered")
	}

	// Promote generation 2 (superseding generation 1). A delayed steer for generation 1
	// MUST NOT be sent to the promoted generation 2 socket!
	gen2 := activateTestConnection(t, h, Target{WorkspaceID: wsID, OwnerUserID: ownerID, RuntimeID: runtimeID, Generation: 2}, uuid.New())
	assertStopped(t, gen1)
	gen1.Release()

	h.NotifySteerRunForGeneration(wsID, runtimeID, 1, runID, uuid.New(), "stale gen 1 secret text")
	if len(gen2.send) != 0 {
		t.Fatal("stale generation 1 steer text leaked to promoted generation 2 socket")
	}

	// Generation 2 steer delivers to gen2.
	input2 := uuid.New()
	h.NotifySteerRunForGeneration(wsID, runtimeID, 2, runID, input2, "for gen 2")
	select {
	case msg := <-gen2.send:
		var payload protocol.SteerRunPayload
		if msg.Type != protocol.TypeSteerRun || json.Unmarshal(msg.Payload, &payload) != nil ||
			payload.RunID != runID || payload.InputID != input2 || payload.Text != "for gen 2" {
			t.Fatalf("unexpected gen 2 steer frame: %+v payload=%+v", msg, payload)
		}
	default:
		t.Fatal("gen 2 steer was not delivered")
	}
}
