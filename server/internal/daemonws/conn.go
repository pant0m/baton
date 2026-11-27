package daemonws

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"baton/server/pkg/protocol"
)

const (
	readLimit      = 64 << 20
	heartbeatLease = 60 * time.Second
	writeLimit     = 5 * time.Second
)

type Connection struct {
	target  Target
	tokenID uuid.UUID
	hub     *Hub
	ctx     context.Context
	cancel  context.CancelFunc
	send    chan protocol.Envelope
	pending map[string]rpcWaiter // guarded by hub.mu
}

func (c *Connection) Context() context.Context {
	return c.ctx
}

func (c *Connection) enqueue(frame protocol.Envelope) bool {
	select {
	case <-c.ctx.Done():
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
func (c *Connection) Serve(socket *websocket.Conn, verifiedAt, expires time.Time, now func() time.Time, heartbeat func(context.Context) error) {
	c.serve(socket, verifiedAt, expires, now, heartbeat, heartbeatLease)
}

func (c *Connection) serve(socket *websocket.Conn, verifiedAt, expires time.Time, now func() time.Time, heartbeat func(context.Context) error, timeout time.Duration) {
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		defer socket.Close()
		defer c.Release()
		c.write(socket, expires, now)
	}()
	defer func() {
		c.Release()
		<-writerDone
	}()

	socket.SetReadLimit(readLimit)
	deadline := verifiedAt.Add(timeout)
	lease := time.AfterFunc(time.Until(deadline), c.Release)
	defer func() { lease.Stop() }()
	for c.ctx.Err() == nil {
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
				heartbeat(c.ctx) != nil {
				return
			}
			verifiedAt = time.Now()
			// A heartbeat that finishes after expiry cannot re-arm the lease.
			if !verifiedAt.Before(deadline) || !lease.Stop() {
				return
			}
			deadline = verifiedAt.Add(timeout)
			lease = time.AfterFunc(time.Until(deadline), c.Release)
			if !c.enqueue(message(protocol.TypeHeartbeatAck, protocol.HeartbeatAckPayload{ServerTime: now(), Online: true})) {
				return
			}
		}
	}
}

func (c *Connection) write(socket *websocket.Conn, expires time.Time, now func() time.Time) {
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
		case <-c.ctx.Done():
			return
		case <-expired:
			return
		case frame := <-c.send:
			select {
			case <-c.ctx.Done():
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
