package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

const (
	MaxIssueCIFixAttempts = 3
	maxCISummaryRunes     = 8000
	maxCICheckNameRunes   = 256
)

type ReportIssueCIInput struct {
	Status    string `json:"status"`
	CheckName string `json:"check_name"`
	Summary   string `json:"summary"`
	PRURL     string `json:"pr_url"`
}

type ReportIssueCIResult struct {
	CommentID      uuid.UUID  `json:"comment_id"`
	TriggeredRunID *uuid.UUID `json:"triggered_run_id"`
	CIFixAttempt   int        `json:"ci_fix_attempt"`
	LimitReached   bool       `json:"limit_reached"`
	// SameFailure reports that the last CI fix run ended with the same failure.
	SameFailure bool `json:"same_failure"`
}

func validRunPRURL(raw string) bool {
	if raw == "" {
		return true
	}
	if len(raw) > 1024 || !utf8.ValidString(raw) || strings.ContainsFunc(raw, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	}) {
		return false
	}
	parsed, err := url.Parse(raw)
	return err == nil && (parsed.Scheme == "https" || parsed.Scheme == "http") && parsed.Host != ""
}

func formatCISummaryComment(status, checkName, prURL, summary string) string {
	var b strings.Builder
	label := strings.ToUpper(status)
	if checkName != "" {
		fmt.Fprintf(&b, "### CI Status: %s (`%s`)\n", label, checkName)
	} else {
		fmt.Fprintf(&b, "### CI Status: %s\n", label)
	}
	if prURL != "" {
		fmt.Fprintf(&b, "PR: %s\n", prURL)
	}
	trimmed := strings.TrimSpace(summary)
	if trimmed != "" {
		if utf8.RuneCountInString(trimmed) > maxCISummaryRunes {
			runes := []rune(trimmed)
			trimmed = string(runes[:maxCISummaryRunes]) + "\n...(truncated)"
		}
		b.WriteString("\n```\n")
		b.WriteString(strings.ReplaceAll(trimmed, "```", "'''"))
		b.WriteString("\n```")
	}
	return b.String()
}

func (s *IssueService) ReportCIStatus(ctx context.Context, wsID uuid.UUID, ref string, actor Actor, in ReportIssueCIInput) (ReportIssueCIResult, error) {
	if _, isRun := RunPrincipalFrom(ctx); isRun {
		return ReportIssueCIResult{}, ErrRunForbidden
	}
	if actor.Type == "" || actor.ID == uuid.Nil {
		return ReportIssueCIResult{}, errMissingActor
	}
	status := strings.TrimSpace(in.Status)
	if status != "passed" && status != "failed" {
		return ReportIssueCIResult{}, ErrValidation{Field: "status", Message: "status must be passed or failed"}
	}
	checkName := strings.TrimSpace(in.CheckName)
	if utf8.RuneCountInString(checkName) > maxCICheckNameRunes || strings.ContainsFunc(checkName, unicode.IsControl) {
		return ReportIssueCIResult{}, ErrValidation{Field: "check_name", Message: "check name must be at most 256 characters without control characters"}
	}
	prURL := strings.TrimSpace(in.PRURL)
	if !validRunPRURL(prURL) {
		return ReportIssueCIResult{}, ErrValidation{Field: "pr_url", Message: "PR URL must be an HTTP or HTTPS URL of at most 1024 bytes without control characters"}
	}
	if !utf8.ValidString(in.Summary) {
		return ReportIssueCIResult{}, ErrValidation{Field: "summary", Message: "summary must be valid UTF-8"}
	}
	summary := strings.ReplaceAll(in.Summary, "\x00", "")
	commentBody := formatCISummaryComment(status, checkName, prURL, summary)

	var out ReportIssueCIResult
	var createdComment Comment
	var prUpdatedRun db.Run
	var triggeredRun db.Run
	var triggeredInput db.RunInput
	var repeatedFix db.Run
	var issueID uuid.UUID

	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		// Rank 1: workspaces (shared)
		if err := lockIssueWorkspaceShare(ctx, q, wsID); err != nil {
			return err
		}
		workspace, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		loaded, err := LoadIssue(ctx, q, workspace, ref)
		if err != nil {
			return err
		}
		// Rank 5: issues
		issue, err := q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: wsID, ID: loaded.ID})
		if err != nil {
			return issueLookupError("lock issue for CI status", err)
		}

		now := s.now()
		// Rank 7: comments (INSERT only)
		commentRow, err := q.CreateComment(ctx, db.CreateCommentParams{
			WorkspaceID: wsID,
			IssueID:     issue.ID,
			AuthorType:  actor.Type,
			AuthorID:    actor.ID,
			Body:        commentBody,
			IsNote:      false,
			Mentions:    []byte("[]"),
			CreatedAt:   now,
		})
		if err != nil {
			return fmt.Errorf("create CI status comment: %w", err)
		}
		createdComment = Comment{Comment: commentRow, Mentions: []Mention{}}
		out.CommentID = commentRow.ID

		// Rank 10: squads & Rank 11: agents (only needed if status == "failed" and issue has an assignee)
		var squadID pgtype.UUID
		var squadRole string
		var targetAgentID uuid.UUID
		var targetAgent db.Agent
		if status == "failed" && issue.StatusKey != "backlog" && !issue.StartDeferred && !issue.DependencyStartHeld && issue.AssigneeID.Valid {
			switch issue.AssigneeType.String {
			case ActorSquad:
				squads, err := q.LockActiveSquadsForUse(ctx, db.LockActiveSquadsForUseParams{
					WorkspaceID: wsID,
					Ids:         []uuid.UUID{issue.AssigneeID.Bytes},
				})
				if err != nil {
					return fmt.Errorf("lock squad for CI fix: %w", err)
				}
				if len(squads) > 0 {
					squadID = pgconv.UUID(squads[0].ID)
					squadRole = SquadRoleLeader
					targetAgentID = squads[0].LeaderAgentID
				}
			case ActorAgent:
				targetAgentID = issue.AssigneeID.Bytes
			}
			if targetAgentID != uuid.Nil {
				agents, err := lockCollaborationAgents(ctx, q, wsID, []uuid.UUID{targetAgentID}, true)
				if err != nil {
					return err
				}
				targetAgent = agents[targetAgentID]
			}
		}

		// Rank 13: runs
		if prURL != "" {
			updatedRun, prErr := q.SetLatestIssueRunPRURL(ctx, db.SetLatestIssueRunPRURLParams{
				WorkspaceID: wsID,
				IssueID:     pgconv.UUID(issue.ID),
				PrUrl:       prURL,
				UpdatedAt:   now,
			})
			if prErr != nil && !errors.Is(prErr, pgx.ErrNoRows) {
				return fmt.Errorf("update latest run PR URL: %w", prErr)
			}
			if prErr == nil {
				prUpdatedRun = updatedRun
			}
		}

		existingFixes, err := q.CountIssueCIFixRuns(ctx, db.CountIssueCIFixRunsParams{
			WorkspaceID: wsID,
			IssueID:     pgconv.UUID(issue.ID),
		})
		if err != nil {
			return fmt.Errorf("count issue CI fix runs: %w", err)
		}
		out.CIFixAttempt = int(existingFixes)

		if status != "failed" || issue.StatusKey == "backlog" || issue.StartDeferred || issue.DependencyStartHeld {
			return nil
		}
		category, err := q.GetIssueStatusCategory(ctx, db.GetIssueStatusCategoryParams{
			WorkspaceID: wsID,
			Key:         issue.StatusKey,
		})
		if err != nil {
			return fmt.Errorf("read issue status category for CI fix: %w", err)
		}
		if category == "done" || category == "closed" {
			return nil
		}
		unfinished, err := q.HasUnfinishedIssueRun(ctx, db.HasUnfinishedIssueRunParams{
			WorkspaceID: wsID,
			IssueID:     pgconv.UUID(issue.ID),
		})
		if err != nil {
			return fmt.Errorf("check unfinished issue runs for CI fix: %w", err)
		}
		if unfinished {
			return nil
		}
		latestFix, err := q.GetLatestIssueCIFixRun(ctx, db.GetLatestIssueCIFixRunParams{WorkspaceID: wsID, IssueID: issue.ID})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("read latest CI fix run: %w", err)
		}
		if err == nil && sameCIFailure(latestFix.CiReport, commentBody) {
			out.SameFailure = true
			repeatedFix, issueID = latestFix.Run, issue.ID
			return nil
		}
		if existingFixes >= MaxIssueCIFixAttempts {
			out.LimitReached = true
			return nil
		}
		priorRuns, err := q.ListLatestRunsForIssues(ctx, db.ListLatestRunsForIssuesParams{
			WorkspaceID: wsID,
			IssueIds:    []uuid.UUID{issue.ID},
		})
		if err != nil {
			return fmt.Errorf("read latest run for CI fix: %w", err)
		}
		requester := agentRequester(ctx, actor)
		if len(priorRuns) > 0 {
			if priorOrigin := runRowOriginUserID(priorRuns[0]); priorOrigin.Valid {
				requester = priorOrigin.Bytes
			} else {
				requester = uuid.Nil
			}
		}
		visible, err := canAccessAgent(ctx, q, targetAgent, requester)
		if err != nil {
			return err
		}
		if !visible {
			return nil
		}

		params := db.EnqueueRunParams{
			WorkspaceID:     wsID,
			IssueID:         pgconv.UUID(issue.ID),
			SquadID:         squadID,
			AgentID:         targetAgent.ID,
			RuntimeID:       targetAgent.RuntimeID,
			TriggerKind:     "ci_fix",
			TriggeredByType: actor.Type,
			TriggeredByID:   actor.ID,
			Attempt:         1,
			CreatedAt:       now,
			RunMode:         "rpc",
			TriggerContext:  []byte("{}"),
		}
		enqueueCtx := ctx
		if len(priorRuns) > 0 {
			priorOrigin := runRowOriginUserID(priorRuns[0])
			params.ParentRunID = pgconv.UUID(priorRuns[0].ID)
			params.OriginUserID = priorOrigin
			enqueueCtx = withExplicitRunOrigin(ctx, priorOrigin)
		}
		hasWorkflow, err := issueHasScopedWorkflow(ctx, q, issue)
		if err != nil {
			return err
		}
		if hasWorkflow {
			steps, stepErr := ApplicableIssueSteps(ctx, q, wsID, issue.ProjectID, issue.IssueTypeKey)
			if stepErr != nil {
				return stepErr
			}
			if step, ok := findIssueStep(steps, issue.StatusKey); ok {
				if err := setIssueWorkflowRunContext(ctx, q, issue, step, &params); err != nil {
					return err
				}
			}
		}
		triggeredRun, err = enqueueRun(enqueueCtx, q, params)
		if err != nil {
			return err
		}
		// Rank 14: run_inputs (INSERT only)
		triggeredInput, err = q.InsertRunInput(ctx, db.InsertRunInputParams{
			WorkspaceID:     wsID,
			RunID:           triggeredRun.ID,
			Kind:            "initial_comment",
			SourceCommentID: pgconv.UUID(commentRow.ID),
			RootID:          pgconv.UUID(commentRow.ID),
			SquadID:         squadID,
			SquadRole:       squadRole,
			AuthorType:      actor.Type,
			AuthorID:        actor.ID,
			Body:            commentRow.Body,
			Status:          "pending",
			CreatedAt:       now,
		})
		if err != nil {
			return fmt.Errorf("insert CI fix run input: %w", err)
		}
		out.TriggeredRunID = &triggeredRun.ID
		out.CIFixAttempt = int(existingFixes) + 1
		return nil
	})
	if err != nil {
		return ReportIssueCIResult{}, err
	}

	s.publish(wsID, actor, EventCommentCreated, createdComment)
	if prUpdatedRun.ID != uuid.Nil {
		s.Runs.publishRun(actor, prUpdatedRun)
	}
	if triggeredRun.ID != uuid.Nil {
		s.Runs.publishQueued(actor, triggeredRun)
		s.Runs.publishRunInput(actor, triggeredRun, triggeredInput, nil)
	}
	if repeatedFix.ID != uuid.Nil && s.Runs.Inbox != nil {
		detail := RepeatedFailureDetail{Check: cmp.Or(checkName, "CI"), Output: outputTail(summary)}
		s.Runs.notifyRunFailure(ctx, wsID, issueID, actor, repeatedFix, uuid.Nil, runVerificationRepeated, &detail)
	}
	return out, nil
}

// sameCIFailure compares two CI failure reports by their failure fingerprint.
func sameCIFailure(previous, current string) bool {
	fingerprint := func(report string) string {
		return protocol.FailureFingerprint([]protocol.VerificationCheckResult{{Name: "ci", OutputSnippet: report}}, "")
	}
	return fingerprint(previous) == fingerprint(current)
}
