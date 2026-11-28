package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

func (h *Handler) mcpRoutes(scoped, writes chi.Router) {
	scoped.Get("/api/mcp-servers", h.listMCPServers)
	scoped.Get("/api/agents/{id}/mcp-servers", h.listMCPAssignments)
	scoped.Get("/api/agents/{id}/private-mcp-servers", h.listPrivateMCPServers)

	writes.Post("/api/mcp-servers", h.createMCPServer)
	writes.Patch("/api/mcp-servers/{id}", h.updateMCPServer)
	writes.Delete("/api/mcp-servers/{id}", h.deleteMCPServer)
	writes.Put("/api/agents/{id}/mcp-servers/{mcp_id}", h.assignMCPServer)
	writes.Delete("/api/agents/{id}/mcp-servers/{mcp_id}", h.unassignMCPServer)
	writes.Post("/api/agents/{id}/private-mcp-servers", h.createPrivateMCPServer)
	writes.Patch("/api/agents/{id}/private-mcp-servers/{pid}", h.updatePrivateMCPServer)
	writes.Delete("/api/agents/{id}/private-mcp-servers/{pid}", h.deletePrivateMCPServer)
}

func (h *Handler) readMCPJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	var raw json.RawMessage
	invalid := func() { writeValidationError(w, "", "expected an MCP request object") }
	if !h.decodeJSONLimit(w, r, &raw, 64<<10, func(err error) {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			writeError(w, http.StatusRequestEntityTooLarge, "request_too_large", "MCP request body exceeds the size limit")
			return
		}
		invalid()
	}) {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if len(raw) == 0 || raw[0] != '{' || !utf8.Valid(raw) || decoder.Decode(dst) != nil {
		invalid()
		return false
	}
	var arguments struct {
		Args []*string `json:"args"`
	}
	if err := json.Unmarshal(raw, &arguments); err != nil {
		invalid()
		return false
	}
	for _, arg := range arguments.Args {
		if arg == nil {
			writeValidationError(w, "args", "arguments must be strings")
			return false
		}
	}
	return true
}

func (h *Handler) writeMCPError(w http.ResponseWriter, action string, err error) {
	h.writeServiceError(w, action, err,
		serviceError{service.ErrMCPNotFound, http.StatusNotFound, "not_found", service.ErrMCPNotFound.Error()},
		serviceError{service.ErrAgentNotFound, http.StatusNotFound, "not_found", service.ErrAgentNotFound.Error()},
		serviceError{service.ErrMCPNameConflict, http.StatusConflict, "mcp_name_conflict", service.ErrMCPNameConflict.Error()},
	)
}

func (h *Handler) listMCPServers(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	rows, err := h.mcp.List(r.Context(), ws.ID)
	if err != nil {
		h.writeMCPError(w, "list MCP servers", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"mcp_servers": rows})
}

func (h *Handler) createMCPServer(w http.ResponseWriter, r *http.Request) {
	var in service.MCPInput
	if !h.readMCPJSON(w, r, &in) {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	row, err := h.mcp.Create(r.Context(), ws.ID, member.UserID, in)
	if err != nil {
		h.writeMCPError(w, "create MCP server", err)
		return
	}
	writeJSON(w, http.StatusCreated, row)
}

func (h *Handler) updateMCPServer(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrMCPNotFound)
	if !ok {
		return
	}
	var in service.MCPInput
	if !h.readMCPJSON(w, r, &in) {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	row, err := h.mcp.Update(r.Context(), ws.ID, id, in)
	if err != nil {
		h.writeMCPError(w, "update MCP server", err)
		return
	}
	writeJSON(w, http.StatusOK, row)
}

func (h *Handler) deleteMCPServer(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrMCPNotFound)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.mcp.Delete(r.Context(), ws.ID, id); err != nil {
		h.writeMCPError(w, "delete MCP server", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) listMCPAssignments(w http.ResponseWriter, r *http.Request) {
	agent, ok := readResourceIDWith(w, r, "id", service.ErrAgentNotFound)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	rows, err := h.mcp.ListAssignments(r.Context(), ws.ID, agent)
	if err != nil {
		h.writeMCPError(w, "list MCP assignments", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"mcp_servers": rows})
}

func (h *Handler) assignMCPServer(w http.ResponseWriter, r *http.Request) {
	agent, ok := readResourceIDWith(w, r, "id", service.ErrAgentNotFound)
	if !ok {
		return
	}
	id, ok := readResourceIDWith(w, r, "mcp_id", service.ErrMCPNotFound)
	if !ok {
		return
	}
	var in struct {
		Enabled *bool `json:"enabled"`
	}
	if !h.readMCPJSON(w, r, &in) {
		return
	}
	if in.Enabled == nil {
		writeValidationError(w, "enabled", "enabled is required")
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	row, err := h.mcp.Assign(r.Context(), ws.ID, agent, id, *in.Enabled)
	if err != nil {
		h.writeMCPError(w, "assign MCP server", err)
		return
	}
	writeJSON(w, http.StatusOK, row)
}

func (h *Handler) unassignMCPServer(w http.ResponseWriter, r *http.Request) {
	agent, ok := readResourceIDWith(w, r, "id", service.ErrAgentNotFound)
	if !ok {
		return
	}
	id, ok := readResourceIDWith(w, r, "mcp_id", service.ErrMCPNotFound)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.mcp.Unassign(r.Context(), ws.ID, agent, id); err != nil {
		h.writeMCPError(w, "unassign MCP server", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) listPrivateMCPServers(w http.ResponseWriter, r *http.Request) {
	agent, ok := readResourceIDWith(w, r, "id", service.ErrAgentNotFound)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	rows, err := h.mcp.ListPrivate(r.Context(), ws.ID, agent)
	if err != nil {
		h.writeMCPError(w, "list private MCP servers", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"private_mcp_servers": rows})
}

func (h *Handler) createPrivateMCPServer(w http.ResponseWriter, r *http.Request) {
	agent, ok := readResourceIDWith(w, r, "id", service.ErrAgentNotFound)
	if !ok {
		return
	}
	var in service.PrivateMCPInput
	if !h.readMCPJSON(w, r, &in) {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	row, err := h.mcp.CreatePrivate(r.Context(), ws.ID, agent, in)
	if err != nil {
		h.writeMCPError(w, "create private MCP server", err)
		return
	}
	writeJSON(w, http.StatusCreated, row)
}

func (h *Handler) updatePrivateMCPServer(w http.ResponseWriter, r *http.Request) {
	agent, ok := readResourceIDWith(w, r, "id", service.ErrAgentNotFound)
	if !ok {
		return
	}
	id, ok := readResourceIDWith(w, r, "pid", service.ErrMCPNotFound)
	if !ok {
		return
	}
	var in service.PrivateMCPInput
	if !h.readMCPJSON(w, r, &in) {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	row, err := h.mcp.UpdatePrivate(r.Context(), ws.ID, agent, id, in)
	if err != nil {
		h.writeMCPError(w, "update private MCP server", err)
		return
	}
	writeJSON(w, http.StatusOK, row)
}

func (h *Handler) deletePrivateMCPServer(w http.ResponseWriter, r *http.Request) {
	agent, ok := readResourceIDWith(w, r, "id", service.ErrAgentNotFound)
	if !ok {
		return
	}
	id, ok := readResourceIDWith(w, r, "pid", service.ErrMCPNotFound)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.mcp.DeletePrivate(r.Context(), ws.ID, agent, id); err != nil {
		h.writeMCPError(w, "delete private MCP server", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
