package handler

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

func (h *Handler) listIssueDependenciesAmong(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	rawParams := r.URL.Query()["issue_ids"]
	var ids []uuid.UUID
	for _, raw := range rawParams {
		for part := range strings.SplitSeq(raw, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			id, err := uuid.Parse(part)
			if err != nil {
				writeValidationError(w, "issue_ids", "expected comma-separated issue UUIDs")
				return
			}
			ids = append(ids, id)
		}
	}
	edges, err := h.issues.DependenciesAmong(r.Context(), ws.ID, ids)
	if err != nil {
		h.writeIssueError(w, "list dependencies among issues", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Edges []service.DependencyEdge `json:"edges"`
	}{Edges: edges})
}

func (h *Handler) listIssueDependencies(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	result, err := h.issues.Dependencies(r.Context(), ws.ID, chi.URLParam(r, "issue"))
	if err != nil {
		h.writeIssueError(w, "list issue dependencies", err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *Handler) addIssueDependency(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Blocker string `json:"blocker"`
	}
	if !h.readJSON(w, r, &in, func() {
		writeValidationError(w, "blocker", "expected an issue identifier or ID")
	}) {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.issues.AddDependency(r.Context(), ws.ID, chi.URLParam(r, "issue"), in.Blocker); err != nil {
		h.writeIssueError(w, "add issue dependency", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) removeIssueDependency(w http.ResponseWriter, r *http.Request) {
	blocker, ok := readValidatedID(w, r, "blocker_id", "expected a UUID")
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.issues.RemoveDependency(r.Context(), ws.ID, chi.URLParam(r, "issue"), blocker); err != nil {
		h.writeIssueError(w, "remove issue dependency", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
