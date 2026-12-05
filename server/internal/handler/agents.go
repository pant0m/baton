package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

func (h *Handler) readAgentInput(w http.ResponseWriter, r *http.Request) (service.AgentInput, bool) {
	var in *struct {
		service.AgentInput
		Runtime            json.RawMessage `json:"runtime_id"`
		MaxRunTokens       json.RawMessage `json:"max_run_tokens"`
		MaxRunCostUSD      json.RawMessage `json:"max_run_cost_usd"`
		DoomLoopProtection json.RawMessage `json:"doom_loop_protection"`
		AutoBindDefaults        json.RawMessage `json:"auto_bind_defaults"`
		FallbackRoutes          json.RawMessage `json:"fallback_routes"`
		ConversationStartersRaw json.RawMessage `json:"conversation_starters"`
		SharedUsers             json.RawMessage `json:"shared_user_ids"`
		Visibility              json.RawMessage `json:"visibility"`
		ToolDetailsVisibility   json.RawMessage `json:"tool_details_visibility"`
		EnvVarsRaw              json.RawMessage `json:"env_vars"`
		CustomArgsRaw      json.RawMessage `json:"custom_args"`
	}
	if !h.decodeJSONLimit(w, r, &in, 128<<10, func(err error) {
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
	if in.MaxRunTokens != nil {
		var tokens *int64
		if err := json.Unmarshal(in.MaxRunTokens, &tokens); err != nil {
			writeValidationError(w, "max_run_tokens", "invalid agent field")
			return service.AgentInput{}, false
		}
		if tokens == nil {
			in.AgentInput.ClearMaxRunTokens = true
		} else {
			in.AgentInput.MaxRunTokens = tokens
		}
	}
	if in.MaxRunCostUSD != nil {
		var cost *float64
		if err := json.Unmarshal(in.MaxRunCostUSD, &cost); err != nil {
			writeValidationError(w, "max_run_cost_usd", "invalid agent field")
			return service.AgentInput{}, false
		}
		if cost == nil {
			in.AgentInput.ClearMaxRunCostUSD = true
		} else {
			in.AgentInput.MaxRunCostUSD = cost
		}
	}
	if in.DoomLoopProtection != nil {
		var enabled *bool
		if err := json.Unmarshal(in.DoomLoopProtection, &enabled); err != nil || enabled == nil {
			writeValidationError(w, "doom_loop_protection", "invalid agent field")
			return service.AgentInput{}, false
		}
		in.AgentInput.DoomLoopProtection = enabled
	}
	if in.AutoBindDefaults != nil {
		var enabled *bool
		if err := json.Unmarshal(in.AutoBindDefaults, &enabled); err != nil || enabled == nil {
			writeValidationError(w, "auto_bind_defaults", "invalid agent field")
			return service.AgentInput{}, false
		}
		in.AgentInput.AutoBindDefaults = enabled
	}
	if in.FallbackRoutes != nil {
		var routes []service.FallbackRoute
		dec := json.NewDecoder(bytes.NewReader(in.FallbackRoutes))
		if !unknownJSONFieldsAllowed(r) {
			dec.DisallowUnknownFields()
		}
		if err := dec.Decode(&routes); err != nil {
			writeValidationError(w, "fallback_routes", "invalid agent field")
			return service.AgentInput{}, false
		}
		if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
			writeValidationError(w, "fallback_routes", "invalid agent field")
			return service.AgentInput{}, false
		}
		if routes == nil {
			routes = []service.FallbackRoute{}
		}
		in.AgentInput.FallbackRoutes = &routes
	}
	if in.ConversationStartersRaw != nil {
		var starters []service.ConversationStarter
		dec := json.NewDecoder(bytes.NewReader(in.ConversationStartersRaw))
		if !unknownJSONFieldsAllowed(r) {
			dec.DisallowUnknownFields()
		}
		if err := dec.Decode(&starters); err != nil {
			writeValidationError(w, "conversation_starters", "invalid agent field")
			return service.AgentInput{}, false
		}
		if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
			writeValidationError(w, "conversation_starters", "invalid agent field")
			return service.AgentInput{}, false
		}
		if starters == nil {
			starters = []service.ConversationStarter{}
		}
		in.AgentInput.ConversationStarters = &starters
	}
	if in.SharedUsers != nil {
		var ids []uuid.UUID
		if err := json.Unmarshal(in.SharedUsers, &ids); err != nil || ids == nil {
			writeValidationError(w, "shared_user_ids", "expected an array of user UUIDs")
			return service.AgentInput{}, false
		}
		in.AgentInput.SharedUserIDs = &ids
	}
	if in.Visibility != nil {
		var visibility *string
		if err := json.Unmarshal(in.Visibility, &visibility); err != nil || visibility == nil {
			writeValidationError(w, "visibility", "expected workspace, members, or private")
			return service.AgentInput{}, false
		}
		in.AgentInput.Visibility = visibility
	}
	if in.ToolDetailsVisibility != nil {
		var visibility *string
		if err := json.Unmarshal(in.ToolDetailsVisibility, &visibility); err != nil || visibility == nil {
			writeValidationError(w, "tool_details_visibility", "expected everyone or restricted")
			return service.AgentInput{}, false
		}
		in.AgentInput.ToolDetailsVisibility = visibility
	}
	if _, run := middleware.RunPrincipalFrom(r.Context()); run && (in.EnvVarsRaw != nil || in.CustomArgsRaw != nil) {
		writeError(w, http.StatusForbidden, "forbidden", "run tokens cannot set env_vars or custom_args")
		return service.AgentInput{}, false
	}
	if in.EnvVarsRaw != nil {
		var envVars map[string]*string
		if err := json.Unmarshal(in.EnvVarsRaw, &envVars); err != nil {
			writeValidationError(w, "env_vars", "invalid agent field")
			return service.AgentInput{}, false
		}
		in.AgentInput.EnvVars = envVars
	}
	if in.CustomArgsRaw != nil {
		var customArgs []string
		if err := json.Unmarshal(in.CustomArgsRaw, &customArgs); err != nil {
			writeValidationError(w, "custom_args", "invalid agent field")
			return service.AgentInput{}, false
		}
		in.AgentInput.CustomArgs = customArgs
	}
	return in.AgentInput, true
}

func (h *Handler) requireVisibleAgent(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, ok := readResourceIDWith(w, r, "id", service.ErrAgentNotFound)
		if !ok {
			return
		}
		ws, _, _ := middleware.WorkspaceFrom(r.Context())
		if _, err := h.agents.Get(r.Context(), ws.ID, id); err != nil {
			h.writeAgentError(w, "check agent visibility", err)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type agentDisplay struct {
	ID             uuid.UUID  `json:"id"`
	Name           string     `json:"name"`
	Description    string     `json:"description"`
	Avatar         string     `json:"avatar"`
	RuntimeID      *uuid.UUID `json:"runtime_id,omitempty"`
	RuntimeStatus  string     `json:"runtime_status"`
	IsChiefOfStaff bool       `json:"is_chief_of_staff"`
	ArchivedAt     *time.Time `json:"archived_at"`
}

// chiefAgentDetail exposes portable non-secret configuration to Chief of Staff
// runs (so Chief can inspect or copy an agent) while still withholding env vars,
// custom CLI args, and fallback routing internals.
type chiefAgentDetail struct {
	SharedUserIDs *[]uuid.UUID `json:"shared_user_ids,omitempty"`
	agentDisplay
	Instructions         string                        `json:"instructions"`
	BuiltinInstructions  string                        `json:"builtin_instructions,omitempty"`
	Model                string                        `json:"model"`
	ThinkingLevel        string                        `json:"thinking_level"`
	MaxConcurrency       int32                         `json:"max_concurrency"`
	Visibility           string                        `json:"visibility"`
	ConversationStarters []service.ConversationStarter `json:"conversation_starters"`
}

func displayChiefAgentDetail(agent service.AgentResponse, runtimeOnline bool) chiefAgentDetail {
	starters := agent.ConversationStarters
	if starters == nil {
		starters = []service.ConversationStarter{}
	}
	return chiefAgentDetail{
		SharedUserIDs:        agent.SharedUserIDs,
		agentDisplay:         displayAgent(agent, true, runtimeOnline),
		Instructions:         agent.Instructions,
		BuiltinInstructions:  agent.BuiltinInstructions,
		Model:                agent.Model,
		ThinkingLevel:        agent.ThinkingLevel,
		MaxConcurrency:       agent.MaxConcurrency,
		Visibility:           agent.Visibility,
		ConversationStarters: starters,
	}
}

func displayAgent(agent service.AgentResponse, includeRuntime, runtimeOnline bool) agentDisplay {
	d := agentDisplay{
		ID: agent.ID, Name: agent.Name, Description: agent.Description, Avatar: agent.Avatar,
		IsChiefOfStaff: agent.IsChiefOfStaff, ArchivedAt: agent.ArchivedAt,
	}
	switch {
	case agent.RuntimeID == nil:
		d.RuntimeStatus = "unbound"
	case runtimeOnline:
		d.RuntimeStatus = "online"
	default:
		d.RuntimeStatus = "offline"
	}
	if includeRuntime {
		d.RuntimeID = agent.RuntimeID
	}
	return d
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
	w.Header().Set("Cache-Control", "private, no-store")
	if runPrincipal, run := middleware.RunPrincipalFrom(r.Context()); run {
		online, err := h.runtimes.OnlineByID(r.Context(), ws.ID)
		if err != nil {
			h.internalError(w, "list agent runtime statuses", err)
			return
		}
		display := make([]agentDisplay, 0, len(rows))
		for _, agent := range rows {
			runtimeOnline := agent.RuntimeID != nil && online[*agent.RuntimeID]
			display = append(display, displayAgent(agent, runPrincipal.IsChiefOfStaff, runtimeOnline))
		}
		writeJSON(w, http.StatusOK, struct {
			Agents []agentDisplay `json:"agents"`
		}{Agents: display})
		return
	}
	if requestIsGuest(r) {
		for i := range rows {
			rows[i] = guestAgent(rows[i])
		}
	}
	writeJSON(w, http.StatusOK, struct {
		Agents []service.AgentResponse `json:"agents"`
	}{Agents: rows})
}

func (h *Handler) getAgent(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrAgentNotFound)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	agent, err := h.agents.Get(r.Context(), ws.ID, id)
	if err != nil {
		h.writeAgentError(w, "get agent", err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	if runPrincipal, run := middleware.RunPrincipalFrom(r.Context()); run {
		online, err := h.runtimes.IsOnline(r.Context(), ws.ID, agent.RuntimeID)
		if err != nil {
			h.internalError(w, "get agent runtime status", err)
			return
		}
		if runPrincipal.IsChiefOfStaff {
			writeJSON(w, http.StatusOK, displayChiefAgentDetail(agent, online))
			return
		}
		writeJSON(w, http.StatusOK, displayAgent(agent, false, online))
		return
	}
	if requestIsGuest(r) {
		agent = guestAgent(agent)
	}
	writeJSON(w, http.StatusOK, agent)
}

func (h *Handler) enableChiefOfStaff(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength != 0 {
		var body map[string]json.RawMessage
		if !h.readCollaborationJSON(w, r, &body, 8<<10) {
			return
		}
		if body == nil {
			writeValidationError(w, "", "expected an empty object")
			return
		}
		for field := range body {
			writeValidationError(w, field, "unknown field")
			return
		}
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	agent, err := h.agents.EnableChiefOfStaff(r.Context(), ws.ID, member.UserID)
	if err != nil {
		h.writeAgentError(w, "enable chief of staff", err)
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
	actorUserID, _ := actorUserAndRole(r.Context(), member)
	agent, err := h.agents.Create(r.Context(), ws.ID, actorUserID, in)
	if err != nil {
		h.writeAgentError(w, "create agent", err)
		return
	}
	writeJSON(w, http.StatusCreated, agent)
}

func (h *Handler) updateAgent(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrAgentNotFound)
	if !ok {
		return
	}
	in, ok := h.readAgentInput(w, r)
	if !ok {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	_, role := actorUserAndRole(r.Context(), member)
	in.RequireOwnedMembersAgent = !service.CanAdministerWorkspace(role)
	agent, err := h.agents.Update(r.Context(), ws.ID, id, in)
	if err != nil {
		h.writeAgentError(w, "update agent", err)
		return
	}
	writeJSON(w, http.StatusOK, agent)
}

func (h *Handler) listAgentPromptRevisions(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrAgentNotFound)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	list, err := h.agents.ListPromptRevisions(r.Context(), ws.ID, id)
	if err != nil {
		h.writeAgentError(w, "list agent prompt revisions", err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, list)
}

func (h *Handler) getAgentPromptRevision(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrAgentNotFound)
	if !ok {
		return
	}
	revision, ok := readRevisionNumber(w, r)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	out, err := h.agents.PromptRevision(r.Context(), ws.ID, id, revision)
	if err != nil {
		h.writeAgentError(w, "get agent prompt revision", err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, out)
}

func (h *Handler) rollbackAgentPrompt(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrAgentNotFound)
	if !ok {
		return
	}
	revision, ok := readRevisionNumber(w, r)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	agent, err := h.agents.RollbackPrompt(r.Context(), ws.ID, id, revision)
	if err != nil {
		h.writeAgentError(w, "roll back agent prompt", err)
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
	id, ok := readResourceIDWith(w, r, "id", service.ErrAgentNotFound)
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
	h.writeServiceError(w, action, err,
		runtimeNotSharedError,
		forbiddenError(service.ErrRunForbidden),
		notFoundError(service.ErrAgentNotFound),
		notFoundError(service.ErrAgentPromptRevisionNotFound),
		conflictError(service.ErrAgentNameConflict, "agent_name_conflict"),
		conflictError(service.ErrAgentAlreadyArchived, "agent_already_archived"),
		conflictError(service.ErrAgentNotArchived, "agent_not_archived"),
	)
}
