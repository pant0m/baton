package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var ErrDeliveryRequired = errors.New("a member must review the delivery before this issue can be completed; post the delivery as a comment, then run \"baton issue status <issue> in_review --review-comment <comment-id>\"")

type deliveryRequiredError struct {
	issue  string
	status string
}

func (e deliveryRequiredError) Error() string {
	if e.issue == "" {
		return ErrDeliveryRequired.Error()
	}
	return fmt.Sprintf("%s cannot be moved to %q yet: a member must review the delivery first; post the delivery as a comment, then run \"baton issue status %s in_review --review-comment <comment-id>\"", e.issue, e.status, e.issue)
}

func (e deliveryRequiredError) Unwrap() error { return ErrDeliveryRequired }

var ErrReviewRequired = errors.New("this delivery requires a human review")
var ErrReviewConflict = errors.New("this review round is no longer pending")
var ErrReviewForbidden = errors.New("only the designated reviewer can sign this round")

type ReviewDelivery struct {
	Summary   string
	CommentID *uuid.UUID
}

type ReviewDecision struct {
	readyPRs                     []int32
	ApproveOnly                  bool
	merged                       bool
	ID                           uuid.UUID
	State, Reason, BackStatusKey string
}

func reviewReturnTarget(step Step) bool {
	return step.StatusKey != "backlog" && step.StatusKey != "blocked" && !step.RequiresReview && step.Category != "done" && step.Category != "closed"
}

func validatedReviewText(text, field string, required bool) (string, error) {
	text = strings.TrimSpace(text)
	if required && text == "" || utf8.RuneCountInString(text) > 8000 || strings.ContainsRune(text, 0) {
		return "", ErrValidation{Field: field, Message: "expected text of up to 8000 characters"}
	}
	return text, nil
}

func reviewActivity(ctx context.Context, q *db.Queries, actor Actor, round db.IssueReview, action string, now time.Time, readyPRs ...int32) error {
	details := map[string]any{"review_id": round.ID, "round_no": round.RoundNo, "reviewer_id": round.ReviewerID, "reason": round.DecisionReason}
	if action == "returned" {
		details["structured_reason"] = true
		details["reason"] = strings.TrimPrefix(round.DecisionReason, structuredReturnPrefix)
	}
	if len(readyPRs) > 0 {
		details["ready_prs"] = readyPRs
	}
	if action == "approved" && round.Automatic && actor.Type == "system" {
		details["merged_prs"] = true
	}
	changes, err := json.Marshal([]IssueActivityChange{{Action: "review_" + action, Details: details}})
	if err != nil {
		return err
	}
	return q.InsertIssueActivities(ctx, db.InsertIssueActivitiesParams{WorkspaceID: round.WorkspaceID, IssueIds: []uuid.UUID{round.IssueID},
		ActorType: actor.Type, ActorID: actor.ID, Changes: changes, CreatedAt: now})
}

func approvedReview(rounds []db.IssueReview, workflowID uuid.UUID, key string) bool {
	for _, r := range rounds {
		if r.WorkflowID == workflowID && r.StatusKey == key {
			return r.State == "approved" && !r.InvalidatedAt.Valid
		}
	}
	return false
}

func checkReviewPosition(steps []Step, target Step, workflowID uuid.UUID, rounds []db.IssueReview) error {
	if target.Category == "closed" || target.StatusKey == blockedStatusKey {
		return nil
	}
	for _, gate := range steps {
		if gate.RequiresReview && gate.StatusKey != target.StatusKey && (gate.Position < target.Position || target.Category == "done") &&
			!approvedReview(rounds, workflowID, gate.StatusKey) {
			return ErrReviewRequired
		}
	}
	return nil
}

// A future gate does not prevent reorganizing work. A transfer must not discard an outstanding
// delivery or combine a workflow change with a jump through an unapproved gate.
func abandonsReview(oldSteps, newSteps []Step, fromKey string, target Step, oldWorkflow, newWorkflow uuid.UUID, rounds []db.IssueReview) bool {
	from, hasFrom := findIssueStep(oldSteps, fromKey)
	// Filing finished work does not advance it in the source. The destination still checks its own approvals.
	if target.Category == "closed" || (target.Category == "done" && (fromKey == target.StatusKey || from.Category == "done")) {
		return false
	}
	toInOld, hasTo := findIssueStep(oldSteps, target.StatusKey)
	for _, gate := range oldSteps {
		if !gate.RequiresReview || approvedReview(rounds, oldWorkflow, gate.StatusKey) {
			continue
		}
		retained, ok := findIssueStep(newSteps, gate.StatusKey)
		if oldWorkflow == newWorkflow && ok && retained.RequiresReview {
			continue
		}
		// Blocked pauses work even though it sorts after the review gates.
		fromAtOrPastGate := hasFrom && fromKey != blockedStatusKey && from.Position >= gate.Position
		toAtOrPastGate := hasTo && target.StatusKey != blockedStatusKey && toInOld.Position >= gate.Position
		if fromAtOrPastGate || toAtOrPastGate || target.Category == "done" {
			return true
		}
		for _, round := range rounds {
			if round.WorkflowID == oldWorkflow && round.StatusKey == gate.StatusKey {
				if round.State == "returned" || round.State == "pending" {
					return true
				}
				break
			}
		}
	}
	return false
}

func (s *IssueService) reviewIssue(ctx context.Context, ws uuid.UUID, ref string) (db.Issue, error) {
	workspace, err := issueWorkspace(ctx, s.queries, ws)
	if err != nil {
		return db.Issue{}, err
	}
	return LoadIssue(ctx, s.queries, workspace, ref)
}

func (s *IssueService) Reviews(ctx context.Context, ws uuid.UUID, ref string) ([]db.IssueReview, error) {
	return s.ReviewHistory(ctx, ws, ref, false, true)
}

func (s *IssueService) ReviewHistory(ctx context.Context, ws uuid.UUID, ref string, latestOnly, lean bool) ([]db.IssueReview, error) {
	row, err := s.reviewIssue(ctx, ws, ref)
	if err != nil {
		return nil, err
	}
	var rounds []db.IssueReview
	if latestOnly {
		rounds, err = s.queries.ListLatestIssueReview(ctx, db.ListLatestIssueReviewParams{WorkspaceID: ws, IssueID: row.ID})
	} else {
		rounds, err = s.queries.ListIssueReviews(ctx, db.ListIssueReviewsParams{WorkspaceID: ws, IssueID: row.ID})
	}
	if err != nil {
		return nil, err
	}
	var ids []uuid.UUID
	for i, r := range rounds {
		var snapshots []FrozenDeliverableSnapshot
		if err = json.Unmarshal(rounds[i].FrozenDeliverables, &snapshots); err != nil {
			return nil, err
		}
		visible := snapshots[:0]
		for _, snap := range snapshots {
			if snap.DocID != nil {
				_, err := visibleDoc(ctx, s.queries, ws, *snap.DocID, false)
				if errors.Is(err, ErrDocNotFound) {
					continue
				}
				if err != nil {
					return nil, err
				}
			}
			visible = append(visible, snap)
		}
		if len(visible) != len(snapshots) {
			rounds[i].FrozenDeliverables, err = json.Marshal(visible)
			if err != nil {
				return nil, err
			}
		}
		if r.State == "returned" && (!lean || !strings.HasPrefix(r.DecisionReason, structuredReturnPrefix) && legacyReviewStart.MatchString(r.DecisionReason)) {
			ids = append(ids, r.ID)
		}
	}
	comments, err := reviewLineCommentsByRound(ctx, s.queries, ws, ids)
	if err != nil {
		return nil, err
	}
	for i, r := range rounds {
		if r.State != "returned" {
			continue
		}
		if lean {
			rounds[i].DecisionReason = normalizeReviewReason(r.DecisionReason, comments[r.ID])
		} else {
			rounds[i].DecisionReason = composeReviewFeedback(r.DecisionReason, comments[r.ID])
		}
	}
	return rounds, nil
}

func (s *IssueService) MyReviews(ctx context.Context, ws, member uuid.UUID) ([]db.ListMyPendingReviewsRow, error) {
	return s.queries.ListMyPendingReviews(ctx, db.ListMyPendingReviewsParams{WorkspaceID: ws, ReviewerID: member})
}

func (s *IssueService) ReassignReview(ctx context.Context, ws uuid.UUID, ref string, id, reviewer uuid.UUID, role string) error {
	actor, err := ActorFromContext(ctx)
	if err != nil {
		return err
	}
	if actor.Type != ActorMember {
		return ErrReviewForbidden
	}
	var issueID uuid.UUID
	var formerReviewer uuid.UUID
	var reassigned db.IssueReview
	ctx, inboxHints := WithInboxHints(ctx)
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := lockIssueWorkspace(ctx, q, ws); err != nil {
			return err
		}
		workspace, err := issueWorkspace(ctx, q, ws)
		if err != nil {
			return err
		}
		row, err := LoadIssue(ctx, q, workspace, ref)
		if err != nil {
			return err
		}
		row, err = q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: ws, ID: row.ID})
		if err != nil {
			return err
		}
		round, err := q.GetIssueReview(ctx, db.GetIssueReviewParams{WorkspaceID: ws, IssueID: row.ID, ID: id})
		if err != nil {
			return issueLookupError("get review", err)
		}
		if actor.ID != round.ReviewerID && !CanAdministerWorkspace(role) {
			return ErrReviewForbidden
		}
		if reviewProcessing(round, s.now()) || round.State != "pending" || round.StatusKey != row.StatusKey {
			return ErrReviewConflict
		}
		exists, err := reviewerCanOpenIssue(ctx, q, row, reviewer)
		if err != nil {
			return err
		}
		if !exists {
			return ErrValidation{Field: "reviewer_id", Message: "reviewer must have access to this issue"}
		}
		if round.ReviewerID == reviewer {
			return nil
		}
		if round.SubmittedByType == ActorMember && round.SubmittedByID == reviewer {
			return ErrValidation{Field: "reviewer_id", Message: "a round cannot be reassigned to its submitter"}
		}
		if _, err := q.ReassignIssueReview(ctx, db.ReassignIssueReviewParams{WorkspaceID: ws, IssueID: row.ID, ID: id, ReviewerID: reviewer}); err != nil {
			return err
		}
		now := s.now()
		current, err := q.MoveIssue(ctx, db.MoveIssueParams{WorkspaceID: ws, ID: row.ID, StatusKey: row.StatusKey, Position: row.Position,
			AssigneeType: pgconv.Text(ActorMember), AssigneeID: pgconv.UUID(reviewer), SelfCompleted: row.SelfCompleted, UpdatedAt: now})
		if err != nil {
			return err
		}
		if err := RecordIssueActivities(ctx, q, actor, &row, current, IssueActivityContext{SkipProjectInbox: []uuid.UUID{reviewer}}); err != nil {
			return err
		}
		issueID = row.ID
		formerReviewer = round.ReviewerID
		round.ReviewerID = reviewer
		reassigned = round
		return reviewActivity(ctx, q, actor, round, "reassigned", now)
	})
	if err == nil && issueID != uuid.Nil {
		s.Inbox.publishInboxChanged(ws, formerReviewer, actor)
		s.publishInboxHints(actor, inboxHints)
		s.publish(ws, actor, EventActivityCreated, issueID)
		if row, readErr := s.Get(ctx, ws, issueID.String()); readErr == nil {
			s.publish(ws, actor, EventIssueUpdated, row)
			if s.Inbox != nil && !(actor.Type == ActorMember && actor.ID == reviewer) {
				s.notifyReviewRequestedInbox(ctx, ws, reviewer, row, actor, "", &reassigned)
			}
		}
	}
	return err
}

func canCancelReview(ctx context.Context, q *db.Queries, wsID uuid.UUID, actor Actor, issue db.Issue, round db.IssueReview) (bool, error) {
	if actor.Type != ActorMember {
		return false, nil
	}
	if actor.ID == round.ReviewerID {
		return true, nil
	}
	if !round.Automatic && issue.CreatorType == ActorMember && issue.CreatorID == actor.ID {
		return true, nil
	}
	member, err := q.GetMember(ctx, db.GetMemberParams{WorkspaceID: wsID, UserID: actor.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check review cancel permission: %w", err)
	}
	return CanAdministerWorkspace(member.Role), nil
}

func authorizeReviewSigner(ctx context.Context, q *db.Queries, actor Actor, round db.IssueReview) error {
	if actor.Type != ActorMember {
		return ErrReviewForbidden
	}
	if actor.ID == round.ReviewerID {
		return nil
	}
	if round.Automatic {
		member, err := q.GetMember(ctx, db.GetMemberParams{WorkspaceID: round.WorkspaceID, UserID: actor.ID})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if CanAdministerWorkspace(member.Role) {
			return nil
		}
	}
	return ErrReviewForbidden
}

func (s *IssueService) DecideReview(ctx context.Context, ws uuid.UUID, ref string, decision ReviewDecision) (IssueMoveResult, error) {
	actor, err := ActorFromContext(ctx)
	if err != nil {
		return IssueMoveResult{}, err
	}
	if actor.Type != ActorMember {
		return IssueMoveResult{}, ErrReviewForbidden
	}
	row, err := s.reviewIssue(ctx, ws, ref)
	if err != nil {
		return IssueMoveResult{}, err
	}
	round, err := s.queries.GetIssueReview(ctx, db.GetIssueReviewParams{WorkspaceID: ws, IssueID: row.ID, ID: decision.ID})
	if err != nil {
		return IssueMoveResult{}, issueLookupError("read review round", err)
	}
	if decision.State == "cancelled" {
		allowed, err := canCancelReview(ctx, s.queries, ws, actor, row, round)
		if err != nil {
			return IssueMoveResult{}, err
		}
		if !allowed {
			return IssueMoveResult{}, ErrReviewForbidden
		}
	} else if err := authorizeReviewSigner(ctx, s.queries, actor, round); err != nil {
		return IssueMoveResult{}, err
	}
	var target string
	switch decision.State {
	case "approved":
		target = round.NextStatusKey
	case "returned":
		target = round.BackStatusKey.String
		if !round.BackStatusKey.Valid {
			target = decision.BackStatusKey
		}
		if target == "" {
			return IssueMoveResult{}, ErrValidation{Field: "back_status_key", Message: "choose a return step"}
		}
	case "cancelled":
		target = "cancelled"
	default:
		return IssueMoveResult{}, ErrValidation{Field: "state", Message: "expected approved, returned or cancelled"}
	}
	// For "returned", whether an empty reason is allowed depends on inline review comments
	// read under the issue row lock inside signReview, so only check bounds/NULs here.
	decision.Reason, err = validatedReviewText(decision.Reason, "reason", decision.State == "cancelled")
	if err != nil {
		return IssueMoveResult{}, err
	}
	return s.Move(ctx, ws, ref, IssueMoveInput{StatusKey: target, decision: &decision})
}

func signReview(ctx context.Context, q *db.Queries, actor Actor, issue db.Issue, r db.IssueReview, target Step, steps []Step, decision ReviewDecision, now time.Time) (db.IssueReview, error) {
	if actor.Type != ActorMember {
		return r, ErrReviewForbidden
	}
	if decision.State == "cancelled" {
		allowed, err := canCancelReview(ctx, q, r.WorkspaceID, actor, issue, r)
		if err != nil {
			return r, err
		}
		if !allowed {
			return r, ErrReviewForbidden
		}
	} else if err := authorizeReviewSigner(ctx, q, actor, r); err != nil {
		return r, err
	}
	if r.ID != decision.ID || r.State != "pending" {
		return r, ErrReviewConflict
	}
	reason, err := validatedReviewText(decision.Reason, "reason", decision.State == "cancelled")
	if err != nil {
		return r, err
	}
	if decision.State == "returned" {
		gate, found := findIssueStep(steps, r.StatusKey)
		if !found || !reviewReturnTarget(target) || target.Position >= gate.Position || r.BackStatusKey.Valid && r.BackStatusKey.String != target.StatusKey {
			return r, ErrValidation{Field: "back_status_key", Message: "choose an earlier executable step"}
		}
		comments, err := q.ListReviewLineComments(ctx, db.ListReviewLineCommentsParams{WorkspaceID: r.WorkspaceID, ReviewID: r.ID})
		if err != nil {
			return r, fmt.Errorf("list review line comments for return: %w", err)
		}
		if reason == "" && len(comments) == 0 {
			return r, ErrValidation{Field: "reason", Message: "expected text of up to 8000 characters"}
		}
		reason = structuredReturnPrefix + reason
	}
	frozenDeliverables := []byte("[]")
	if decision.State == "approved" {
		deliverables, err := q.LockIssueDeliverablesForIssue(ctx, db.LockIssueDeliverablesForIssueParams{
			WorkspaceID: r.WorkspaceID,
			IssueID:     r.IssueID,
		})
		if err != nil {
			return r, fmt.Errorf("lock deliverables for review freeze: %w", err)
		}
		snapshots := make([]FrozenDeliverableSnapshot, 0, len(deliverables))
		for _, d := range deliverables {
			snapshots = append(snapshots, FrozenDeliverableSnapshot{
				DeliverableID: d.ID,
				SlotKey:       d.SlotKey,
				Title:         d.Title,
				Kind:          d.Kind,
				Version:       d.CurrentVersion,
				AttachmentID:  pgconv.PtrUUID(d.CurrentAttachmentID),
				DocID:         pgconv.PtrUUID(d.CurrentDocID),
				DocRevision:   ptrInt4(d.CurrentDocRevision),
				ExternalURL:   d.CurrentUrl,
				Filename:      d.CurrentFilename,
			})
		}
		frozenDeliverables, err = json.Marshal(snapshots)
		if err != nil {
			return r, fmt.Errorf("marshal frozen deliverables: %w", err)
		}
		if len(deliverables) > 0 {
			if err := q.AcceptIssueDeliverablesForIssue(ctx, db.AcceptIssueDeliverablesForIssueParams{
				AcceptedReviewID: pgconv.UUID(r.ID),
				AcceptedAt:       pgconv.Timestamptz(now),
				UpdatedAt:        now,
				WorkspaceID:      r.WorkspaceID,
				IssueID:          r.IssueID,
			}); err != nil {
				return r, fmt.Errorf("freeze accepted deliverables: %w", err)
			}
		}
	}
	decisionBy := pgconv.UUID(actor.ID)
	if decision.merged {
		decisionBy.Valid = false
	}
	if decision.State == "returned" && !r.Automatic && target.Handler.ID != nil {
		r.ReturnToType, r.ReturnToID = target.Handler.Type, *target.Handler.ID
	}
	r, err = q.DecideIssueReview(ctx, db.DecideIssueReviewParams{WorkspaceID: r.WorkspaceID, IssueID: r.IssueID, ID: r.ID, State: decision.State,
		ReturnToType: r.ReturnToType, ReturnToID: r.ReturnToID, DecisionBy: decisionBy, DecisionReason: reason, DecidedAt: pgconv.Timestamptz(now), FrozenDeliverables: frozenDeliverables})
	if err != nil {
		return r, err
	}
	answered, err := q.ArchiveDecidedReviewRequests(ctx, db.ArchiveDecidedReviewRequestsParams{
		WorkspaceID: r.WorkspaceID, IssueID: pgconv.UUID(r.IssueID), ReviewID: r.ID, Now: pgconv.Timestamptz(now),
	})
	if err != nil {
		return r, fmt.Errorf("archive decided review requests: %w", err)
	}
	for _, userID := range answered {
		noteInboxHint(ctx, r.WorkspaceID, userID)
	}
	if decision.merged {
		actor = Actor{Type: "system"}
	}
	return r, reviewActivity(ctx, q, actor, r, decision.State, now, decision.readyPRs...)
}

func reviewDeliveryComment(ctx context.Context, q *db.Queries, issue db.Issue, commentID *uuid.UUID) (db.Comment, error) {
	principal, isRun := RunPrincipalFrom(ctx)
	var comment db.Comment
	var err error
	if commentID != nil {
		comment, err = q.GetComment(ctx, db.GetCommentParams{WorkspaceID: issue.WorkspaceID, ID: *commentID})
	} else {
		comment, err = q.LatestRunDelivery(ctx, db.LatestRunDeliveryParams{WorkspaceID: issue.WorkspaceID, IssueID: issue.ID, SourceRunID: pgconv.UUID(principal.RunID)})
	}
	if err != nil {
		return db.Comment{}, err
	}
	if comment.IssueID != issue.ID || comment.DeletedAt.Valid || comment.IsNote ||
		isRun && comment.SourceRunID != pgconv.UUID(principal.RunID) {
		return db.Comment{}, pgx.ErrNoRows
	}
	return comment, nil
}

func invalidReviewDelivery() error {
	return ErrValidation{Field: "review_delivery", Message: "submit a delivery summary or an identifiable delivery comment"}
}

func submitReview(ctx context.Context, q *db.Queries, actor Actor, before, after db.Issue, step Step, workflowID uuid.UUID, delivery ReviewDelivery, latest *db.IssueReview, forwardApproval, automatic bool, now time.Time) (*db.IssueReview, error) {
	if step.Handler.ID == nil || step.EffectiveNextStatusKey == nil {
		return nil, ErrReviewRequired
	}
	visible, err := reviewerCanOpenIssue(ctx, q, after, *step.Handler.ID)
	if err != nil {
		return nil, err
	}
	if !visible {
		return nil, ErrValidation{Field: "reviewer", Message: "reviewer must have access to this issue"}
	}
	summary, err := validatedReviewText(delivery.Summary, "review_summary", false)
	if err != nil {
		return nil, err
	}
	p := db.CreateIssueReviewParams{Automatic: automatic, WorkspaceID: after.WorkspaceID, IssueID: after.ID, WorkflowID: workflowID, StatusKey: step.StatusKey,
		ReviewerID: *step.Handler.ID, StepCriteria: step.Instructions, IssueCriteria: after.AcceptanceCriteria,
		SubmittedByType: actor.Type, SubmittedByID: actor.ID, ReturnToType: actor.Type, ReturnToID: actor.ID,
		Delivery: summary, NextStatusKey: *step.EffectiveNextStatusKey, BackStatusKey: pgconv.TextPtr(step.BackStatusKey), SubmittedAt: now}
	if before.AssigneeID.Valid && (before.AssigneeType.String == ActorSquad || before.AssigneeID.Bytes == actor.ID) {
		p.ReturnToType, p.ReturnToID = before.AssigneeType.String, before.AssigneeID.Bytes
	}
	_, isRun := RunPrincipalFrom(ctx)
	if forwardApproval && latest != nil {
		// Consecutive review steps inspect the signed version even if the original comment was edited.
		p.Delivery, p.SourceCommentID, p.CommentRevision, p.SourceRunID = latest.Delivery, latest.SourceCommentID, latest.CommentRevision, latest.SourceRunID
		p.ReturnToType, p.ReturnToID = latest.ReturnToType, latest.ReturnToID
	} else if delivery.CommentID != nil || isRun {
		if err := setReviewDeliveryComment(ctx, q, after, delivery.CommentID, &p); err != nil {
			return nil, err
		}
	} else if summary == "" {
		return nil, ErrValidation{Field: "review_delivery", Message: "choose a delivery comment or provide a summary"}
	}
	if automatic && latest != nil && latest.State == "returned" && latest.SourceRunID == p.SourceRunID {
		return nil, ErrValidation{Field: "review_delivery", Message: "start a new run before delivering returned work"}
	}
	if latest != nil && latest.State == "returned" && latest.WorkflowID == workflowID && latest.StatusKey == step.StatusKey &&
		latest.Delivery == p.Delivery && latest.SourceCommentID == p.SourceCommentID && latest.CommentRevision == p.CommentRevision &&
		latest.IssueCriteria == p.IssueCriteria && latest.StepCriteria == p.StepCriteria {
		filter, viewer := docViewer(ctx)
		deliverables, dErr := q.ListIssueDeliverables(ctx, db.ListIssueDeliverablesParams{FilterViewer: filter, ViewerID: viewer, WorkspaceID: after.WorkspaceID, IssueID: after.ID})
		if dErr != nil {
			return nil, dErr
		}
		hasNewDeliverable := slices.ContainsFunc(deliverables, func(d db.IssueDeliverable) bool {
			return !latest.DecidedAt.Valid || d.UpdatedAt.After(latest.DecidedAt.Time)
		})
		if !hasNewDeliverable {
			return nil, ErrValidation{Field: "review_delivery", Message: "revise the returned delivery or its acceptance criteria before submitting again"}
		}
	}
	round, err := q.CreateIssueReview(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("create review round: %w", err)
	}
	if err := reviewActivity(ctx, q, actor, round, "submitted", now); err != nil {
		return nil, err
	}
	return &round, nil
}

func setReviewDeliveryComment(ctx context.Context, q *db.Queries, issue db.Issue, id *uuid.UUID, params *db.CreateIssueReviewParams) error {
	c, err := reviewDeliveryComment(ctx, q, issue, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return invalidReviewDelivery()
	}
	if err != nil {
		return fmt.Errorf("read review delivery comment: %w", err)
	}
	params.Delivery, params.SourceCommentID, params.CommentRevision, params.SourceRunID = c.Body, pgconv.UUID(c.ID), pgconv.Int4(c.Revision), c.SourceRunID
	return nil
}

func (s *IssueService) resubmitMemberReview(ctx context.Context, q *db.Queries, issue db.Issue, actor Actor, delivery ReviewDelivery) (*db.IssueReview, error) {
	if actor.Type != ActorMember || viewerIsGuest(ctx) {
		return nil, ErrReviewForbidden
	}
	rounds, err := q.ListLatestIssueReview(ctx, db.ListLatestIssueReviewParams{WorkspaceID: issue.WorkspaceID, IssueID: issue.ID})
	if err != nil {
		return nil, fmt.Errorf("read pending member review: %w", err)
	}
	if len(rounds) == 0 {
		return nil, ErrReviewForbidden
	}
	prior := rounds[0]
	if prior.State != "pending" || prior.StatusKey != issue.StatusKey || prior.SubmittedByType != ActorMember || prior.SubmittedByID != actor.ID {
		return nil, ErrReviewForbidden
	}
	now := s.now()
	if reviewProcessing(prior, now) || prior.WaitingForMerge {
		return nil, ErrReviewConflict
	}
	summary, err := validatedReviewText(delivery.Summary, "review_summary", false)
	if err != nil {
		return nil, err
	}
	p := replacementReviewParams(issue, prior, actor, now)
	p.Automatic, p.Delivery = false, summary
	if delivery.CommentID != nil {
		if err := setReviewDeliveryComment(ctx, q, issue, delivery.CommentID, &p); err != nil {
			return nil, err
		}
	} else if summary == "" {
		return nil, invalidReviewDelivery()
	}
	if p.Delivery == prior.Delivery && p.SourceCommentID == prior.SourceCommentID && p.CommentRevision == prior.CommentRevision && p.IssueCriteria == prior.IssueCriteria {
		return nil, nil
	}
	return replaceReview(ctx, q, prior, actor, p)
}

// A new round keeps a decision submitted against the older snapshot from signing the replacement.
func (s *IssueService) resubmitRunReview(ctx context.Context, q *db.Queries, issue db.Issue, principal RunPrincipal, commentID *uuid.UUID) (*db.IssueReview, error) {
	if principal.IssueID != issue.ID && !principal.IsChiefOfStaff {
		return nil, nil
	}
	rounds, err := q.ListLatestIssueReview(ctx, db.ListLatestIssueReviewParams{WorkspaceID: issue.WorkspaceID, IssueID: issue.ID})
	if err != nil {
		return nil, fmt.Errorf("read pending review for resubmission: %w", err)
	}
	if len(rounds) == 0 || rounds[0].State != "pending" || rounds[0].StatusKey != issue.StatusKey {
		return nil, nil
	}
	prior := rounds[0]
	if prior.SubmittedByType != ActorAgent || prior.SubmittedByID != principal.AgentID {
		return nil, nil
	}
	comment, err := reviewDeliveryComment(ctx, q, issue, commentID)
	if errors.Is(err, pgx.ErrNoRows) {
		if commentID != nil {
			return nil, invalidReviewDelivery()
		}
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read revised delivery comment: %w", err)
	}
	if prior.SourceCommentID.Valid {
		if prior.SourceCommentID == pgconv.UUID(comment.ID) {
			if comment.Revision <= prior.CommentRevision.Int32 {
				return nil, nil
			}
		} else {
			previous, err := q.GetComment(ctx, db.GetCommentParams{WorkspaceID: issue.WorkspaceID, ID: prior.SourceCommentID.Bytes})
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return nil, fmt.Errorf("read previous delivery comment: %w", err)
			}
			if err == nil && (comment.CreatedAt.Before(previous.CreatedAt) ||
				comment.CreatedAt.Equal(previous.CreatedAt) && slices.Compare(comment.ID[:], previous.ID[:]) < 0) {
				return nil, nil
			}
		}
	}
	now := s.now()
	if reviewProcessing(prior, now) || prior.WaitingForMerge {
		return nil, ErrReviewConflict
	}
	actor := Actor{Type: ActorAgent, ID: principal.AgentID}
	p := replacementReviewParams(issue, prior, actor, now)
	p.Delivery, p.SourceCommentID, p.CommentRevision, p.SourceRunID = comment.Body, pgconv.UUID(comment.ID), pgconv.Int4(comment.Revision), comment.SourceRunID
	return replaceReview(ctx, q, prior, actor, p)
}

func replacementReviewParams(issue db.Issue, prior db.IssueReview, actor Actor, now time.Time) db.CreateIssueReviewParams {
	return db.CreateIssueReviewParams{
		WorkspaceID: issue.WorkspaceID, IssueID: issue.ID, WorkflowID: prior.WorkflowID, StatusKey: prior.StatusKey,
		ReviewerID: prior.ReviewerID, StepCriteria: prior.StepCriteria, IssueCriteria: issue.AcceptanceCriteria,
		SubmittedByType: actor.Type, SubmittedByID: actor.ID, ReturnToType: prior.ReturnToType, ReturnToID: prior.ReturnToID,
		NextStatusKey: prior.NextStatusKey, BackStatusKey: prior.BackStatusKey, SubmittedAt: now, Automatic: prior.Automatic,
	}
}

func replaceReview(ctx context.Context, q *db.Queries, prior db.IssueReview, actor Actor, p db.CreateIssueReviewParams) (*db.IssueReview, error) {
	now := p.SubmittedAt
	cancelled, err := q.DecideIssueReview(ctx, db.DecideIssueReviewParams{
		WorkspaceID: prior.WorkspaceID, IssueID: prior.IssueID, ID: prior.ID, State: "cancelled",
		ReturnToType: prior.ReturnToType, ReturnToID: prior.ReturnToID, DecidedAt: pgconv.Timestamptz(now),
		FrozenDeliverables: prior.FrozenDeliverables,
	})
	if err != nil {
		return nil, fmt.Errorf("supersede previous delivery round: %w", err)
	}
	if err := reviewActivity(ctx, q, actor, cancelled, "cancelled", now); err != nil {
		return nil, err
	}
	round, err := q.CreateIssueReview(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("create revised review round: %w", err)
	}
	if err := reviewActivity(ctx, q, actor, round, "submitted", now); err != nil {
		return nil, err
	}
	return &round, nil
}

func deliveryReviewer(ctx context.Context, q *db.Queries, issue db.Issue, steps []Step) (*Actor, error) {
	gate, ok := findIssueStep(steps, "in_review")
	if !ok || gate.RequiresReview || gate.Handler.Type != "none" || gate.EffectiveNextStatusKey == nil {
		return nil, nil
	}
	if issue.ParentID.Valid {
		parent, err := q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: issue.WorkspaceID, ID: issue.ParentID.Bytes})
		if err != nil {
			return nil, err
		}
		if parent.AssigneeType.String == ActorAgent || parent.AssigneeType.String == ActorSquad {
			return nil, nil
		}
	}
	candidates := []uuid.UUID{}
	if issue.OwnerID.Valid {
		candidates = append(candidates, issue.OwnerID.Bytes)
	}
	if issue.CreatorType == ActorMember {
		candidates = append(candidates, issue.CreatorID)
	}
	for _, id := range candidates {
		exists, err := reviewerCanOpenIssue(ctx, q, issue, id)
		if err != nil {
			return nil, err
		}
		if exists {
			return &Actor{Type: ActorMember, ID: id}, nil
		}
	}
	if len(candidates) > 0 && issue.ProjectID.Valid {
		owner, err := q.GetDeliveryFallbackOwner(ctx, issue.WorkspaceID)
		if err != nil {
			return nil, fmt.Errorf("resolve fallback delivery reviewer: %w", err)
		}
		return &Actor{Type: ActorMember, ID: owner}, nil
	}
	return nil, nil
}

func reviewerCanOpenIssue(ctx context.Context, q *db.Queries, issue db.Issue, id uuid.UUID) (bool, error) {
	return q.MemberCanOpenIssue(ctx, db.MemberCanOpenIssueParams{WorkspaceID: issue.WorkspaceID, IssueID: issue.ID, UserID: id})
}

type reviewTransitionOutcome struct {
	fallback          *Actor
	submitted         *db.IssueReview
	deliverySubmitted bool
	hasApprovedReview bool
}

// Called after locking the issue and before enqueueing an assignee. Decisions, handoffs and snapshots commit together.
func (s *IssueService) transitionReview(ctx context.Context, q *db.Queries, actor Actor, before, after db.Issue, delivery ReviewDelivery, decision *ReviewDecision, plan *agentCompletionPlan) (reviewTransitionOutcome, error) {
	var out reviewTransitionOutcome
	workflowID, err := applicableIssueWorkflowID(ctx, q, after.WorkspaceID, after.ProjectID, after.IssueTypeKey)
	if err != nil {
		return out, err
	}
	steps, err := issueWorkflowSteps(ctx, q, after.WorkspaceID, workflowID)
	if err != nil {
		return out, err
	}
	target, ok := findIssueStep(steps, after.StatusKey)
	if !ok {
		return out, ErrStatusNotInWorkflow
	}
	oldWorkflow := workflowID
	projectChanged := before.ProjectID != after.ProjectID
	placementChanged := projectChanged || before.IssueTypeKey != after.IssueTypeKey
	if placementChanged {
		oldWorkflow, err = applicableIssueWorkflowID(ctx, q, before.WorkspaceID, before.ProjectID, before.IssueTypeKey)
		if err != nil {
			return out, err
		}
	}
	workflowChanged := oldWorkflow != workflowID
	if plan == nil && !projectChanged && !workflowChanged && target.StatusKey == before.StatusKey && decision == nil {
		return out, nil
	}
	var automatic *Actor
	if plan == nil {
		if _, run := RunPrincipalFrom(ctx); run && before.StatusKey != after.StatusKey && (target.Category == "done" || target.StatusKey == "in_review") {
			automatic, err = deliveryReviewer(ctx, q, after, steps)
			if err != nil {
				return out, err
			}
			if automatic == nil && target.StatusKey == "in_review" && !after.ParentID.Valid {
				if gate, hasGate := findIssueStep(steps, "in_review"); hasGate && !gate.RequiresReview && gate.Handler.Type == "none" && gate.EffectiveNextStatusKey != nil {
					wsRow, wsErr := issueWorkspace(ctx, q, after.WorkspaceID)
					if wsErr != nil {
						return out, wsErr
					}
					var evidence string
					if NormalizeAgentIssueCompletion(wsRow.AgentIssueCompletion) == AgentIssueCompletionChecked {
						evidence, err = latestFinishedIssueRunEvidence(ctx, q, after.WorkspaceID, after.ID)
						if err != nil {
							return out, err
						}
					}
					if gated, _ := ShouldGateAgentIssueCompletion(wsRow.AgentIssueCompletion, true, false, true, "done", false, evidence); gated {
						revID, _, revErr := resolveAgentCompletionReviewer(ctx, q, after)
						if revErr != nil {
							return out, revErr
						}
						automatic = &Actor{Type: ActorMember, ID: revID}
					}
				}
			}
			if automatic != nil {
				if target.Category == "done" {
					ident := after.ID.String()
					if wsRow, wsErr := issueWorkspace(ctx, q, after.WorkspaceID); wsErr == nil && wsRow.IssuePrefix != "" && after.Number > 0 {
						ident = FormatIssueIdentifier(wsRow.IssuePrefix, after.Number)
					}
					return out, deliveryRequiredError{issue: ident, status: target.StatusKey}
				}
				target.RequiresReview = true
				target.Handler = StepHandler{Type: ActorMember, ID: &automatic.ID}
				if prior, ok := findIssueStep(steps, before.StatusKey); ok && prior.Position < target.Position && reviewReturnTarget(prior) {
					target.BackStatusKey = &prior.StatusKey
				}
			}
		}
	}
	rounds, err := q.ListIssueReviews(ctx, db.ListIssueReviewsParams{WorkspaceID: after.WorkspaceID, IssueID: after.ID})
	if err != nil {
		return out, err
	}
	if workflowChanged {
		oldSteps, err := issueWorkflowSteps(ctx, q, before.WorkspaceID, oldWorkflow)
		if err != nil {
			return out, err
		}
		if abandonsReview(oldSteps, steps, before.StatusKey, target, oldWorkflow, workflowID, rounds) {
			return out, ErrReviewRequired
		}
	}
	if len(rounds) > 0 && rounds[0].State == "pending" {
		prior := rounds[0]
		if plan != nil || decision == nil || before.StatusKey != prior.StatusKey || projectChanged || workflowChanged {
			return out, ErrReviewRequired
		}
		rounds[0], err = signReview(ctx, q, actor, before, prior, target, steps, *decision, s.now())
		if err != nil {
			return out, err
		}
		if decision.State == "returned" && (prior.Automatic || target.Handler.Type == "none") {
			out.fallback = &Actor{Type: prior.ReturnToType, ID: prior.ReturnToID}
		}
	} else if decision != nil {
		return out, ErrReviewConflict
	}
	var invalidate []string
	if workflowChanged {
		// Approval remains attached to this issue while the same workflow governs its delivery.
		for _, r := range rounds {
			if r.State == "approved" && !r.InvalidatedAt.Valid {
				invalidate = append(invalidate, r.StatusKey)
			}
		}
		rounds = nil
	}
	if err := checkReviewPosition(steps, target, workflowID, rounds); err != nil {
		return out, err
	}
	for _, gate := range steps {
		if (target.Position <= gate.Position || target.Category == "closed") && approvedReview(rounds, workflowID, gate.StatusKey) {
			invalidate = append(invalidate, gate.StatusKey)
		}
	}
	if len(invalidate) > 0 {
		if err := q.InvalidateReviewApprovals(ctx, db.InvalidateReviewApprovalsParams{WorkspaceID: after.WorkspaceID, IssueID: after.ID, Keys: invalidate, InvalidatedAt: pgconv.Timestamptz(s.now())}); err != nil {
			return out, err
		}
	}
	for _, step := range steps {
		if !slices.Contains(invalidate, step.StatusKey) && approvedReview(rounds, workflowID, step.StatusKey) {
			out.hasApprovedReview = true
			break
		}
	}
	if decision != nil && decision.State == "approved" {
		out.hasApprovedReview = true
	}
	var latest *db.IssueReview
	if len(rounds) > 0 {
		latest = &rounds[0]
	}
	if plan != nil {
		fallback, submitted, deliverySubmitted, err := submitRedirectedCompletionReview(ctx, q, actor, before, after, workflowID, steps, plan, delivery, latest, s.now())
		out.fallback = fallback
		out.submitted = submitted
		out.deliverySubmitted = deliverySubmitted
		return out, err
	}
	if target.RequiresReview {
		if automatic != nil {
			out.fallback = automatic
		}
		submitted, err := submitReview(ctx, q, actor, before, after, target, workflowID, delivery, latest, decision != nil && decision.State == "approved", automatic != nil, s.now())
		out.submitted = submitted
		out.deliverySubmitted = submitted != nil
		return out, err
	}
	return out, nil
}

func (s *IssueService) notifyReviewRequestedInbox(ctx context.Context, wsID, reviewerID uuid.UUID, issue Issue, actor Actor, summary string, submitted *db.IssueReview) {
	if s.Inbox == nil {
		return
	}
	issueID := issue.ID
	actorID := actor.ID
	details := map[string]any{"status_key": issue.StatusKey}
	var deliveryCommentID, deliveryRunID *uuid.UUID
	if submitted != nil {
		details["review_id"] = submitted.ID
		deliveryCommentID = pgconv.PtrUUID(submitted.SourceCommentID)
		deliveryRunID = pgconv.PtrUUID(submitted.SourceRunID)
	}
	s.Inbox.NotifyBestEffort(ctx, CreateInboxItemInput{
		WorkspaceID:       wsID,
		UserID:            reviewerID,
		IssueID:           &issueID,
		Kind:              "review_requested",
		IssueIdentifier:   issue.Identifier,
		Title:             issue.Title,
		Body:              summary,
		ActorType:         actor.Type,
		ActorID:           &actorID,
		Details:           details,
		DeliveryCommentID: deliveryCommentID,
		DeliveryRunID:     deliveryRunID,
	})
}

// Project switches and workflow edits can move many issues without calling Move. Check those placements before applying the remap.
func planReviewMigration(ctx context.Context, q *db.Queries, ws uuid.UUID, scope workflowIssueScope, oldSteps, newSteps []Step, oldWorkflow, newWorkflow uuid.UUID, remap map[string]string) ([]uuid.UUID, error) {
	if len(scope.issueIDs) == 0 && len(scope.projectIDs) == 0 && !scope.workflowID.Valid {
		return nil, nil
	}
	rows, err := q.ListOpenWorkflowReviewPlacements(ctx, db.ListOpenWorkflowReviewPlacementsParams{
		WorkspaceID: ws, ProjectIds: scope.projectIDs, IssueIds: scope.issueIDs, GoverningWorkflowID: scope.workflowID,
	})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	history, err := q.ListWorkflowReviewRounds(ctx, db.ListWorkflowReviewRoundsParams{WorkspaceID: ws, IssueIds: ids})
	if err != nil {
		return nil, err
	}
	byIssue := make(map[uuid.UUID][]db.IssueReview)
	for _, r := range history {
		byIssue[r.IssueID] = append(byIssue[r.IssueID], r)
	}
	var blocked []string
	var invalidate []uuid.UUID
	for _, row := range rows {
		rounds := byIssue[row.ID]
		key := row.StatusKey
		if mapped, ok := remap[key]; ok {
			key = mapped
		}
		target, exists := findIssueStep(newSteps, key)
		if !exists {
			// Deleting a project detaches its issues without changing their status.
			target.StatusKey = key
		}
		invalid := abandonsReview(oldSteps, newSteps, row.StatusKey, target, oldWorkflow, newWorkflow, rounds)
		for i := range rounds {
			r := &rounds[i]
			if r.State != "approved" || r.InvalidatedAt.Valid {
				continue
			}
			gate, retained := findIssueStep(newSteps, r.StatusKey)
			if oldWorkflow != newWorkflow || r.WorkflowID != newWorkflow || !retained || !gate.RequiresReview || target.Position <= gate.Position {
				invalidate = append(invalidate, r.ID)
				r.InvalidatedAt.Valid = true
			}
		}
		if (row.Category == "done" || row.Category == "closed") && key == row.StatusKey &&
			(len(rounds) == 0 || rounds[0].State != "pending") {
			continue
		}
		if target.RequiresReview && (len(rounds) == 0 || rounds[0].State != "pending" || rounds[0].StatusKey != key) {
			invalid = true
		}
		if len(rounds) > 0 && rounds[0].State == "pending" {
			r := rounds[0]
			next, ok := findIssueStep(newSteps, r.NextStatusKey)
			gateRetained := target.RequiresReview
			if r.Automatic {
				gateRetained = target.StatusKey == "in_review" && !target.RequiresReview && target.Handler.Type == "none"
			}
			if oldWorkflow != newWorkflow || !gateRetained || key != r.StatusKey || !ok || next.Position <= target.Position {
				invalid = true
			}
			if r.BackStatusKey.Valid {
				back, ok := findIssueStep(newSteps, r.BackStatusKey.String)
				if !ok || back.Position >= target.Position || !reviewReturnTarget(back) {
					invalid = true
				}
			}
		}
		oldTarget, _ := findIssueStep(oldSteps, row.StatusKey)
		if !invalid && (oldWorkflow != newWorkflow || key != row.StatusKey || oldTarget.Position != target.Position || !slices.EqualFunc(oldSteps, newSteps, func(a, b Step) bool { return a.StatusKey == b.StatusKey && a.RequiresReview == b.RequiresReview })) {
			invalid = checkReviewPosition(newSteps, target, newWorkflow, rounds) != nil
		}
		if invalid {
			blocked = append(blocked, fmt.Sprint(row.Number))
		}
	}
	if len(blocked) > 0 {
		if len(scope.issueIDs) > 0 {
			return nil, ErrReviewRequired
		}
		return nil, ErrValidation{Field: "reviews", Message: "resolve review placement for issue numbers " + strings.Join(blocked, ", ")}
	}
	return invalidate, nil
}

func applyReviewMigration(ctx context.Context, q *db.Queries, ws uuid.UUID, scope workflowIssueScope, oldSteps, newSteps []Step, oldWorkflow, newWorkflow uuid.UUID, remap map[string]string, now time.Time) error {
	ids, err := planReviewMigration(ctx, q, ws, scope, oldSteps, newSteps, oldWorkflow, newWorkflow, remap)
	if err != nil || len(ids) == 0 {
		return err
	}
	return q.InvalidateReviewRounds(ctx, db.InvalidateReviewRoundsParams{WorkspaceID: ws, Ids: ids, InvalidatedAt: pgconv.Timestamptz(now)})
}
