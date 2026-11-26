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

type pinResponse struct {
	ID         uuid.UUID `json:"id"`
	ItemType   string    `json:"item_type"`
	ItemID     uuid.UUID `json:"item_id"`
	Title      string    `json:"title"`
	Identifier *string   `json:"identifier"`
	// Icon is empty for a project without an icon and null for an issue.
	Icon *string `json:"icon"`
	// Position is a sort key. Positions may have gaps and are compacted by reorder.
	Position  int32     `json:"position"`
	CreatedAt time.Time `json:"created_at"`
}

func toPinResponse(pin service.Pin, prefix string) pinResponse {
	out := pinResponse{
		ID: pin.ID, ItemType: pin.ItemType, ItemID: pin.ItemID,
		Title: pin.Title, Position: pin.Position, CreatedAt: pin.CreatedAt,
	}
	if pin.ItemType == "issue" {
		out.Identifier = new(service.FormatIssueIdentifier(prefix, pin.IssueNumber))
	} else {
		out.Icon = &pin.Icon
	}
	return out
}

func writePinList(w http.ResponseWriter, pins []service.Pin, prefix string) {
	out := struct {
		Pins []pinResponse `json:"pins"`
	}{Pins: make([]pinResponse, 0, len(pins))}
	for _, pin := range pins {
		out.Pins = append(out.Pins, toPinResponse(pin, prefix))
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handler) listPins(w http.ResponseWriter, r *http.Request) {
	workspace, member, _ := middleware.WorkspaceFrom(r.Context())
	pins, err := h.pins.List(r.Context(), workspace.ID, member.UserID)
	if err != nil {
		h.writePinError(w, "list pins", err)
		return
	}
	writePinList(w, pins, workspace.IssuePrefix)
}

func (h *Handler) createPin(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ItemType string `json:"item_type"`
		ItemID   string `json:"item_id"`
	}
	if !h.decodeJSONLimit(w, r, &input, 64<<10, func(err error) {
		var malformed *json.UnmarshalTypeError
		if errors.As(err, &malformed) && malformed.Field != "" {
			writeValidationError(w, malformed.Field, "invalid JSON type for "+malformed.Field)
			return
		}
		writeValidationError(w, "item_type", "expected a JSON object with item_type and item_id")
	}) {
		return
	}
	id, ok := parsePinTarget(w, input.ItemType, input.ItemID)
	if !ok {
		return
	}
	workspace, member, _ := middleware.WorkspaceFrom(r.Context())
	pin, err := h.pins.Create(r.Context(), workspace.ID, member.UserID, input.ItemType, id)
	if err != nil {
		h.writePinError(w, "create pin", err)
		return
	}
	writeJSON(w, http.StatusCreated, toPinResponse(pin, workspace.IssuePrefix))
}

func (h *Handler) deletePin(w http.ResponseWriter, r *http.Request) {
	kind := chi.URLParam(r, "item_type")
	id, ok := parsePinTarget(w, kind, chi.URLParam(r, "item_id"))
	if !ok {
		return
	}
	workspace, member, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.pins.Delete(r.Context(), workspace.ID, member.UserID, kind, id); err != nil {
		h.writePinError(w, "delete pin", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) reorderPins(w http.ResponseWriter, r *http.Request) {
	var input struct {
		IDs []uuid.UUID `json:"ids"`
	}
	invalid := func() { writeValidationError(w, "ids", "ids must be an array of pin UUIDs") }
	if !h.readJSON(w, r, &input, invalid) {
		return
	}
	if input.IDs == nil {
		invalid()
		return
	}
	workspace, member, _ := middleware.WorkspaceFrom(r.Context())
	pins, err := h.pins.Reorder(r.Context(), workspace.ID, member.UserID, input.IDs)
	if err != nil {
		h.writePinError(w, "reorder pins", err)
		return
	}
	writePinList(w, pins, workspace.IssuePrefix)
}

func parsePinTarget(w http.ResponseWriter, kind, item string) (uuid.UUID, bool) {
	if kind != "issue" && kind != "project" {
		writeValidationError(w, "item_type", "item_type must be issue or project")
		return uuid.Nil, false
	}
	id, err := uuid.Parse(item)
	if err != nil {
		writeValidationError(w, "item_id", "item_id must be a UUID")
		return uuid.Nil, false
	}
	return id, true
}

func (h *Handler) writePinError(w http.ResponseWriter, action string, err error) {
	var validation service.ErrValidation
	switch {
	case errors.As(err, &validation):
		writeValidationError(w, validation.Field, validation.Message)
	case errors.Is(err, service.ErrNotMember):
		writeError(w, http.StatusForbidden, "forbidden", "forbidden")
	case errors.Is(err, service.ErrPinNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, service.ErrAlreadyPinned):
		writeError(w, http.StatusConflict, "already_pinned", err.Error())
	case errors.Is(err, service.ErrPinLimit):
		writeError(w, http.StatusConflict, "pin_limit", err.Error())
	default:
		h.internalError(w, action, err)
	}
}
