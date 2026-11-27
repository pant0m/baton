package daemonws

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"baton/server/pkg/protocol"
)

func openTestDaemon(t *testing.T, heartbeat func(context.Context) error) (*Hub, Target, *websocket.Conn, <-chan struct{}) {
	t.Helper()
	h := NewHub()
	t.Cleanup(h.Close)
	target := Target{WorkspaceID: uuid.New(), OwnerUserID: uuid.New(), RuntimeID: uuid.New(), Generation: 1}
	handlerDone := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(handlerDone)
		u := websocket.Upgrader{}
		socket, err := u.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer socket.Close()
		c := h.Reserve(r.Context(), target, uuid.New())
		if c == nil {
			return
		}
		defer c.Release()
		if c.Promote(r.Context(), time.Time{}, time.Now) {
			c.serve(socket, time.Now(), time.Time{}, time.Now, heartbeat, 300*time.Millisecond)
		}
	}))
	t.Cleanup(server.Close)
	socket, _, err := websocket.DefaultDialer.DialContext(t.Context(), "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = socket.Close() })
	return h, target, socket, handlerDone
}

func sendTestHeartbeat(t *testing.T, socket *websocket.Conn, target Target) {
	t.Helper()
	beat := message(protocol.TypeHeartbeat, protocol.HeartbeatPayload{RuntimeID: target.RuntimeID, Generation: target.Generation})
	if err := socket.WriteJSON(beat); err != nil {
		t.Fatal(err)
	}
	if err := socket.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var ack protocol.Envelope
	if err := socket.ReadJSON(&ack); err != nil || ack.Type != protocol.TypeHeartbeatAck {
		t.Fatalf("heartbeat acknowledgement = %q, %v", ack.Type, err)
	}
}

func TestRPCFramesDoNotKeepDaemonConnectedWithoutHeartbeat(t *testing.T) {
	h, target, socket, handlerDone := openTestDaemon(t, func(context.Context) error { return nil })
	sendTestHeartbeat(t, socket, target)

	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	writes := make(chan int, 1)
	go func() {
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		sent := 0
		defer func() { writes <- sent }()
		reply := message(protocol.TypeRPCResponse, protocol.RPCResponsePayload{OK: true})
		reply.RequestID = "unsolicited"
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := socket.WriteJSON(reply); err != nil {
					return
				}
				sent++
			}
		}
	}()
	_, _, err := socket.ReadMessage()
	stop()
	if sent := <-writes; sent < 2 {
		t.Fatalf("only %d RPC frames sent before disconnect", sent)
	}
	if !websocket.IsCloseError(err, websocket.ClosePolicyViolation) {
		t.Fatalf("no heartbeat did not expire daemon connection: %v", err)
	}
	select {
	case <-handlerDone:
	case <-time.After(time.Second):
		t.Fatal("expired daemon handler is still running")
	}
	if _, err := h.CallRPC(t.Context(), target, protocol.RPCBrowseDirs, nil, time.Second); !errors.Is(err, ErrRuntimeOffline) {
		t.Fatalf("expired daemon still handles RPC: %v", err)
	}
}

func TestBlockedHeartbeatExpiresEstablishedConnection(t *testing.T) {
	entered := make(chan struct{})
	cancelled := make(chan error, 1)
	beats := 0
	h, target, socket, handlerDone := openTestDaemon(t, func(ctx context.Context) error {
		beats++
		if beats == 1 {
			return nil
		}
		close(entered)
		<-ctx.Done()
		cancelled <- ctx.Err()
		return ctx.Err()
	})
	sendTestHeartbeat(t, socket, target)
	beat := message(protocol.TypeHeartbeat, protocol.HeartbeatPayload{RuntimeID: target.RuntimeID, Generation: target.Generation})
	if err := socket.WriteJSON(beat); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("second heartbeat did not start")
	}
	select {
	case err := <-cancelled:
		if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("blocked heartbeat returned %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("heartbeat lease did not cancel the blocked heartbeat")
	}
	if _, err := h.CallRPC(t.Context(), target, protocol.RPCBrowseDirs, nil, time.Second); !errors.Is(err, ErrRuntimeOffline) {
		t.Fatalf("expired daemon still handles RPC: %v", err)
	}
	if _, _, err := socket.ReadMessage(); !websocket.IsCloseError(err, websocket.ClosePolicyViolation) {
		t.Fatalf("expired daemon socket did not close: %v", err)
	}
	select {
	case <-handlerDone:
	case <-time.After(time.Second):
		t.Fatal("expired daemon handler is still running")
	}
}
