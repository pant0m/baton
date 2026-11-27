package daemonws

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"baton/server/pkg/protocol"
)

const (
	readLimit   = 16 << 20
	idleTimeout = 60 * time.Second
	writeLimit  = 5 * time.Second
)

type Connection struct {
	id      uuid.UUID
	target  Target
	tokenID uuid.UUID
	hub     *Hub
	send    chan protocol.Envelope
	done    chan struct{}
	once    sync.Once
	pending map[string]chan protocol.RPCResponsePayload // guarded by hub.mu
}

func (c *Connection) Release() {
	c.hub.Unregister(c.target.RuntimeID, c.id)
}

func (c *Connection) stop() {
	c.once.Do(func() { close(c.done) })
}

func (c *Connection) enqueue(frame protocol.Envelope) bool {
	select {
	case <-c.done:
		return false
	default:
	}
	select {
	case c.send <- frame:
		return true
	default:
		c.Release()
		return false
	}
}

// Serve owns the socket. The writer closes it to unblock the reader on shutdown.
func (c *Connection) Serve(ctx context.Context, socket *websocket.Conn, expires time.Time, now func() time.Time, heartbeat func(context.Context) error) {
	ctx, cancel := context.WithCancel(ctx)
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		defer cancel()
		defer socket.Close()
		defer c.Release()
		c.write(ctx, socket, expires, now)
	}()
	defer func() {
		c.Release()
		cancel()
		<-writerDone
	}()

	socket.SetReadLimit(readLimit)
	for ctx.Err() == nil {
		if err := socket.SetReadDeadline(time.Now().Add(idleTimeout)); err != nil {
			return
		}
		var frame protocol.Envelope
		if err := socket.ReadJSON(&frame); err != nil {
			return
		}
		if !expires.IsZero() && !now().Before(expires) {
			return
		}
		switch frame.Type {
		case protocol.TypeRPCResponse:
			c.deliverRPC(frame)
		case protocol.TypeHeartbeat:
			var payload protocol.HeartbeatPayload
			if err := json.Unmarshal(frame.Payload, &payload); err != nil ||
				payload.RuntimeID != c.target.RuntimeID || payload.Generation != c.target.Generation ||
				heartbeat(ctx) != nil {
				return
			}
			if !c.enqueue(message(protocol.TypeHeartbeatAck, protocol.HeartbeatAckPayload{ServerTime: now(), Online: true})) {
				return
			}
		}
	}
}

func (c *Connection) write(ctx context.Context, socket *websocket.Conn, expires time.Time, now func() time.Time) {
	var expired <-chan time.Time
	if !expires.IsZero() {
		timer := time.NewTimer(expires.Sub(now()))
		defer timer.Stop()
		expired = timer.C
	}
	defer func() {
		_ = socket.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.ClosePolicyViolation, ""), time.Now().Add(time.Second))
	}()
	for {
		select {
		case <-c.done:
			return
		case <-ctx.Done():
			return
		case <-expired:
			return
		case frame := <-c.send:
			select {
			case <-c.done:
				return
			default:
			}
			if !expires.IsZero() && !now().Before(expires) {
				return
			}
			if err := socket.SetWriteDeadline(time.Now().Add(writeLimit)); err != nil {
				return
			}
			if err := socket.WriteJSON(frame); err != nil {
				return
			}
		}
	}
}
