package handler

import (
	"net/http"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
)

type chatPinnedAgentResponse struct {
	AgentID   uuid.UUID `json:"agent_id"`
	Position  int32     `json:"position"`
	CreatedAt time.Time `json:"created_at"`
}

func toChatPinnedAgentResponse(row db.ChatPinnedAgent) chatPinnedAgentResponse {
	return chatPinnedAgentResponse{
		AgentID:   row.AgentID,
		Position:  row.Position,
		CreatedAt: row.CreatedAt,
	}
}

func writeChatPinnedAgentList(w http.ResponseWriter, rows []db.ChatPinnedAgent) {
	out := struct {
		PinnedAgents []chatPinnedAgentResponse `json:"pinned_agents"`
	}{PinnedAgents: make([]chatPinnedAgentResponse, 0, len(rows))}
	for _, row := range rows {
		out.PinnedAgents = append(out.PinnedAgents, toChatPinnedAgentResponse(row))
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handler) listChatPinnedAgents(w http.ResponseWriter, r *http.Request) {
	if _, ok := readCollaborationQuery(w, r); !ok {
		return
	}
	ws, userID := chatScope(r)
	rows, err := h.chats.ListPinnedAgents(r.Context(), ws, userID)
	if err != nil {
		h.writeChatPinnedAgentError(w, "list chat pinned agents", err)
		return
	}
	writeChatPinnedAgentList(w, rows)
}

func (h *Handler) pinChatAgent(w http.ResponseWriter, r *http.Request) {
	var input struct {
		AgentID string `json:"agent_id"`
	}
	if !h.decodeJSONLimit(w, r, &input, 4<<10, func(err error) {
		if field, message, ok := describeJSONDecodeError(err); ok && field != "" {
			writeValidationError(w, field, message)
			return
		}
		writeValidationError(w, "agent_id", "expected a JSON object with agent_id")
	}) {
		return
	}
	agentID, err := uuid.Parse(input.AgentID)
	if err != nil || agentID == uuid.Nil {
		writeValidationError(w, "agent_id", "agent_id must be a UUID")
		return
	}
	ws, userID := chatScope(r)
	pin, created, err := h.chats.PinAgent(r.Context(), ws, userID, agentID)
	if err != nil {
		h.writeChatPinnedAgentError(w, "pin chat agent", err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, toChatPinnedAgentResponse(pin))
}

func (h *Handler) unpinChatAgent(w http.ResponseWriter, r *http.Request) {
	agentID, ok := readValidatedID(w, r, "agent_id", "agent_id must be a UUID")
	if !ok {
		return
	}
	ws, userID := chatScope(r)
	if err := h.chats.UnpinAgent(r.Context(), ws, userID, agentID); err != nil {
		h.writeChatPinnedAgentError(w, "unpin chat agent", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) reorderChatPinnedAgents(w http.ResponseWriter, r *http.Request) {
	var input struct {
		AgentIDs []uuid.UUID `json:"agent_ids"`
	}
	invalid := func() { writeValidationError(w, "agent_ids", "agent_ids must be an array of agent UUIDs") }
	if !h.decodeJSONLimit(w, r, &input, 64<<10, func(err error) {
		if field, message, ok := describeJSONDecodeError(err); ok && field != "" {
			writeValidationError(w, field, message)
			return
		}
		invalid()
	}) {
		return
	}
	if input.AgentIDs == nil {
		invalid()
		return
	}
	ws, userID := chatScope(r)
	rows, err := h.chats.ReorderPinnedAgents(r.Context(), ws, userID, input.AgentIDs)
	if err != nil {
		h.writeChatPinnedAgentError(w, "reorder chat pinned agents", err)
		return
	}
	writeChatPinnedAgentList(w, rows)
}

func (h *Handler) writeChatPinnedAgentError(w http.ResponseWriter, action string, err error) {
	h.writeServiceError(w, action, err,
		notFoundError(service.ErrAgentNotFound),
		conflictError(service.ErrChatPinnedAgentLimit, "chat_pinned_agent_limit"),
	)
}
