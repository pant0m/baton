package handler

import (
	"encoding/json"
	"errors"
	"net/http"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

func (h *Handler) listIssueTypes(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	rows, err := h.issues.ListTypes(r.Context(), ws.ID)
	if err != nil {
		h.internalError(w, "list issue types", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		IssueTypes []service.IssueType `json:"issue_types"`
	}{rows})
}

type issueTypeRequest struct {
	Key                *string                   `json:"key"`
	Name               *string                   `json:"name"`
	Color              *string                   `json:"color"`
	Icon               *string                   `json:"icon"`
	Description        *string                   `json:"description"`
	DefaultAssignee    json.RawMessage           `json:"default_assignee"`
	WorkflowID         json.RawMessage           `json:"workflow_id"`
	AcceptanceTemplate *string                   `json:"acceptance_template"`
	Fields             *[]service.IssueTypeField `json:"fields"`
	Position           *int32                    `json:"position"`
	Remap              json.RawMessage           `json:"remap"`
}

func (h *Handler) readIssueTypeInput(w http.ResponseWriter, r *http.Request) (service.IssueTypeInput, bool) {
	var req *issueTypeRequest
	if !h.readCollaborationJSON(w, r, &req, 2<<20) {
		return service.IssueTypeInput{}, false
	}
	if req == nil {
		writeValidationError(w, "", "expected an issue type object")
		return service.IssueTypeInput{}, false
	}
	if r.Method == http.MethodPost && req.Position != nil {
		writeValidationError(w, "position", "position can only be changed on an existing issue type")
		return service.IssueTypeInput{}, false
	}
	in := service.IssueTypeInput{
		Key: req.Key, Name: req.Name, Color: req.Color, Icon: req.Icon, Description: req.Description,
		AcceptanceTemplate: req.AcceptanceTemplate, Fields: req.Fields, Position: req.Position,
	}
	if req.DefaultAssignee != nil {
		in.SetDefaultAssignee = true
		if err := json.Unmarshal(req.DefaultAssignee, &in.DefaultAssignee); err != nil {
			writeValidationError(w, "default_assignee", "expected an assignee type and ID, or null")
			return service.IssueTypeInput{}, false
		}
	}
	if req.WorkflowID != nil {
		id, ok := readIssueUUID(w, "workflow_id", req.WorkflowID)
		if !ok {
			return service.IssueTypeInput{}, false
		}
		in.WorkflowID = id
	}
	if r.Method == http.MethodPost && req.Remap != nil {
		writeValidationError(w, "remap", "remap requires an existing issue type")
		return service.IssueTypeInput{}, false
	}
	var ok bool
	in.Remap, ok = readWorkflowRemap(w, req.Remap)
	return in, ok
}

func (h *Handler) createIssueType(w http.ResponseWriter, r *http.Request) {
	in, ok := h.readIssueTypeInput(w, r)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	out, err := h.issues.CreateType(r.Context(), ws.ID, in)
	if err != nil {
		h.writeServiceError(w, "create issue type", err, notFoundError(service.ErrIssueTypeNotFound))
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func (h *Handler) updateIssueType(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	in, ok := h.readIssueTypeInput(w, r)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	out, err := h.issues.UpdateType(r.Context(), ws.ID, id, in)
	if err != nil {
		h.writeIssueTypeError(w, "update issue type", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handler) deleteIssueType(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	var remap map[string]string
	if r.ContentLength != 0 {
		var req struct {
			Remap json.RawMessage `json:"remap"`
		}
		if !h.readCollaborationJSON(w, r, &req, 2<<20) {
			return
		}
		remap, ok = readWorkflowRemap(w, req.Remap)
		if !ok {
			return
		}
	}
	if err := h.issues.DeleteType(r.Context(), ws.ID, id, remap); err != nil {
		h.writeIssueTypeError(w, "delete issue type", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) writeIssueTypeError(w http.ResponseWriter, action string, err error) {
	var inUse service.ErrStepsInUse
	if errors.As(err, &inUse) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": map[string]any{
			"code": "workflow_steps_in_use", "message": inUse.Error(), "statuses": toStatusUsage(inUse.Statuses),
		}})
		return
	}
	h.writeServiceError(w, action, err,
		notFoundError(service.ErrIssueTypeNotFound),
		conflictError(service.ErrReviewRequired, "review_required"),
	)
}
