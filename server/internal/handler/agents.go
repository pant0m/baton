package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

func agentID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", service.ErrAgentNotFound.Error())
		return uuid.Nil, false
	}
	return id, true
}

func (h *Handler) readAgentInput(w http.ResponseWriter, r *http.Request) (service.AgentInput, bool) {
	var in *struct {
		service.AgentInput
		Runtime json.RawMessage `json:"runtime_id"`
	}
	if !h.decodeJSONLimit(w, r, &in, 64<<10, func(err error) {
		var typed *json.UnmarshalTypeError
		if errors.As(err, &typed) {
			writeValidationError(w, typed.Field, "invalid agent field")
			return
		}
		writeValidationError(w, "", "expected an agent object")
	}) {
		return service.AgentInput{}, false
	}
	if in == nil {
		writeValidationError(w, "", "expected an agent object")
		return service.AgentInput{}, false
	}
	if in.Runtime != nil {
		id, ok := readIssueUUID(w, "runtime_id", in.Runtime)
		if !ok {
			return service.AgentInput{}, false
		}
		in.AgentInput.RuntimeID = id
	}
	return in.AgentInput, true
}

type agentDisplay struct {
	ID          uuid.UUID  `json:"id"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	ArchivedAt  *time.Time `json:"archived_at"`
}

func displayAgent(agent service.AgentResponse) agentDisplay {
	return agentDisplay{ID: agent.ID, Name: agent.Name, Description: agent.Description, ArchivedAt: agent.ArchivedAt}
}

func (h *Handler) listAgents(w http.ResponseWriter, r *http.Request) {
	includeArchived := r.URL.Query().Get("include_archived")
	if includeArchived != "" && includeArchived != "true" && includeArchived != "false" {
		writeValidationError(w, "include_archived", "expected true or false")
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	rows, err := h.agents.List(r.Context(), ws.ID, includeArchived == "true")
	if err != nil {
		h.writeAgentError(w, "list agents", err)
		return
	}
	if _, run := middleware.RunPrincipalFrom(r.Context()); run {
		display := make([]agentDisplay, 0, len(rows))
		for _, agent := range rows {
			display = append(display, displayAgent(agent))
		}
		writeJSON(w, http.StatusOK, struct {
			Agents []agentDisplay `json:"agents"`
		}{Agents: display})
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Agents []service.AgentResponse `json:"agents"`
	}{Agents: rows})
}

func (h *Handler) getAgent(w http.ResponseWriter, r *http.Request) {
	id, ok := agentID(w, r)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	agent, err := h.agents.Get(r.Context(), ws.ID, id)
	if err != nil {
		h.writeAgentError(w, "get agent", err)
		return
	}
	if _, run := middleware.RunPrincipalFrom(r.Context()); run {
		writeJSON(w, http.StatusOK, displayAgent(agent))
		return
	}
	writeJSON(w, http.StatusOK, agent)
}

func (h *Handler) createAgent(w http.ResponseWriter, r *http.Request) {
	in, ok := h.readAgentInput(w, r)
	if !ok {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	agent, err := h.agents.Create(r.Context(), ws.ID, member.UserID, in)
	if err != nil {
		h.writeAgentError(w, "create agent", err)
		return
	}
	writeJSON(w, http.StatusCreated, agent)
}

func (h *Handler) updateAgent(w http.ResponseWriter, r *http.Request) {
	id, ok := agentID(w, r)
	if !ok {
		return
	}
	in, ok := h.readAgentInput(w, r)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	agent, err := h.agents.Update(r.Context(), ws.ID, id, in)
	if err != nil {
		h.writeAgentError(w, "update agent", err)
		return
	}
	writeJSON(w, http.StatusOK, agent)
}

func (h *Handler) archiveAgent(w http.ResponseWriter, r *http.Request) {
	h.setAgentArchived(w, r, true)
}

func (h *Handler) restoreAgent(w http.ResponseWriter, r *http.Request) {
	h.setAgentArchived(w, r, false)
}

func (h *Handler) setAgentArchived(w http.ResponseWriter, r *http.Request, archived bool) {
	id, ok := agentID(w, r)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	var agent service.AgentResponse
	var err error
	if archived {
		agent, err = h.agents.Archive(r.Context(), ws.ID, id)
	} else {
		agent, err = h.agents.Restore(r.Context(), ws.ID, id)
	}
	if err != nil {
		h.writeAgentError(w, "change agent archive state", err)
		return
	}
	writeJSON(w, http.StatusOK, agent)
}

func (h *Handler) writeAgentError(w http.ResponseWriter, action string, err error) {
	var validation service.ErrValidation
	switch {
	case errors.As(err, &validation):
		writeValidationError(w, validation.Field, validation.Message)
	case errors.Is(err, service.ErrAgentNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, service.ErrAgentNameConflict):
		writeError(w, http.StatusConflict, "agent_name_conflict", err.Error())
	case errors.Is(err, service.ErrAgentAlreadyArchived):
		writeError(w, http.StatusConflict, "agent_already_archived", err.Error())
	case errors.Is(err, service.ErrAgentNotArchived):
		writeError(w, http.StatusConflict, "agent_not_archived", err.Error())
	default:
		h.internalError(w, action, err)
	}
}
