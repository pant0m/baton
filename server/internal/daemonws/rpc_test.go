package daemonws

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/pkg/protocol"
)

func TestRPCCorrelationTimeoutAndDisconnect(t *testing.T) {
	h := NewHub()
	defer h.Close()
	target := Target{WorkspaceID: uuid.New(), OwnerUserID: uuid.New(), RuntimeID: uuid.New(), Generation: 2}
	old := h.Register(target, uuid.New())
	c := h.Register(target, uuid.New())
	for _, wrong := range []Target{
		{WorkspaceID: uuid.New(), OwnerUserID: target.OwnerUserID, RuntimeID: target.RuntimeID, Generation: 2},
		{WorkspaceID: target.WorkspaceID, OwnerUserID: uuid.New(), RuntimeID: target.RuntimeID, Generation: 2},
		{WorkspaceID: target.WorkspaceID, OwnerUserID: target.OwnerUserID, RuntimeID: target.RuntimeID, Generation: 1},
	} {
		if _, err := h.CallRPC(t.Context(), wrong, protocol.RPCBrowseDirs, nil, time.Second); !errors.Is(err, ErrRuntimeOffline) {
			t.Fatalf("RPC accepted mismatched identity: %v", err)
		}
	}
	type callResult struct {
		payload protocol.RPCResponsePayload
		err     error
	}
	start := func(timeout time.Duration) (protocol.Envelope, <-chan callResult) {
		t.Helper()
		result := make(chan callResult, 1)
		go func() {
			payload, err := h.CallRPC(t.Context(), target, protocol.RPCBrowseDirs, nil, timeout)
			result <- callResult{payload, err}
		}()
		select {
		case frame := <-c.send:
			if frame.Type != protocol.TypeRPCRequest || frame.RequestID == "" {
				t.Fatalf("bad request envelope: %+v", frame)
			}
			return frame, result
		case <-time.After(time.Second):
			t.Fatal("request was not delivered")
			return protocol.Envelope{}, nil
		}
	}
	replied := func(id, path string) protocol.Envelope {
		return protocol.Envelope{Type: protocol.TypeRPCResponse, RequestID: id,
			Payload: json.RawMessage(`{"ok":true,"result":{"current_path":"` + path + `"}}`)}
	}

	first, result := start(30 * time.Millisecond)
	old.deliverRPC(replied(first.RequestID, "/stale-connection"))
	c.deliverRPC(replied(uuid.NewString(), "/wrong-request"))
	if got := <-result; !errors.Is(got.err, ErrRPCTimeout) {
		t.Fatalf("RPC accepted a mismatched response: %v", got.err)
	}
	h.mu.Lock()
	waiters := len(c.pending)
	h.mu.Unlock()
	if waiters != 0 {
		t.Fatalf("timed out RPC retained %d waiters", waiters)
	}

	second, result := start(time.Second)
	c.deliverRPC(replied(first.RequestID, "/late"))
	c.deliverRPC(replied(second.RequestID, "/correct"))
	got := <-result
	if got.err != nil || !got.payload.OK || string(got.payload.Result) != `{"current_path":"/correct"}` {
		t.Fatalf("RPC returned %#v", got)
	}

	_, result = start(time.Minute)
	c.Release()
	select {
	case got := <-result:
		if !errors.Is(got.err, ErrRuntimeOffline) {
			t.Fatalf("disconnect returned %v", got.err)
		}
	case <-time.After(time.Second):
		t.Fatal("disconnect did not wake the waiter")
	}
}
