package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"baton/server/pkg/protocol"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

func TestWebSocketReconnectDispatchAndSupersession(t *testing.T) {
	root, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rt := protocol.RegisteredRuntime{ID: uuid.New(), MachineID: uuid.NewString(), CLIKind: "pi", Generation: 4}
	var connects atomic.Int32
	sendTask := make(chan struct{})
	rpcReply := make(chan protocol.RPCResponsePayload, 1)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/daemon/ws":
			if connects.Add(1) == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			defer conn.Close()
			_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			var first protocol.Envelope
			if err := conn.ReadJSON(&first); err != nil || first.Type != protocol.TypeHeartbeat {
				t.Errorf("missing heartbeat after reconnect: %v", err)
				return
			}
			if conn.WriteJSON(frame(protocol.TypeHeartbeatAck, "", protocol.HeartbeatAckPayload{Online: true})) != nil {
				return
			}
			select {
			case <-sendTask:
			case <-ctx.Done():
				return
			}
			task := frame(protocol.TypeTaskAvailable, "", protocol.TaskAvailablePayload{RuntimeID: rt.ID})
			req := frame(protocol.TypeRPCRequest, "browse-request", protocol.RPCRequestPayload{Method: protocol.RPCBrowseDirs})
			if conn.WriteJSON(task) != nil || conn.WriteJSON(req) != nil {
				return
			}
			for {
				var reply protocol.Envelope
				if err := conn.ReadJSON(&reply); err != nil {
					t.Error(err)
					return
				}
				switch reply.Type {
				case protocol.TypeHeartbeat:
					if conn.WriteJSON(frame(protocol.TypeHeartbeatAck, "", protocol.HeartbeatAckPayload{Online: true})) != nil {
						return
					}
				case protocol.TypeRPCResponse:
					var out protocol.RPCResponsePayload
					if reply.RequestID != "browse-request" || json.Unmarshal(reply.Payload, &out) != nil {
						t.Error("RPC response had the wrong request ID or payload")
					}
					rpcReply <- out
					_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.ClosePolicyViolation, ""), time.Now().Add(time.Second))
					return
				}
			}
		case "/api/runtimes":
			newRuntime := rt
			newRuntime.Generation++
			respond(t, w, protocol.RegisterResponse{Runtimes: []protocol.RegisteredRuntime{newRuntime}})
		default:
			t.Errorf("unexpected route %s", r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	cfg := Config{APIURL: server.URL, PAT: testPAT, WorkspaceID: uuid.NewString(), BrowseRoot: root, WSHeartbeatInterval: time.Second}
	client, err := newClient(cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	d := daemon{cfg: cfg, client: client, runtime: rt, wakeup: make(chan struct{}, 1),
		rpc: &rpcHandler{cfg: cfg}, rpcSlots: make(chan struct{}, 1)}
	done := make(chan error, 1)
	go func() { done <- d.websocketLoop(ctx) }()
	receive(t, d.wakeup)
	close(sendTask)
	receive(t, d.wakeup)
	out := rpcDecode[protocol.BrowseDirsResponse](t, receive(t, rpcReply))
	if out.CurrentPath != root {
		t.Fatalf("wrong RPC browse root: %s", out.CurrentPath)
	}
	if err := receive(t, done); !errors.Is(err, errGenerationReplaced) || connects.Load() != 2 {
		t.Fatalf("failed to stop the superseded daemon: %v after %d connects", err, connects.Load())
	}
	d.rpcWorkers.Wait()
}
