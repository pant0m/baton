package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"baton/server/pkg/protocol"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

func TestWebSocketReconnectDispatchAndSupersession(t *testing.T) {
	t.Parallel()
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

func TestSocketFrameEscapingAndOversizeFallback(t *testing.T) {
	t.Parallel()
	const limit = 1024
	response := frame(protocol.TypeRPCResponse, "read-skill", rpcResult(strings.Repeat("<>&", 200)))
	raw, err := encodeSocketFrame(response, limit)
	if err != nil || len(raw) >= limit || !bytes.Contains(raw, []byte("<>&")) || bytes.Contains(raw, []byte(`\u003c`)) {
		t.Fatalf("markup expanded while encoding a valid frame: len=%d err=%v", len(raw), err)
	}

	// The payload fits by itself, but the encoded envelope exceeds the budget.
	response = frame(protocol.TypeRPCResponse, "read-skill", rpcResult(strings.Repeat("x", limit-30)))
	if len(response.Payload) >= limit {
		t.Fatal("test payload must fit before envelope encoding")
	}
	raw, err = encodeSocketFrame(response, limit)
	var decoded protocol.Envelope
	if err != nil || len(raw) >= limit || json.Unmarshal(raw, &decoded) != nil || decoded.RequestID != response.RequestID {
		t.Fatalf("could not decode bounded fallback: len=%d %v", len(raw), err)
	}
	var out protocol.RPCResponsePayload
	if err := json.Unmarshal(decoded.Payload, &out); err != nil || out.OK || out.Error == nil || out.Error.Code != "too_large" {
		t.Fatalf("unexpected overflow response: %+v %v", out, err)
	}
}

func TestDaemonBrowseFIFOAndShutdown(t *testing.T) {
	t.Parallel()
	root, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(root, "named-pipe")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	runtimeID := uuid.New()
	replies := make(chan protocol.RPCResponsePayload, 1)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/daemon/register":
			respond(t, w, protocol.RegisterResponse{Runtimes: []protocol.RegisteredRuntime{{ID: runtimeID, Generation: 1}}})
		case "/api/daemon/runs/claim":
			w.WriteHeader(http.StatusNoContent)
		case "/api/daemon/ws":
			socket, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			defer socket.Close()
			_ = socket.SetReadDeadline(time.Now().Add(3 * time.Second))
			req := frame(protocol.TypeRPCRequest, "browse-fifo", protocol.RPCRequestPayload{
				Method: protocol.RPCBrowseDirs, Params: frame("", "", protocol.BrowseDirsRequest{Path: fifo}).Payload,
			})
			if err := socket.WriteJSON(req); err != nil {
				t.Error(err)
				return
			}
			for {
				var reply protocol.Envelope
				if err := socket.ReadJSON(&reply); err != nil {
					t.Error(err)
					return
				}
				if reply.RequestID == req.RequestID {
					var out protocol.RPCResponsePayload
					if err := json.Unmarshal(reply.Payload, &out); err != nil {
						t.Error(err)
					}
					replies <- out
					return
				}
			}
		default:
			t.Errorf("unexpected route %s", r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	cfg := Config{APIURL: server.URL, PAT: testPAT, WorkspaceID: uuid.NewString(), MaxConcurrency: 1,
		BrowseRoot: root, DataDir: t.TempDir(), Binaries: map[string]string{"pi": fakePi(t, "exit 1")},
		WSHeartbeatInterval: time.Hour, SkillScanDirs: []string{}}
	done := make(chan error, 1)
	go func() { done <- Run(ctx, cfg) }()
	select {
	case response := <-replies:
		if response.OK || response.Error == nil || response.Error.Code != "invalid_path" {
			t.Fatalf("FIFO produced unexpected response: %+v", response)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("browsing the FIFO blocked")
	}
	cancel()
	if err := receive(t, done); err != nil {
		t.Fatalf("daemon shutdown: %v", err)
	}
}

func TestSocketLargeSkillResponseSurvivesBackpressure(t *testing.T) {
	t.Parallel()
	base, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	skill := filepath.Join(base, "large")
	writeTestFile(t, filepath.Join(skill, "SKILL.md"), "---\nname: large\ndescription: Large response\n---\nbody")
	content := strings.Repeat("x", 1<<20)
	for _, file := range []string{"first.txt", "second.txt", "third.txt", "fourth.txt"} {
		writeTestFile(t, filepath.Join(skill, file), content)
	}
	peerReady := make(chan *websocket.Conn, 1)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer peer.Close()
		peerReady <- peer
		<-ctx.Done()
	}))
	defer func() { cancel(); server.Close() }()
	socket, _, err := websocket.DefaultDialer.DialContext(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	if err := socket.UnderlyingConn().(*net.TCPConn).SetWriteBuffer(64 << 10); err != nil {
		t.Fatal(err)
	}
	peer := receive(t, peerReady)
	defer peer.Close()
	cfg := Config{BrowseRoot: base, WSHeartbeatInterval: time.Hour}
	d := daemon{cfg: cfg, rpc: &rpcHandler{cfg: cfg, candidates: map[string]skillLocation{"large": {root: base, rel: "large"}}},
		rpcSlots: make(chan struct{}, 1)}
	done := make(chan error, 1)
	go func() { done <- d.serveSocket(ctx, socket) }()
	if err := peer.SetReadDeadline(time.Now().Add(20 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var heartbeat protocol.Envelope
	if err := peer.ReadJSON(&heartbeat); err != nil || heartbeat.Type != protocol.TypeHeartbeat {
		t.Fatalf("expected initial heartbeat: %v %v", heartbeat.Type, err)
	}
	req := frame(protocol.TypeRPCRequest, "large-request", protocol.RPCRequestPayload{
		Method: protocol.RPCReadSkill, Params: frame("", "", protocol.ReadSkillRequest{CandidateID: "large"}).Payload,
	})
	if err := peer.WriteJSON(req); err != nil {
		t.Fatal(err)
	}
	_, reader, err := peer.NextReader()
	if err != nil {
		t.Fatal(err)
	}
	// The writer has entered the frame. Pause reads beyond the control frame deadline.
	time.Sleep(5250 * time.Millisecond)
	raw, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("socket closed under RPC backpressure: %v", err)
	}
	var reply protocol.Envelope
	var out protocol.RPCResponsePayload
	if err := json.Unmarshal(raw, &reply); err != nil || reply.RequestID != req.RequestID || json.Unmarshal(reply.Payload, &out) != nil {
		t.Fatalf("invalid large response: %s %v", reply.RequestID, err)
	}
	bundle := rpcDecode[protocol.ReadSkillResponse](t, out).Skill
	if len(bundle.Files) != 4 || bundle.Files[3].Content != content {
		t.Fatal("large response lost supporting file data")
	}
	req = frame(protocol.TypeRPCRequest, "follow-up", protocol.RPCRequestPayload{Method: protocol.RPCBrowseDirs})
	if err := peer.WriteJSON(req); err != nil {
		t.Fatal(err)
	}
	if err := peer.ReadJSON(&reply); err != nil || reply.RequestID != req.RequestID || json.Unmarshal(reply.Payload, &out) != nil {
		t.Fatalf("follow-up RPC failed: %s %v", reply.RequestID, err)
	}
	rpcDecode[protocol.BrowseDirsResponse](t, out)
	cancel()
	_ = receive(t, done)
	d.rpcWorkers.Wait()
}
