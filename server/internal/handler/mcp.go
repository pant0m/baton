package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"baton/server/internal/config"
	"baton/server/internal/middleware"
	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
)

func (h *Handler) mcpRoutes(scoped, writes chi.Router) {
	scoped.Post("/api/apps/{id}/personal/start", h.personalAppMachine)
	scoped.Patch("/api/apps/{id}/personal", h.personalAppMachine)
	scoped.Delete("/api/apps/{id}/personal", h.disconnectPersonalApp)
	writes.Post("/api/apps/catalog/{catalog}", h.addCatalogApp)
	scoped.Get("/api/mcp-servers", h.listMCPServers)
	scoped.With(h.requireVisibleAgent).Get("/api/agents/{id}/mcp-servers", h.listMCPAssignments)
	scoped.With(h.requireVisibleAgent).Get("/api/agents/{id}/private-mcp-servers", h.listPrivateMCPServers)

	writes.Post("/api/mcp-servers", h.createMCPServer)
	writes.Patch("/api/mcp-servers/{id}", h.updateMCPServer)
	writes.Delete("/api/mcp-servers/{id}", h.deleteMCPServer)
	writes.Post("/api/mcp-servers/{id}/oauth/start", h.startMCPServerOAuth)
	writes.Post("/api/mcp-servers/{id}/oauth/disconnect", h.disconnectMCPServerOAuth)

	writes.With(h.requireVisibleAgent).Delete("/api/agents/{id}/mcp-servers/{mcp_id}", h.unassignMCPServer)
	writes.With(h.requireVisibleAgent).Post("/api/agents/{id}/private-mcp-servers", h.createPrivateMCPServer)
	writes.With(h.requireVisibleAgent).Patch("/api/agents/{id}/private-mcp-servers/{pid}", h.updatePrivateMCPServer)
	writes.With(h.requireVisibleAgent).Delete("/api/agents/{id}/private-mcp-servers/{pid}", h.deletePrivateMCPServer)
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
		serviceError{service.ErrAppConnectionNotFound, http.StatusNotFound, "app_connection_not_found", service.ErrAppConnectionNotFound.Error()},
		serviceError{service.ErrAgentNotFound, http.StatusNotFound, "not_found", service.ErrAgentNotFound.Error()},
		serviceError{service.ErrMCPNameConflict, http.StatusConflict, "mcp_name_conflict", service.ErrMCPNameConflict.Error()},
		serviceError{service.ErrMCPOAuthStateInvalid, http.StatusBadRequest, "invalid_oauth_state", service.ErrMCPOAuthStateInvalid.Error()},
		serviceError{service.ErrMCPOAuthForbidden, http.StatusForbidden, "forbidden", service.ErrMCPOAuthForbidden.Error()},
		serviceError{service.ErrMCPOAuthExchangeFailed, http.StatusBadGateway, "oauth_error", service.ErrMCPOAuthExchangeFailed.Error()},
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
		AccountScope *string `json:"account_scope"`
		Enabled      *bool   `json:"enabled"`
	}
	if !h.readMCPJSON(w, r, &in) {
		return
	}
	if in.Enabled == nil {
		writeValidationError(w, "enabled", "enabled is required")
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	var row service.AgentMCPAssignment
	var err error
	if in.AccountScope == nil {
		row, err = h.mcp.Assign(r.Context(), ws.ID, agent, id, *in.Enabled)
	} else {
		row, err = h.mcp.AssignScope(r.Context(), ws.ID, agent, id, *in.Enabled, *in.AccountScope)
	}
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

func (h *Handler) startMCPServerOAuth(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrMCPNotFound)
	if !ok {
		return
	}
	in := struct {
		ReturnTo string `json:"return_to"`
	}{ReturnTo: "settings"}
	if r.ContentLength != 0 && !h.readMCPJSON(w, r, &in) {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	redirectURI := config.Origin(h.deps.Config.AppURL) + "/api/mcp/oauth/callback"
	res, err := h.mcp.StartOAuth(r.Context(), ws.ID, id, member.UserID, redirectURI, in.ReturnTo)
	if err != nil {
		h.writeMCPError(w, "start MCP OAuth", err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, res)
}

func (h *Handler) callbackMCPOAuth(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserFrom(r.Context())
	query := r.URL.Query()
	asJSON := strings.Contains(r.Header.Get("Accept"), "application/json") || query.Get("format") == "json"
	if strings.TrimSpace(query.Get("error")) != "" {
		res, err := h.mcp.CancelOAuth(r.Context(), user.ID, query.Get("state"))
		if asJSON {
			writeError(w, http.StatusUnauthorized, "oauth_denied", "OAuth authorization was denied")
			return
		}
		h.endOAuthNavigation(w, r, user, res, err, "denied")
		return
	}
	redirectURI := config.Origin(h.deps.Config.AppURL) + "/api/mcp/oauth/callback"
	res, err := h.mcp.CompleteOAuthCallback(r.Context(), user.ID, query.Get("state"), query.Get("code"), redirectURI)
	if !asJSON {
		outcome := "connected"
		if err != nil {
			outcome = "failed"
		}
		h.endOAuthNavigation(w, r, user, res, err, outcome)
		return
	}
	if err != nil {
		h.writeMCPError(w, "complete MCP OAuth callback", err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, res)
}

// endOAuthNavigation ends a browser visit to the callback on a readable page:
// the page that started the flow when the flow is the member's own, otherwise
// a short explanation with a link back to Baton.
func (h *Handler) endOAuthNavigation(w http.ResponseWriter, r *http.Request, user db.User, res service.MCPOAuthCallbackResult, err error, outcome string) {
	if err != nil && !errors.Is(err, service.ErrMCPOAuthStateInvalid) && !errors.Is(err, service.ErrMCPOAuthForbidden) &&
		!errors.Is(err, service.ErrMCPOAuthExchangeFailed) && !errors.Is(err, service.ErrMCPNotFound) && !errors.As(err, new(service.ErrValidation)) {
		h.deps.Logger.Error("complete MCP OAuth navigation", "error", err)
	}
	if res.WorkspaceSlug != "" {
		h.redirectAfterOAuth(w, r, res, outcome)
		return
	}
	text := oauthIncompletePage["zh-CN"]
	if user.InterfaceLanguage == "en" {
		text = oauthIncompletePage["en"]
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusBadRequest)
	_, _ = fmt.Fprintf(w, `<!doctype html><html lang="%s"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>%s</title></head>`+
		`<body style="font-family:system-ui,sans-serif;max-width:32rem;margin:4rem auto;padding:0 1rem;line-height:1.5"><h1 style="font-size:1.25rem">%s</h1><p>%s</p><p><a href="%s/">%s</a></p></body></html>`,
		text.lang, text.title, text.title, text.body, html.EscapeString(config.Origin(h.deps.Config.AppURL)), text.link)
}

var oauthIncompletePage = map[string]struct{ lang, title, body, link string }{
	"zh-CN": {"zh-CN", "授权没有完成", "这次授权已失效或无法识别，账号没有连接。请回到 Baton，在应用页重新连接。", "返回 Baton"},
	"en":    {"en", "Authorization could not be completed", "This authorization has expired or could not be recognized, so no account was connected. Go back to Baton and connect again from the Apps page.", "Back to Baton"},
}

// redirectAfterOAuth returns the browser to the page that started the flow.
func (h *Handler) redirectAfterOAuth(w http.ResponseWriter, r *http.Request, res service.MCPOAuthCallbackResult, outcome string) {
	w.Header().Set("Cache-Control", "private, no-store")
	target := config.Origin(h.deps.Config.AppURL) + "/" + res.WorkspaceSlug + "/settings/mcp?oauth=" + outcome
	if res.ReturnTo == "apps" {
		target = config.Origin(h.deps.Config.AppURL) + "/" + res.WorkspaceSlug + "/apps?app=" + res.MCPServerID.String() + "&oauth=" + outcome
	}
	http.Redirect(w, r, target, http.StatusFound)
}

func (h *Handler) disconnectMCPServerOAuth(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrMCPNotFound)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	row, err := h.mcp.DisconnectOAuth(r.Context(), ws.ID, id)
	if err != nil {
		h.writeMCPError(w, "disconnect MCP OAuth", err)
		return
	}
	writeJSON(w, http.StatusOK, row)
}
