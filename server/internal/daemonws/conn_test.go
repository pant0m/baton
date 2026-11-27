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

func TestRPCFramesDoNotKeepDaemonConnectedWithoutHeartbeat(t *testing.T) {
	h := NewHub()
	defer h.Close()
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
		if c.Promote(r.Context()) {
			c.serve(socket, time.Time{}, time.Now, func(context.Context) error { return nil }, 300*time.Millisecond)
		}
	}))
	defer server.Close()
	socket, _, err := websocket.DefaultDialer.DialContext(t.Context(), "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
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
	_, _, err = socket.ReadMessage()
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
