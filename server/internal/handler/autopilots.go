package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
	"baton/server/pkg/db/pgconv"
)

func (h *Handler) autopilotActorRoutes(actor chi.Router) {
	read := actor.With(requireUserOrChiefOfStaff)
	read.Get("/api/autopilots/cron-preview", h.previewAutopilotCron)
	read.Get("/api/autopilots", h.listAutopilots)
	read.Get("/api/autopilots/{id}", h.getAutopilot)
	read.Get("/api/autopilots/{id}/runs", h.listAutopilotRuns)

	admin := actor.With(requireAdminOrChiefOfStaffAdmin)
	admin.Post("/api/autopilots", h.createAutopilot)
	admin.Patch("/api/autopilots/{id}", h.updateAutopilot)
	admin.Post("/api/autopilots/{id}/trigger", h.triggerAutopilot)
}

func (h *Handler) autopilotRoutes(_, writes chi.Router) {
	writes.Delete("/api/autopilots/{id}", h.deleteAutopilot)
}

func (h *Handler) writeAutopilotError(w http.ResponseWriter, action string, err error) {
	h.writeServiceError(w, action, err,
		notFoundError(service.ErrAutopilotNotFound),
		conflictError(service.ErrProjectArchived, "project_archived"),
		serviceError{service.ErrAutopilotWebhookInvalid, http.StatusUnauthorized, "unauthorized", service.ErrAutopilotWebhookInvalid.Error()},
	)
}

func (h *Handler) previewAutopilotCron(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	expr := q.Get("expr")
	tz := q.Get("tz")
	res := service.PreviewCron(expr, tz, h.deps.Now(), 5)
	writeJSON(w, http.StatusOK, res)
}

func (h *Handler) listAutopilots(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	items, err := h.autopilots.List(r.Context(), ws.ID)
	if err != nil {
		h.writeAutopilotError(w, "list autopilots", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Autopilots []service.AutopilotView `json:"autopilots"`
	}{Autopilots: items})
}

func (h *Handler) getAutopilot(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrAutopilotNotFound)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	ap, err := h.autopilots.Get(r.Context(), ws.ID, id)
	if err != nil {
		h.writeAutopilotError(w, "get autopilot", err)
		return
	}
	writeJSON(w, http.StatusOK, ap)
}

func (h *Handler) createAutopilot(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name                     string                       `json:"name"`
		Description              string                       `json:"description"`
		ExecutionMode            string                       `json:"execution_mode"`
		TriggerKind              string                       `json:"trigger_kind"`
		Enabled                  *bool                        `json:"enabled"`
		CronExpression           string                       `json:"cron_expression"`
		Timezone                 string                       `json:"timezone"`
		PayloadFilterPath        string                       `json:"payload_filter_path"`
		PayloadFilterValue       string                       `json:"payload_filter_value"`
		Conditions               *service.AutopilotConditions `json:"conditions"`
		ProjectID                *uuid.UUID                   `json:"project_id"`
		AssigneeType             string                       `json:"assignee_type"`
		AssigneeID               *uuid.UUID                   `json:"assignee_id"`
		IssueTitleTemplate       string                       `json:"issue_title_template"`
		IssueDescriptionTemplate string                       `json:"issue_description_template"`
	}
	if !h.readCollaborationJSON(w, r, &in, 128<<10) {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	userID, ok := originatorUserID(r.Context(), member)
	if !ok {
		writeError(w, http.StatusForbidden, "forbidden", "forbidden")
		return
	}
	created, err := h.autopilots.Create(r.Context(), ws.ID, userID, service.CreateAutopilotInput{
		Name:                     in.Name,
		Description:              in.Description,
		ExecutionMode:            in.ExecutionMode,
		TriggerKind:              in.TriggerKind,
		Enabled:                  in.Enabled,
		CronExpression:           in.CronExpression,
		Timezone:                 in.Timezone,
		PayloadFilterPath:        in.PayloadFilterPath,
		PayloadFilterValue:       in.PayloadFilterValue,
		Conditions:               in.Conditions,
		ProjectID:                in.ProjectID,
		AssigneeType:             in.AssigneeType,
		AssigneeID:               in.AssigneeID,
		IssueTitleTemplate:       in.IssueTitleTemplate,
		IssueDescriptionTemplate: in.IssueDescriptionTemplate,
	})
	if err != nil {
		h.writeAutopilotError(w, "create autopilot", err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (h *Handler) updateAutopilot(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrAutopilotNotFound)
	if !ok {
		return
	}
	var payload struct {
		Name                     *string                      `json:"name"`
		Description              *string                      `json:"description"`
		ExecutionMode            *string                      `json:"execution_mode"`
		TriggerKind              *string                      `json:"trigger_kind"`
		Enabled                  *bool                        `json:"enabled"`
		CronExpression           *string                      `json:"cron_expression"`
		Timezone                 *string                      `json:"timezone"`
		PayloadFilterPath        *string                      `json:"payload_filter_path"`
		PayloadFilterValue       *string                      `json:"payload_filter_value"`
		Conditions               *service.AutopilotConditions `json:"conditions"`
		ProjectID                json.RawMessage              `json:"project_id"`
		AssigneeType             *string                      `json:"assignee_type"`
		AssigneeID               json.RawMessage              `json:"assignee_id"`
		IssueTitleTemplate       *string                      `json:"issue_title_template"`
		IssueDescriptionTemplate *string                      `json:"issue_description_template"`
	}
	if !h.readCollaborationJSON(w, r, &payload, 128<<10) {
		return
	}
	in := service.UpdateAutopilotInput{
		Name:                     payload.Name,
		Description:              payload.Description,
		ExecutionMode:            payload.ExecutionMode,
		TriggerKind:              payload.TriggerKind,
		Enabled:                  payload.Enabled,
		CronExpression:           payload.CronExpression,
		Timezone:                 payload.Timezone,
		PayloadFilterPath:        payload.PayloadFilterPath,
		PayloadFilterValue:       payload.PayloadFilterValue,
		Conditions:               payload.Conditions,
		AssigneeType:             payload.AssigneeType,
		IssueTitleTemplate:       payload.IssueTitleTemplate,
		IssueDescriptionTemplate: payload.IssueDescriptionTemplate,
	}
	if payload.ProjectID != nil {
		if string(payload.ProjectID) == "null" {
			empty := pgtype.UUID{}
			in.ProjectID = &empty
		} else {
			var pid uuid.UUID
			if err := json.Unmarshal(payload.ProjectID, &pid); err != nil || pid == uuid.Nil {
				writeValidationError(w, "project_id", "project_id must be a UUID or null")
				return
			}
			v := pgconv.UUID(pid)
			in.ProjectID = &v
		}
	}
	if payload.AssigneeID != nil {
		if string(payload.AssigneeID) == "null" {
			empty := pgtype.UUID{}
			in.AssigneeID = &empty
		} else {
			var aid uuid.UUID
			if err := json.Unmarshal(payload.AssigneeID, &aid); err != nil || aid == uuid.Nil {
				writeValidationError(w, "assignee_id", "assignee_id must be a UUID or null")
				return
			}
			v := pgconv.UUID(aid)
			in.AssigneeID = &v
		}
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	updated, err := h.autopilots.Update(r.Context(), ws.ID, id, in)
	if err != nil {
		h.writeAutopilotError(w, "update autopilot", err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *Handler) deleteAutopilot(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrAutopilotNotFound)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.autopilots.Delete(r.Context(), ws.ID, id); err != nil {
		h.writeAutopilotError(w, "delete autopilot", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) triggerAutopilot(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrAutopilotNotFound)
	if !ok {
		return
	}
	var payload map[string]any
	if r.ContentLength != 0 {
		if !h.readCollaborationJSON(w, r, &payload, 256<<10) {
			return
		}
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	run, err := h.autopilots.TriggerManual(r.Context(), ws.ID, id, payload)
	if err != nil {
		h.writeAutopilotError(w, "trigger autopilot", err)
		return
	}
	writeJSON(w, http.StatusCreated, run)
}

func (h *Handler) listAutopilotRuns(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrAutopilotNotFound)
	if !ok {
		return
	}
	values, ok := readCollaborationQuery(w, r, "limit")
	if !ok {
		return
	}
	var limit int32 = 50
	if raw := values.Get("limit"); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 32)
		if err != nil || parsed < 1 || parsed > 200 {
			writeValidationError(w, "limit", "limit must be 1 to 200")
			return
		}
		limit = int32(parsed)
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	runs, err := h.autopilots.ListRuns(r.Context(), ws.ID, id, limit)
	if err != nil {
		h.writeAutopilotError(w, "list autopilot runs", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Runs []service.AutopilotRunView `json:"runs"`
	}{Runs: runs})
}

func (h *Handler) handleAutopilotWebhook(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	const maxBody = 256 << 10
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "webhook payload exceeds 256 KiB limit")
			return
		}
		writeValidationError(w, "body", "failed to read request body")
		return
	}
	var payload map[string]any
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 {
		dec := json.NewDecoder(bytes.NewReader(trimmed))
		dec.UseNumber()
		if err := dec.Decode(&payload); err != nil {
			writeValidationError(w, "body", "expected a JSON object payload")
			return
		}
	}
	run, err := h.autopilots.TriggerWebhook(r.Context(), token, payload)
	if err != nil {
		h.writeAutopilotError(w, "trigger autopilot webhook", err)
		return
	}
	status := http.StatusCreated
	if run.Status == "skipped" {
		status = http.StatusOK
	}
	writeJSON(w, status, struct {
		Status          string                   `json:"status"`
		IssueID         *uuid.UUID               `json:"issue_id,omitempty"`
		IssueIdentifier string                   `json:"issue_identifier,omitempty"`
		ChatID          *uuid.UUID               `json:"chat_id,omitempty"`
		RunID           *uuid.UUID               `json:"run_id,omitempty"`
		Run             service.AutopilotRunView `json:"run"`
	}{
		Status:          run.Status,
		IssueID:         run.IssueID,
		IssueIdentifier: run.IssueIdentifier,
		ChatID:          run.ChatID,
		RunID:           run.RunID,
		Run:             run,
	})
}
