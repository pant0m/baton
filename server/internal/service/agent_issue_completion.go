package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"baton/server/internal/locale"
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
		"workspace rule agent_issue_completion=%s requires member review before closing %s, and this workflow has no in_review step a run can deliver to; post the delivery as a comment (baton comment add %s --body \"...\" or baton_add_comment) and end the run: %s must complete %s",
		e.Rule, e.IssueIdentifier, e.IssueIdentifier, reviewer, e.IssueIdentifier,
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
	Pending            bool               `json:"pending,omitempty"`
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
	deferToRun         bool
}

type settlingCompletionContextKey struct{}

type settlingCompletionRun struct {
	runID              uuid.UUID
	requestedStatusKey string
	evidence           string
}

var errPendingCompletionAlreadySettled = errors.New("pending completion already settled")

func formatPendingCompletionNextStep(identifier, requestedStatusKey, reviewerName string, reviewerID uuid.UUID) string {
	reviewer := fmt.Sprintf("member:%s", reviewerID)
	if reviewerName != "" {
		reviewer = fmt.Sprintf("%s (member:%s)", reviewerName, reviewerID)
	}
	return fmt.Sprintf(
		"Workspace rule agent_issue_completion=checked recorded your request to move %s to %s: %s will be completed when this run ends with passed machine checks; if the checks do not pass or none run, it will go to %s for review. Finish this run so Baton can run the checks and complete or route %s.",
		identifier, requestedStatusKey, identifier, reviewer, identifier,
	)
}

func formatCompletionNextStep(identifier, rule, reviewerName string, reviewerID uuid.UUID, deliverySubmitted bool) string {
	reviewer := fmt.Sprintf("member:%s", reviewerID)
	if reviewerName != "" {
		reviewer = fmt.Sprintf("%s (member:%s)", reviewerName, reviewerID)
	}
	var reason string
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

// resolveAgentCompletionReviewer selects a member reviewer in fallback order:
// issue owner -> member creator -> run origin member -> project lead -> workspace owner.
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
	if principal, fromRun := RunPrincipalFrom(ctx); fromRun {
		originMember := principal.ChainOriginUserID()
		if ok, name, err := tryCandidate(originMember); err != nil || ok {
			return originMember, name, err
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

// checkAgentIssueCreateCompletion prevents a run token from creating a top-level
// issue directly in a done status when workspace completion policy or human
// delivery review applies.
func checkAgentIssueCreateCompletion(ctx context.Context, q *db.Queries, workspace db.Workspace, row db.Issue, steps []Step, step Step) error {
	if _, isRun := RunPrincipalFrom(ctx); !isRun || row.ParentID.Valid || step.Category != "done" {
		return nil
	}
	if existing, err := deliveryReviewer(ctx, q, row, steps); err != nil {
		return err
	} else if existing != nil {
		return ErrReviewRequired
	}
	level := NormalizeAgentIssueCompletion(workspace.AgentIssueCompletion)
	gated, rule := ShouldGateAgentIssueCompletion(level, true, false, true, step.Category, false, "")
	if !gated {
		return nil
	}
	reviewerID, reviewerName, err := resolveAgentCompletionReviewer(ctx, q, row)
	if err != nil {
		return err
	}
	return &AgentCompletionReviewRequiredError{
		IssueIdentifier: workspace.IssuePrefix,
		Rule:            rule,
		ReviewerID:      reviewerID,
		ReviewerName:    reviewerName,
	}
}

// planAgentIssueCompletion runs while the workspace lock is held and before
// locking issue_statuses or issues, so redirecting done -> in_review locks only
// the effective target status and target column.
func planAgentIssueCompletion(ctx context.Context, q *db.Queries, workspace db.Workspace, before db.Issue, in IssueInput) (*agentCompletionPlan, error) {
	principal, isRun := RunPrincipalFrom(ctx)
	if !isRun {
		return nil, nil
	}
	parentID := before.ParentID
	if in.ParentID != nil {
		parentID = *in.ParentID
	}
	detachingToTopLevel := before.ParentID.Valid && !parentID.Valid
	statusChanging := in.StatusKey != nil && *in.StatusKey != before.StatusKey
	if !statusChanging && !detachingToTopLevel {
		return nil, nil
	}
	if parentID.Valid {
		return nil, nil
	}
	level := NormalizeAgentIssueCompletion(workspace.AgentIssueCompletion)

	candidate := before
	candidate.ParentID = parentID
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
		return nil, err
	}
	steps, err := issueWorkflowSteps(ctx, q, workspace.ID, workflowID)
	if err != nil {
		return nil, err
	}
	requestedKey := before.StatusKey
	if in.StatusKey != nil {
		requestedKey = *in.StatusKey
	}
	requestedStep, ok := findIssueStep(steps, requestedKey)
	if !ok || requestedStep.Category != "done" {
		return nil, nil
	}
	if !detachingToTopLevel && level == AgentIssueCompletionAllowed {
		return nil, nil
	}

	rounds, err := q.ListIssueReviews(ctx, db.ListIssueReviewsParams{WorkspaceID: workspace.ID, IssueID: before.ID})
	if err != nil {
		return nil, err
	}
	if len(rounds) > 0 && rounds[0].State == "pending" {
		return nil, nil
	}
	// Promoting an already-done sub-issue to top-level must not bypass either a
	// workflow review gate, delivery review, or workspace completion policy.
	if detachingToTopLevel {
		hasApprovedReview := len(rounds) > 0 && rounds[0].State == "approved"
		if !hasApprovedReview {
			if slices.ContainsFunc(steps, func(s Step) bool {
				return s.RequiresReview && s.StatusKey != requestedStep.StatusKey && s.Position < requestedStep.Position
			}) {
				return nil, ErrReviewRequired
			}
			if existing, err := deliveryReviewer(ctx, q, candidate, steps); err != nil {
				return nil, err
			} else if existing != nil {
				return nil, ErrReviewRequired
			}
		}
		if level == AgentIssueCompletionAllowed {
			return nil, nil
		}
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
	settling, isSettling := ctx.Value(settlingCompletionContextKey{}).(settlingCompletionRun)
	if level == AgentIssueCompletionChecked {
		if isSettling {
			evidence = settling.evidence
		} else {
			evidence, err = latestFinishedIssueRunEvidence(ctx, q, workspace.ID, before.ID)
			if err != nil {
				return nil, err
			}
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
	if !isSettling && rule == AgentIssueCompletionChecked && principal.Scope == "issue" && principal.IssueID == before.ID && principal.RunID != uuid.Nil && !principal.IsGuest {
		return &agentCompletionPlan{
			rule:               rule,
			requestedStatusKey: requestedKey,
			reviewerID:         reviewerID,
			reviewerName:       reviewerName,
			deferToRun:         true,
		}, nil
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

func fenceSettlingRunWrite(ctx context.Context, q *db.Queries, settling settlingCompletionRun, locked db.Run, agent db.Agent) error {
	if locked.ID != settling.runID || locked.Status != "completed" || locked.PendingCompletionStatusKey != settling.requestedStatusKey {
		return errPendingCompletionAlreadySettled
	}
	if locked.ChatID.Valid || locked.IsGuest || !locked.IssueID.Valid {
		return ErrRunForbidden
	}
	if agent.ID == uuid.Nil || agent.ArchivedAt.Valid {
		return ErrRunForbidden
	}
	if locked.TriggeredByType == ActorMember {
		member, err := isIssueMember(ctx, q, locked.WorkspaceID, locked.TriggeredByID)
		if err != nil {
			return err
		}
		if !member {
			return ErrRunForbidden
		}
	}
	if agent.Visibility == AgentVisibilityMembers {
		origin := runRowOriginUserID(locked)
		allowed, err := canAccessAgent(ctx, q, agent, origin.Bytes)
		if err != nil {
			return err
		}
		if !allowed {
			return ErrRunForbidden
		}
	}
	return nil
}

func fenceAndClearPendingCompletion(ctx context.Context, q *db.Queries, wsID, issueID uuid.UUID, clearPending bool, now func() time.Time) error {
	if settling, isSettling := ctx.Value(settlingCompletionContextKey{}).(settlingCompletionRun); isSettling {
		locked, err := q.LockRun(ctx, db.LockRunParams{WorkspaceID: wsID, ID: settling.runID})
		if err != nil {
			return runLookupError(err)
		}
		if locked.Status != "completed" || locked.PendingCompletionStatusKey != settling.requestedStatusKey {
			return errPendingCompletionAlreadySettled
		}
		_, err = q.SetRunPendingCompletion(ctx, db.SetRunPendingCompletionParams{
			WorkspaceID: wsID, ID: locked.ID, PendingCompletionStatusKey: "", UpdatedAt: now(),
		})
		return err
	}
	principal, ok := RunPrincipalFrom(ctx)
	if ok && clearPending && principal.Scope == "issue" && principal.IssueID == issueID && principal.RunID != uuid.Nil {
		if err := DenyChatRunPrincipal(ctx); err != nil {
			return err
		}
		locked, err := q.LockRun(ctx, db.LockRunParams{WorkspaceID: wsID, ID: principal.RunID})
		if err != nil {
			return runLookupError(err)
		}
		if err := fenceLockedRunWrite(ctx, q, locked, now); err != nil {
			return err
		}
		if locked.PendingCompletionStatusKey != "" {
			if _, err := q.SetRunPendingCompletion(ctx, db.SetRunPendingCompletionParams{
				WorkspaceID: wsID, ID: locked.ID, PendingCompletionStatusKey: "", UpdatedAt: now(),
			}); err != nil {
				return fmt.Errorf("clear pending run completion: %w", err)
			}
		}
		return nil
	}
	return fenceRunWrite(ctx, q, wsID, now)
}

func isPermanentPendingCompletionError(err error) bool {
	var valErr ErrValidation
	return errors.Is(err, ErrIssueNotFound) ||
		errors.Is(err, ErrProjectNotFound) ||
		errors.Is(err, ErrStatusNotInWorkflow) ||
		errors.Is(err, ErrRunForbidden) ||
		errors.Is(err, ErrWorkflowStepMoved) ||
		errors.Is(err, ErrReviewRequired) ||
		errors.Is(err, ErrReviewConflict) ||
		errors.Is(err, ErrReviewForbidden) ||
		errors.Is(err, ErrDeliveryRequired) ||
		errors.Is(err, ErrNotMember) ||
		errors.Is(err, ErrAgentNotFound) ||
		errors.As(err, &valErr)
}

func (s *RunService) issueServiceForSettlement() *IssueService {
	if s.Issues != nil {
		return s.Issues
	}
	return &IssueService{
		pool:        s.pool,
		queries:     s.queries,
		now:         s.now,
		statuses:    NewStatusService(s.pool, s.queries, s.now, StatusUsage{}),
		Runs:        s,
		Inbox:       s.Inbox,
		eventSource: s.eventSource,
	}
}

func (s *RunService) clearPendingCompletionBestEffort(ctx context.Context, wsID, runID uuid.UUID, expectedKey string) {
	_ = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		locked, err := q.LockRun(ctx, db.LockRunParams{WorkspaceID: wsID, ID: runID})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			return err
		}
		if locked.PendingCompletionStatusKey == "" || (expectedKey != "" && locked.PendingCompletionStatusKey != expectedKey) {
			return nil
		}
		_, err = q.SetRunPendingCompletion(ctx, db.SetRunPendingCompletionParams{
			WorkspaceID: wsID, ID: runID, PendingCompletionStatusKey: "", UpdatedAt: s.now(),
		})
		return err
	})
}

func (s *RunService) checkPendingCompletions(ctx context.Context, wsID uuid.UUID) {
	ids, err := s.queries.ListPendingCompletionRunIDs(ctx, wsID)
	if err != nil {
		if s.logger != nil && ctx.Err() == nil {
			s.logger.WarnContext(ctx, "list pending issue completions", "workspace_id", wsID, "error", err)
		}
		return
	}
	for _, runID := range ids {
		if ctx.Err() != nil {
			return
		}
		s.settlePendingCompletion(ctx, wsID, runID)
	}
}

func (s *RunService) settlePendingCompletion(ctx context.Context, wsID, runID uuid.UUID) {
	runRow, err := s.queries.GetRunInternal(ctx, db.GetRunInternalParams{WorkspaceID: wsID, ID: runID})
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) && s.logger != nil && ctx.Err() == nil {
			s.logger.WarnContext(ctx, "read run for pending completion", "workspace_id", wsID, "run_id", runID, "error", err)
		}
		return
	}
	if runRow.Status != "completed" || runRow.PendingCompletionStatusKey == "" {
		return
	}
	expectedKey := runRow.PendingCompletionStatusKey
	if !runRow.IssueID.Valid || runRow.ChatID.Valid || runRow.IsGuest {
		s.clearPendingCompletionBestEffort(ctx, wsID, runID, expectedKey)
		return
	}
	agentRow, err := s.queries.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: runRow.AgentID})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && agentRow.ArchivedAt.Valid) {
		s.clearPendingCompletionBestEffort(ctx, wsID, runID, expectedKey)
		return
	}
	if err != nil {
		if s.logger != nil && ctx.Err() == nil {
			s.logger.WarnContext(ctx, "read agent for pending completion", "workspace_id", wsID, "run_id", runID, "error", err)
		}
		return
	}
	var triggerUserID uuid.UUID
	var triggerUserRole string
	if runRow.TriggeredByType == ActorMember {
		triggerUserID = runRow.TriggeredByID
		member, mErr := s.queries.GetMember(ctx, db.GetMemberParams{WorkspaceID: wsID, UserID: runRow.TriggeredByID})
		if errors.Is(mErr, pgx.ErrNoRows) {
			s.clearPendingCompletionBestEffort(ctx, wsID, runID, expectedKey)
			return
		}
		if mErr != nil {
			if s.logger != nil && ctx.Err() == nil {
				s.logger.WarnContext(ctx, "read trigger member for pending completion", "workspace_id", wsID, "run_id", runID, "error", mErr)
			}
			return
		}
		triggerUserRole = member.Role
	}
	var originUserID uuid.UUID
	var originUserRole string
	var originDeparted bool
	if rOrigin := runRowOriginUserID(runRow); rOrigin.Valid {
		originUserID = rOrigin.Bytes
		if originUserID == triggerUserID {
			originUserRole = triggerUserRole
		} else {
			member, mErr := s.queries.GetMember(ctx, db.GetMemberParams{WorkspaceID: wsID, UserID: originUserID})
			switch {
			case errors.Is(mErr, pgx.ErrNoRows):
				originDeparted = true
			case mErr != nil:
				if s.logger != nil && ctx.Err() == nil {
					s.logger.WarnContext(ctx, "read origin member for pending completion", "workspace_id", wsID, "run_id", runID, "error", mErr)
				}
				return
			default:
				originUserRole = member.Role
			}
		}
	}
	activeOriginID := originUserID
	if originDeparted {
		activeOriginID = uuid.Nil
	}
	if agentRow.Visibility == AgentVisibilityMembers {
		if aErr := requireAgentAccess(ctx, s.queries, agentRow, activeOriginID, ErrInvalidRunToken); aErr != nil {
			if errors.Is(aErr, ErrInvalidRunToken) {
				s.clearPendingCompletionBestEffort(ctx, wsID, runID, expectedKey)
			}
			return
		}
	}
	var boundProjectID uuid.UUID
	if boundIssue, bErr := s.queries.GetIssue(ctx, db.GetIssueParams{WorkspaceID: wsID, ID: runRow.IssueID.Bytes}); bErr == nil && boundIssue.ProjectID.Valid {
		boundProjectID = boundIssue.ProjectID.Bytes
	}
	var squadID uuid.UUID
	var isSquadLeader bool
	if runRow.SquadID.Valid && !runRow.IsGuest {
		squad, sqErr := s.queries.GetSquad(ctx, db.GetSquadParams{WorkspaceID: wsID, ID: runRow.SquadID.Bytes})
		if sqErr != nil && !errors.Is(sqErr, pgx.ErrNoRows) {
			return
		}
		if sqErr == nil && !squad.ArchivedAt.Valid {
			squadID = squad.ID
			isSquadLeader = squad.LeaderAgentID == runRow.AgentID
		}
	}

	principal := RunPrincipal{
		WorkflowStep:    runRow.WorkflowStep,
		RunID:           runRow.ID,
		AgentID:         runRow.AgentID,
		IssueID:         runRow.IssueID.Bytes,
		BoundProjectID:  boundProjectID,
		WorkspaceID:     wsID,
		SquadID:         squadID,
		WakeupID:        runRow.WakeupID.Bytes,
		Scope:           "issue",
		IsGuest:         runRow.IsGuest,
		IsChiefOfStaff:  agentRow.IsChiefOfStaff,
		IsSquadLeader:   isSquadLeader,
		TriggerUserID:   triggerUserID,
		TriggerUserRole: triggerUserRole,
		OriginUserID:    originUserID,
		OriginUserRole:  originUserRole,
		OriginDeparted:  originDeparted,
	}
	settling := settlingCompletionRun{
		runID:              runRow.ID,
		requestedStatusKey: expectedKey,
		evidence:           runRow.Evidence,
	}
	moveCtx := context.WithValue(WithRunPrincipal(ctx, principal, ""), settlingCompletionContextKey{}, settling)
	if runRow.AppUserID.Valid {
		moveCtx = context.WithValue(moveCtx, appTriggerMemberKey{}, uuid.UUID(runRow.AppUserID.Bytes))
	}

	_, err = s.issueServiceForSettlement().Move(moveCtx, wsID, uuid.UUID(runRow.IssueID.Bytes).String(), IssueMoveInput{
		StatusKey: expectedKey,
	})
	if err == nil || errors.Is(err, errPendingCompletionAlreadySettled) {
		return
	}
	var reqErr *AgentCompletionReviewRequiredError
	if errors.As(err, &reqErr) {
		s.settleNoReviewStepPendingCompletion(moveCtx, wsID, runRow, settling, reqErr)
		return
	}
	if isPermanentPendingCompletionError(err) {
		s.clearPendingCompletionBestEffort(ctx, wsID, runID, expectedKey)
		return
	}
	if s.logger != nil && ctx.Err() == nil {
		s.logger.WarnContext(ctx, "settle pending issue completion", "workspace_id", wsID, "run_id", runID, "error", err)
	}
}

func (s *RunService) settleNoReviewStepPendingCompletion(ctx context.Context, wsID uuid.UUID, runRow db.Run, settling settlingCompletionRun, reqErr *AgentCompletionReviewRequiredError) {
	actor := Actor{Type: ActorAgent, ID: runRow.AgentID}
	var notifiedUsers []uuid.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		notifiedUsers = nil
		q := s.queries.WithTx(tx)
		if err := lockIssueWorkspaceShare(ctx, q, wsID); err != nil {
			return err
		}
		ws, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		issue, err := q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: wsID, ID: runRow.IssueID.Bytes})
		if errors.Is(err, pgx.ErrNoRows) {
			return fenceAndClearPendingCompletion(ctx, q, wsID, runRow.IssueID.Bytes, false, s.now)
		}
		if err != nil {
			return err
		}
		cat, err := q.GetIssueStatusCategory(ctx, db.GetIssueStatusCategoryParams{WorkspaceID: wsID, Key: issue.StatusKey})
		if err != nil {
			return err
		}
		if cat == "done" || cat == "closed" {
			return fenceAndClearPendingCompletion(ctx, q, wsID, issue.ID, false, s.now)
		}
		if _, err := resolveIssueRunTrigger(ctx, q, actor, &issue, &issue, Step{}, issueTriggerOptions{checkOwner: true}, s.now); err != nil {
			return err
		}
		if s.Inbox == nil {
			return nil
		}
		recipientSet := make(map[uuid.UUID]bool, 4)
		addRecipient := func(id uuid.UUID) {
			if id == uuid.Nil || recipientSet[id] {
				return
			}
			if ok, cErr := reviewerCanOpenIssue(ctx, q, issue, id); cErr == nil && ok {
				recipientSet[id] = true
			}
		}
		if issue.AssigneeType.String == ActorMember && issue.AssigneeID.Valid {
			addRecipient(issue.AssigneeID.Bytes)
		}
		if issue.OwnerID.Valid {
			addRecipient(issue.OwnerID.Bytes)
		}
		if issue.CreatorType == ActorMember && issue.CreatorID != uuid.Nil {
			addRecipient(issue.CreatorID)
		}
		if rOrigin := runRowOriginUserID(runRow); rOrigin.Valid {
			addRecipient(rOrigin.Bytes)
		}
		if len(recipientSet) == 0 && reqErr.ReviewerID != uuid.Nil {
			addRecipient(reqErr.ReviewerID)
		}
		if len(recipientSet) == 0 {
			return nil
		}
		ids := make([]uuid.UUID, 0, len(recipientSet))
		for id := range recipientSet {
			ids = append(ids, id)
		}
		now := s.now()
		identifier := FormatIssueIdentifier(ws.IssuePrefix, issue.Number)
		issueID := issue.ID
		agentID := runRow.AgentID
		for _, userID := range sortUUIDs(ids) {
			pref, pErr := memberInterfaceLanguage(ctx, q, wsID, userID)
			if pErr != nil {
				return pErr
			}
			body := locale.Text(pref,
				"本次运行结束时没有通过的机器检查，且工作流没有验收步骤，需要成员来完成此任务。",
				"This run ended without passed machine checks and the workflow has no review step; a member needs to complete this issue.",
			)
			if reqErr.Rule == AgentIssueCompletionReviewed {
				body = locale.Text(pref,
					"当前工作区要求成员验收，且工作流没有验收步骤，需要成员来完成此任务。",
					"This workspace requires member review and the workflow has no review step; a member needs to complete this issue.",
				)
			}
			params, pErr := inboxItemParams(ctx, q, CreateInboxItemInput{
				WorkspaceID:     wsID,
				UserID:          userID,
				IssueID:         &issueID,
				IssueIdentifier: identifier,
				Kind:            "issue_blocked",
				Title:           issue.Title,
				Body:            body,
				ActorType:       ActorAgent,
				ActorID:         &agentID,
				Details: map[string]any{
					"run_id":               runRow.ID,
					"rule":                 reqErr.Rule,
					"requested_status_key": settling.requestedStatusKey,
					"status_key":           issue.StatusKey,
				},
			}, now)
			if pErr != nil {
				return pErr
			}
			created, cErr := q.CreateInboxItem(ctx, params)
			if errors.Is(cErr, pgx.ErrNoRows) {
				continue
			}
			if cErr != nil {
				return cErr
			}
			if err := applyInboxSnooze(ctx, q, created, now); err != nil {
				return err
			}
			notifiedUsers = append(notifiedUsers, userID)
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, errPendingCompletionAlreadySettled) {
			return
		}
		if isPermanentPendingCompletionError(err) {
			s.clearPendingCompletionBestEffort(ctx, wsID, runRow.ID, settling.requestedStatusKey)
			return
		}
		if s.logger != nil && ctx.Err() == nil {
			s.logger.WarnContext(ctx, "notify unreviewable pending completion", "workspace_id", wsID, "run_id", runRow.ID, "error", err)
		}
		return
	}
	if s.Inbox != nil {
		for _, userID := range notifiedUsers {
			s.Inbox.publishInboxChanged(wsID, userID, actor)
		}
	}
}
