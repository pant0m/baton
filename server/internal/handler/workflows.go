package handler

import (
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

type workflowHandler struct {
	Type string     `json:"type"`
	ID   *uuid.UUID `json:"id"`
}

type workflowStepFields struct {
	StatusKey     string          `json:"status_key"`
	Handler       workflowHandler `json:"handler"`
	Instructions  string          `json:"instructions"`
	NextStatusKey *string         `json:"next_status_key"`
	BackStatusKey *string         `json:"back_status_key"`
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
				StatusKey: step.StatusKey, Handler: workflowHandler(step.Handler), Instructions: step.Instructions,
				NextStatusKey: step.NextStatusKey, BackStatusKey: step.BackStatusKey,
			},
			Position: step.Position, EffectiveNextStatusKey: step.EffectiveNextStatusKey,
		})
	}
	return out
}

func readWorkflowInput(w http.ResponseWriter, r *http.Request) (service.WorkflowInput, bool) {
	var input struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Steps       []struct {
			StatusKey     string           `json:"status_key"`
			Handler       *workflowHandler `json:"handler"`
			Instructions  string           `json:"instructions"`
			NextStatusKey *string          `json:"next_status_key"`
			BackStatusKey *string          `json:"back_status_key"`
		} `json:"steps"`
	}
	// A request can carry 50 instructions of 8000 characters, including JSON escape sequences.
	if !readJSONLimit(w, r, &input, 5<<20, func() {
		writeValidationError(w, "name", "expected a JSON object with a name and steps")
	}) {
		return service.WorkflowInput{}, false
	}
	out := service.WorkflowInput{Name: input.Name, Description: input.Description, Steps: make([]service.Step, 0, len(input.Steps))}
	for _, step := range input.Steps {
		handler := service.StepHandler{Type: "none"}
		if step.Handler != nil {
			handler = service.StepHandler(*step.Handler)
		}
		out.Steps = append(out.Steps, service.Step{
			StatusKey: step.StatusKey, Handler: handler, Instructions: step.Instructions,
			NextStatusKey: step.NextStatusKey, BackStatusKey: step.BackStatusKey,
		})
	}
	return out, true
}

func workflowID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", service.ErrWorkflowNotFound.Error())
		return uuid.Nil, false
	}
	return id, true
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
	id, ok := workflowID(w, r)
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
	in, ok := readWorkflowInput(w, r)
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
	id, ok := workflowID(w, r)
	if !ok {
		return
	}
	in, ok := readWorkflowInput(w, r)
	if !ok {
		return
	}
	workspace, _, _ := middleware.WorkspaceFrom(r.Context())
	workflow, err := h.workflows.Update(r.Context(), workspace.ID, id, in)
	if err != nil {
		h.writeWorkflowError(w, "update workflow", err)
		return
	}
	writeJSON(w, http.StatusOK, toWorkflowResponse(workflow))
}

func (h *Handler) deleteWorkflow(w http.ResponseWriter, r *http.Request) {
	id, ok := workflowID(w, r)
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
	var validation service.ErrValidation
	var inUse service.ErrStepsInUse
	switch {
	case errors.As(err, &validation):
		writeValidationError(w, validation.Field, validation.Message)
	case errors.As(err, &inUse):
		type statusUsage struct {
			StatusKey  string `json:"status_key"`
			IssueCount int    `json:"issue_count"`
		}
		statuses := make([]statusUsage, 0, len(inUse.Statuses))
		for _, status := range inUse.Statuses {
			statuses = append(statuses, statusUsage(status))
		}
		detail := struct {
			Code     string        `json:"code"`
			Message  string        `json:"message"`
			Statuses []statusUsage `json:"statuses"`
		}{"steps_in_use", inUse.Error(), statuses}
		writeJSON(w, http.StatusConflict, map[string]any{"error": detail})
	case errors.Is(err, service.ErrWorkflowNotFound):
		writeError(w, http.StatusNotFound, "not_found", service.ErrWorkflowNotFound.Error())
	case errors.Is(err, service.ErrDefaultWorkflow):
		writeError(w, http.StatusConflict, "default_workflow", service.ErrDefaultWorkflow.Error())
	case errors.Is(err, service.ErrWorkflowInUse):
		writeError(w, http.StatusConflict, "workflow_in_use", service.ErrWorkflowInUse.Error())
	case errors.Is(err, service.ErrNotSupportedYet):
		writeError(w, http.StatusBadRequest, "not_supported_yet", service.ErrNotSupportedYet.Error())
	default:
		h.internalError(w, action, err)
	}
}
