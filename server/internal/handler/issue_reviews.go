package handler

import (
	"baton/server/internal/middleware"
	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"encoding/json"
	"fmt"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"net/http"
)

type reviewResponse struct {
	db.IssueReview
	FrozenDeliverables []service.FrozenDeliverableSnapshot `json:"frozen_deliverables"`
	LineComments       []service.ReviewLineCommentView     `json:"line_comments"`
}

func toReviewResponse(row db.IssueReview, lineComments []service.ReviewLineCommentView) reviewResponse {
	frozen := []service.FrozenDeliverableSnapshot{}
	if len(row.FrozenDeliverables) > 0 {
		_ = json.Unmarshal(row.FrozenDeliverables, &frozen)
		if frozen == nil {
			frozen = []service.FrozenDeliverableSnapshot{}
		}
	}
	if lineComments == nil {
		lineComments = []service.ReviewLineCommentView{}
	}
	return reviewResponse{
		IssueReview:        row,
		FrozenDeliverables: frozen,
		LineComments:       lineComments,
	}
}

func (h *Handler) issueReviewHistory(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	rows, err := h.issues.Reviews(r.Context(), ws.ID, chi.URLParam(r, "issue"))
	if err != nil {
		h.writeIssueError(w, "read review history", err)
		return
	}
	var lineComments map[uuid.UUID][]service.ReviewLineCommentView
	if len(rows) > 0 {
		lineComments, err = h.issues.ReviewLineCommentsByIssue(r.Context(), ws.ID, rows[0].IssueID)
		if err != nil {
			h.writeIssueError(w, "read review line comments", err)
			return
		}
	}
	out := make([]reviewResponse, 0, len(rows))
	for _, row := range rows {
		out = append(out, toReviewResponse(row, lineComments[row.ID]))
	}
	writeJSON(w, http.StatusOK, struct {
		Reviews []reviewResponse `json:"reviews"`
	}{out})
}

func (h *Handler) myIssueReviews(w http.ResponseWriter, r *http.Request) {
	ws, owner := chatScope(r)
	rows, err := h.issues.MyReviews(r.Context(), ws, owner)
	if err != nil {
		h.writeIssueError(w, "read personal review queue", err)
		return
	}
	type item struct {
		SubmittedByType string    `json:"submitted_by_type"`
		SubmittedByID   uuid.UUID `json:"submitted_by_id"`
		FileCount       int32     `json:"file_count"`
		Additions       int32     `json:"additions"`
		Deletions       int32     `json:"deletions"`
		ID              uuid.UUID `json:"id"`
		IssueID         uuid.UUID `json:"issue_id"`
		Identifier      string    `json:"identifier"`
		Title           string    `json:"title"`
		RoundNo         int32     `json:"round_no"`
	}
	out := make([]item, 0, len(rows))
	for _, x := range rows {
		out = append(out, item{x.SubmittedByType, x.SubmittedByID, x.FileCount, x.Additions, x.Deletions, x.ID, x.IssueID, fmt.Sprintf("%s-%d", x.IssuePrefix, x.Number), x.Title, x.RoundNo})
	}
	writeJSON(w, http.StatusOK, struct {
		Reviews []item `json:"reviews"`
	}{out})
}

func (h *Handler) decideIssueReview(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "review")
	if !ok {
		return
	}
	var data struct {
		ApproveOnly bool   `json:"approve_only"`
		State       string `json:"state"`
		Reason      string `json:"reason"`
		Back        string `json:"back_status_key"`
	}
	if !h.readCollaborationJSON(w, r, &data, 64<<10) {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	result, err := h.issues.DecideReview(r.Context(), ws.ID, chi.URLParam(r, "issue"), service.ReviewDecision{ID: id, ApproveOnly: data.ApproveOnly, State: data.State, Reason: data.Reason, BackStatusKey: data.Back})
	if err != nil {
		h.writeIssueError(w, "decide review", err)
		return
	}
	writeJSON(w, http.StatusOK, toIssueDetailResponse(result.Issue))
}

func (h *Handler) reassignIssueReview(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "review")
	if !ok {
		return
	}
	var data struct {
		Reviewer uuid.UUID `json:"reviewer_id"`
	}
	if !h.readCollaborationJSON(w, r, &data, 8<<10) {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	err := h.issues.ReassignReview(r.Context(), ws.ID, chi.URLParam(r, "issue"), id, data.Reviewer, member.Role)
	if err != nil {
		h.writeIssueError(w, "reassign reviewer", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) getIssueReviewDiff(w http.ResponseWriter, r *http.Request) {
	reviewID, ok := readResourceID(w, r, "reviewId")
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	resp, err := h.issues.GetReviewDiff(r.Context(), ws.ID, chi.URLParam(r, "issue"), reviewID)
	if err != nil {
		h.writeIssueError(w, "read review diff", err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) createIssueReviewLineComment(w http.ResponseWriter, r *http.Request) {
	reviewID, ok := readResourceID(w, r, "reviewId")
	if !ok {
		return
	}
	var in service.CreateReviewLineCommentInput
	if !h.readCollaborationJSON(w, r, &in, 64<<10) {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	comment, err := h.issues.CreateReviewLineComment(r.Context(), ws.ID, chi.URLParam(r, "issue"), reviewID, in)
	if err != nil {
		h.writeIssueError(w, "create review line comment", err)
		return
	}
	writeJSON(w, http.StatusCreated, comment)
}

func (h *Handler) deleteIssueReviewLineComment(w http.ResponseWriter, r *http.Request) {
	reviewID, ok := readResourceID(w, r, "reviewId")
	if !ok {
		return
	}
	commentID, ok := readResourceID(w, r, "commentId")
	if !ok {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.issues.DeleteReviewLineComment(r.Context(), ws.ID, chi.URLParam(r, "issue"), reviewID, commentID, member.Role); err != nil {
		h.writeIssueError(w, "delete review line comment", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
