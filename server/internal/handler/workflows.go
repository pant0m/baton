package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

type workflowHandler struct {
	Type string     `json:"type"`
	ID   *uuid.UUID `json:"id"`
}

type workflowStepFields struct {
	RequiresReview bool            `json:"requires_review,omitempty"`
	StatusKey      string          `json:"status_key"`
	Handler        workflowHandler `json:"handler"`
	Instructions   string          `json:"instructions"`
	NextStatusKey  *string         `json:"next_status_key"`
	BackStatusKey  *string         `json:"back_status_key"`
}

type workflowStepResponse struct {
	workflowStepFields
	Position               int32   `json:"position"`
	EffectiveNextStatusKey *string `json:"effective_next_status_key"`
}

type workflowResponse struct {
	ID          uuid.UUID              `json:"id"`
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	IsDefault   bool                   `json:"is_default"`
	CreatedBy   *uuid.UUID             `json:"created_by"`
	CreatedAt   time.Time              `json:"created_at"`
	UpdatedAt   time.Time              `json:"updated_at"`
	Steps       []workflowStepResponse `json:"steps"`
}

func toWorkflowResponse(workflow service.Workflow) workflowResponse {
	out := workflowResponse{
		ID: workflow.ID, Name: workflow.Name, Description: workflow.Description, IsDefault: workflow.IsDefault,
		CreatedBy: workflow.CreatedBy, CreatedAt: workflow.CreatedAt, UpdatedAt: workflow.UpdatedAt,
		Steps: make([]workflowStepResponse, 0, len(workflow.Steps)),
	}
	for _, step := range workflow.Steps {
		out.Steps = append(out.Steps, workflowStepResponse{
			workflowStepFields: workflowStepFields{
				RequiresReview: step.RequiresReview,
				StatusKey:      step.StatusKey, Handler: workflowHandler(step.Handler), Instructions: step.Instructions,
				NextStatusKey: step.NextStatusKey, BackStatusKey: step.BackStatusKey,
			},
			Position: step.Position, EffectiveNextStatusKey: step.EffectiveNextStatusKey,
		})
	}
	return out
}

func (h *Handler) readWorkflowInput(w http.ResponseWriter, r *http.Request) (service.WorkflowInput, bool) {
	var input struct {
		Name        string            `json:"name"`
		Description string            `json:"description"`
		Remap       json.RawMessage   `json:"remap"`
		Steps       []json.RawMessage `json:"steps"`
	}
	// A request can carry 50 instructions of 8000 characters, including JSON escape sequences.
	if !h.readJSONLimit(w, r, &input, 5<<20, func() {
		writeValidationError(w, "name", "expected a JSON object with a name and steps")
	}) {
		return service.WorkflowInput{}, false
	}
	out := service.WorkflowInput{Name: input.Name, Description: input.Description, Steps: make([]service.Step, 0, len(input.Steps))}
	if r.Method == http.MethodPut {
		var ok bool
		out.Remap, ok = readWorkflowRemap(w, input.Remap)
		if !ok {
			return service.WorkflowInput{}, false
		}
	}
	for i, raw := range input.Steps {
		step, ok := readWorkflowStep(w, i, raw)
		if !ok {
			return service.WorkflowInput{}, false
		}
		out.Steps = append(out.Steps, step)
	}
	return out, true
}

func readWorkflowStep(w http.ResponseWriter, index int, raw json.RawMessage) (service.Step, bool) {
	var step struct {
		RequiresReview bool   `json:"requires_review"`
		StatusKey      string `json:"status_key"`
		Handler        *struct {
			Type string  `json:"type"`
			ID   *string `json:"id"`
		} `json:"handler"`
		Instructions  string  `json:"instructions"`
		NextStatusKey *string `json:"next_status_key"`
		BackStatusKey *string `json:"back_status_key"`
	}
	if err := json.Unmarshal(raw, &step); err != nil {
		field := fmt.Sprintf("steps[%d]", index)
		var fieldError *json.UnmarshalTypeError
		if errors.As(err, &fieldError) && fieldError.Field != "" {
			name := strings.ReplaceAll(fieldError.Field, ".", "_")
			if name == "handler" {
				name = "handler_type"
			}
			field += "." + name
		}
		writeValidationError(w, field, "invalid workflow step")
		return service.Step{}, false
	}
	handler := service.StepHandler{Type: "none"}
	if step.Handler != nil {
		handler.Type = step.Handler.Type
		if step.Handler.ID != nil {
			id, err := uuid.Parse(*step.Handler.ID)
			if err != nil {
				writeValidationError(w, fmt.Sprintf("steps[%d].handler_id", index), "handler ID must be a UUID or null")
				return service.Step{}, false
			}
			handler.ID = &id
		}
	}
	return service.Step{
		RequiresReview: step.RequiresReview,
		StatusKey:      step.StatusKey, Handler: handler, Instructions: step.Instructions,
		NextStatusKey: step.NextStatusKey, BackStatusKey: step.BackStatusKey,
	}, true
}

func readWorkflowRemap(w http.ResponseWriter, raw json.RawMessage) (map[string]string, bool) {
	if raw == nil {
		return nil, true
	}
	var entries map[string]*string
	if err := json.Unmarshal(raw, &entries); err != nil || entries == nil {
		writeValidationError(w, "remap", "remap must be an object with string values")
		return nil, false
	}
	remap := make(map[string]string, len(entries))
	for from, to := range entries {
		if to == nil {
			writeValidationError(w, "remap", "remap must be an object with string values")
			return nil, false
		}
		remap[from] = *to
	}
	return remap, true
}

type statusUsage struct {
	StatusKey  string `json:"status_key"`
	IssueCount int    `json:"issue_count"`
}

func toStatusUsage(rows []service.StepUsage) []statusUsage {
	statuses := make([]statusUsage, 0, len(rows))
	for _, status := range rows {
		statuses = append(statuses, statusUsage(status))
	}
	return statuses
}

func (h *Handler) listWorkflows(w http.ResponseWriter, r *http.Request) {
	workspace, _, _ := middleware.WorkspaceFrom(r.Context())
	rows, err := h.workflows.List(r.Context(), workspace.ID)
	if err != nil {
		h.writeWorkflowError(w, "list workflows", err)
		return
	}
	out := struct {
		Workflows []workflowResponse `json:"workflows"`
	}{Workflows: make([]workflowResponse, 0, len(rows))}
	for _, row := range rows {
		out.Workflows = append(out.Workflows, toWorkflowResponse(row))
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handler) getWorkflow(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrWorkflowNotFound)
	if !ok {
		return
	}
	workspace, _, _ := middleware.WorkspaceFrom(r.Context())
	workflow, err := h.workflows.Get(r.Context(), workspace.ID, id)
	if err != nil {
		h.writeWorkflowError(w, "get workflow", err)
		return
	}
	writeJSON(w, http.StatusOK, toWorkflowResponse(workflow))
}

func (h *Handler) createWorkflow(w http.ResponseWriter, r *http.Request) {
	in, ok := h.readWorkflowInput(w, r)
	if !ok {
		return
	}
	workspace, member, _ := middleware.WorkspaceFrom(r.Context())
	workflow, err := h.workflows.Create(r.Context(), workspace.ID, member.UserID, in)
	if err != nil {
		h.writeWorkflowError(w, "create workflow", err)
		return
	}
	writeJSON(w, http.StatusCreated, toWorkflowResponse(workflow))
}

func (h *Handler) updateWorkflow(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrWorkflowNotFound)
	if !ok {
		return
	}
	in, ok := h.readWorkflowInput(w, r)
	if !ok {
		return
	}
	workspace, _, _ := middleware.WorkspaceFrom(r.Context())
	result, err := h.workflows.UpdateWithRemap(r.Context(), workspace.ID, id, in)
	if err != nil {
		h.writeWorkflowError(w, "update workflow", err)
		return
	}
	writeJSON(w, http.StatusOK, toWorkflowResponse(result.Workflow))
}

func (h *Handler) setDefaultWorkflow(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrWorkflowNotFound)
	if !ok {
		return
	}
	workspace, _, _ := middleware.WorkspaceFrom(r.Context())
	workflow, err := h.workflows.SetDefault(r.Context(), workspace.ID, id)
	if err != nil {
		h.writeWorkflowError(w, "set default workflow", err)
		return
	}
	writeJSON(w, http.StatusOK, toWorkflowResponse(workflow))
}

func (h *Handler) deleteWorkflow(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrWorkflowNotFound)
	if !ok {
		return
	}
	workspace, _, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.workflows.Delete(r.Context(), workspace.ID, id); err != nil {
		h.writeWorkflowError(w, "delete workflow", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) writeWorkflowError(w http.ResponseWriter, action string, err error) {
	var inUse service.ErrStepsInUse
	if errors.As(err, &inUse) {
		detail := struct {
			Code     string        `json:"code"`
			Message  string        `json:"message"`
			Statuses []statusUsage `json:"statuses"`
		}{"steps_in_use", inUse.Error(), toStatusUsage(inUse.Statuses)}
		writeJSON(w, http.StatusConflict, map[string]any{"error": detail})
		return
	}
	h.writeServiceError(w, action, err,
		serviceError{service.ErrWorkflowNotFound, http.StatusNotFound, "not_found", service.ErrWorkflowNotFound.Error()},
		serviceError{service.ErrDefaultWorkflow, http.StatusConflict, "default_workflow", service.ErrDefaultWorkflow.Error()},
		serviceError{service.ErrWorkflowInUse, http.StatusConflict, "workflow_in_use", service.ErrWorkflowInUse.Error()},
	)
}
