package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

var (
	ErrStaleNeighbours = errors.New("neighbours no longer identify a slot in the target column")
	errIssueMoveRetry  = errors.New("issue changed before move lock")
)

type IssueMoveInput struct {
	StatusKey         string
	DeferStart        bool
	BeforeID, AfterID *uuid.UUID
	Delivery          ReviewDelivery
	decision          *ReviewDecision
	mergedReviewID    uuid.UUID
}

type IssueMoveResult struct {
	Issue            Issue
	Rebalanced       bool
	CompletionReview *CompletionReviewOutcome
}

func (s *IssueService) Move(ctx context.Context, wsID uuid.UUID, ref string, in IssueMoveInput) (IssueMoveResult, error) {
	if err := DenyChatRunPrincipal(ctx); err != nil {
		return IssueMoveResult{}, err
	}
	actor, err := ActorFromContext(ctx)
	if err != nil {
		return IssueMoveResult{}, err
	}
	principal, run := RunPrincipalFrom(ctx)
	if run && principal.IsGuest {
		return IssueMoveResult{}, RunForbidden("guest run tokens cannot move issues or change issue status")
	}
	if run && in.DeferStart {
		return IssueMoveResult{}, RunForbidden("run token cannot set field \"defer_start\"; only workspace members may defer starting an issue")
	}
	var prClaim *reviewPRClaim
	var result IssueMoveResult
	var queued []db.Run
	var cancelled []archivedRun
	var moved, statusChanged, automaticApproval bool
	var beforeStatus string
	var handoffActor *Actor
	var assignedMemberID, reviewReviewerID *uuid.UUID
	var submittedReview *db.IssueReview
	ctx, inboxHints := WithInboxHints(ctx)
	runMoveTx := func(tx pgx.Tx, exclusiveWorkspace bool) error {
		inboxHints.reset()
		prClaim = nil
		result = IssueMoveResult{}
		queued = nil
		cancelled = nil
		moved, statusChanged, automaticApproval = false, false, false
		beforeStatus = ""
		handoffActor = nil
		assignedMemberID, reviewReviewerID = nil, nil
		submittedReview = nil
		q := s.queries.WithTx(tx)
		if exclusiveWorkspace {
			if err := lockIssueWorkspace(ctx, q, wsID); err != nil {
				return err
			}
		} else {
			if err := lockIssueWorkspaceShare(ctx, q, wsID); err != nil {
				return err
			}
		}
		workspace, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		row, err := LoadIssue(ctx, q, workspace, ref)
		if err != nil {
			return err
		}
		preLockStatus := row.StatusKey
		preLockProject := row.ProjectID
		preLockType := row.IssueTypeKey
		_, isSettling := ctx.Value(settlingCompletionContextKey{}).(settlingCompletionRun)
		if isSettling {
			currentCategory, err := q.GetIssueStatusCategory(ctx, db.GetIssueStatusCategoryParams{WorkspaceID: wsID, Key: row.StatusKey})
			if err != nil {
				return err
			}
			if currentCategory == "done" || currentCategory == "closed" {
				if err := fenceAndClearPendingCompletion(ctx, q, wsID, row.ID, false, s.now); err != nil {
					return err
				}
				result.Issue, err = readIssueDetailWithAttachments(ctx, q, workspace.IssuePrefix, row)
				return err
			}
		}
		if run && !principal.IsChiefOfStaff && row.ID != principal.IssueID {
			if principal.WorkspaceID != wsID {
				return runWorkspaceForbidden(principal.WorkspaceID)
			}
			// On a sub-issue of its own issue a squad leader run may only cancel; finishing it stays with its assignee.
			isDirectChild := principal.Scope == "issue" && principal.IssueID != uuid.Nil &&
				row.ParentID.Valid && row.ParentID.Bytes == principal.IssueID
			if !isDirectChild {
				return runOtherIssueForbidden(ctx, q, workspace, principal, row, "move")
			}
			bound := runBoundIssueIdentifier(ctx, q, workspace, principal)
			targetIdent := FormatIssueIdentifier(workspace.IssuePrefix, row.Number)
			if !runManagesChild(principal, row) {
				return RunForbidden(fmt.Sprintf("run token is bound to issue %s and cannot move sub-issue %s; only a squad leader run on %s may cancel a direct sub-issue, while %s's own assignee run must update or complete %s", bound, targetIdent, bound, targetIdent, targetIdent))
			}
			if in.Delivery.CommentID != nil {
				return RunForbidden(fmt.Sprintf("run token is bound to issue %s and cannot submit a review delivery on sub-issue %s; a squad leader run on %s may only move a direct sub-issue to a closed status such as cancelled without --review-comment, while %s's own assignee run must deliver %s", bound, targetIdent, bound, targetIdent, targetIdent))
			}
			category, err := q.GetIssueStatusCategory(ctx, db.GetIssueStatusCategoryParams{WorkspaceID: wsID, Key: in.StatusKey})
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if err != nil || category != "closed" {
				return RunForbidden(fmt.Sprintf("run token is bound to issue %s and cannot move sub-issue %s to %q; a squad leader run on %s may only move a direct sub-issue to a closed status (for example \"baton issue status %s cancelled\"), while %s's own assignee run must advance or complete %s", bound, targetIdent, in.StatusKey, bound, targetIdent, targetIdent, targetIdent))
			}
		}
		if in.mergedReviewID != uuid.Nil {
			history, err := q.ListIssueReviews(ctx, db.ListIssueReviewsParams{WorkspaceID: wsID, IssueID: row.ID})
			if err != nil {
				return err
			}
			if len(history) == 0 || history[0].ID != in.mergedReviewID || !history[0].Automatic || history[0].StatusKey != row.StatusKey {
				return ErrReviewConflict
			}
			merged, err := allPRsMerged(ctx, q, row)
			if err != nil {
				return err
			}
			if !merged {
				return ErrReviewConflict
			}
			if history[0].State == "pending" {
				in.decision = &ReviewDecision{ID: history[0].ID, State: "approved", merged: true}
			} else if !history[0].WaitingForMerge {
				return ErrReviewConflict
			}
		}
		if in.decision != nil {
			r, err := q.GetIssueReview(ctx, db.GetIssueReviewParams{WorkspaceID: wsID, IssueID: row.ID, ID: in.decision.ID})
			if err != nil {
				return issueLookupError("read review round", err)
			}
			if reviewProcessing(r, s.now()) && !in.decision.merged {
				return ErrReviewConflict
			}
			if actor.Type != ActorMember {
				return ErrReviewForbidden
			}
			if in.decision.State == "cancelled" {
				allowed, err := canCancelReview(ctx, q, wsID, actor, row, r)
				if err != nil {
					return err
				}
				if !allowed {
					return ErrReviewForbidden
				}
			} else if err := authorizeReviewSigner(ctx, q, actor, r); err != nil {
				return err
			}
			if r.State != "pending" {
				if r.Automatic {
					return ErrReviewConflict
				}
				history, err := q.ListIssueReviews(ctx, db.ListIssueReviewsParams{WorkspaceID: wsID, IssueID: row.ID})
				if err != nil {
					return err
				}
				if len(history) == 0 || history[0].ID != r.ID || r.InvalidatedAt.Valid {
					return ErrReviewConflict
				}
				if r.State != in.decision.State || r.DecisionBy != pgconv.UUID(actor.ID) {
					return ErrReviewConflict
				}
				result.Issue, err = readIssueDetailWithAttachments(ctx, q, workspace.IssuePrefix, row)
				return err
			}
			automaticApproval = r.Automatic && in.decision.State == "approved"
			if automaticApproval && !in.decision.merged {
				prClaim, err = s.claimReviewPR(ctx, q, row, r, in.decision.ApproveOnly)
				if err != nil || prClaim != nil {
					return err
				}
			}
		}
		completionPlan, err := planAgentIssueCompletion(ctx, q, workspace, row, IssueInput{StatusKey: &in.StatusKey})
		if err != nil {
			return err
		}
		effectiveStatusKey := in.StatusKey
		if completionPlan != nil && !completionPlan.deferToRun {
			effectiveStatusKey = completionPlan.redirectStatusKey
		}
		target, step, _, statusErr := s.issueUpdateStatus(ctx, tx, q, row, IssueInput{StatusKey: &effectiveStatusKey})
		if (completionPlan == nil || completionPlan.deferToRun) && run && !principal.IsChiefOfStaff && !row.ParentID.Valid && row.StatusKey != in.StatusKey {
			if errors.Is(statusErr, ErrStatusNotInWorkflow) {
				category, err := q.GetIssueStatusCategory(ctx, db.GetIssueStatusCategoryParams{WorkspaceID: wsID, Key: in.StatusKey})
				if err != nil {
					return err
				}
				if category == "done" {
					steps, err := ApplicableIssueSteps(ctx, q, wsID, row.ProjectID, row.IssueTypeKey)
					if err != nil {
						return err
					}
					return runTopLevelDoneForbidden(FormatIssueIdentifier(workspace.IssuePrefix, row.Number), in.StatusKey, steps)
				}
			}
			if statusErr == nil && step.Category == "done" {
				steps, err := ApplicableIssueSteps(ctx, q, wsID, row.ProjectID, row.IssueTypeKey)
				if err != nil {
					return err
				}
				gate, ok := findIssueStep(steps, "in_review")
				if !ok || gate.RequiresReview || gate.Handler.Type != "none" {
					return runTopLevelDoneForbidden(FormatIssueIdentifier(workspace.IssuePrefix, row.Number), in.StatusKey, steps)
				}
			}
		}
		if statusErr != nil {
			return statusErr
		}
		if completionPlan != nil && completionPlan.deferToRun {
			if _, err := validatedReviewText(in.Delivery.Summary, "review_summary", false); err != nil {
				return err
			}
			row, err = q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: wsID, ID: row.ID})
			if err != nil {
				return issueLookupError("lock issue for deferred completion", err)
			}
			if !exclusiveWorkspace && (row.StatusKey != preLockStatus || row.ProjectID != preLockProject || row.IssueTypeKey != preLockType) {
				return errIssueMoveRetry
			}
			if run && principal.WorkflowStep != "" && principal.WorkflowStep != row.StatusKey && !runManagesChild(principal, row) {
				return ErrWorkflowStepMoved
			}
			_, cErr := reviewDeliveryComment(ctx, q, row, in.Delivery.CommentID)
			if cErr != nil {
				if errors.Is(cErr, pgx.ErrNoRows) {
					if in.Delivery.CommentID != nil {
						return invalidReviewDelivery()
					}
				} else {
					return fmt.Errorf("read run delivery comment: %w", cErr)
				}
			}
			if _, err := resolveIssueRunTrigger(ctx, q, actor, &row, &row, Step{}, issueTriggerOptions{
				checkOwner: true, pendingCompletionStatusKey: &target,
			}, s.now); err != nil {
				return err
			}
			deliverySubmitted := cErr == nil || strings.TrimSpace(in.Delivery.Summary) != ""
			issue, err := readIssueDetailWithAttachments(ctx, q, workspace.IssuePrefix, row)
			if err != nil {
				return err
			}
			result = IssueMoveResult{
				Issue: issue,
				CompletionReview: &CompletionReviewOutcome{
					Rule:               completionPlan.rule,
					RequestedStatusKey: target,
					StatusKey:          row.StatusKey,
					Pending:            true,
					Reviewer: CompletionReviewer{
						Type: ActorMember,
						ID:   completionPlan.reviewerID,
						Name: completionPlan.reviewerName,
					},
					DeliverySubmitted: deliverySubmitted,
					NextStep:          formatPendingCompletionNextStep(issue.Identifier, target, completionPlan.reviewerName, completionPlan.reviewerID),
				},
			}
			return nil
		}
		column, err := q.IssueColumnPositions(ctx, db.IssueColumnPositionsParams{WorkspaceID: wsID, StatusKey: target})
		if err != nil {
			return fmt.Errorf("read issue column: %w", err)
		}
		current := issueColumnIndex(column, row.ID)
		if current >= 0 {
			column = slices.Delete(column, current, current+1)
		}
		memberDelivery := !run && in.StatusKey == row.StatusKey && (in.Delivery.CommentID != nil || strings.TrimSpace(in.Delivery.Summary) != "")
		slot := current
		if target != row.StatusKey || (!run && (!memberDelivery || in.BeforeID != nil || in.AfterID != nil)) {
			slot, err = issueMoveSlot(column, in)
			if err != nil {
				return err
			}
		}

		ids := []uuid.UUID{row.ID}
		var before, after *float64
		if (!run || current != slot) && slot > 0 {
			before = &column[slot-1].Position
			ids = append(ids, column[slot-1].ID)
		}
		if (!run || current != slot) && slot < len(column) {
			after = &column[slot].Position
			ids = append(ids, column[slot].ID)
		}
		position, fits := Between(before, after)
		rebalance := current != slot && !fits
		if rebalance {
			ids = make([]uuid.UUID, 1, len(column)+1)
			ids[0] = row.ID
			for _, card := range column {
				ids = append(ids, card.ID)
			}
		}
		if _, err := q.LockIssueSet(ctx, db.LockIssueSetParams{WorkspaceID: wsID, Ids: ids}); err != nil {
			return fmt.Errorf("lock issues for move: %w", err)
		}
		// Plain PATCH can edit the assignee while the workspace lock is held.
		row, err = q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: wsID, ID: row.ID})
		if err != nil {
			return issueLookupError("read locked issue for move", err)
		}
		if !exclusiveWorkspace && (row.StatusKey != preLockStatus || row.ProjectID != preLockProject || row.IssueTypeKey != preLockType) {
			return errIssueMoveRetry
		}
		if run && target != row.StatusKey && principal.WorkflowStep != "" && principal.WorkflowStep != row.StatusKey && !runManagesChild(principal, row) {
			return ErrWorkflowStepMoved
		}
		var completionOutcome *CompletionReviewOutcome
		if current != slot || target != row.StatusKey || completionPlan != nil {
			if rebalance {
				position, err = rebalanceIssueColumn(ctx, q, wsID, target, column, row.ID, slot)
				if err != nil {
					return err
				}
			}
			previous := row
			beforeStatus = row.StatusKey
			moved = true
			statusChanged = target != row.StatusKey
			row.StatusKey = target
			var fallback *Actor
			if statusChanged || completionPlan != nil {
				revOut, err := s.transitionReview(ctx, q, actor, previous, row, in.Delivery, in.decision, completionPlan)
				if err != nil {
					return err
				}
				fallback = revOut.fallback
				submittedReview = revOut.submitted
				row.SelfCompleted = !row.ParentID.Valid && NextIssueSelfCompleted(previous.SelfCompleted, run, statusChanged, actor.Type, step.Category, revOut.hasApprovedReview)
				if fallback != nil {
					setIssueAssignee(&row, fallback)
					if run && fallback.Type == ActorMember {
						reviewReviewerID = &fallback.ID
					}
				}
				if step.RequiresReview && step.Handler.ID != nil {
					rid := *step.Handler.ID
					reviewReviewerID = &rid
				}
				if completionPlan != nil {
					identifier := FormatIssueIdentifier(workspace.IssuePrefix, row.Number)
					completionOutcome = &CompletionReviewOutcome{
						Rule:               completionPlan.rule,
						RequestedStatusKey: completionPlan.requestedStatusKey,
						StatusKey:          target,
						Reviewer: CompletionReviewer{
							Type: ActorMember,
							ID:   completionPlan.reviewerID,
							Name: completionPlan.reviewerName,
						},
						DeliverySubmitted: revOut.deliverySubmitted,
						NextStep:          formatCompletionNextStep(identifier, completionPlan.rule, completionPlan.reviewerName, completionPlan.reviewerID, revOut.deliverySubmitted),
					}
				}
			}
			trigger, err := resolveIssueRunTrigger(ctx, q, actor, &previous, &row, step, issueTriggerOptions{
				setsAssignee:           fallback != nil || automaticApproval || in.mergedReviewID != uuid.Nil,
				checkOwner:             statusChanged || completionPlan != nil,
				clearPendingCompletion: true,
			}, s.now)
			if err != nil {
				return err
			}
			row, err = q.MoveIssue(ctx, db.MoveIssueParams{
				WorkspaceID: wsID, ID: row.ID, StatusKey: target, Position: position,
				AssigneeType: row.AssigneeType, AssigneeID: row.AssigneeID, SelfCompleted: row.SelfCompleted, UpdatedAt: s.now(),
			})
			if err != nil {
				return fmt.Errorf("move issue: %w", err)
			}
			if err := autoSubscribeIssueUpdate(ctx, q, previous, row, row.UpdatedAt); err != nil {
				return err
			}
			if row.AssigneeType.String == ActorMember && row.AssigneeID.Valid &&
				(previous.AssigneeType != row.AssigneeType || previous.AssigneeID != row.AssigneeID) {
				mid := uuid.UUID(row.AssigneeID.Bytes)
				assignedMemberID = &mid
			}
			queued, err = trigger.persistIssueUpdate(ctx, q, previous, &row, step.Category, in.DeferStart)
			if err != nil {
				return err
			}
			cancelled = trigger.cancelled
			handoffActor = trigger.handoff
			change := IssueActivityContext{Handoff: trigger.handoff}
			if reviewReviewerID != nil {
				change.SkipProjectInbox = []uuid.UUID{*reviewReviewerID}
			}
			if err := RecordIssueActivities(ctx, q, actor, &previous, row, change); err != nil {
				return err
			}
		}
		issue, err := readIssueDetailWithAttachments(ctx, q, workspace.IssuePrefix, row)
		if err != nil {
			return err
		}
		result = IssueMoveResult{Issue: issue, Rebalanced: rebalance, CompletionReview: completionOutcome}
		if run && !statusChanged && completionPlan == nil {
			if err := fenceAndClearPendingCompletion(ctx, q, wsID, row.ID, step.Category != "done", s.now); err != nil {
				return err
			}
			if !isSettling {
				submittedReview, err = s.resubmitRunReview(ctx, q, row, principal, in.Delivery.CommentID)
			}
		} else if memberDelivery && !statusChanged {
			submittedReview, err = s.resubmitMemberReview(ctx, q, row, actor, in.Delivery)
		}
		if submittedReview != nil {
			reviewReviewerID = &submittedReview.ReviewerID
		}
		return err
	}
	// Review signing and explicit neighbour-slot reordering serialize on the workspace lock;
	// ordinary status moves run concurrently under FOR SHARE and retry exclusively on race.
	needExclusive := in.decision != nil || in.mergedReviewID != uuid.Nil || in.BeforeID != nil || in.AfterID != nil
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		return runMoveTx(tx, needExclusive)
	})
	if errors.Is(err, errIssueMoveRetry) {
		err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			return runMoveTx(tx, true)
		})
	}
	if err == nil && prClaim != nil {
		return s.finishReviewPR(ctx, actor, prClaim, *in.decision)
	}
	if err == nil && (moved || submittedReview != nil) {
		if moved {
			s.publish(wsID, actor, EventIssueUpdated, result.Issue)
		}
		s.publishSupersededIssueRuns(actor, cancelled)
		for _, r := range queued {
			s.Runs.publishQueued(actor, r)
		}
		if statusChanged || submittedReview != nil {
			s.publish(wsID, actor, EventActivityCreated, result.Issue.ID)
		}
		s.publishInboxHints(actor, inboxHints)
		if statusChanged {
			s.Runs.checkChangedIssueDependencies(ctx, wsID, actor, []uuid.UUID{result.Issue.ID})
			s.Runs.checkJoinedParentWakeup(ctx, wsID, actor, result.Issue)
		}
		if result.Rebalanced {
			s.publish(wsID, actor, EventIssuePositionsChanged, result.Issue.StatusKey)
		}
		var alreadyNotified []uuid.UUID
		if s.Inbox != nil {
			issueID := result.Issue.ID
			actorID := actor.ID
			if reviewReviewerID != nil && !(actor.Type == ActorMember && actor.ID == *reviewReviewerID) {
				alreadyNotified = append(alreadyNotified, *reviewReviewerID)
				s.notifyReviewRequestedInbox(ctx, wsID, *reviewReviewerID, result.Issue, actor, in.Delivery.Summary, submittedReview)
			} else if assignedMemberID != nil && !(actor.Type == ActorMember && actor.ID == *assignedMemberID) {
				alreadyNotified = append(alreadyNotified, *assignedMemberID)
				s.Inbox.NotifyBestEffort(ctx, CreateInboxItemInput{
					WorkspaceID:     wsID,
					UserID:          *assignedMemberID,
					IssueID:         &issueID,
					Kind:            "issue_assigned",
					IssueIdentifier: result.Issue.Identifier,
					Title:           result.Issue.Title,
					Body:            result.Issue.Description,
					ActorType:       actor.Type,
					ActorID:         &actorID,
					Details:         map[string]any{"status_key": result.Issue.StatusKey},
				})
			}
		}
		if statusChanged {
			s.notifyBlockedInbox(ctx, wsID, result.Issue, beforeStatus, actor, alreadyNotified...)
			if s.Autopilots != nil {
				s.Autopilots.OnIssueStatusChanged(ctx, wsID, actor, beforeStatus, result.Issue, handoffActor, queued)
			}
		}
	}
	return result, err
}

func issueColumnIndex(column []db.IssueColumnPositionsRow, id uuid.UUID) int {
	return slices.IndexFunc(column, func(card db.IssueColumnPositionsRow) bool { return card.ID == id })
}

// issueMoveSlot validates anchors in the target column's board order with the moved issue removed.
// When both anchors are present, before must precede after, and the slot is directly below before.
func issueMoveSlot(column []db.IssueColumnPositionsRow, in IssueMoveInput) (int, error) {
	slot := 0
	if in.BeforeID != nil {
		index := issueColumnIndex(column, *in.BeforeID)
		if index < 0 {
			return 0, ErrStaleNeighbours
		}
		slot = index + 1
	}
	if in.AfterID != nil {
		index := issueColumnIndex(column, *in.AfterID)
		if index < 0 || (in.BeforeID != nil && index < slot) {
			return 0, ErrStaleNeighbours
		}
		if in.BeforeID == nil {
			slot = index
		}
	}
	return slot, nil
}

// rebalanceIssueColumn requires the workspace, target status and affected issues to be locked.
func rebalanceIssueColumn(ctx context.Context, q *db.Queries, wsID uuid.UUID, statusKey string, column []db.IssueColumnPositionsRow, movedID uuid.UUID, slot int) (float64, error) {
	ordered := make([]uuid.UUID, len(column)+1)
	ordered[slot] = movedID
	for i, card := range column[:slot] {
		ordered[i] = card.ID
	}
	for i, card := range column[slot:] {
		ordered[slot+1+i] = card.ID
	}
	if err := q.RebalanceIssueColumn(ctx, db.RebalanceIssueColumnParams{
		WorkspaceID: wsID, StatusKey: statusKey, OrderedIds: ordered, MovedID: pgconv.UUID(movedID),
	}); err != nil {
		return 0, fmt.Errorf("rebalance issue column: %w", err)
	}
	return float64(slot) * issuePositionStep, nil
}

func runTopLevelDoneForbidden(ident, statusKey string, steps []Step) error {
	if gate, ok := findIssueStep(steps, "in_review"); ok {
		if gate.RequiresReview {
			return RunForbidden(fmt.Sprintf("run token bound to issue %s cannot move %s directly to %q because the workflow requires a review at in_review; post the delivery as a comment, then run \"baton issue status %s in_review --review-comment <comment-id>\"", ident, ident, statusKey, ident))
		}
		return RunForbidden(fmt.Sprintf("run token bound to issue %s cannot move %s directly to %q because in_review has a configured handler in this workflow; post the delivery as a comment, then run \"baton issue status %s in_review\"", ident, ident, statusKey, ident))
	}
	return RunForbidden(fmt.Sprintf("run token bound to issue %s cannot move top-level issue %s directly to %q because this workflow has no unreviewed in_review step; post the delivery as a comment so a workspace member or the Chief of Staff agent can complete %s", ident, ident, statusKey, ident))
}
