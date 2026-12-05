package handler

import (
	"errors"
	"net/http"
	"net/url"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
	"baton/server/pkg/protocol"
)

func (h *Handler) daemonRPCRoutes(scoped, writes chi.Router) {
	scoped.Post("/api/runtimes/{id}/browse-dirs", h.browseRuntimeDirs)
	scoped.Get("/api/runtimes/{id}/providers", h.listRuntimeProviders)
	writes.Get("/api/runtimes/{id}/local-skills", h.listRuntimeSkills)
	writes.Post("/api/skills/import/runtime", h.importRuntimeSkill)
	writes.Post("/api/agents/generate", h.generateAgent)
}

func (h *Handler) browseRuntimeDirs(w http.ResponseWriter, r *http.Request) {
	id, ok := readValidatedID(w, r, "id", "runtime ID must be a UUID")
	if !ok {
		return
	}
	var in protocol.BrowseDirsRequest
	if !h.readJSON(w, r, &in, func() { writeValidationError(w, "path", "expected a directory request") }) {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	out, err := h.daemonRPC.BrowseDirs(r.Context(), ws.ID, id, in)
	if err != nil {
		h.writeDaemonRPCError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handler) listRuntimeSkills(w http.ResponseWriter, r *http.Request) {
	id, ok := readValidatedID(w, r, "id", "runtime ID must be a UUID")
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	out, err := h.daemonRPC.LocalSkills(r.Context(), ws.ID, id)
	if err != nil {
		h.writeDaemonRPCError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// refreshQuery accepts an absent refresh parameter or exactly one true/false value.
func refreshQuery(w http.ResponseWriter, r *http.Request) (refresh, ok bool) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	values := query["refresh"]
	value := query.Get("refresh")
	if err != nil || len(values) > 1 || len(values) == 1 && value != "true" && value != "false" {
		writeValidationError(w, "refresh", "expected true or false")
		return false, false
	}
	return value == "true", true
}

func (h *Handler) listRuntimeModels(w http.ResponseWriter, r *http.Request) {
	id, ok := readValidatedID(w, r, "id", "runtime ID must be a UUID")
	if !ok {
		return
	}
	refresh, ok := refreshQuery(w, r)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	out, err := h.daemonRPC.RuntimeModels(r.Context(), ws.ID, id, refresh)
	if err != nil {
		h.writeDaemonRPCError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handler) listRuntimeProviders(w http.ResponseWriter, r *http.Request) {
	id, ok := readValidatedID(w, r, "id", "runtime ID must be a UUID")
	if !ok {
		return
	}
	refresh, ok := refreshQuery(w, r)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	out, err := h.daemonRPC.RuntimeProviders(r.Context(), ws.ID, id, refresh)
	if err != nil {
		h.writeDaemonRPCError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handler) importRuntimeSkill(w http.ResponseWriter, r *http.Request) {
	var in struct {
		RuntimeID   uuid.UUID `json:"runtime_id"`
		CandidateID string    `json:"candidate_id"`
		OnConflict  string    `json:"on_conflict"`
	}
	if !h.readJSON(w, r, &in, func() { writeValidationError(w, "", "expected a runtime skill import request") }) {
		return
	}
	if in.RuntimeID == uuid.Nil {
		writeValidationError(w, "runtime_id", "runtime ID is required")
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	out, err := h.daemonRPC.ImportRuntimeSkill(r.Context(), ws.ID, member.UserID, in.RuntimeID, in.CandidateID, in.OnConflict)
	if err != nil {
		h.writeDaemonRPCError(w, err)
		return
	}
	writeSkillImport(w, out)
}

func (h *Handler) generateAgent(w http.ResponseWriter, r *http.Request) {
	var in struct {
		RuntimeID    uuid.UUID                   `json:"runtime_id"`
		Prompt       string                      `json:"prompt"`
		CurrentDraft *protocol.AgentDraft        `json:"current_draft"`
		History      []protocol.AgentBuilderTurn `json:"history"`
	}
	// A revision carries the whole draft and up to 12 earlier messages, which outgrow the default body limit.
	if !h.readJSONLimit(w, r, &in, 1<<20, func() { writeValidationError(w, "", "expected an agent generation request") }) {
		return
	}
	if in.RuntimeID == uuid.Nil {
		writeValidationError(w, "runtime_id", "runtime ID is required")
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	out, err := h.daemonRPC.GenerateAgent(r.Context(), ws.ID, in.RuntimeID, service.GenerateAgentInput{
		Prompt: in.Prompt, CurrentDraft: in.CurrentDraft, History: in.History,
	})
	if err != nil {
		h.writeDaemonRPCError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handler) writeDaemonRPCError(w http.ResponseWriter, err error) {
	var failure service.DaemonRPCFailure
	if errors.As(err, &failure) {
		switch failure.Code {
		case "not_found":
			writeError(w, http.StatusNotFound, "not_found", "daemon resource not found")
		case "invalid_path", "invalid_argument", "candidate_not_found", "too_large":
			writeError(w, http.StatusBadRequest, failure.Code, "daemon rejected the request")
		case "forbidden":
			writeError(w, http.StatusForbidden, "forbidden", "daemon denied the request")
		case "runtime_busy":
			writeError(w, http.StatusConflict, "runtime_busy", "runtime is busy")
		default:
			writeError(w, http.StatusBadGateway, "daemon_rpc_failed", "daemon RPC failed")
		}
		return
	}
	for _, m := range []serviceError{
		runtimeNotSharedError,
		conflictError(service.ErrRuntimeOffline, "runtime_offline"),
		{service.ErrRPCTimeout, http.StatusGatewayTimeout, "rpc_timeout", ""},
		notFoundError(service.ErrRuntimeNotFound),
		{service.ErrInvalidDaemonResponse, http.StatusBadGateway, "invalid_daemon_response", ""},
	} {
		if errors.Is(err, m.target) {
			m.write(w, err)
			return
		}
	}
	// Skill RPCs (scan, read, import) fail with skill errors.
	h.writeSkillError(w, "call daemon RPC", err)
}
