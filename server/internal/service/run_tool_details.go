package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

// An agent's tool_details_visibility decides who may read the inputs and
// outputs of the tool calls in its run logs.
const (
	ToolDetailsEveryone   = "everyone"
	ToolDetailsRestricted = "restricted"
)

var hiddenToolEvent = json.RawMessage(`{"redacted":true}`)

// canReadToolDetails reports whether the reader of run runID may see the
// inputs and outputs of agent's tool calls. A restricted agent shows them to
// workspace owners and admins and to the member who created it. A run token
// stands for its agent rather than for the member who started the run, so it
// sees them only in its own run. Without a reader the answer is no.
func canReadToolDetails(ctx context.Context, agent db.Agent, runID uuid.UUID) bool {
	if agent.ToolDetailsVisibility != ToolDetailsRestricted {
		return true
	}
	if run, ok := RunPrincipalFrom(ctx); ok {
		return run.RunID == runID
	}
	viewer, ok := ViewerFromContext(ctx)
	return ok && (CanAdministerWorkspace(viewer.Role) || viewer.UserID == agent.CreatedBy)
}

// runEventView is how one reader sees a run's events: readers other than the
// workspace owner get the agent's secret values masked, and readers a
// restricted agent does not show its tool details to get them withheld.
type runEventView struct {
	hideToolDetails bool
	maskSecrets     bool
	secrets         []string
}

func loadRunEventView(ctx context.Context, q *db.Queries, run db.Run, masterKey []byte) (runEventView, error) {
	agent, err := q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: run.WorkspaceID, ID: run.AgentID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		// Without the agent nobody but owners and admins can be its reader.
		agent = db.Agent{ToolDetailsVisibility: ToolDetailsRestricted}
	case err != nil:
		return runEventView{}, fmt.Errorf("load agent for run events: %w", err)
	}
	view := runEventView{hideToolDetails: !canReadToolDetails(ctx, agent, run.ID), maskSecrets: shouldRedactRunForViewer(ctx)}
	if view.maskSecrets {
		if view.secrets, err = loadRedactionSecretsForAgent(ctx, q, run.WorkspaceID, run.AgentID, masterKey); err != nil {
			return runEventView{}, err
		}
	}
	return view, nil
}

func (v runEventView) payload(kind string, payload json.RawMessage) json.RawMessage {
	if v.hideToolDetails {
		payload = withoutToolDetails(kind, payload)
	}
	if v.maskSecrets {
		payload = redactRunEventPayload(kind, payload, v.secrets)
	}
	return payload
}

func (v runEventView) items(items []protocol.RunEventItem) []protocol.RunEventItem {
	if !v.hideToolDetails && !v.maskSecrets {
		return items
	}
	out := make([]protocol.RunEventItem, len(items))
	for i, item := range items {
		item.Payload = v.payload(item.Kind, item.Payload)
		out[i] = item
	}
	return out
}

// withoutToolDetails removes the inputs and outputs of tool calls from an
// event payload. A tool event keeps its call ID, name, error flag and duration
// and is marked redacted. An assistant turn keeps its text and thinking, but
// each content block the adapter could not translate is reduced to its type,
// because those blocks can carry a tool call's arguments. Other events are
// returned unchanged.
func withoutToolDetails(kind string, payload json.RawMessage) json.RawMessage {
	switch kind {
	case protocol.EventKindToolStart, protocol.EventKindToolUpdate, protocol.EventKindToolEnd:
		event := protocol.NormalizeRunEvent(kind, payload)
		if event.Tool == nil {
			return hiddenToolEvent
		}
		encoded, err := json.Marshal(protocol.ToolEventPayload{
			CallID: event.Tool.CallID, Name: event.Tool.Name, IsError: event.Tool.IsError,
			DurationMs: event.Tool.DurationMs, Redacted: true,
		})
		if err != nil {
			return hiddenToolEvent
		}
		return encoded
	case protocol.EventKindMessage:
		event := protocol.NormalizeRunEvent(kind, payload)
		if event.Text == nil || event.Text.Type != protocol.TextTurnEnd || len(event.Text.Unsupported) == 0 {
			return payload
		}
		turn := protocol.TurnEnd(event.Text.Texts, event.Text.Thinkings)
		turn.Error = event.Text.Error
		for _, block := range event.Text.Unsupported {
			turn.Unsupported = append(turn.Unsupported, withoutBlockContent(block))
		}
		encoded, err := json.Marshal(turn)
		if err != nil {
			return payload
		}
		return encoded
	}
	return payload
}

func withoutBlockContent(block json.RawMessage) json.RawMessage {
	var head struct {
		Type string `json:"type"`
	}
	hidden := struct {
		Type     string `json:"type,omitempty"`
		Redacted bool   `json:"redacted"`
	}{Redacted: true}
	if json.Unmarshal(block, &head) == nil && isBlockType(head.Type) {
		hidden.Type = head.Type
	}
	encoded, err := json.Marshal(hidden)
	if err != nil {
		return hiddenToolEvent
	}
	return encoded
}

// isBlockType accepts the short identifiers engines use for content block
// types, so a free-form value never passes through as a type.
func isBlockType(value string) bool {
	if value == "" || len(value) > 64 {
		return false
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == '.') {
			return false
		}
	}
	return true
}
