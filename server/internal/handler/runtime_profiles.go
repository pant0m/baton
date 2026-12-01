package handler

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
	"baton/server/pkg/protocol"
)

func (h *Handler) runtimeProfileRoutes(actor, scoped, writes chi.Router) {
	actor.With(requireUserOrChiefOfStaff).Get("/api/runtime-profiles", h.listRuntimeProfiles)
	actor.With(requireUserOrChiefOfStaff).Get("/api/runtime-profiles/{id}", h.getRuntimeProfile)

	writes.Post("/api/runtime-profiles", h.createRuntimeProfile)
	writes.Patch("/api/runtime-profiles/{id}", h.updateRuntimeProfile)
	writes.Delete("/api/runtime-profiles/{id}", h.deleteRuntimeProfile)

	daemon := scoped.With(middleware.RequirePAT, allowUnknownJSONFields)
	daemon.Post("/api/daemon/runtime-profiles", h.resolveDaemonRuntimeProfiles)
	daemon.Post("/api/runtimes/profiles/resolve", h.resolveDaemonRuntimeProfiles)
}

func (h *Handler) writeRuntimeProfileError(w http.ResponseWriter, action string, err error) {
	h.writeServiceError(w, action, err,
		notFoundError(service.ErrRuntimeProfileNotFound),
		forbiddenError(service.ErrForbidden),
		forbiddenError(service.ErrMemberForbidden),
		forbiddenError(service.ErrRuntimeForbidden),
		conflictError(service.ErrRuntimeProfileSlugConflict, "slug_conflict"),
		conflictError(service.ErrRuntimeInUse, "runtime_in_use"),
	)
}

func (h *Handler) listRuntimeProfiles(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	profiles, err := h.runtimeProfiles.List(r.Context(), ws.ID)
	if err != nil {
		h.writeRuntimeProfileError(w, "list runtime profiles", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Profiles []service.RuntimeProfile `json:"profiles"`
	}{Profiles: profiles})
}

func (h *Handler) getRuntimeProfile(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrRuntimeProfileNotFound)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	profile, err := h.runtimeProfiles.Get(r.Context(), ws.ID, id)
	if err != nil {
		h.writeRuntimeProfileError(w, "get runtime profile", err)
		return
	}
	writeJSON(w, http.StatusOK, profile)
}

func (h *Handler) createRuntimeProfile(w http.ResponseWriter, r *http.Request) {
	var in service.CreateRuntimeProfileInput
	if !h.readCollaborationJSON(w, r, &in, 128<<10) {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	created, err := h.runtimeProfiles.Create(r.Context(), ws.ID, member.UserID, in)
	if err != nil {
		h.writeRuntimeProfileError(w, "create runtime profile", err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (h *Handler) updateRuntimeProfile(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrRuntimeProfileNotFound)
	if !ok {
		return
	}
	var in service.UpdateRuntimeProfileInput
	if !h.readCollaborationJSON(w, r, &in, 128<<10) {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	updated, err := h.runtimeProfiles.Update(r.Context(), ws.ID, member.UserID, id, in)
	if err != nil {
		h.writeRuntimeProfileError(w, "update runtime profile", err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *Handler) deleteRuntimeProfile(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrRuntimeProfileNotFound)
	if !ok {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.runtimeProfiles.Delete(r.Context(), ws.ID, member.UserID, id); err != nil {
		h.writeRuntimeProfileError(w, "delete runtime profile", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Deleted bool `json:"deleted"`
	}{Deleted: true})
}

func (h *Handler) resolveDaemonRuntimeProfiles(w http.ResponseWriter, r *http.Request) {
	var in protocol.ResolveDaemonRuntimeProfilesRequest
	if !h.readJSON(w, r, &in, func() {
		writeValidationError(w, "", "expected a daemon runtime profile resolution request")
	}) {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	profiles, err := h.runtimeProfiles.ResolveForDaemon(r.Context(), ws.ID, member.UserID, member.Role, in)
	if err != nil {
		h.writeRuntimeProfileError(w, "resolve daemon runtime profiles", err)
		return
	}
	writeJSON(w, http.StatusOK, protocol.ResolveDaemonRuntimeProfilesResponse{Profiles: profiles})
}
