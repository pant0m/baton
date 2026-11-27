package handler

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

type runResponse struct {
	ID              uuid.UUID  `json:"id"`
	WorkspaceID     uuid.UUID  `json:"workspace_id"`
	IssueID         uuid.UUID  `json:"issue_id"`
	AgentID         uuid.UUID  `json:"agent_id"`
	RuntimeID       *uuid.UUID `json:"runtime_id"`
	TriggerKind     string     `json:"trigger_kind"`
	TriggeredByType string     `json:"triggered_by_type"`
	TriggeredByID   uuid.UUID  `json:"triggered_by_id"`
	Status          string     `json:"status"`
	Attempt         int32      `json:"attempt"`
	RetryOfRunID    *uuid.UUID `json:"retry_of_run_id"`
	FailureKind     string     `json:"failure_kind"`
	FailureMessage  string     `json:"failure_message"`
	ClaimedAt       *time.Time `json:"claimed_at"`
	StartedAt       *time.Time `json:"started_at"`
	FinishedAt      *time.Time `json:"finished_at"`
	LastHeartbeatAt *time.Time `json:"last_heartbeat_at"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

func toRunResponse(row db.Run) runResponse {
	return runResponse{
		ID: row.ID, WorkspaceID: row.WorkspaceID, IssueID: row.IssueID.Bytes, AgentID: row.AgentID,
		RuntimeID: issueUUIDPointer(row.RuntimeID), TriggerKind: row.TriggerKind, TriggeredByType: row.TriggeredByType,
		TriggeredByID: row.TriggeredByID, Status: row.Status, Attempt: row.Attempt, RetryOfRunID: issueUUIDPointer(row.RetryOfRunID),
		FailureKind: row.FailureKind, FailureMessage: service.PublicRunFailureMessage(row.Status, row.FailureKind, row.FailureMessage), ClaimedAt: tokenTimestamp(row.ClaimedAt),
		StartedAt: tokenTimestamp(row.StartedAt), FinishedAt: tokenTimestamp(row.FinishedAt),
		LastHeartbeatAt: tokenTimestamp(row.LastHeartbeatAt), CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
}

func (h *Handler) runRoutes(scoped chi.Router) {
	scoped.Get("/api/runs", h.listRuns)
	scoped.Get("/api/issues/{issue}/runs", h.listRuns)
	scoped.Get("/api/runs/{id}", h.getRun)
	scoped.Get("/api/runs/{id}/events", h.listRunEvents)
	scoped.Get("/api/runs/{id}/usage", h.listRunUsage)
	scoped.Post("/api/runs/{id}/cancel", h.cancelRun)
	daemon := scoped.With(middleware.RequirePAT)
	daemon.Post("/api/daemon/runs/claim", h.claimRun)
	daemon.Post("/api/daemon/runs/{id}/events", h.ingestRunEvents)
	daemon.Post("/api/daemon/runs/{id}/usage", daemonRunReport(h, "report run usage", h.runs.ReportUsage))
	daemon.Put("/api/daemon/runs/{id}/session", daemonRunReport(h, "update run session", h.runs.UpdateSession))
	daemon.Post("/api/daemon/runs/{id}/start", daemonRunAction(h, "start run", h.runs.StartRun))
	daemon.Post("/api/daemon/runs/{id}/heartbeat", daemonRunAction(h, "heartbeat run", h.runs.HeartbeatRun))
	daemon.Post("/api/daemon/runs/{id}/finish", daemonRunAction(h, "finish run", h.runs.FinishRun))
}

func (h *Handler) writeRunError(w http.ResponseWriter, action string, err error) {
	var validation service.ErrValidation
	switch {
	case errors.As(err, &validation):
		writeValidationError(w, validation.Field, validation.Message)
	case errors.Is(err, service.ErrRunNotFound), errors.Is(err, service.ErrIssueNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, service.ErrRuntimeForbidden):
		writeError(w, http.StatusForbidden, "forbidden", "runtime does not belong to this user or run")
	case errors.Is(err, service.ErrStaleGeneration):
		writeError(w, http.StatusConflict, "stale_generation", service.ErrStaleGeneration.Error())
	case errors.Is(err, service.ErrRunNotStartable):
		writeError(w, http.StatusConflict, "run_not_startable", service.ErrRunNotStartable.Error())
	case errors.Is(err, service.ErrRunNotActive):
		writeError(w, http.StatusConflict, "run_not_active", service.ErrRunNotActive.Error())
	case errors.Is(err, service.ErrEventSequenceConflict):
		writeError(w, http.StatusConflict, "event_sequence_conflict", err.Error())
	case errors.Is(err, service.ErrRunAlreadyFinished):
		writeError(w, http.StatusConflict, "run_already_finished", service.ErrRunAlreadyFinished.Error())
	default:
		h.internalError(w, action, err)
	}
}

func readRunID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil || id == uuid.Nil {
		writeError(w, http.StatusNotFound, "not_found", service.ErrRunNotFound.Error())
		return uuid.Nil, false
	}
	return id, true
}

func (h *Handler) readRunJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	return h.readJSON(w, r, dst, func() { writeValidationError(w, "", "invalid run request") })
}

func (h *Handler) claimRun(w http.ResponseWriter, r *http.Request) {
	var in protocol.ClaimRequest
	if !h.readRunJSON(w, r, &in) {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	bundle, err := h.runs.Claim(r.Context(), ws.ID, member.UserID, in)
	if err != nil {
		h.writeRunError(w, "claim run", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if bundle == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, http.StatusOK, bundle)
}

func daemonRunAction[Request, Response any](h *Handler, action string,
	do func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, Request) (Response, error),
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := readRunID(w, r)
		if !ok {
			return
		}
		var in Request
		if !h.readRunJSON(w, r, &in) {
			return
		}
		ws, member, _ := middleware.WorkspaceFrom(r.Context())
		out, err := do(r.Context(), ws.ID, member.UserID, id, in)
		if err != nil {
			h.writeRunError(w, action, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}
}

func (h *Handler) getRun(w http.ResponseWriter, r *http.Request) {
	id, ok := readRunID(w, r)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	run, err := h.runs.Get(r.Context(), ws.ID, id)
	if err != nil {
		h.writeRunError(w, "get run", err)
		return
	}
	writeJSON(w, http.StatusOK, toRunResponse(run))
}

func (h *Handler) cancelRun(w http.ResponseWriter, r *http.Request) {
	id, ok := readRunID(w, r)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	run, err := h.runs.CancelRun(r.Context(), ws.ID, id)
	if err != nil {
		h.writeRunError(w, "cancel run", err)
		return
	}
	writeJSON(w, http.StatusOK, toRunResponse(run))
}

func (h *Handler) listRuns(w http.ResponseWriter, r *http.Request) {
	in, ok := readRunList(w, r)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	runs, next, err := h.runs.List(r.Context(), ws.ID, in)
	if err != nil {
		h.writeRunError(w, "list runs", err)
		return
	}
	out := make([]runResponse, 0, len(runs))
	for _, run := range runs {
		out = append(out, toRunResponse(run))
	}
	writeJSON(w, http.StatusOK, struct {
		Runs       []runResponse `json:"runs"`
		NextCursor *string       `json:"next_cursor"`
	}{out, next})
}

func readRunList(w http.ResponseWriter, r *http.Request) (service.RunListInput, bool) {
	in := service.RunListInput{IssueRef: chi.URLParam(r, "issue")}
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeValidationError(w, "", "invalid query string")
		return in, false
	}
	for key, entries := range values {
		if len(entries) != 1 || entries[0] == "" {
			writeValidationError(w, key, "expected one value for "+key)
			return in, false
		}
		value := entries[0]
		switch key {
		case "issue_id", "agent_id":
			id, err := uuid.Parse(value)
			if err != nil || id == uuid.Nil {
				writeValidationError(w, key, "expected a UUID")
				return in, false
			}
			filter := pgtype.UUID{Bytes: id, Valid: true}
			if key == "issue_id" {
				if in.IssueRef != "" {
					writeValidationError(w, key, "issue is specified by the path")
					return in, false
				}
				in.IssueID = filter
			} else {
				in.AgentID = filter
			}
		case "status":
			in.Status = value
		case "cursor":
			in.Cursor = value
		case "limit":
			limit, err := strconv.ParseInt(value, 10, 32)
			if err != nil || limit < 1 || limit > 200 {
				writeValidationError(w, key, "limit must be 1 to 200")
				return in, false
			}
			in.Limit = int32(limit)
		default:
			writeValidationError(w, key, "unknown run list parameter")
			return in, false
		}
	}
	return in, true
}
