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
	"time"
)

type reviewResponse struct {
	db.IssueReview
	FrozenDeliverables []service.FrozenDeliverableSnapshot `json:"frozen_deliverables"`
}

func toReviewResponse(row db.IssueReview) reviewResponse {
	frozen := []service.FrozenDeliverableSnapshot{}
	if len(row.FrozenDeliverables) > 0 {
		_ = json.Unmarshal(row.FrozenDeliverables, &frozen)
		if frozen == nil {
			frozen = []service.FrozenDeliverableSnapshot{}
		}
	}
	return reviewResponse{
		IssueReview:        row,
		FrozenDeliverables: frozen,
	}
}

func (h *Handler) issueReviewHistory(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	rows, err := h.issues.ReviewHistory(r.Context(), ws.ID, chi.URLParam(r, "issue"), r.URL.Query().Get("latest") == "1", r.URL.Query().Get("format") == "lean")
	if err != nil {
		h.writeIssueError(w, "read review history", err)
		return
	}
	out := make([]reviewResponse, 0, len(rows))
	for _, row := range rows {
		out = append(out, toReviewResponse(row))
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
	type assignee struct {
		Type string    `json:"type"`
		ID   uuid.UUID `json:"id"`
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
		StatusKey       string    `json:"status_key"`
		Delivery        string    `json:"delivery"`
		SubmittedAt     time.Time `json:"submitted_at"`
		IssueUpdatedAt  time.Time `json:"issue_updated_at"`
		Assignee        *assignee `json:"assignee"`
	}
	out := make([]item, 0, len(rows))
	for _, x := range rows {
		var assigned *assignee
		if x.AssigneeType.Valid && x.AssigneeID.Valid {
			assigned = &assignee{Type: x.AssigneeType.String, ID: x.AssigneeID.Bytes}
		}
		out = append(out, item{
			SubmittedByType: x.SubmittedByType,
			SubmittedByID:   x.SubmittedByID,
			FileCount:       x.FileCount,
			Additions:       x.Additions,
			Deletions:       x.Deletions,
			ID:              x.ID,
			IssueID:         x.IssueID,
			Identifier:      fmt.Sprintf("%s-%d", x.IssuePrefix, x.Number),
			Title:           x.Title,
			RoundNo:         x.RoundNo,
			StatusKey:       x.StatusKey,
			Delivery:        service.NeutralDocMentions(x.Delivery),
			SubmittedAt:     x.SubmittedAt,
			IssueUpdatedAt:  x.IssueUpdatedAt,
			Assignee:        assigned,
		})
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
	resp, err := h.issues.ReviewDiff(r.Context(), ws.ID, chi.URLParam(r, "issue"), reviewID, r.URL.Query().Get("comments_only") == "1")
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
