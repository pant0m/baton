package handler

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

type agentWorkloadResponse struct {
	AgentID               uuid.UUID  `json:"agent_id"`
	Online                bool       `json:"online"`
	Queued                int64      `json:"queued"`
	Running               int64      `json:"running"`
	RunCount              int64      `json:"run_count"`
	LastActiveAt          *time.Time `json:"last_active_at"`
	MachineName           string     `json:"machine_name"`
	CLIKind               string     `json:"cli_kind"`
	ConfiguredModel       string     `json:"configured_model"`
	LastRunID             *uuid.UUID `json:"last_run_id"`
	LastRunChatID         *uuid.UUID `json:"last_run_chat_id"`
	LastRunStatus         string     `json:"last_run_status"`
	LastRunFailureKind    string     `json:"last_run_failure_kind"`
	LastRunFailureMessage string     `json:"last_run_failure_message"`
	LastRunFinishedAt     *time.Time `json:"last_run_finished_at"`
}

func (h *Handler) listAgentWorkload(w http.ResponseWriter, r *http.Request) {
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	userID := member.UserID
	if run, ok := middleware.RunPrincipalFrom(r.Context()); ok {
		userID = run.ActiveOriginUserID()
	}
	rows, err := h.agents.Workload(r.Context(), ws.ID, userID)
	if err != nil {
		h.internalError(w, "list agent workload", err)
		return
	}
	agents := make([]agentWorkloadResponse, 0, len(rows))
	for _, row := range rows {
		agents = append(agents, agentWorkloadResponse{
			AgentID:               row.AgentID,
			Online:                row.Online,
			Queued:                row.Queued,
			Running:               row.Running,
			RunCount:              row.RunCount,
			LastActiveAt:          pgconv.PtrTimestamptz(row.LastActiveAt),
			MachineName:           row.MachineName,
			CLIKind:               row.CliKind,
			ConfiguredModel:       row.ConfiguredModel,
			LastRunID:             pgconv.PtrUUID(row.LastRunID),
			LastRunChatID:         pgconv.PtrUUID(row.LastRunChatID),
			LastRunStatus:         row.LastRunStatus,
			LastRunFailureKind:    row.LastRunFailureKind,
			LastRunFailureMessage: row.LastRunFailureMessage,
			LastRunFinishedAt:     pgconv.PtrTimestamptz(row.LastRunFinishedAt),
		})
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, struct {
		Agents []agentWorkloadResponse `json:"agents"`
	}{agents})
}

func (h *Handler) getIssueUsage(w http.ResponseWriter, r *http.Request) {
	values, ok := readCollaborationQuery(w, r, "include_descendants")
	if !ok {
		return
	}
	includeDescendants := false
	if raw := values.Get("include_descendants"); raw != "" {
		switch raw {
		case "true":
			includeDescendants = true
		case "false":
			includeDescendants = false
		default:
			writeValidationError(w, "include_descendants", "include_descendants must be true or false")
			return
		}
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	out, err := h.usage.IssueSummaryWithOptions(r.Context(), ws.ID, chi.URLParam(r, "issue"), includeDescendants)
	if err != nil {
		h.writeIssueError(w, "get issue usage", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handler) readRunWaits(w http.ResponseWriter, r *http.Request, ws uuid.UUID, rows []db.Run) (map[uuid.UUID]service.RunWait, bool) {
	var ids []uuid.UUID
	for _, row := range rows {
		if row.Status == "queued" || row.Status == "claimed" {
			ids = append(ids, row.ID)
		}
	}
	waits, err := h.runs.WaitReasons(r.Context(), ws, ids)
	if err != nil {
		h.internalError(w, "read run wait reasons", err)
		return nil, false
	}
	return waits, true
}

func (h *Handler) smokeTestAgent(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	out, err := h.chats.SmokeTestAgent(r.Context(), ws.ID, member.UserID, id)
	if err != nil {
		h.collaborationError(w, "smoke test agent", err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}
