package handler

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
	"baton/server/pkg/protocol"
)

func (h *Handler) issueEnvironmentRoutes(actor, scoped chi.Router) {
	actor.Get("/api/issues/{issue}/environments", h.listIssueEnvironments)
	actor.Get("/api/issues/{issue}/environments/{envId}/logs", h.getIssueEnvironmentLogs)

	scoped.Post("/api/issues/{issue}/environments/control", h.controlIssueEnvironment)

	daemon := scoped.With(middleware.RequirePAT, allowUnknownJSONFields)
	daemon.Post("/api/daemon/issues/{issue}/environments/report", h.reportDaemonIssueEnvironment)
	daemon.Post("/api/issues/{issue}/environments/report", h.reportDaemonIssueEnvironment)
}

func (h *Handler) writeIssueEnvironmentError(w http.ResponseWriter, action string, err error) {
	var rpcFailure service.DaemonRPCFailure
	if errors.As(err, &rpcFailure) {
		switch rpcFailure.Code {
		case "not_found":
			writeError(w, http.StatusNotFound, "not_found", "environment not found")
		case "forbidden":
			writeError(w, http.StatusForbidden, "forbidden", "environment path is forbidden")
		case "invalid_path", "invalid_argument", "invalid_spec", "invalid_request":
			writeValidationError(w, "", "daemon rejected environment request")
		default:
			writeError(w, http.StatusBadGateway, "daemon_rpc_failed", "daemon environment RPC failed")
		}
		return
	}
	h.writeServiceError(w, action, err,
		notFoundError(service.ErrIssueNotFound),
		notFoundError(service.ErrIssueEnvironmentNotFound),
		notFoundError(service.ErrRuntimeNotFound),
		forbiddenError(service.ErrRunForbidden),
		forbiddenError(service.ErrRuntimeForbidden),
		conflictError(service.ErrStaleGeneration, "stale_generation"),
		conflictError(service.ErrRuntimeOffline, "runtime_offline"),
		serviceError{service.ErrRPCTimeout, http.StatusGatewayTimeout, "rpc_timeout", ""},
		serviceError{service.ErrInvalidDaemonResponse, http.StatusBadGateway, "invalid_daemon_response", ""},
	)
}

func (h *Handler) listIssueEnvironments(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	out, err := h.issueEnvironments.List(r.Context(), ws.ID, chi.URLParam(r, "issue"))
	if err != nil {
		h.writeIssueEnvironmentError(w, "list issue environments", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handler) controlIssueEnvironment(w http.ResponseWriter, r *http.Request) {
	var in service.ControlIssueEnvironmentInput
	if !h.readCollaborationJSON(w, r, &in, 64<<10) {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "control issue environment", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	env, err := h.issueEnvironments.Control(r.Context(), ws.ID, chi.URLParam(r, "issue"), actor, in)
	if err != nil {
		h.writeIssueEnvironmentError(w, "control issue environment", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Environment service.IssueEnvironment `json:"environment"`
		Status      string                   `json:"status"`
	}{
		Environment: env,
		Status:      "ok",
	})
}

func (h *Handler) getIssueEnvironmentLogs(w http.ResponseWriter, r *http.Request) {
	envID, ok := readResourceIDWith(w, r, "envId", service.ErrIssueEnvironmentNotFound)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	out, err := h.issueEnvironments.GetLogs(r.Context(), ws.ID, chi.URLParam(r, "issue"), envID)
	if err != nil {
		h.writeIssueEnvironmentError(w, "get issue environment logs", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handler) reportDaemonIssueEnvironment(w http.ResponseWriter, r *http.Request) {
	var in protocol.ReportIssueEnvironmentRequest
	if !h.readJSON(w, r, &in, func() {
		writeValidationError(w, "", "expected an issue environment report")
	}) {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	env, err := h.issueEnvironments.ReportFromDaemon(r.Context(), ws.ID, member.UserID, chi.URLParam(r, "issue"), in)
	if err != nil {
		h.writeIssueEnvironmentError(w, "report daemon issue environment", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Environment service.IssueEnvironment `json:"environment"`
		Status      string                   `json:"status"`
	}{
		Environment: env,
		Status:      "ok",
	})
}
