// Package protocol defines the wire messages shared by the server and daemon.
package protocol

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

const (
	TypeHeartbeat     = "daemon:heartbeat"
	TypeHeartbeatAck  = "daemon:heartbeat_ack"
	TypeCloseSession  = "daemon:close_session"
	TypeTaskAvailable = "daemon:task_available"
	TypeCancelRun     = "daemon:cancel_run"
	TypeSteerRun      = "daemon:steer_run"
	TypeRPCRequest    = "daemon:rpc_request"
	TypeRPCResponse   = "daemon:rpc_response"
)

type Envelope struct {
	Type      string          `json:"type"`
	RequestID string          `json:"request_id,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

type HeartbeatPayload struct {
	RuntimeID    uuid.UUID   `json:"runtime_id"`
	Generation   int64       `json:"generation"`
	ActiveRunIDs []uuid.UUID `json:"active_run_ids"`
	SentAt       time.Time   `json:"sent_at"`
}

type HeartbeatAckPayload struct {
	ServerTime time.Time `json:"server_time"`
	Online     bool      `json:"online"`
}

// TaskAvailablePayload wakes the daemon so it can claim a run over HTTP.
type TaskAvailablePayload struct {
	WorkspaceID uuid.UUID `json:"workspace_id"`
	RuntimeID   uuid.UUID `json:"runtime_id"`
}

type CancelRunPayload struct {
	RunID  uuid.UUID `json:"run_id"`
	Reason string    `json:"reason"`
}

type SteerRunPayload struct {
	RunID   uuid.UUID `json:"run_id"`
	InputID uuid.UUID `json:"input_id"`
	Text    string    `json:"text"`
}
