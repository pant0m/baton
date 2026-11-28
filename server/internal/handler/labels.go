package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
)

type labelResponse struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Color       string    `json:"color"`
	Description string    `json:"description"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type labelSummaryResponse struct {
	ID    uuid.UUID `json:"id"`
	Name  string    `json:"name"`
	Color string    `json:"color"`
}

func toLabelResponse(row db.Label) labelResponse {
	return labelResponse{
		ID: row.ID, Name: row.Name, Color: row.Color, Description: row.Description,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
}

func toLabelSummaryResponses(rows []service.LabelSummary) []labelSummaryResponse {
	out := make([]labelSummaryResponse, 0, len(rows))
	for _, row := range rows {
		out = append(out, labelSummaryResponse(row))
	}
	return out
}

func (h *Handler) listLabels(w http.ResponseWriter, r *http.Request) {
	workspace, _, _ := middleware.WorkspaceFrom(r.Context())
	rows, truncated, err := h.labels.List(r.Context(), workspace.ID)
	if err != nil {
		h.internalError(w, "list labels", err)
		return
	}
	if truncated {
		w.Header().Set("X-Baton-Truncated", "true")
	}
	out := make([]labelResponse, 0, len(rows))
	for _, row := range rows {
		out = append(out, toLabelResponse(row))
	}
	writeJSON(w, http.StatusOK, struct {
		Labels []labelResponse `json:"labels"`
	}{Labels: out})
}

// readLabelFields accepts only name, color and description, each as a JSON string.
func (h *Handler) readLabelFields(w http.ResponseWriter, r *http.Request) (map[string]*string, bool) {
	var fields map[string]json.RawMessage
	if !h.readJSON(w, r, &fields, func() {
		writeValidationError(w, "", "expected a JSON object with label fields")
	}) {
		return nil, false
	}
	if fields == nil {
		writeValidationError(w, "", "expected a JSON object with label fields")
		return nil, false
	}
	out := make(map[string]*string, len(fields))
	for field, raw := range fields {
		switch field {
		case "name", "color", "description":
			value, ok := readIssueValue[string](w, field, raw)
			if !ok {
				return nil, false
			}
			out[field] = value
		default:
			writeValidationError(w, field, "unknown label field")
			return nil, false
		}
	}
	return out, true
}

func (h *Handler) createLabel(w http.ResponseWriter, r *http.Request) {
	fields, ok := h.readLabelFields(w, r)
	if !ok {
		return
	}
	var in service.CreateLabelInput
	for field, target := range map[string]*string{"name": &in.Name, "color": &in.Color, "description": &in.Description} {
		if value := fields[field]; value != nil {
			*target = *value
		}
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "create label", err)
		return
	}
	workspace, _, _ := middleware.WorkspaceFrom(r.Context())
	label, err := h.labels.Create(r.Context(), workspace.ID, actor, in)
	if err != nil {
		h.writeLabelError(w, "create label", err)
		return
	}
	writeJSON(w, http.StatusCreated, toLabelResponse(label))
}

func (h *Handler) updateLabel(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	fields, ok := h.readLabelFields(w, r)
	if !ok {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "update label", err)
		return
	}
	workspace, _, _ := middleware.WorkspaceFrom(r.Context())
	label, err := h.labels.Update(r.Context(), workspace.ID, actor, id, service.UpdateLabelInput{
		Name: fields["name"], Color: fields["color"], Description: fields["description"],
	})
	if err != nil {
		h.writeLabelError(w, "update label", err)
		return
	}
	writeJSON(w, http.StatusOK, toLabelResponse(label))
}

func (h *Handler) deleteLabel(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "delete label", err)
		return
	}
	workspace, _, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.labels.Delete(r.Context(), workspace.ID, actor, id); err != nil {
		h.writeLabelError(w, "delete label", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) writeLabelError(w http.ResponseWriter, action string, err error) {
	var validation service.ErrValidation
	switch {
	case errors.As(err, &validation):
		writeValidationError(w, validation.Field, validation.Message)
	case errors.Is(err, service.ErrLabelNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, service.ErrLabelNameTaken):
		writeError(w, http.StatusConflict, "label_name_taken", err.Error())
	default:
		h.internalError(w, action, err)
	}
}

func readLabelIDs(w http.ResponseWriter, field string, raw json.RawMessage) ([]uuid.UUID, bool) {
	var values []*string
	if err := json.Unmarshal(raw, &values); err != nil || values == nil {
		writeValidationError(w, field, "expected an array of label IDs")
		return nil, false
	}
	ids := make([]uuid.UUID, 0, len(values))
	for i, value := range values {
		if value == nil {
			writeValidationError(w, field, "label ID "+strconv.Itoa(i)+" must be a UUID")
			return nil, false
		}
		id, err := uuid.Parse(*value)
		if err != nil || id == uuid.Nil || len(*value) != 36 {
			writeValidationError(w, field, "label ID "+strconv.Itoa(i)+" must be a UUID")
			return nil, false
		}
		ids = append(ids, id)
	}
	return ids, true
}
