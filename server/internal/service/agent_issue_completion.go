package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

var ErrAgentCompletionReviewRequired = errors.New("agent issue completion requires member review")

type AgentCompletionReviewRequiredError struct {
	IssueIdentifier string
	Rule            string
	ReviewerID      uuid.UUID
	ReviewerName    string
}

func (e *AgentCompletionReviewRequiredError) Error() string {
	reviewer := fmt.Sprintf("member:%s", e.ReviewerID)
	if e.ReviewerName != "" {
		reviewer = fmt.Sprintf("%s (member:%s)", e.ReviewerName, e.ReviewerID)
	}
	return fmt.Sprintf(
		"workspace rule agent_issue_completion=%s requires member review before closing %s, and this workflow has no in_review step; reviewer is %s: post a delivery comment (baton comment add %s --body \"...\" or baton_add_comment) and assign the issue to member:%s (baton issue assign %s --member %s or baton_assign_issue)",
		e.Rule, e.IssueIdentifier, reviewer, e.IssueIdentifier, e.ReviewerID, e.IssueIdentifier, e.ReviewerID,
	)
}

func (e *AgentCompletionReviewRequiredError) Unwrap() error {
	return ErrAgentCompletionReviewRequired
}

type CompletionReviewer struct {
	Type string    `json:"type"`
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type CompletionReviewOutcome struct {
	Rule               string             `json:"rule"`
	RequestedStatusKey string             `json:"requested_status_key"`
	StatusKey          string             `json:"status_key"`
	Reviewer           CompletionReviewer `json:"reviewer"`
	DeliverySubmitted  bool               `json:"delivery_submitted"`
	NextStep           string             `json:"next_step"`
}

// ShouldGateAgentIssueCompletion reports whether workspace completion policy
// intercepts a run token moving a top-level issue into a done status when no
// member review already applies.
func ShouldGateAgentIssueCompletion(level string, isRun, isSubIssue, statusChanged bool, targetCategory string, memberReviewApplies bool, latestFinishedRunEvidence string) (bool, string) {
	if !isRun || isSubIssue || !statusChanged || targetCategory != "done" || memberReviewApplies {
		return false, ""
	}
	switch NormalizeAgentIssueCompletion(level) {
	case AgentIssueCompletionChecked:
		if latestFinishedRunEvidence == RunEvidenceChecked {
			return false, ""
		}
		return true, AgentIssueCompletionChecked
	case AgentIssueCompletionReviewed:
		return true, AgentIssueCompletionReviewed
	default:
		return false, ""
	}
}

// NextIssueSelfCompleted computes issues.self_completed across status and field edits.
func NextIssueSelfCompleted(current, isRun, statusChanged bool, actorType, targetCategory string, hasApprovedReview bool) bool {
	if !statusChanged {
		return current
	}
	if targetCategory != "done" {
		return false
	}
	return isRun && actorType == ActorAgent && !hasApprovedReview
}

func hasApprovedWorkflowReview(rounds []db.IssueReview, workflowID uuid.UUID, steps []Step) bool {
	for _, step := range steps {
		if approvedReview(rounds, workflowID, step.StatusKey) {
			return true
		}
	}
	return false
}

type agentCompletionPlan struct {
	rule               string
	requestedStatusKey string
	redirectStatusKey  string
	reviewerID         uuid.UUID
	reviewerName       string
}

func formatCompletionNextStep(identifier, rule, reviewerName string, reviewerID uuid.UUID, deliverySubmitted bool) string {
	reviewer := fmt.Sprintf("member:%s", reviewerID)
	if reviewerName != "" {
		reviewer = fmt.Sprintf("%s (member:%s)", reviewerName, reviewerID)
	}
	reason := fmt.Sprintf("Workspace rule agent_issue_completion=%s requires member review before closing %s", rule, identifier)
	if rule == AgentIssueCompletionChecked {
		reason = fmt.Sprintf("Workspace rule agent_issue_completion=checked moved %s to in_review for %s because no finished run on this issue has checked evidence", identifier, reviewer)
	} else {
		reason = fmt.Sprintf("Workspace rule agent_issue_completion=reviewed moved %s to in_review for %s", identifier, reviewer)
	}
	if deliverySubmitted {
		return fmt.Sprintf(
			"%s with your delivery attached. To revise the delivery before review, post a new comment with 'baton comment add %s --body \"...\"' (or baton_add_comment) and run 'baton issue status %s in_review --review-comment <comment-id>' (or baton_move_issue with status_key=\"in_review\" and review_comment_id).",
			reason, identifier, identifier,
		)
	}
	return fmt.Sprintf(
		"%s. Post a delivery comment with 'baton comment add %s --body \"...\"' (or baton_add_comment) and attach it with 'baton issue status %s in_review --review-comment <comment-id>' (or baton_move_issue with status_key=\"in_review\" and review_comment_id).",
		reason, identifier, identifier,
	)
}

func latestFinishedIssueRunEvidence(ctx context.Context, q *db.Queries, wsID, issueID uuid.UUID) (string, error) {
	row, err := q.GetLatestFinishedIssueRunEvidence(ctx, db.GetLatestFinishedIssueRunEvidenceParams{
		WorkspaceID: wsID,
		IssueID:     issueID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read latest finished issue run evidence: %w", err)
	}
	return row.Evidence, nil
}

const maxRunChainHops = 32

func resolveRunChainTriggerMember(ctx context.Context, q *db.Queries, wsID, startRunID uuid.UUID) (uuid.UUID, error) {
	if startRunID == uuid.Nil {
		return uuid.Nil, nil
	}
	visited := make(map[uuid.UUID]bool, 8)
	curID := startRunID
	for range maxRunChainHops {
		if curID == uuid.Nil || visited[curID] {
			break
		}
		visited[curID] = true
		r, err := q.GetRunInternal(ctx, db.GetRunInternalParams{WorkspaceID: wsID, ID: curID})
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, nil
		}
		if err != nil {
			return uuid.Nil, fmt.Errorf("read run chain step: %w", err)
		}
		if r.TriggeredByType == ActorMember && r.TriggeredByID != uuid.Nil {
			return r.TriggeredByID, nil
		}
		switch {
		case r.ParentRunID.Valid && !visited[r.ParentRunID.Bytes]:
			curID = r.ParentRunID.Bytes
			continue
		case r.RetryOfRunID.Valid && !visited[r.RetryOfRunID.Bytes]:
			curID = r.RetryOfRunID.Bytes
			continue
		case r.RoutedFromRunID.Valid && !visited[r.RoutedFromRunID.Bytes]:
			curID = r.RoutedFromRunID.Bytes
			continue
		}
		if r.WakeupID.Valid {
			w, wErr := q.GetWakeup(ctx, db.GetWakeupParams{WorkspaceID: wsID, ID: r.WakeupID.Bytes})
			if wErr != nil && !errors.Is(wErr, pgx.ErrNoRows) {
				return uuid.Nil, fmt.Errorf("read wakeup in run chain: %w", wErr)
			}
			if wErr == nil {
				if w.CreatorUserID.Valid && w.CreatorUserID.Bytes != uuid.Nil {
					return w.CreatorUserID.Bytes, nil
				}
				if w.CreatedByType == ActorMember && w.CreatedByID != uuid.Nil {
					return w.CreatedByID, nil
				}
				if w.CreatedRunID.Valid && !visited[w.CreatedRunID.Bytes] {
					curID = w.CreatedRunID.Bytes
					continue
				}
			}
		}
		srcRunID, sErr := q.GetRunInitialSourceRunID(ctx, db.GetRunInitialSourceRunIDParams{WorkspaceID: wsID, RunID: r.ID})
		if sErr != nil && !errors.Is(sErr, pgx.ErrNoRows) {
			return uuid.Nil, fmt.Errorf("read run input source run: %w", sErr)
		}
		if sErr == nil && srcRunID.Valid && !visited[srcRunID.Bytes] {
			curID = srcRunID.Bytes
			continue
		}
		if r.AppUserID.Valid && r.AppUserID.Bytes != uuid.Nil {
			return r.AppUserID.Bytes, nil
		}
		break
	}
	return uuid.Nil, nil
}

// resolveAgentCompletionReviewer selects a member reviewer in fallback order:
// issue owner -> member creator -> run-chain triggering member -> project lead -> workspace owner.
// Every candidate must be able to open the issue.
func resolveAgentCompletionReviewer(ctx context.Context, q *db.Queries, issue db.Issue) (uuid.UUID, string, error) {
	checked := make(map[uuid.UUID]bool, 6)
	tryCandidate := func(id uuid.UUID) (bool, string, error) {
		if id == uuid.Nil || checked[id] {
			return false, "", nil
		}
		checked[id] = true
		ok, err := reviewerCanOpenIssue(ctx, q, issue, id)
		if err != nil {
			return false, "", err
		}
		if !ok {
			return false, "", nil
		}
		profile, err := q.GetMemberProfile(ctx, db.GetMemberProfileParams{WorkspaceID: issue.WorkspaceID, UserID: id})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return false, "", fmt.Errorf("read reviewer profile: %w", err)
		}
		return true, profile.Name, nil
	}

	if issue.OwnerID.Valid {
		if ok, name, err := tryCandidate(issue.OwnerID.Bytes); err != nil || ok {
			return issue.OwnerID.Bytes, name, err
		}
	}
	if issue.CreatorType == ActorMember {
		if ok, name, err := tryCandidate(issue.CreatorID); err != nil || ok {
			return issue.CreatorID, name, err
		}
	}
	if principal, fromRun := RunPrincipalFrom(ctx); fromRun && principal.RunID != uuid.Nil {
		triggerMember, err := resolveRunChainTriggerMember(ctx, q, issue.WorkspaceID, principal.RunID)
		if err != nil {
			return uuid.Nil, "", err
		}
		if ok, name, err := tryCandidate(triggerMember); err != nil || ok {
			return triggerMember, name, err
		}
	}
	if issue.ProjectID.Valid {
		proj, err := q.GetProject(ctx, db.GetProjectParams{WorkspaceID: issue.WorkspaceID, ID: issue.ProjectID.Bytes})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, "", fmt.Errorf("read issue project for reviewer: %w", err)
		}
		if err == nil && proj.LeadType.String == ActorMember && proj.LeadID.Valid {
			if ok, name, err := tryCandidate(proj.LeadID.Bytes); err != nil || ok {
				return proj.LeadID.Bytes, name, err
			}
		}
	}
	owners, err := q.ListWorkspaceOwnerUserIDs(ctx, issue.WorkspaceID)
	if err != nil {
		return uuid.Nil, "", fmt.Errorf("list workspace owners for reviewer: %w", err)
	}
	for _, ownerID := range owners {
		if ok, name, err := tryCandidate(ownerID); err != nil || ok {
			return ownerID, name, err
		}
	}
	return uuid.Nil, "", ErrReviewRequired
}

// planAgentIssueCompletion runs while the workspace lock is held and before
// locking issue_statuses or issues, so redirecting done -> in_review locks only
// the effective target status and target column.
func planAgentIssueCompletion(ctx context.Context, q *db.Queries, workspace db.Workspace, before db.Issue, in IssueInput) (*agentCompletionPlan, error) {
	_, isRun := RunPrincipalFrom(ctx)
	if !isRun || in.StatusKey == nil || *in.StatusKey == before.StatusKey {
		return nil, nil
	}
	parentID := before.ParentID
	if in.ParentID != nil {
		parentID = *in.ParentID
	}
	if parentID.Valid {
		return nil, nil
	}
	level := NormalizeAgentIssueCompletion(workspace.AgentIssueCompletion)
	if level == AgentIssueCompletionAllowed {
		return nil, nil
	}

	candidate := before
	if in.ProjectID != nil {
		candidate.ProjectID = *in.ProjectID
	}
	if in.IssueTypeKey != nil {
		candidate.IssueTypeKey = *in.IssueTypeKey
	}
	if in.OwnerID != nil {
		candidate.OwnerID = *in.OwnerID
	}

	workflowID, err := applicableIssueWorkflowID(ctx, q, workspace.ID, candidate.ProjectID, candidate.IssueTypeKey)
	if err != nil {
		return nil, nil
	}
	steps, err := issueWorkflowSteps(ctx, q, workspace.ID, workflowID)
	if err != nil {
		return nil, nil
	}
	requestedKey := *in.StatusKey
	requestedStep, ok := findIssueStep(steps, requestedKey)
	if !ok || requestedStep.Category != "done" {
		return nil, nil
	}

	rounds, err := q.ListIssueReviews(ctx, db.ListIssueReviewsParams{WorkspaceID: workspace.ID, IssueID: before.ID})
	if err != nil {
		return nil, err
	}
	if len(rounds) > 0 && rounds[0].State == "pending" {
		return nil, nil
	}
	memberReviewApplies := slices.ContainsFunc(steps, func(s Step) bool {
		return s.RequiresReview && s.StatusKey != requestedStep.StatusKey && s.Position < requestedStep.Position
	})
	if !memberReviewApplies {
		existing, err := deliveryReviewer(ctx, q, candidate, steps)
		if err != nil {
			return nil, err
		}
		memberReviewApplies = existing != nil
	}
	if memberReviewApplies {
		return nil, nil
	}

	var evidence string
	if level == AgentIssueCompletionChecked {
		evidence, err = latestFinishedIssueRunEvidence(ctx, q, workspace.ID, before.ID)
		if err != nil {
			return nil, err
		}
	}
	gated, rule := ShouldGateAgentIssueCompletion(level, true, false, true, requestedStep.Category, false, evidence)
	if !gated {
		return nil, nil
	}

	reviewerID, reviewerName, err := resolveAgentCompletionReviewer(ctx, q, candidate)
	if err != nil {
		return nil, err
	}
	identifier := FormatIssueIdentifier(workspace.IssuePrefix, before.Number)
	gate, hasInReview := findIssueStep(steps, "in_review")
	if !hasInReview || gate.RequiresReview || gate.Handler.Type != "none" || gate.EffectiveNextStatusKey == nil || gate.Position >= requestedStep.Position {
		return nil, &AgentCompletionReviewRequiredError{
			IssueIdentifier: identifier,
			Rule:            rule,
			ReviewerID:      reviewerID,
			ReviewerName:    reviewerName,
		}
	}
	return &agentCompletionPlan{
		rule:               rule,
		requestedStatusKey: requestedKey,
		redirectStatusKey:  gate.StatusKey,
		reviewerID:         reviewerID,
		reviewerName:       reviewerName,
	}, nil
}

func submitRedirectedCompletionReview(ctx context.Context, q *db.Queries, actor Actor, before, after db.Issue, workflowID uuid.UUID, steps []Step, plan *agentCompletionPlan, delivery ReviewDelivery, latest *db.IssueReview, now time.Time) (*Actor, *db.IssueReview, bool, error) {
	gate, ok := findIssueStep(steps, plan.redirectStatusKey)
	if !ok {
		return nil, nil, false, ErrStatusNotInWorkflow
	}
	summary, err := validatedReviewText(delivery.Summary, "review_summary", false)
	if err != nil {
		return nil, nil, false, err
	}
	var backStatus *string
	if prior, ok := findIssueStep(steps, before.StatusKey); ok && prior.Position < gate.Position && reviewReturnTarget(prior) {
		backStatus = &prior.StatusKey
	}
	p := db.CreateIssueReviewParams{
		Automatic:       true,
		WorkspaceID:     after.WorkspaceID,
		IssueID:         after.ID,
		WorkflowID:      workflowID,
		StatusKey:       gate.StatusKey,
		ReviewerID:      plan.reviewerID,
		StepCriteria:    gate.Instructions,
		IssueCriteria:   after.AcceptanceCriteria,
		SubmittedByType: actor.Type,
		SubmittedByID:   actor.ID,
		ReturnToType:    actor.Type,
		ReturnToID:      actor.ID,
		Delivery:        summary,
		NextStatusKey:   plan.requestedStatusKey,
		BackStatusKey:   pgconv.TextPtr(backStatus),
		SubmittedAt:     now,
	}
	if before.AssigneeID.Valid && (before.AssigneeType.String == ActorSquad || before.AssigneeType.String == ActorAgent) {
		p.ReturnToType, p.ReturnToID = before.AssigneeType.String, before.AssigneeID.Bytes
	}
	principal, isRun := RunPrincipalFrom(ctx)
	deliverySubmitted := false
	if delivery.CommentID != nil {
		if err := setReviewDeliveryComment(ctx, q, after, delivery.CommentID, &p); err != nil {
			return nil, nil, false, err
		}
		deliverySubmitted = true
	} else if isRun {
		c, cErr := reviewDeliveryComment(ctx, q, after, nil)
		if cErr != nil && !errors.Is(cErr, pgx.ErrNoRows) {
			return nil, nil, false, fmt.Errorf("read run delivery comment: %w", cErr)
		}
		if cErr == nil {
			p.Delivery = c.Body
			p.SourceCommentID = pgconv.UUID(c.ID)
			p.CommentRevision = pgconv.Int4(c.Revision)
			p.SourceRunID = c.SourceRunID
			deliverySubmitted = true
		} else if summary != "" {
			deliverySubmitted = true
		} else if principal.IssueID == after.ID && principal.RunID != uuid.Nil {
			p.SourceRunID = pgconv.UUID(principal.RunID)
		}
	}
	if latest != nil && latest.State == "returned" && p.SourceRunID.Valid && latest.SourceRunID == p.SourceRunID {
		return nil, nil, false, ErrValidation{Field: "review_delivery", Message: "start a new run before delivering returned work"}
	}
	round, err := q.CreateIssueReview(ctx, p)
	if err != nil {
		return nil, nil, false, fmt.Errorf("create redirected completion review round: %w", err)
	}
	if err := reviewActivity(ctx, q, actor, round, "submitted", now); err != nil {
		return nil, nil, false, err
	}
	reviewer := &Actor{Type: ActorMember, ID: plan.reviewerID}
	return reviewer, &round, deliverySubmitted, nil
}
