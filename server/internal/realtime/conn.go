package realtime

import (
	"context"
	"io"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

const (
	pingInterval   = 30 * time.Second
	pongTimeout    = 60 * time.Second
	writeTimeout   = 5 * time.Second
	sessionExpired = 4401
)

type Connection struct {
	closeCode           int // set under hub.mu before closing done
	hub                 *Hub
	workspaceID, userID uuid.UUID
	restricted          bool // guarded by hub.mu
	connectedSeq        uint64
	send                chan []byte
	done                chan struct{}
}

// SetRestricted changes which workspace-wide frames the connection receives.
func (c *Connection) SetRestricted(restricted bool) {
	c.hub.mu.Lock()
	defer c.hub.mu.Unlock()
	c.restricted = restricted
}

func (c *Connection) stop(code int) {
	if c.closeCode == 0 {
		c.closeCode = code
		close(c.done)
	}
}

// enqueue is called with the hub lock held.
func (c *Connection) enqueue(frame []byte) {
	if c.closeCode != 0 {
		return
	}
	select {
	case c.send <- frame:
	default:
		// Keep the reservation until the socket is closed so the cap
		// still counts a dropped connection with a write in progress.
		c.stop(websocket.CloseGoingAway)
	}
}

func (c *Connection) Release() {
	c.hub.mu.Lock()
	defer c.hub.mu.Unlock()
	c.hub.remove(c, websocket.CloseGoingAway)
}

func (c *Connection) Serve(ctx context.Context, socket *websocket.Conn, expires time.Time, now func() time.Time) {
	c.hub.mu.Lock()
	if c.hub.closed {
		c.hub.mu.Unlock()
		_ = socket.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseGoingAway, "connection closed"), time.Now().Add(writeTimeout))
		socket.Close()
		return
	}
	c.hub.running.Add(1)
	c.hub.mu.Unlock()
	defer c.hub.running.Done()
	defer c.Release()

	socket.SetReadLimit(4096)
	_ = socket.SetReadDeadline(time.Now().Add(pongTimeout))
	socket.SetPongHandler(func(string) error {
		return socket.SetReadDeadline(time.Now().Add(pongTimeout))
	})
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		defer socket.Close()
		c.write(ctx, socket, expires, now, stop)
	}()
	for {
		_, reader, err := socket.NextReader()
		if err != nil {
			break
		}
		// Consume fragmented messages through one reader so the limit applies to the full message.
		if _, err := io.Copy(io.Discard, reader); err != nil {
			break
		}
	}
	close(stop)
	<-stopped
}

func (c *Connection) write(ctx context.Context, socket *websocket.Conn, expires time.Time, now func() time.Time, stop <-chan struct{}) {
	heartbeat, err := (Event{Type: "ping", WorkspaceID: c.workspaceID, Payload: struct{}{}}).Encode()
	if err != nil {
		return
	}
	ping := time.NewTicker(c.hub.pingInterval)
	defer ping.Stop()
	var expiry <-chan time.Time
	var timer *time.Timer
	if !expires.IsZero() {
		timer = time.NewTimer(expires.Sub(now()))
		defer timer.Stop()
		expiry = timer.C
	}
	closeSocket := func(code int, reason string) {
		_ = socket.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, reason), time.Now().Add(writeTimeout))
	}
	closeStopped := func() {
		reason := "connection closed"
		if c.closeCode == sessionExpired {
			reason = "authentication expired"
		}
		closeSocket(c.closeCode, reason)
	}
	expired := func() bool {
		if !expires.IsZero() && !now().Before(expires) {
			closeSocket(sessionExpired, "authentication expired")
			return true
		}
		return false
	}
	for {
		if expired() {
			return
		}
		select {
		case <-stop:
			return
		case <-ctx.Done():
			return
		case <-c.done:
			closeStopped()
			return
		case <-expiry:
			if expired() {
				return
			}
			timer.Reset(expires.Sub(now()))
		case <-ping.C:
			if err := socket.WriteControl(websocket.PingMessage, nil, time.Now().Add(writeTimeout)); err != nil {
				return
			}
			c.enqueueHeartbeat(heartbeat)
		case frame := <-c.send:
			select {
			case <-c.done:
				closeStopped()
				return
			default:
			}
			if expired() {
				return
			}
			deadline := time.Now().Add(writeTimeout)
			if !expires.IsZero() {
				deadline = time.Now().Add(min(writeTimeout, expires.Sub(now())))
			}
			_ = socket.SetWriteDeadline(deadline)
			if err := socket.WriteMessage(websocket.TextMessage, frame); err != nil {
				return
			}
		}
	}
}

func (c *Connection) enqueueHeartbeat(frame []byte) {
	c.hub.mu.Lock()
	defer c.hub.mu.Unlock()
	// Queued data already supplies liveness, and a heartbeat must not evict a connection.
	if len(c.send) == 0 {
		c.enqueue(frame)
	}
}
