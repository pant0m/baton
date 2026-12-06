package handler

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
)

func (h *Handler) readPersonalMessagingFields(w http.ResponseWriter, r *http.Request, allowed ...string) (map[string]json.RawMessage, bool) {
	var fields map[string]json.RawMessage
	if !h.readJSONLimit(w, r, &fields, 4<<10, func() { writeValidationError(w, "body", "expected a JSON object") }) {
		return nil, false
	}
	if fields == nil {
		writeValidationError(w, "body", "expected a JSON object")
		return nil, false
	}
	for field := range fields {
		if !slices.Contains(allowed, field) {
			if field == "" {
				field = "body"
			}
			writeValidationError(w, field, "unknown messaging field")
			return nil, false
		}
	}
	return fields, true
}

func (h *Handler) bindMessagingSender(w http.ResponseWriter, r *http.Request) {
	fields, ok := h.readPersonalMessagingFields(w, r, "code")
	if !ok {
		return
	}
	var code string
	if json.Unmarshal(fields["code"], &code) != nil || strings.TrimSpace(code) == "" {
		writeValidationError(w, "code", "binding code is required")
		return
	}
	ws, m, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.imChannels.BindSender(r.Context(), ws.ID, m.UserID, code); err != nil {
		h.writeIMChannelError(w, "bind messaging sender", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) previewMessagingBinding(w http.ResponseWriter, r *http.Request) {
	fields, ok := h.readPersonalMessagingFields(w, r, "code")
	if !ok {
		return
	}
	var code string
	if json.Unmarshal(fields["code"], &code) != nil || strings.TrimSpace(code) == "" {
		writeValidationError(w, "code", "binding code is required")
		return
	}
	ws, m, _ := middleware.WorkspaceFrom(r.Context())
	preview, err := h.imChannels.PreviewBinding(r.Context(), ws.ID, m.UserID, code)
	if err != nil {
		h.writeIMChannelError(w, "preview messaging binding", err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, preview)
}

func (h *Handler) listMessagingBindings(w http.ResponseWriter, r *http.Request) {
	ws, m, _ := middleware.WorkspaceFrom(r.Context())
	rows, err := h.imChannels.ListBindings(r.Context(), ws.ID, m.UserID)
	if err != nil {
		h.writeIMChannelError(w, "list messaging bindings", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Bindings []db.ListIMSenderBindingsRow `json:"bindings"`
	}{rows})
}

func (h *Handler) removeMessagingBinding(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrIMBindingNotFound)
	if !ok {
		return
	}
	ws, m, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.imChannels.RemoveBinding(r.Context(), ws.ID, m.UserID, id); err != nil {
		h.writeIMChannelError(w, "remove messaging binding", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
