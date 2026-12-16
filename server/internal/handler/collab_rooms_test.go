package handler

import (
	"bytes"
	"context"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"baton/server/internal/config"
	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/jackc/pgx/v5/pgxpool"
)

const testCollabSecret = "test-only-secret-at-least-32-bytes"

func roomFrame(room string, kind uint64, payload ...byte) []byte {
	frame := binary.AppendUvarint(nil, uint64(len(room)))
	frame = append(frame, room...)
	frame = binary.AppendUvarint(frame, kind)
	return append(frame, payload...)
}

func TestReadCollabFrame(t *testing.T) {
	t.Parallel()
	room, kind, ok := readCollabFrame(roomFrame("a/b", 0, 1, 2))
	if !ok || room != "a/b" || kind != 0 {
		t.Fatalf("room=%q kind=%d ok=%v", room, kind, ok)
	}
	room, kind, ok = readCollabFrame(collabCloseFrame("issue/x/y", "archived"))
	if !ok || room != "issue/x/y" || kind != collabCloseMessage {
		t.Fatalf("close frame room=%q kind=%d ok=%v", room, kind, ok)
	}
	for _, bad := range [][]byte{nil, {5, 'a'}, {1, 'a'}, {2, 0xff, 0xfe, 0}, bytes.Repeat([]byte{0xff}, 12)} {
		if _, _, ok := readCollabFrame(bad); ok {
			t.Fatalf("accepted malformed frame %v", bad)
		}
	}
	if !connectionLevelFrame([]byte{collabPongMessage}) || connectionLevelFrame([]byte{0}) {
		t.Fatal("connection-level frame detection")
	}
}

func TestLiveSocketBindsSeveralRoomsOfOneMember(t *testing.T) {
	t.Parallel()
	socket := newLiveSocket(nil, nil)
	member, ws := uuid.New(), uuid.New()
	a := liveTicket{Workspace: ws, Doc: uuid.New(), Epoch: uuid.New(), ID: member, Type: "member"}
	b := liveTicket{Workspace: ws, Doc: uuid.New(), Epoch: uuid.New(), ID: member, Type: "member", Kind: collabKindIssue}
	if !socket.bind(a, true) || !socket.bind(b, true) {
		t.Fatal("second room on one connection was refused")
	}
	if got := b.room(); !strings.HasPrefix(got, "issue/") {
		t.Fatalf("issue room name %q", got)
	}
	other := a
	other.ID = uuid.New()
	other.Doc = uuid.New()
	if socket.bind(other, true) {
		t.Fatal("a second member joined a connection")
	}
	renewal := a
	renewal.Exp = 99
	if !socket.bind(renewal, false) || socket.room(a.room()).ticket.Load().Exp != 99 {
		t.Fatal("token renewal was not recorded")
	}
	unknown := a
	unknown.Doc = uuid.New()
	if socket.bind(unknown, false) {
		t.Fatal("a token renewal opened a room")
	}
	socket.room(a.room()).closed = true
	if socket.bind(a, true) {
		t.Fatal("a closed room was reopened without a fresh authentication")
	}
	socket.forgetClosed(a.room())
	if !socket.bind(a, true) {
		t.Fatal("a fresh authentication could not reopen the room")
	}
}

type relayHarness struct {
	h        *Handler
	client   *websocket.Conn
	inbound  chan []byte
	toClient chan []byte
	socket   func() *liveSocket
}

func newRelayHarness(t *testing.T, h *Handler) *relayHarness {
	t.Helper()
	r := &relayHarness{h: h, inbound: make(chan []byte, 16), toClient: make(chan []byte, 16)}
	ready := make(chan string, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var upgrade websocket.Upgrader
		conn, err := upgrade.Upgrade(w, req, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		ready <- req.Header.Get("X-Baton-Socket")
		go func() {
			for frame := range r.toClient {
				if conn.WriteMessage(websocket.BinaryMessage, frame) != nil {
					return
				}
			}
		}()
		for {
			_, msg, err := conn.ReadMessage()
			if err != nil {
				close(r.inbound)
				return
			}
			r.inbound <- msg
		}
	}))
	t.Cleanup(upstream.Close)
	h.deps.Config = config.Config{CollabURL: upstream.URL, CollabSecret: testCollabSecret}
	proxy := httptest.NewServer(http.HandlerFunc(h.collabSocket))
	t.Cleanup(proxy.Close)
	client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(proxy.URL, "http")+"/api/collab", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	r.client = client
	id := <-ready
	r.socket = func() *liveSocket {
		// The relay registers the socket after its upstream dial returns, which can be after the upstream handler ran.
		deadline := time.Now().Add(2 * time.Second)
		for {
			if entry, ok := h.liveSockets.Load(id); ok {
				return entry.(*liveSocket)
			}
			if time.Now().After(deadline) {
				t.Fatal("missing liveSocket")
			}
			time.Sleep(time.Millisecond)
		}
	}
	return r
}

func (r *relayHarness) expectInbound(t *testing.T, want []byte) {
	t.Helper()
	select {
	case got, ok := <-r.inbound:
		if !ok {
			t.Fatalf("upstream closed, want %v", want)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("upstream got %v, want %v", got, want)
		}
	case <-time.After(time.Second):
		t.Fatalf("upstream did not receive %v", want)
	}
}

func (r *relayHarness) expectClient(t *testing.T, want []byte) {
	t.Helper()
	_ = r.client.SetReadDeadline(time.Now().Add(time.Second))
	_, got, err := r.client.ReadMessage()
	if err != nil {
		t.Fatalf("client read: %v, want %v", err, want)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("client got %v, want %v", got, want)
	}
}

func TestCollabRelayExpiresOneRoomAndKeepsTheOthers(t *testing.T) {
	t.Parallel()
	var now atomic.Int64
	start := time.Now().Unix()
	now.Store(start)
	h := &Handler{deps: Deps{Now: func() time.Time { return time.Unix(now.Load(), 0) }}}
	r := newRelayHarness(t, h)
	member, ws := uuid.New(), uuid.New()
	a := liveTicket{Workspace: ws, Doc: uuid.New(), Epoch: uuid.New(), ID: member, Type: "member", Exp: start + 60}
	b := liveTicket{Workspace: ws, Doc: uuid.New(), Epoch: uuid.New(), ID: member, Type: "member", Exp: start + 600}
	socket := r.socket()
	if !socket.bind(a, true) || !socket.bind(b, true) {
		t.Fatal("bind")
	}
	edit := roomFrame(a.room(), 0, 2, 1)
	if err := r.client.WriteMessage(websocket.BinaryMessage, edit); err != nil {
		t.Fatal(err)
	}
	r.expectInbound(t, edit)

	now.Store(start + 60)
	if err := r.client.WriteMessage(websocket.BinaryMessage, roomFrame(a.room(), 0, 2, 2)); err != nil {
		t.Fatal(err)
	}
	r.expectClient(t, collabCloseFrame(a.room(), "ticket_expired"))
	r.expectInbound(t, collabCloseFrame(a.room(), "ticket_expired"))

	other := roomFrame(b.room(), 0, 2, 3)
	if err := r.client.WriteMessage(websocket.BinaryMessage, other); err != nil {
		t.Fatal(err)
	}
	r.expectInbound(t, other)
	// Later frames for the expired room are dropped, not relayed.
	if err := r.client.WriteMessage(websocket.BinaryMessage, roomFrame(a.room(), 1, 9)); err != nil {
		t.Fatal(err)
	}
	if err := r.client.WriteMessage(websocket.BinaryMessage, other); err != nil {
		t.Fatal(err)
	}
	r.expectInbound(t, other)

	// A fresh authentication may reopen the room.
	auth := roomFrame(a.room(), collabAuthMessage, 0, 1, 'x')
	if err := r.client.WriteMessage(websocket.BinaryMessage, auth); err != nil {
		t.Fatal(err)
	}
	r.expectInbound(t, auth)
	if socket.room(a.room()) != nil {
		t.Fatal("closed room survived a fresh authentication")
	}
}

func TestCollabRelayWithholdsContentOfUnauthorizedRooms(t *testing.T) {
	t.Parallel()
	h := &Handler{deps: Deps{Now: time.Now}}
	r := newRelayHarness(t, h)
	room := uuid.NewString() + "/" + uuid.NewString()
	r.toClient <- roomFrame(room, 0, 1, 2, 3)
	denied := roomFrame(room, collabAuthMessage, 1, 1, 'x')
	r.toClient <- denied
	r.expectClient(t, denied)
	pong := []byte{collabPongMessage}
	if err := r.client.WriteMessage(websocket.BinaryMessage, pong); err != nil {
		t.Fatal(err)
	}
	r.expectInbound(t, pong)
	if err := r.client.WriteMessage(websocket.BinaryMessage, []byte{0xff}); err != nil {
		t.Fatal(err)
	}
	_ = r.client.SetReadDeadline(time.Now().Add(time.Second))
	_, _, err := r.client.ReadMessage()
	if closeErr, ok := err.(*websocket.CloseError); !ok || closeErr.Text != "rejected" {
		t.Fatalf("malformed frame: %v", err)
	}
}

func collabTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	// testutil imports handler, so create a temporary database directly for package-internal socket checks.
	dsn := os.Getenv("BATON_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("BATON_TEST_DATABASE_URL not set")
	}
	adminPool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(adminPool.Close)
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
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(t.Context(), `
		CREATE TABLE workspaces (id uuid PRIMARY KEY, deleted_at timestamptz);
		CREATE TABLE members (id uuid PRIMARY KEY DEFAULT gen_random_uuid(), workspace_id uuid NOT NULL, user_id uuid NOT NULL, role text NOT NULL, created_at timestamptz NOT NULL DEFAULT now());
		CREATE TABLE projects (id uuid PRIMARY KEY, workspace_id uuid NOT NULL, visibility text NOT NULL DEFAULT 'workspace');
		CREATE TABLE docs (
			id uuid PRIMARY KEY, workspace_id uuid NOT NULL, project_id uuid, parent_id uuid,
			title text NOT NULL, content text NOT NULL, icon text NOT NULL, visibility text NOT NULL DEFAULT 'workspace',
			position double precision NOT NULL, revision integer NOT NULL, scope_changed_revision integer NOT NULL DEFAULT 0,
			created_by_type text NOT NULL, created_by_id uuid NOT NULL,
			updated_by_type text NOT NULL, updated_by_id uuid NOT NULL, archived_at timestamptz, purge_pending_at timestamptz,
			created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now()
		);
		CREATE TABLE doc_collab_states (
			workspace_id uuid NOT NULL, doc_id uuid NOT NULL, epoch uuid NOT NULL,
			revision integer NOT NULL DEFAULT 0, state bytea, PRIMARY KEY (workspace_id, doc_id)
		);
	`); err != nil {
		t.Fatal(err)
	}
	return pool
}

func TestArchivingOneDocClosesOnlyItsRoom(t *testing.T) {
	t.Parallel()
	pool := collabTestPool(t)
	wsID, userID := uuid.New(), uuid.New()
	if _, err := pool.Exec(t.Context(), `INSERT INTO workspaces (id) VALUES ($1)`, wsID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO members (workspace_id, user_id, role) VALUES ($1, $2, 'member')`, wsID, userID); err != nil {
		t.Fatal(err)
	}
	tickets := map[bool]liveTicket{}
	for _, archived := range []bool{true, false} {
		docID, epoch := uuid.New(), uuid.New()
		if _, err := pool.Exec(t.Context(), `INSERT INTO docs (id, workspace_id, title, content, icon, position, revision, created_by_type, created_by_id, updated_by_type, updated_by_id, archived_at) VALUES ($1, $2, 'Spec', 'hello', 'doc', 1, 2, 'member', $3, 'member', $3, CASE WHEN $4 THEN now() END)`, docID, wsID, userID, archived); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(t.Context(), `INSERT INTO doc_collab_states (workspace_id, doc_id, epoch, revision, state) VALUES ($1, $2, $3, 1, '\x00')`, wsID, docID, epoch); err != nil {
			t.Fatal(err)
		}
		tickets[archived] = liveTicket{Workspace: wsID, Doc: docID, Epoch: epoch, ID: userID, Type: "member", Exp: time.Now().Add(5 * time.Minute).Unix()}
	}
	q := db.New(pool)
	h := &Handler{docs: service.NewDocService(pool, q, nil, nil, time.Now), deps: Deps{Pool: pool, Queries: q, Now: time.Now}}
	r := newRelayHarness(t, h)
	socket := r.socket()
	archived, open := tickets[true], tickets[false]
	if !socket.bind(archived, true) || !socket.bind(open, true) {
		t.Fatal("bind")
	}
	// The sidecar's update for the archived doc is withheld and its room closed.
	r.toClient <- roomFrame(archived.room(), 0, 2, 1)
	r.expectClient(t, collabCloseFrame(archived.room(), "archived"))
	r.expectInbound(t, collabCloseFrame(archived.room(), "archived"))
	update := roomFrame(open.room(), 0, 2, 2)
	r.toClient <- update
	r.expectClient(t, update)
	if h.checkLiveRoom(socket, open.room(), &open) != true {
		t.Fatal("the other room was closed")
	}

	// Internal /check also reports 409 doc_archived rather than 404.
	internalSrv := httptest.NewServer(h.CollabInternal())
	defer internalSrv.Close()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, internalSrv.URL+"/internal/docs/"+archived.Doc.String()+"/check", nil)
	req.Header.Set("X-Collab-Secret", testCollabSecret)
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
