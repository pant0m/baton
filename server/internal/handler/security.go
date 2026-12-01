package handler

import (
	"net/http"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

func (h *Handler) getEncryptionStatus(w http.ResponseWriter, r *http.Request) {
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	status, err := h.security.GetEncryptionStatus(r.Context(), ws.ID, member.Role)
	if err != nil {
		h.writeServiceError(w, "get encryption status", err, forbiddenError(service.ErrSecurityForbidden))
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (h *Handler) rotateDEK(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength > 0 {
		var empty struct{}
		if !h.readCollaborationJSON(w, r, &empty, 4<<10) {
			return
		}
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	res, err := h.security.RotateDEK(r.Context(), ws.ID, member.Role)
	if err != nil {
		h.writeServiceError(w, "rotate workspace DEK", err,
			forbiddenError(service.ErrSecurityOwnerRequired),
			forbiddenError(service.ErrSecurityForbidden),
		)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
