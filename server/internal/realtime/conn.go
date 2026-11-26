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
	stopping            bool // guarded by hub.mu
	hub                 *Hub
	workspaceID, userID uuid.UUID
	send                chan []byte
	done                chan struct{}
}

func (c *Connection) stop() {
	if !c.stopping {
		c.stopping = true
		close(c.done)
	}
}

// enqueue is called with the hub lock held.
func (c *Connection) enqueue(frame []byte) {
	if c.stopping {
		return
	}
	select {
	case c.send <- frame:
	default:
		// Keep the reservation until the socket is closed so the cap
		// still counts a dropped connection with a write in progress.
		c.stop()
	}
}

func (c *Connection) Release() {
	c.hub.mu.Lock()
	defer c.hub.mu.Unlock()
	c.hub.remove(c)
}

func (c *Connection) Serve(ctx context.Context, socket *websocket.Conn, expires time.Time, now func() time.Time) {
	c.hub.mu.Lock()
	if c.hub.closed {
		c.hub.mu.Unlock()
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
			closeSocket(websocket.CloseGoingAway, "connection closed")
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
			c.hub.mu.Lock()
			c.enqueue(heartbeat)
			c.hub.mu.Unlock()
		case frame := <-c.send:
			select {
			case <-c.done:
				closeSocket(websocket.CloseGoingAway, "connection closed")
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
