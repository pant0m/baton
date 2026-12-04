package handler

import (
	"baton/server/internal/config"
	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"context"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/jackc/pgx/v5/pgxpool"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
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

func TestArchivingDocClosesLiveSocketWithArchivedReason(t *testing.T) {
	// testutil imports handler, so create a temporary database directly for package-internal socket check.
	dsn := os.Getenv("BATON_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("BATON_TEST_DATABASE_URL not set")
	}
	adminPool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer adminPool.Close()
	dbName := "baton_test_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	if _, err := adminPool.Exec(t.Context(), "CREATE DATABASE "+dbName); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = adminPool.Exec(context.Background(), "DROP DATABASE IF EXISTS "+dbName+" WITH (FORCE)")
	})
	cfgConn, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfgConn.ConnConfig.Database = dbName
	pool, err := pgxpool.NewWithConfig(t.Context(), cfgConn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(t.Context(), `
		CREATE TABLE workspaces (id uuid PRIMARY KEY, deleted_at timestamptz);
		CREATE TABLE members (id uuid PRIMARY KEY DEFAULT gen_random_uuid(), workspace_id uuid NOT NULL, user_id uuid NOT NULL, role text NOT NULL, created_at timestamptz NOT NULL DEFAULT now());
		CREATE TABLE projects (id uuid PRIMARY KEY, workspace_id uuid NOT NULL, visibility text NOT NULL DEFAULT 'workspace');
		CREATE TABLE docs (
			id uuid PRIMARY KEY, workspace_id uuid NOT NULL, project_id uuid, parent_id uuid,
			title text NOT NULL, content text NOT NULL, icon text NOT NULL, position double precision NOT NULL,
			revision integer NOT NULL, created_by_type text NOT NULL, created_by_id uuid NOT NULL,
			updated_by_type text NOT NULL, updated_by_id uuid NOT NULL, archived_at timestamptz,
			created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now()
		);
		CREATE TABLE doc_collab_states (
			workspace_id uuid NOT NULL, doc_id uuid NOT NULL, epoch uuid NOT NULL,
			revision integer NOT NULL DEFAULT 0, state bytea, PRIMARY KEY (workspace_id, doc_id)
		);
		CREATE TABLE doc_revisions (
			id uuid PRIMARY KEY DEFAULT gen_random_uuid(), workspace_id uuid NOT NULL, doc_id uuid NOT NULL,
			revision integer NOT NULL, title text NOT NULL, content text NOT NULL, summary text NOT NULL DEFAULT '',
			author_type text NOT NULL, author_id uuid NOT NULL, contributors jsonb, block_authors jsonb,
			group_revision integer NOT NULL DEFAULT 1, group_started_at timestamptz, source jsonb, run_id uuid,
			created_at timestamptz NOT NULL DEFAULT now()
		);
	`); err != nil {
		t.Fatal(err)
	}

	wsID, userID, docID, epoch := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(t.Context(), `INSERT INTO workspaces (id) VALUES ($1)`, wsID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO members (workspace_id, user_id, role) VALUES ($1, $2, 'member')`, wsID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO docs (id, workspace_id, title, content, icon, position, revision, created_by_type, created_by_id, updated_by_type, updated_by_id, archived_at) VALUES ($1, $2, 'Spec', 'hello', 'doc', 1, 2, 'member', $3, 'member', $3, now())`, docID, wsID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO doc_collab_states (workspace_id, doc_id, epoch, revision) VALUES ($1, $2, $3, 1)`, wsID, docID, epoch); err != nil {
		t.Fatal(err)
	}

	secret := "test-only-secret-at-least-32-bytes"
	ready := make(chan string, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var upgrade websocket.Upgrader
		conn, err := upgrade.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		ready <- r.Header.Get("X-Baton-Socket")
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}))
	defer upstream.Close()

	q := db.New(pool)
	h := &Handler{
		docs: service.NewDocService(pool, q, nil, nil, time.Now),
		deps: Deps{
			Pool:    pool,
			Queries: q,
			Config:  config.Config{CollabURL: upstream.URL, CollabSecret: secret},
			Now:     time.Now,
		},
	}

	proxy := httptest.NewServer(http.HandlerFunc(h.collabSocket))
	defer proxy.Close()
	client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(proxy.URL, "http")+"/api/collab", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	socketID := <-ready
	entry, ok := h.liveSockets.Load(socketID)
	if !ok {
		t.Fatal("missing liveSocket")
	}
	lt := &liveTicket{
		Workspace: wsID,
		Doc:       docID,
		Epoch:     epoch,
		ID:        userID,
		Type:      "member",
		Exp:       time.Now().Add(5 * time.Minute).Unix(),
	}
	entry.(*liveSocket).ticket.Store(lt)

	if h.checkLiveSocket(entry.(*liveSocket), lt) {
		t.Fatal("expected checkLiveSocket to close socket on archived doc")
	}

	_ = client.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
	_, _, readErr := client.ReadMessage()
	if closeErr, ok := readErr.(*websocket.CloseError); !ok || closeErr.Text != "archived" {
		t.Fatalf("client read after archive = %v, want CloseError(archived)", readErr)
	}

	// Internal /check also reports 409 doc_archived rather than 404.
	internalSrv := httptest.NewServer(h.CollabInternal())
	defer internalSrv.Close()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, internalSrv.URL+"/internal/docs/"+docID.String()+"/check", nil)
	req.Header.Set("X-Collab-Secret", secret)
	req.Header.Set("X-Workspace-ID", wsID.String())
	req.Header.Set("X-Member-ID", userID.String())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("internal /check on archived doc status = %d, want 409", resp.StatusCode)
	}
}
