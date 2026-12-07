package handler

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
	"baton/server/pkg/db/pgconv"
)

func (h *Handler) quickActionRoutes(scoped chi.Router) {
	scoped.Get("/api/quick-actions", h.listQuickActions)
	scoped.Post("/api/quick-actions", h.createQuickAction)
	scoped.Patch("/api/quick-actions/{id}", h.updateQuickAction)
	scoped.Delete("/api/quick-actions/{id}", h.deleteQuickAction)
	scoped.Post("/api/issues/{issue}/quick-actions/{qaId}/run", h.runQuickAction)
}

func (h *Handler) writeQuickActionError(w http.ResponseWriter, action string, err error) {
	h.writeServiceError(w, action, err,
		notFoundError(service.ErrQuickActionNotFound),
		notFoundError(service.ErrIssueNotFound),
		forbiddenError(service.ErrQuickActionForbidden),
		conflictError(service.ErrStatusNotInWorkflow, "status_not_in_workflow"),
		conflictError(service.ErrReviewRequired, "review_required"),
	)
}

func (h *Handler) listQuickActions(w http.ResponseWriter, r *http.Request) {
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	viewerID, _ := originatorUserID(r.Context(), member)
	items, err := h.quickActions.List(r.Context(), ws.ID, viewerID)
	if err != nil {
		h.writeQuickActionError(w, "list quick actions", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		QuickActions []service.QuickActionView `json:"quick_actions"`
	}{QuickActions: items})
}

func (h *Handler) createQuickAction(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name            string     `json:"name"`
		Description     string     `json:"description"`
		Prompt          string     `json:"prompt"`
		TargetAgentID   *uuid.UUID `json:"target_agent_id"`
		TargetSquadID   *uuid.UUID `json:"target_squad_id"`
		TargetStatusKey string     `json:"target_status_key"`
		Visibility      string     `json:"visibility"`
	}
	if !h.readCollaborationJSON(w, r, &in, 64<<10) {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	originator, ok := requireOriginatorUserID(w, r, member, "manage quick actions")
	if !ok {
		return
	}
	_, role := actorUserAndRole(r.Context(), member)
	created, err := h.quickActions.Create(r.Context(), ws.ID, originator, role, service.CreateQuickActionInput{
		Name:            in.Name,
		Description:     in.Description,
		Prompt:          in.Prompt,
		TargetAgentID:   in.TargetAgentID,
		TargetSquadID:   in.TargetSquadID,
		TargetStatusKey: in.TargetStatusKey,
		Visibility:      in.Visibility,
	})
	if err != nil {
		h.writeQuickActionError(w, "create quick action", err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (h *Handler) updateQuickAction(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrQuickActionNotFound)
	if !ok {
		return
	}
	var payload struct {
		Name            *string         `json:"name"`
		Description     *string         `json:"description"`
		Prompt          *string         `json:"prompt"`
		TargetAgentID   json.RawMessage `json:"target_agent_id"`
		TargetSquadID   json.RawMessage `json:"target_squad_id"`
		TargetStatusKey *string         `json:"target_status_key"`
		Visibility      *string         `json:"visibility"`
	}
	if !h.readCollaborationJSON(w, r, &payload, 64<<10) {
		return
	}
	in := service.UpdateQuickActionInput{
		Name:            payload.Name,
		Description:     payload.Description,
		Prompt:          payload.Prompt,
		TargetStatusKey: payload.TargetStatusKey,
		Visibility:      payload.Visibility,
	}
	if payload.TargetAgentID != nil {
		if string(payload.TargetAgentID) == "null" {
			empty := pgtype.UUID{}
			in.TargetAgentID = &empty
		} else {
			var aid uuid.UUID
			if err := json.Unmarshal(payload.TargetAgentID, &aid); err != nil || aid == uuid.Nil {
				writeValidationError(w, "target_agent_id", "target_agent_id must be a UUID or null")
				return
			}
			v := pgconv.UUID(aid)
			in.TargetAgentID = &v
		}
	}
	if payload.TargetSquadID != nil {
		if string(payload.TargetSquadID) == "null" {
			empty := pgtype.UUID{}
			in.TargetSquadID = &empty
		} else {
			var sid uuid.UUID
			if err := json.Unmarshal(payload.TargetSquadID, &sid); err != nil || sid == uuid.Nil {
				writeValidationError(w, "target_squad_id", "target_squad_id must be a UUID or null")
				return
			}
			v := pgconv.UUID(sid)
			in.TargetSquadID = &v
		}
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	originator, ok := requireOriginatorUserID(w, r, member, "manage quick actions")
	if !ok {
		return
	}
	_, role := actorUserAndRole(r.Context(), member)
	updated, err := h.quickActions.Update(r.Context(), ws.ID, id, originator, role, in)
	if err != nil {
		h.writeQuickActionError(w, "update quick action", err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *Handler) deleteQuickAction(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrQuickActionNotFound)
	if !ok {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	originator, ok := requireOriginatorUserID(w, r, member, "manage quick actions")
	if !ok {
		return
	}
	_, role := actorUserAndRole(r.Context(), member)
	if err := h.quickActions.Delete(r.Context(), ws.ID, id, originator, role); err != nil {
		h.writeQuickActionError(w, "delete quick action", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) runQuickAction(w http.ResponseWriter, r *http.Request) {
	qaID, ok := readResourceIDWith(w, r, "qaId", service.ErrQuickActionNotFound)
	if !ok {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "run quick action", err)
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	viewerID, _ := originatorUserID(r.Context(), member)
	res, err := h.quickActions.Run(r.Context(), ws.ID, chi.URLParam(r, "issue"), qaID, viewerID, actor)
	if err != nil {
		switch {
		case writeCollaborationError(w, err):
		case errors.Is(err, service.ErrQuickActionNotFound), errors.Is(err, service.ErrQuickActionForbidden):
			h.writeQuickActionError(w, "run quick action", err)
		default:
			// The comment and the status change fail the way they do on their own routes.
			h.writeIssueError(w, "run quick action", err)
		}
		return
	}
	runs := make([]runSummaryResponse, 0, len(res.TriggeredRuns))
	for _, run := range res.TriggeredRuns {
		runs = append(runs, toRunSummaryResponse(run))
	}
	inputs := toRunInputResponses(res.RunInputs)
	writeJSON(w, http.StatusOK, struct {
		CommentID      uuid.UUID            `json:"comment_id"`
		MovedStatusKey string               `json:"moved_status_key"`
		RunQueued      bool                 `json:"run_queued"`
		TriggeredRuns  []runSummaryResponse `json:"triggered_runs"`
		RunInputs      []runInputResponse   `json:"run_inputs"`
	}{
		CommentID:      res.CommentID,
		MovedStatusKey: res.MovedStatusKey,
		RunQueued:      len(runs) > 0,
		TriggeredRuns:  runs,
		RunInputs:      inputs,
	})
}
