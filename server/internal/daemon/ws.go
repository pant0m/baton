package daemon

import (
	"baton/server/pkg/agent/warmpool"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"baton/server/pkg/protocol"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

func (d *daemon) websocketLoop(ctx context.Context) error {
	backoff := 250 * time.Millisecond
	for ctx.Err() == nil {
		connected, err := d.connectSocket(ctx)
		if terminalRuntimeError(err) || errors.Is(err, errGenerationReplaced) {
			return err
		}
		if connected {
			backoff = 250 * time.Millisecond
		}
		if !waitContext(ctx, backoff) {
			break
		}
		backoff = min(backoff*2, 15*time.Second)
	}
	return ctx.Err()
}

var errGenerationReplaced = errors.New("daemon runtime generation was superseded")

func (d *daemon) connectSocket(ctx context.Context) (bool, error) {
	endpoint := *d.client.base
	if endpoint.Scheme == "https" {
		endpoint.Scheme = "wss"
	} else {
		endpoint.Scheme = "ws"
	}
	endpoint.Path = strings.TrimRight(endpoint.Path, "/") + "/api/daemon/ws"
	query := endpoint.Query()
	query.Set("runtime_id", d.runtime.ID.String())
	query.Set("generation", strconv.FormatInt(d.runtime.Generation, 10))
	endpoint.RawQuery = query.Encode()
	dialer := *websocket.DefaultDialer
	dialer.HandshakeTimeout = 5 * time.Second
	socket, response, err := dialer.DialContext(ctx, endpoint.String(), d.client.headers())
	if err != nil {
		if response != nil {
			defer response.Body.Close()
			if response.StatusCode == http.StatusConflict {
				return false, errGenerationReplaced
			}
			return false, d.client.responseError(response)
		}
		return false, err
	}
	err = d.serveSocket(ctx, socket)
	var closed *websocket.CloseError
	if errors.As(err, &closed) {
		if strings.Contains(strings.ToLower(closed.Text), "supersed") ||
			strings.Contains(strings.ToLower(closed.Text), "stale_generation") {
			return true, errGenerationReplaced
		}
		// The server also uses policy closes for shutdown and revoked credentials.
		// A current generation can reconnect after a server restart.
		if closed.Code == websocket.ClosePolicyViolation && ctx.Err() == nil {
			current, checkErr := d.client.currentGeneration(ctx, d.runtime.MachineID, d.runtime.CLIKind)
			if checkErr != nil {
				return true, checkErr
			}
			if current != d.runtime.Generation {
				return true, errGenerationReplaced
			}
		}
	}
	return true, err
}

const maxSocketFrame = 60 << 20

func encodeJSON(value any) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	err := encoder.Encode(value)
	return buffer.Bytes(), err
}

func encodeSocketFrame(message protocol.Envelope, limit int) ([]byte, error) {
	if len(message.Payload) < limit {
		raw, err := encodeJSON(message)
		if err != nil || len(raw) < limit {
			return raw, err
		}
	}
	if message.Type != protocol.TypeRPCResponse {
		return nil, errors.New("daemon WebSocket frame exceeds the size limit")
	}
	raw, err := encodeJSON(frame(protocol.TypeRPCResponse, message.RequestID,
		rpcFailure("too_large", "RPC response exceeds the WebSocket size limit")))
	if len(raw) >= limit {
		return nil, errors.New("daemon WebSocket error frame exceeds the size limit")
	}
	return raw, err
}

func frame(kind, requestID string, payload any) protocol.Envelope {
	raw, _ := encodeJSON(payload)
	return protocol.Envelope{Type: kind, RequestID: requestID, Payload: raw}
}

func (d *daemon) serveSocket(parent context.Context, socket *websocket.Conn) error {
	// Parking is possible only while changes to the task and agent can reach us.
	pool := warmpool.New(warmpool.Config{})
	d.mu.Lock()
	d.warmPool = pool
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		d.warmPool = nil
		d.mu.Unlock()
		d.log(pool.Close())
	}()
	ctx, cancel := context.WithCancel(parent)
	out := make(chan protocol.Envelope, 16)
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		defer socket.Close()
		ticker := time.NewTicker(d.cfg.WSHeartbeatInterval)
		defer ticker.Stop()
		write := func(message protocol.Envelope) bool {
			raw, err := encodeSocketFrame(message, maxSocketFrame)
			timeout := 5 * time.Second
			if message.Type == protocol.TypeRPCResponse {
				timeout = 25 * time.Second
			}
			return err == nil && socket.SetWriteDeadline(time.Now().Add(timeout)) == nil &&
				socket.WriteMessage(websocket.TextMessage, raw) == nil
		}
		heartbeat := func() bool {
			return write(frame(protocol.TypeHeartbeat, "", protocol.HeartbeatPayload{
				RuntimeID: d.runtime.ID, Generation: d.runtime.Generation, ActiveRunIDs: d.activeIDs(), SentAt: time.Now().UTC(),
			}))
		}
		if !heartbeat() {
			return
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !heartbeat() {
					return
				}
			case message := <-out:
				if !write(message) {
					return
				}
			}
		}
	}()
	stop := context.AfterFunc(ctx, func() { socket.Close() })
	defer func() {
		cancel()
		<-writerDone
		stop()
	}()

	d.wake()
	socket.SetReadLimit(1 << 20)
	if err := socket.SetReadDeadline(time.Now().Add(4 * d.cfg.WSHeartbeatInterval)); err != nil {
		return err
	}
	for {
		var message protocol.Envelope
		if err := socket.ReadJSON(&message); err != nil {
			return err
		}
		switch message.Type {
		case protocol.TypeHeartbeatAck:
			if err := socket.SetReadDeadline(time.Now().Add(4 * d.cfg.WSHeartbeatInterval)); err != nil {
				return err
			}
		case protocol.TypeCloseSession:
			var sid string
			if json.Unmarshal(message.Payload, &sid) == nil && validSessionID(sid) {
				if p := d.getWarmPool(); p != nil {
					p.Evict(warmpool.SessionKey(d.adapter.Kind(), sid))
				}
			}
		case protocol.TypeTaskAvailable:
			d.wake()
		case protocol.TypeCancelRun:
			var payload protocol.CancelRunPayload
			if json.Unmarshal(message.Payload, &payload) == nil {
				d.cancelRun(payload.RunID)
			}
		case protocol.TypeSteerRun:
			var payload protocol.SteerRunPayload
			if json.Unmarshal(message.Payload, &payload) == nil &&
				payload.RunID != uuid.Nil && payload.InputID != uuid.Nil {
				d.steerRun(payload.RunID, payload.InputID, payload.Text)
			}
		case protocol.TypeRPCRequest:
			d.dispatchRPC(ctx, message, out)
		}
	}
}

func (d *daemon) dispatchRPC(ctx context.Context, message protocol.Envelope, out chan<- protocol.Envelope) {
	if message.RequestID == "" {
		return
	}
	reply := func(response protocol.RPCResponsePayload) {
		select {
		case out <- frame(protocol.TypeRPCResponse, message.RequestID, response):
		case <-ctx.Done():
		}
	}
	select {
	case d.rpcSlots <- struct{}{}:
		d.rpcWorkers.Add(1)
		go func() {
			defer d.rpcWorkers.Done()
			defer func() { <-d.rpcSlots }()
			var in protocol.RPCRequestPayload
			if json.Unmarshal(message.Payload, &in) != nil {
				reply(rpcFailure("invalid_request", "malformed RPC request"))
				return
			}
			timeout := 30 * time.Second
			if in.Method == protocol.RPCGenerateAgent {
				timeout = 90 * time.Second
			}
			request, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			response := d.rpc.handle(request, in)
			if request.Err() != nil {
				response = rpcFailure("cancelled", "daemon RPC was cancelled or timed out")
			}
			reply(response)
		}()
	default:
		select {
		case out <- frame(protocol.TypeRPCResponse, message.RequestID, rpcFailure("runtime_busy", "daemon RPC worker limit reached")):
		default:
		}
	}
}
