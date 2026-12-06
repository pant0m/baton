package service

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
)

// notifySquadReportInbox delivers a squad's result to the people who follow its issue. Handoffs inside a squad
// stay on the issue; the leader's comment from the run after which nothing else is queued or waiting is the
// result. It goes once to each subscriber the comment did not already reach as a mention or reply.
func (s *RunService) notifySquadReportInbox(ctx context.Context, wsID uuid.UUID, run db.Run) {
	if s.Inbox == nil || run.Status != "completed" || !run.SquadID.Valid || !run.IssueID.Valid {
		return
	}
	issueID := uuid.UUID(run.IssueID.Bytes)
	squad, err := s.queries.GetSquad(ctx, db.GetSquadParams{WorkspaceID: wsID, ID: run.SquadID.Bytes})
	if err != nil || squad.LeaderAgentID != run.AgentID {
		return
	}
	issue, err := s.queries.GetIssue(ctx, db.GetIssueParams{WorkspaceID: wsID, ID: issueID})
	if err != nil || issue.AssigneeType.String != ActorSquad || issue.AssigneeID.Bytes != squad.ID {
		return
	}
	if busy, err := s.queries.HasUnfinishedIssueRun(ctx, db.HasUnfinishedIssueRunParams{WorkspaceID: wsID, IssueID: run.IssueID}); err != nil || busy {
		return
	}
	if waiting, err := s.queries.CountPendingIssueWakeups(ctx, db.CountPendingIssueWakeupsParams{WorkspaceID: wsID, IssueID: issueID}); err != nil || waiting > 0 {
		return
	}
	comment, err := s.queries.GetSquadReportComment(ctx, db.GetSquadReportCommentParams{
		WorkspaceID: wsID, IssueID: issueID, RunID: run.ID, AgentID: run.AgentID,
	})
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) && s.logger != nil {
			s.logger.WarnContext(ctx, "read squad report comment", "run_id", run.ID, "error", err)
		}
		return
	}
	recipients, err := s.queries.ListSquadReportRecipients(ctx, db.ListSquadReportRecipientsParams{
		WorkspaceID: wsID, IssueID: issueID, CommentID: comment.ID,
	})
	if err != nil || len(recipients) == 0 {
		return
	}
	ws, err := s.queries.GetWorkspaceByID(ctx, wsID)
	if err != nil {
		return
	}
	identifier := FormatIssueIdentifier(ws.IssuePrefix, issue.Number)
	leader := run.AgentID
	for _, userID := range recipients {
		s.Inbox.NotifyBestEffort(ctx, CreateInboxItemInput{
			WorkspaceID:     wsID,
			UserID:          userID,
			IssueID:         &issueID,
			Kind:            "squad_report",
			IssueIdentifier: identifier,
			Title:           issue.Title,
			Body:            comment.Body,
			ActorType:       ActorAgent,
			ActorID:         &leader,
			Details:         map[string]any{"comment_id": comment.ID, "squad_id": squad.ID, "run_id": run.ID},
		})
	}
}
