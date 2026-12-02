package handler

import (
	"baton/server/internal/config"
	"baton/server/internal/service"
	"context"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCollabControlRefusalAndFallback(t *testing.T) {
	code := 400
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Collab-Secret") != "test-only-secret-at-least-32-bytes" {
			t.Error("missing control credential")
		}
		w.Header().Set("X-Baton-Collab", "1")
		w.WriteHeader(code)
	}))
	defer upstream.Close()
	h := &Handler{deps: Deps{Config: config.Config{CollabURL: upstream.URL, CollabSecret: "test-only-secret-at-least-32-bytes"}, Now: time.Now}}
	if err := h.collabControl(t.Context(), "flush", uuid.New(), uuid.New(), uuid.New(), service.Actor{}); err == nil {
		t.Fatal("accepted refusal")
	}
	code = 503
	if err := h.collabControl(t.Context(), "flush", uuid.New(), uuid.New(), uuid.New(), service.Actor{}); err != nil {
		t.Fatal(err)
	}
}

func TestCollabProxyForwardsOnlyWebSocketHandshake(t *testing.T) {
	seen := make(chan *http.Request, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r.Clone(r.Context())
		var upgrade websocket.Upgrader
		conn, err := upgrade.Upgrade(w, r, nil)
		if err == nil {
			conn.Close()
		}
	}))
	defer upstream.Close()
	h := &Handler{deps: Deps{Config: config.Config{CollabURL: upstream.URL, CollabSecret: "test-only-secret-at-least-32-bytes"}}}
	proxy := httptest.NewServer(http.HandlerFunc(h.collabSocket))
	defer proxy.Close()
	header := http.Header{"Cookie": {"session=example"}, "Authorization": {"Bearer example"}, "X-Collab-Secret": {"example"}}
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(proxy.URL, "http")+"/api/collab?ignored=true", header)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	forwarded := <-seen
	if forwarded.URL.RequestURI() != "/api/collab" || forwarded.Header.Get("Cookie") != "" || forwarded.Header.Get("Authorization") != "" || forwarded.Header.Get("X-Collab-Secret") != "" {
		t.Fatal("proxy forwarded request metadata beyond the handshake")
	}
}

func TestCollabCommittedWriteIsNotRepeatedAfterUpstreamFailure(t *testing.T) {
	h := &Handler{deps: Deps{Config: config.Config{CollabSecret: "test-only-secret-at-least-32-bytes"}}}
	private := httptest.NewServer(h.CollabInternal())
	defer private.Close()
	node := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/internal/apply/")
		req, _ := http.NewRequest("POST", private.URL+"/internal/commits/"+key, nil)
		req.Header.Set("X-Collab-Secret", "test-only-secret-at-least-32-bytes")
		reply, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Error(err)
			return
		}
		defer reply.Body.Close()
		if reply.StatusCode != 204 {
			t.Errorf("callback status %d", reply.StatusCode)
		}
		w.WriteHeader(503)
	}))
	defer node.Close()
	h.deps.Config.CollabURL = node.URL
	var calls atomic.Int32
	d, err := h.dispatchLiveWrite(t.Context(), uuid.New(), uuid.New(), uuid.New(), service.Actor{}, func() (service.DocDetail, error) {
		calls.Add(1)
		return service.DocDetail{Content: "written"}, nil
	})
	if calls.Load() != 1 || err != nil || d.Content != "written" {
		t.Fatalf("calls=%d result=%v err=%v", calls.Load(), d, err)
	}
}

func TestCollabProxyClosesStalledClientOnWriteTimeout(t *testing.T) {
	socketIDCh := make(chan string, 1)
	upstreamClosed := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		socketIDCh <- r.Header.Get("X-Baton-Socket")
		var upgrade websocket.Upgrader
		conn, err := upgrade.Upgrade(w, r, nil)
		if err != nil {
			close(upstreamClosed)
			return
		}
		defer conn.Close()
		go func() {
			defer close(upstreamClosed)
			for {
				if _, _, err := conn.ReadMessage(); err != nil {
					return
				}
			}
		}()
		payload := make([]byte, 256<<10)
		for {
			if conn.WriteMessage(websocket.BinaryMessage, payload) != nil {
				return
			}
		}
	}))
	defer upstream.Close()

	h := &Handler{
		collabWriteTimeout: 80 * time.Millisecond,
		deps: Deps{
			Config: config.Config{CollabURL: upstream.URL, CollabSecret: "test-only-secret-at-least-32-bytes"},
			Now:    time.Now,
		},
	}
	handlerDone := make(chan struct{})
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(handlerDone)
		h.collabSocket(w, r)
	}))
	defer proxy.Close()

	dialer := websocket.Dialer{
		NetDialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			var d net.Dialer
			c, err := d.DialContext(ctx, network, addr)
			if err == nil {
				if tcp, ok := c.(*net.TCPConn); ok {
					_ = tcp.SetReadBuffer(4096)
				}
			}
			return c, err
		},
	}
	client, _, err := dialer.Dial("ws"+strings.TrimPrefix(proxy.URL, "http")+"/api/collab", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	socketID := <-socketIDCh
	select {
	case <-handlerDone:
	case <-time.After(600 * time.Millisecond):
		t.Errorf("stalled client kept collabSocket goroutines alive past write timeout")
	}
	select {
	case <-upstreamClosed:
	case <-time.After(200 * time.Millisecond):
		t.Errorf("stalled client did not close upstream target socket on write timeout")
	}
	if _, exists := h.liveSockets.Load(socketID); exists {
		t.Errorf("stalled client left socket %s registered in liveSockets", socketID)
	}
}

func TestCollabProxyClosesInboundFrameAfterTicketExpiry(t *testing.T) {
	var nowUnix atomic.Int64
	start := time.Now().Unix()
	nowUnix.Store(start)

	var h *Handler
	inbound := make(chan string, 4)
	ready := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		socketID := r.Header.Get("X-Baton-Socket")
		var upgrade websocket.Upgrader
		conn, err := upgrade.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		_, first, err := conn.ReadMessage()
		if err != nil {
			return
		}
		inbound <- string(first)
		if entry, ok := h.liveSockets.Load(socketID); ok {
			entry.(*liveSocket).ticket.Store(&liveTicket{
				Workspace: uuid.New(),
				Doc:       uuid.New(),
				Epoch:     uuid.New(),
				ID:        uuid.New(),
				Type:      "member",
				Exp:       start + 60,
			})
		}
		close(ready)
		for {
			_, msg, err := conn.ReadMessage()
			if err != nil {
				close(inbound)
				return
			}
			inbound <- string(msg)
		}
	}))
	defer upstream.Close()

	h = &Handler{
		deps: Deps{
			Config: config.Config{CollabURL: upstream.URL, CollabSecret: "test-only-secret-at-least-32-bytes"},
			Now:    func() time.Time { return time.Unix(nowUnix.Load(), 0) },
		},
	}
	proxy := httptest.NewServer(http.HandlerFunc(h.collabSocket))
	defer proxy.Close()

	client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(proxy.URL, "http")+"/api/collab", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	if err := client.WriteMessage(websocket.TextMessage, []byte("handshake")); err != nil {
		t.Fatal(err)
	}
	if got := <-inbound; got != "handshake" {
		t.Fatalf("first frame = %q, want handshake", got)
	}
	<-ready

	if err := client.WriteMessage(websocket.TextMessage, []byte("valid-edit")); err != nil {
		t.Fatal(err)
	}
	if got := <-inbound; got != "valid-edit" {
		t.Fatalf("valid frame = %q, want valid-edit", got)
	}

	// Advance Go's clock to ticket expiry and send an inbound edit.
	nowUnix.Store(start + 60)
	if err := client.WriteMessage(websocket.TextMessage, []byte("expired-edit")); err != nil {
		t.Fatal(err)
	}
	select {
	case msg, ok := <-inbound:
		if ok {
			t.Errorf("proxy forwarded inbound frame %q after ticket expired by Go clock", msg)
		}
	case <-time.After(500 * time.Millisecond):
		t.Errorf("upstream connection remained open after expired inbound frame")
	}

	_ = client.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
	_, _, readErr := client.ReadMessage()
	if closeErr, ok := readErr.(*websocket.CloseError); !ok || closeErr.Text != "ticket_expired" {
		t.Errorf("client read after expired inbound frame = %v, want CloseError(ticket_expired)", readErr)
	}
}
