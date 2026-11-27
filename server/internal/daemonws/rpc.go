package daemonws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"baton/server/pkg/protocol"
)

var (
	ErrRuntimeOffline = errors.New("runtime is offline")
	ErrRPCTimeout     = errors.New("daemon RPC timed out")
)

func (h *Hub) CallRPC(ctx context.Context, target Target, method string, params json.RawMessage, timeout time.Duration) (protocol.RPCResponsePayload, error) {
	var zero protocol.RPCResponsePayload
	payload, err := json.Marshal(protocol.RPCRequestPayload{Method: method, Params: params})
	if err != nil {
		return zero, fmt.Errorf("encode daemon RPC request: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	requestID := uuid.NewString()
	waiter := make(chan protocol.RPCResponsePayload, 1)

	h.mu.Lock()
	c := h.current[target.RuntimeID]
	if c == nil || c.target != target {
		h.mu.Unlock()
		return zero, ErrRuntimeOffline
	}
	if c.pending == nil {
		c.pending = make(map[string]chan protocol.RPCResponsePayload)
	}
	c.pending[requestID] = waiter
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(c.pending, requestID)
		h.mu.Unlock()
	}()

	if !c.enqueue(protocol.Envelope{Type: protocol.TypeRPCRequest, RequestID: requestID, Payload: payload}) {
		return zero, ErrRuntimeOffline
	}
	select {
	case response := <-waiter:
		return response, nil
	case <-c.done:
		return zero, ErrRuntimeOffline
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return zero, ErrRPCTimeout
		}
		return zero, ctx.Err()
	}
}

func (c *Connection) deliverRPC(frame protocol.Envelope) {
	var response protocol.RPCResponsePayload
	if len(frame.Payload) == 0 || frame.Payload[0] != '{' || json.Unmarshal(frame.Payload, &response) != nil {
		return
	}
	h := c.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.current[c.target.RuntimeID] != c {
		return
	}
	if waiter := c.pending[frame.RequestID]; waiter != nil {
		delete(c.pending, frame.RequestID)
		waiter <- response
	}
}
