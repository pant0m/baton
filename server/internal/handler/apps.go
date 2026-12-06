package handler

import (
	"net/http"

	"baton/server/internal/config"
	"baton/server/internal/middleware"
	"baton/server/internal/service"

	"github.com/go-chi/chi/v5"
)

func (h *Handler) listApps(w http.ResponseWriter, r *http.Request) {
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	user := member.UserID
	if run, ok := middleware.RunPrincipalFrom(r.Context()); ok {
		user = run.TriggerUserID
	}
	apps, err := h.mcp.ListApps(r.Context(), ws.ID, user)
	if err != nil {
		h.writeMCPError(w, "list apps", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": apps, "catalog": service.AppCatalog()})
}
func (h *Handler) addCatalogApp(w http.ResponseWriter, r *http.Request) {
	var in service.AppInstallInput
	if !h.readMCPJSON(w, r, &in) {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	row, err := h.mcp.AddCatalogApp(r.Context(), ws.ID, member.UserID, chi.URLParam(r, "catalog"), config.Origin(h.deps.Config.AppURL)+"/api/mcp/oauth/callback", in)
	if err != nil {
		h.writeMCPError(w, "add catalog app", err)
		return
	}
	writeJSON(w, http.StatusCreated, row)
}
func (h *Handler) personalAppMachine(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrMCPNotFound)
	if !ok {
		return
	}
	var in struct {
		AllowSharedMachines *bool `json:"allow_shared_machines"`
	}
	if !h.readMCPJSON(w, r, &in) {
		return
	}
	if in.AllowSharedMachines == nil {
		writeValidationError(w, "allow_shared_machines", "choose where the personal account may be used")
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	if r.Method == http.MethodPatch {
		if err := h.mcp.UpdatePersonalMachine(r.Context(), ws.ID, id, member.UserID, *in.AllowSharedMachines); err != nil {
			h.writeMCPError(w, "update personal app machines", err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	start, err := h.mcp.StartPersonalOAuth(r.Context(), ws.ID, id, member.UserID, config.Origin(h.deps.Config.AppURL)+"/api/mcp/oauth/callback", *in.AllowSharedMachines)
	if err != nil {
		h.writeMCPError(w, "start personal app OAuth", err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, start)
}
func (h *Handler) disconnectPersonalApp(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrMCPNotFound)
	if !ok {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.mcp.DisconnectPersonal(r.Context(), ws.ID, id, member.UserID); err != nil {
		h.writeMCPError(w, "disconnect personal app", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
