package handler

import (
	"errors"
	"io"
	"net/http"

	"github.com/go-chi/chi/v5"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

func (h *Handler) writeVCSPRError(w http.ResponseWriter, action string, err error) {
	h.writeServiceError(w, action, err,
		notFoundError(service.ErrIssueNotFound),
		notFoundError(service.ErrPullRequestNotFound),
		notFoundError(service.ErrWorkspaceNotFound),
		serviceError{service.ErrVCSWebhookUnauthorized, http.StatusUnauthorized, "unauthorized", service.ErrVCSWebhookUnauthorized.Error()},
	)
}

func (h *Handler) listIssuePullRequests(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	prs, err := h.vcsPRs.ListByIssue(r.Context(), ws.ID, chi.URLParam(r, "issue"))
	if err != nil {
		h.writeVCSPRError(w, "list issue pull requests", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		PullRequests []service.PullRequestView `json:"pull_requests"`
	}{PullRequests: prs})
}

func (h *Handler) linkIssuePullRequest(w http.ResponseWriter, r *http.Request) {
	var in service.LinkPullRequestInput
	if !h.readCollaborationJSON(w, r, &in, 64<<10) {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "link issue pull request", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	pr, err := h.vcsPRs.LinkManual(r.Context(), ws.ID, chi.URLParam(r, "issue"), actor, in)
	if err != nil {
		h.writeVCSPRError(w, "link issue pull request", err)
		return
	}
	writeJSON(w, http.StatusCreated, pr)
}

func (h *Handler) deleteIssuePullRequest(w http.ResponseWriter, r *http.Request) {
	prID, ok := readResourceIDWith(w, r, "prId", service.ErrPullRequestNotFound)
	if !ok {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "delete issue pull request", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.vcsPRs.Delete(r.Context(), ws.ID, chi.URLParam(r, "issue"), prID, actor); err != nil {
		h.writeVCSPRError(w, "delete issue pull request", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) handleVCSWebhook(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	const maxVCSWebhookBody = 2 << 20
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxVCSWebhookBody))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "webhook payload exceeds 2 MiB limit")
			return
		}
		writeValidationError(w, "body", "failed to read webhook body")
		return
	}
	res, err := h.vcsPRs.HandleWebhook(r.Context(), slug, r.Header, body)
	if err != nil {
		h.writeVCSPRError(w, "handle VCS webhook", err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
