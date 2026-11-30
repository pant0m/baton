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
	AgentID      uuid.UUID  `json:"agent_id"`
	Online       bool       `json:"online"`
	Queued       int64      `json:"queued"`
	Running      int64      `json:"running"`
	RunCount     int64      `json:"run_count"`
	LastActiveAt *time.Time `json:"last_active_at"`
}

func (h *Handler) listAgentWorkload(w http.ResponseWriter, r *http.Request) {
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	rows, err := h.agents.Workload(r.Context(), ws.ID, member.UserID)
	if err != nil {
		h.internalError(w, "list agent workload", err)
		return
	}
	agents := make([]agentWorkloadResponse, 0, len(rows))
	for _, row := range rows {
		agents = append(agents, agentWorkloadResponse{
			AgentID:      row.AgentID,
			Online:       row.Online,
			Queued:       row.Queued,
			Running:      row.Running,
			RunCount:     row.RunCount,
			LastActiveAt: pgconv.PtrTimestamptz(row.LastActiveAt),
		})
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, struct {
		Agents []agentWorkloadResponse `json:"agents"`
	}{agents})
}

func (h *Handler) getIssueUsage(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	out, err := h.usage.IssueSummary(r.Context(), ws.ID, chi.URLParam(r, "issue"))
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
