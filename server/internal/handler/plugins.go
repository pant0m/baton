package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

func (h *Handler) pluginRoutes(scoped, writes chi.Router) {
	scoped.Get("/api/plugins/{id}/data/{key}", h.getPluginData)
	scoped.Get("/api/plugins/pages", h.listPluginPages)
	scoped.Get("/api/plugins/catalog", h.listPluginCatalog)
	scoped.Get("/api/plugins", h.listPlugins)
	scoped.Get("/api/plugins/{id}", h.getPlugin)
	scoped.With(h.requireVisibleAgent).Get("/api/agents/{id}/plugins", h.listAgentPlugins)

	writes.Post("/api/plugins/install-template", h.installPluginTemplate)
	writes.Post("/api/plugins/preview-git", h.previewGitPlugin)
	writes.Post("/api/plugins/preview-ui", h.previewPluginUI)
	writes.Put("/api/plugins/{id}/ui", h.replacePluginUI)
	writes.Post("/api/plugins/install-git", h.installGitPlugin)
	writes.Post("/api/plugins/{id}/sync-git", h.syncGitPlugin)
	writes.Post("/api/plugins", h.createPlugin)
	writes.Patch("/api/plugins/{id}", h.updatePlugin)
	writes.Delete("/api/plugins/{id}", h.deletePlugin)
	writes.With(h.requireVisibleAgent).Put("/api/agents/{id}/plugins/{pluginId}", h.bindPlugin)
	writes.With(h.requireVisibleAgent).Delete("/api/agents/{id}/plugins/{pluginId}", h.unbindPlugin)
}

func (h *Handler) writePluginError(w http.ResponseWriter, action string, err error) {
	var manifest service.PluginManifestError
	if errors.As(err, &manifest) {
		details := map[string]any{"reason": manifest.Reason}
		for name, value := range manifest.Params {
			details[name] = value
		}
		type validationDetail struct {
			Code    string         `json:"code"`
			Message string         `json:"message"`
			Field   string         `json:"field"`
			Details map[string]any `json:"details"`
		}
		writeJSON(w, http.StatusBadRequest, struct {
			Error validationDetail `json:"error"`
		}{validationDetail{"validation", manifest.Message, manifest.Field, details}})
		return
	}
	h.writeServiceError(w, action, err,
		notFoundError(service.ErrPluginNotFound),
		notFoundError(service.ErrProjectNotFound),
		forbiddenError(service.ErrRunForbidden),
		forbiddenError(service.ErrPluginNotBound),
		notFoundError(service.ErrPluginTemplateNotFound),
		notFoundError(service.ErrAgentNotFound),
		conflictError(service.ErrPluginNameConflict, "plugin_name_conflict"),
	)
}

func (h *Handler) listPluginCatalog(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, struct {
		Templates []service.PluginTemplate `json:"templates"`
	}{Templates: h.plugins.Catalog()})
}

func (h *Handler) listPlugins(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	plugins, err := h.plugins.List(r.Context(), ws.ID)
	if err != nil {
		h.writePluginError(w, "list plugins", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Plugins []service.PluginSummary `json:"plugins"`
	}{Plugins: plugins})
}

func (h *Handler) getPlugin(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrPluginNotFound)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	plugin, err := h.plugins.Get(r.Context(), ws.ID, id)
	if err != nil {
		h.writePluginError(w, "get plugin", err)
		return
	}
	writeJSON(w, http.StatusOK, plugin)
}

func (h *Handler) installPluginTemplate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		TemplateKey  string `json:"template_key"`
		AutoBind     *bool  `json:"auto_bind"`
		Enabled      *bool  `json:"enabled"`
		ConfirmPages bool   `json:"confirm_pages"`
	}
	if !h.readCollaborationJSON(w, r, &in, 64<<10) {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	plugin, err := h.plugins.InstallTemplate(r.Context(), ws.ID, member.UserID, in.TemplateKey, in.AutoBind, in.ConfirmPages)
	if err != nil {
		h.writePluginError(w, "install plugin template", err)
		return
	}
	writeJSON(w, http.StatusCreated, plugin)
}

func (h *Handler) previewGitPlugin(w http.ResponseWriter, r *http.Request) {
	var in service.PreviewGitPluginInput
	if !h.readCollaborationJSON(w, r, &in, 64<<10) {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	preview, err := h.plugins.PreviewFromGit(r.Context(), ws.ID, in)
	if err != nil {
		h.writePluginError(w, "preview git plugin", err)
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

func (h *Handler) installGitPlugin(w http.ResponseWriter, r *http.Request) {
	var in service.InstallGitPluginInput
	if !h.readCollaborationJSON(w, r, &in, 64<<10) {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	plugin, err := h.plugins.InstallFromGit(r.Context(), ws.ID, member.UserID, in)
	if err != nil {
		h.writePluginError(w, "install git plugin", err)
		return
	}
	writeJSON(w, http.StatusCreated, plugin)
}

func (h *Handler) syncGitPlugin(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrPluginNotFound)
	if !ok {
		return
	}
	var in service.SyncGitPluginInput
	if r.ContentLength != 0 {
		if !h.readCollaborationJSON(w, r, &in, 16<<10) {
			return
		}
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	plugin, err := h.plugins.SyncFromGit(r.Context(), ws.ID, id, in)
	if err != nil {
		h.writePluginError(w, "sync git plugin", err)
		return
	}
	writeJSON(w, http.StatusOK, plugin)
}

func (h *Handler) createPlugin(w http.ResponseWriter, r *http.Request) {
	var in service.CreatePluginInput
	if !h.readCollaborationJSON(w, r, &in, service.MaxPluginTotalBytes+512<<10) {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	plugin, err := h.plugins.Create(r.Context(), ws.ID, member.UserID, in)
	if err != nil {
		h.writePluginError(w, "create plugin", err)
		return
	}
	writeJSON(w, http.StatusCreated, plugin)
}

func (h *Handler) updatePlugin(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrPluginNotFound)
	if !ok {
		return
	}
	var payload struct {
		Name         *string         `json:"name"`
		Version      *string         `json:"version"`
		Description  *string         `json:"description"`
		Enabled      *bool           `json:"enabled"`
		AutoBind     *bool           `json:"auto_bind"`
		ManifestJSON json.RawMessage `json:"manifest_json"`
		HooksJSON    json.RawMessage `json:"hooks_json"`
		MCPJSON      json.RawMessage `json:"mcp_json"`
		Files        json.RawMessage `json:"files"`
		ConfirmPages bool            `json:"confirm_pages"`
	}
	if !h.readCollaborationJSON(w, r, &payload, service.MaxPluginTotalBytes+512<<10) {
		return
	}
	in := service.UpdatePluginInput{
		Name:         payload.Name,
		Version:      payload.Version,
		Description:  payload.Description,
		Enabled:      payload.Enabled,
		AutoBind:     payload.AutoBind,
		ManifestJSON: payload.ManifestJSON,
		HooksJSON:    payload.HooksJSON,
		MCPJSON:      payload.MCPJSON,
		ConfirmPages: payload.ConfirmPages,
	}
	if payload.Files != nil {
		in.ReplaceFiles = true
		if string(payload.Files) != "null" {
			if err := json.Unmarshal(payload.Files, &in.Files); err != nil {
				writeValidationError(w, "files", "files must be an array of file objects")
				return
			}
		}
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	plugin, err := h.plugins.Update(r.Context(), ws.ID, id, in)
	if err != nil {
		h.writePluginError(w, "update plugin", err)
		return
	}
	writeJSON(w, http.StatusOK, plugin)
}

func (h *Handler) deletePlugin(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrPluginNotFound)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.plugins.Delete(r.Context(), ws.ID, id); err != nil {
		h.writePluginError(w, "delete plugin", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) listAgentPlugins(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrAgentNotFound)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	plugins, err := h.plugins.ListAgentPlugins(r.Context(), ws.ID, id)
	if err != nil {
		h.writePluginError(w, "list agent plugins", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Plugins []service.AgentPluginView `json:"plugins"`
	}{Plugins: plugins})
}

func (h *Handler) bindPlugin(w http.ResponseWriter, r *http.Request) {
	agentID, ok := readResourceIDWith(w, r, "id", service.ErrAgentNotFound)
	if !ok {
		return
	}
	pluginID, ok := readResourceIDWith(w, r, "pluginId", service.ErrPluginNotFound)
	if !ok {
		return
	}
	enabled := true
	if r.ContentLength != 0 {
		var input struct {
			Enabled *bool `json:"enabled"`
		}
		if !h.readCollaborationJSON(w, r, &input, 16<<10) {
			return
		}
		if input.Enabled != nil {
			enabled = *input.Enabled
		}
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	binding, err := h.plugins.BindPlugin(r.Context(), ws.ID, agentID, pluginID, enabled)
	if err != nil {
		h.writePluginError(w, "bind plugin", err)
		return
	}
	writeJSON(w, http.StatusOK, binding)
}

func (h *Handler) unbindPlugin(w http.ResponseWriter, r *http.Request) {
	agentID, ok := readResourceIDWith(w, r, "id", service.ErrAgentNotFound)
	if !ok {
		return
	}
	pluginID, ok := readResourceIDWith(w, r, "pluginId", service.ErrPluginNotFound)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.plugins.UnbindPlugin(r.Context(), ws.ID, agentID, pluginID); err != nil {
		h.writePluginError(w, "unbind plugin", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) listPluginPages(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	pages, err := h.plugins.PublishedPages(r.Context(), ws.ID)
	if err != nil {
		h.writePluginError(w, "list plugin pages", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Plugins []service.PublishedPluginPages `json:"plugins"`
	}{pages})
}

// requirePluginDataWriter admits bound agent runs (checked by the service) and administrators' personal access tokens.
func requirePluginDataWriter(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := middleware.RunPrincipalFrom(r.Context()); ok {
			next.ServeHTTP(w, r)
			return
		}
		_, member, _ := middleware.WorkspaceFrom(r.Context())
		if _, pat := middleware.AccessTokenFrom(r.Context()); !pat || !service.CanAdministerWorkspace(member.Role) {
			writeError(w, http.StatusForbidden, "forbidden", "plugin data is written by agent runs bound to the plugin or with an administrator's personal access token")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (h *Handler) previewPluginUI(w http.ResponseWriter, r *http.Request) {
	var in service.PluginUIPreviewInput
	if !h.readCollaborationJSON(w, r, &in, 128<<10) {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	preview, err := h.plugins.PreviewUI(r.Context(), ws.ID, in)
	if err != nil {
		h.writePluginError(w, "preview plugin pages", err)
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

func (h *Handler) replacePluginUI(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrPluginNotFound)
	if !ok {
		return
	}
	var in service.ReplacePluginUIInput
	if !h.readCollaborationJSON(w, r, &in, 128<<10) {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	plugin, err := h.plugins.ReplaceUI(r.Context(), ws.ID, id, in)
	if err != nil {
		h.writePluginError(w, "replace plugin pages", err)
		return
	}
	writeJSON(w, http.StatusOK, plugin)
}

func (h *Handler) deletePluginData(w http.ResponseWriter, r *http.Request) {
	id, ok := readValidatedID(w, r, "id", "expected a plugin UUID")
	if !ok {
		return
	}
	// A body would be ignored, so a project_id sent there would delete the workspace-level key instead.
	if n, _ := r.Body.Read(make([]byte, 1)); n > 0 || r.ContentLength > 0 {
		writeValidationError(w, "project_id", "send project_id as a query parameter; this request takes no body")
		return
	}
	_, _ = io.Copy(io.Discard, r.Body)
	values, ok := readCollaborationQuery(w, r, "project_id")
	if !ok {
		return
	}
	project, ok := pluginPageProjectID(w, values.Get("project_id"))
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	removed, err := h.plugins.DeleteData(r.Context(), ws.ID, id, chi.URLParam(r, "key"), project)
	if err != nil {
		h.writePluginError(w, "delete plugin data", err)
		return
	}
	w.Header().Set(removedHeader, strconv.FormatInt(removed, 10))
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) putPluginData(w http.ResponseWriter, r *http.Request) {
	id, ok := readValidatedID(w, r, "id", "expected a plugin UUID")
	if !ok {
		return
	}
	// A query would be ignored, so a project_id sent there would write the workspace-level key instead.
	if r.URL.Query().Has("project_id") {
		writeValidationError(w, "project_id", "send project_id in the request body, not as a query parameter")
		return
	}
	if _, ok := readCollaborationQuery(w, r); !ok {
		return
	}
	var in service.PluginDataInput
	if !h.readCollaborationJSON(w, r, &in, 128<<10) {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.plugins.PutData(r.Context(), ws.ID, id, chi.URLParam(r, "key"), in); err != nil {
		h.writePluginError(w, "write plugin data", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) getPluginData(w http.ResponseWriter, r *http.Request) {
	id, ok := readValidatedID(w, r, "id", "expected a plugin UUID")
	if !ok {
		return
	}
	values, ok := readCollaborationQuery(w, r, "project_id")
	if !ok {
		return
	}
	project, ok := pluginPageProjectID(w, values.Get("project_id"))
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	value, err := h.plugins.GetData(r.Context(), ws.ID, id, chi.URLParam(r, "key"), project)
	if err != nil {
		h.writePluginError(w, "read plugin data", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Value json.RawMessage `json:"value"`
	}{value})
}

func pluginPageProjectID(w http.ResponseWriter, raw string) (*uuid.UUID, bool) {
	if raw == "" {
		return nil, true
	}
	id, err := uuid.Parse(raw)
	if err != nil || id == uuid.Nil {
		writeValidationError(w, "project_id", "expected a project UUID")
		return nil, false
	}
	return &id, true
}
