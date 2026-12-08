package realtime

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

func reserve(t *testing.T, h *Hub, workspace, user uuid.UUID) *Connection {
	t.Helper()
	c, err := h.Reserve(workspace, user)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Release)
	return c
}

func assertQueue(t *testing.T, c *Connection, want bool) {
	t.Helper()
	select {
	case frame := <-c.send:
		if !want || string(frame) != "change" {
			t.Fatalf("unexpected frame %q", frame)
		}
	default:
		if want {
			t.Fatal("no frame queued")
		}
	}
}

func TestPublishReachesOnlyTheWorkspace(t *testing.T) {
	h := NewHub()
	first, other, user := uuid.New(), uuid.New(), uuid.New()
	a := reserve(t, h, first, user)
	b := reserve(t, h, other, user)
	h.Publish(first, nil, []byte("change"))
	assertQueue(t, a, true)
	assertQueue(t, b, false)
}

func TestUserScopedEventReachesOnlyThatUsersConnections(t *testing.T) {
	h := NewHub()
	workspace, user := uuid.New(), uuid.New()
	first := reserve(t, h, workspace, user)
	second := reserve(t, h, workspace, user)
	other := reserve(t, h, workspace, uuid.New())
	h.Publish(workspace, &user, []byte("change"))
	assertQueue(t, first, true)
	assertQueue(t, second, true)
	assertQueue(t, other, false)
}

func TestSlowConsumerIsDisconnectedWithoutBlockingPublish(t *testing.T) {
	h := NewHub()
	workspace, user := uuid.New(), uuid.New()
	slow := reserve(t, h, workspace, user)
	fast := reserve(t, h, workspace, user)
	for range 256 {
		h.Publish(workspace, nil, []byte("change"))
		assertQueue(t, fast, true)
	}
	select {
	case <-slow.done:
		t.Fatal("connection dropped before its queue overflowed")
	default:
	}
	h.Publish(workspace, nil, []byte("change"))
	assertQueue(t, fast, true)
	select {
	case <-slow.done:
	default:
		t.Fatal("slow connection still registered")
	}
	slow.Release()
	if n := h.Count(); n != 1 {
		t.Fatalf("connections = %d, want 1", n)
	}
	fast.Release()
	if n := h.Count(); n != 0 {
		t.Fatalf("connections = %d, want 0", n)
	}
}

func TestHubCloseEndsAllConnections(t *testing.T) {
	h := NewHub()
	c := reserve(t, h, uuid.New(), uuid.New())
	h.Close()
	select {
	case <-c.done:
	default:
		t.Fatal("connection still registered")
	}
	if n := h.Count(); n != 0 {
		t.Fatalf("connections = %d, want 0", n)
	}
	if _, err := h.Reserve(uuid.New(), uuid.New()); err != ErrClosed {
		t.Fatalf("reserve after close: %v", err)
	}
}

func TestSlowConsumerSocketClosesAndReleasesReservation(t *testing.T) {
	h := NewHub()
	workspace, user := uuid.New(), uuid.New()
	c := reserve(t, h, workspace, user)
	allowWriter := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upgrader := websocket.Upgrader{}
		socket, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		<-allowWriter
		c.Serve(r.Context(), socket, time.Time{}, time.Now)
	}))
	defer server.Close()
	defer h.Close()
	client, _, err := websocket.DefaultDialer.DialContext(t.Context(), "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		close(allowWriter)
		t.Fatal(err)
	}
	defer client.Close()
	for range queueSize + 1 {
		h.Publish(workspace, nil, []byte("change"))
	}
	close(allowWriter)
	_ = client.SetReadDeadline(time.Now().Add(time.Second))
	if _, frame, err := client.ReadMessage(); !websocket.IsCloseError(err, websocket.CloseGoingAway) {
		t.Fatalf("read = %s, %v", frame, err)
	}
	deadline := time.Now().Add(time.Second)
	for h.Count() != 0 {
		if time.Now().After(deadline) {
			t.Fatal("dropped connection still registered")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestHeartbeatRepeatsUntilConnectionCloses(t *testing.T) {
	for _, closeBy := range []string{"client", "hub"} {
		t.Run(closeBy, func(t *testing.T) {
			h := NewHub()
			h.pingInterval = 20 * time.Millisecond
			workspace := uuid.New()
			c := reserve(t, h, workspace, uuid.New())
			stopped := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(stopped)
				upgrader := websocket.Upgrader{}
				socket, err := upgrader.Upgrade(w, r, nil)
				if err != nil {
					return
				}
				c.Serve(r.Context(), socket, time.Time{}, time.Now)
			}))
			defer server.Close()
			defer h.Close()

			client, _, err := websocket.DefaultDialer.DialContext(t.Context(), "ws"+strings.TrimPrefix(server.URL, "http"), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			_ = client.SetReadDeadline(time.Now().Add(time.Second))
			want := `{"type":"ping","workspace_id":"` + workspace.String() + `","actor":null,"payload":{}}`
			for range 2 {
				kind, frame, err := client.ReadMessage()
				if err != nil || kind != websocket.TextMessage || string(frame) != want {
					t.Fatalf("heartbeat = (%d, %s, %v), want text %s", kind, frame, err, want)
				}
			}
			if closeBy == "hub" {
				h.Close()
			} else {
				client.Close()
			}
			select {
			case <-stopped:
			case <-time.After(time.Second):
				t.Fatal("connection did not finish serving after close")
			}
			if n := h.Count(); n != 0 {
				t.Fatalf("connections after close = %d, want 0", n)
			}
		})
	}
}

func TestHeartbeatSkipsBusyQueue(t *testing.T) {
	for _, queued := range []int{1, queueSize} {
		t.Run(fmt.Sprint(queued), func(t *testing.T) {
			h := NewHub()
			c := reserve(t, h, uuid.New(), uuid.New())
			for range queued {
				h.Publish(c.workspaceID, nil, []byte("change"))
			}

			c.enqueueHeartbeat([]byte("ping"))

			if got := len(c.send); got != queued {
				t.Errorf("queue length = %d, want %d", got, queued)
			}
			select {
			case <-c.done:
				t.Error("heartbeat stopped a busy connection")
			default:
			}
		})
	}
}

func nextFrame(t *testing.T, c *Connection) string {
	t.Helper()
	select {
	case frame := <-c.send:
		return string(frame)
	default:
		return ""
	}
}

func TestRestrictedConnectionsGetTargetedAndRestrictedFramesOnly(t *testing.T) {
	h := NewHub()
	workspace, guest, member := uuid.New(), uuid.New(), uuid.New()
	g, err := h.ReserveRestricted(workspace, guest)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(g.Release)
	m := reserve(t, h, workspace, member)
	h.Publish(workspace, nil, []byte("everyone"))
	h.Publish(workspace, &guest, []byte("mine"))
	h.PublishRestricted(workspace, []byte("hint"))
	if got := []string{nextFrame(t, g), nextFrame(t, g), nextFrame(t, g)}; got[0] != "mine" || got[1] != "hint" || got[2] != "" {
		t.Fatalf("restricted frames = %q", got)
	}
	if got := []string{nextFrame(t, m), nextFrame(t, m)}; got[0] != "everyone" || got[1] != "" {
		t.Fatalf("member frames = %q", got)
	}
	g.SetRestricted(false)
	h.Publish(workspace, nil, []byte("everyone"))
	h.PublishRestricted(workspace, []byte("hint"))
	if got := []string{nextFrame(t, g), nextFrame(t, g)}; got[0] != "everyone" || got[1] != "" {
		t.Fatalf("lifted frames = %q", got)
	}
}

func TestRestrictedUserIDsListsUsersWithRestrictedConnections(t *testing.T) {
	h := NewHub()
	workspace, guest, member := uuid.New(), uuid.New(), uuid.New()
	g, err := h.ReserveRestricted(workspace, guest)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(g.Release)
	reserve(t, h, workspace, member)
	if got := h.RestrictedUserIDs(workspace); len(got) != 1 || got[0] != guest {
		t.Fatalf("restricted users = %v, want [%s]", got, guest)
	}
	g.SetRestricted(false)
	if got := h.RestrictedUserIDs(workspace); len(got) != 0 {
		t.Fatalf("restricted users after lift = %v", got)
	}
}

func TestServeOnClosedHubSendsGoingAwayCloseFrame(t *testing.T) {
	t.Parallel()
	h := NewHub()
	c := reserve(t, h, uuid.New(), uuid.New())
	upgraded := make(chan struct{})
	proceed := make(chan struct{})
	stopped := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(stopped)
		upgrader := websocket.Upgrader{}
		socket, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		close(upgraded)
		<-proceed
		c.Serve(r.Context(), socket, time.Time{}, time.Now)
	}))
	defer srv.Close()

	client, _, err := websocket.DefaultDialer.DialContext(t.Context(), "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	<-upgraded
	h.Close()
	close(proceed)

	_ = client.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, _, err = client.ReadMessage()
	if !websocket.IsCloseError(err, websocket.CloseGoingAway) {
		t.Fatalf("close err = %v, want close code %d", err, websocket.CloseGoingAway)
	}
	<-stopped
}
