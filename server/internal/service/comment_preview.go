package service

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

const (
	commentPreviewRouted            = "routed"
	commentPreviewActiveRun         = "active_run"
	commentPreviewBacklog           = "backlog"
	commentPreviewNote              = "note"
	commentPreviewArchivedAgent     = "archived_agent"
	commentPreviewArchivedSquad     = "archived_squad"
	commentPreviewUnavailableLeader = "squad_leader_unavailable"
)

type CommentPreviewInput struct {
	Body      string
	ReplyToID *uuid.UUID
}

type CommentPreviewRecipient struct {
	Type    string    `json:"type"`
	ID      uuid.UUID `json:"id"`
	Name    string    `json:"name"`
	Outcome string    `json:"outcome"`
	Reason  string    `json:"reason"`
}

func (s *CommentService) PreviewRouting(ctx context.Context, wsID uuid.UUID, ref string, actor Actor, in CommentPreviewInput) ([]CommentPreviewRecipient, error) {
	if actor.Type != ActorMember {
		return nil, ErrRunForbidden
	}
	body := in.Body
	if body != "" {
		var err error
		body, err = validateCommentBody(body)
		if err != nil {
			return nil, err
		}
	}
	out := []CommentPreviewRecipient{}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		ws, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		issue, err := LoadIssue(ctx, q, ws, ref)
		if err != nil {
			return err
		}
		comment := Comment{Comment: db.Comment{Body: body, IsNote: IsNote(body)}, Mentions: ParseMentions(body)}
		var parent db.Comment
		if in.ReplyToID != nil {
			parent, err = q.GetComment(ctx, db.GetCommentParams{WorkspaceID: wsID, ID: *in.ReplyToID})
			if err != nil {
				return commentLookupError("find preview reply target", err)
			}
			if parent.IssueID != issue.ID {
				return ErrCommentNotFound
			}
			if parent.DeletedAt.Valid {
				return ErrCommentDeleted
			}
			comment.ReplyToID = pgconv.UUID(parent.ID)
			comment.RootID = pgconv.UUID(commentRootID(parent))
		}
		r := commentRoutingContext{issue: issue, actor: actor, comment: comment}
		if err := r.loadRecipients(ctx, q, parent, false); err != nil {
			return err
		}
		if assignee := r.autoAssignee(); assignee != nil {
			setIssueAssignee(&r.issue, assignee)
		}
		plan, err := r.resolve(ctx, q, nil, s.now(), true)
		if err != nil {
			return err
		}
		out, err = r.previewRows(ctx, q, plan)
		return err
	})
	return out, err
}

func (r commentRoutingContext) previewRows(ctx context.Context, q *db.Queries, plan commentRoutingPlan) ([]CommentPreviewRecipient, error) {
	active := map[uuid.UUID]bool{}
	if plan.suppression == "" && len(plan.targets) > 0 {
		runs, err := r.unfinishedRuns(ctx, q, plan.targets)
		if err != nil {
			return nil, err
		}
		for _, run := range runs {
			if activeRun(run.Status) {
				active[run.AgentID] = true
			}
		}
	}
	out := make([]CommentPreviewRecipient, 0, len(plan.targets)+len(plan.skipped))
	for _, target := range plan.targets {
		outcome, reason := "start", commentPreviewRouted
		switch {
		case plan.suppression != "":
			outcome, reason = "skipped", plan.suppression
		case active[target.agent]:
			outcome, reason = "busy", commentPreviewActiveRun
		}
		for _, id := range target.aliases {
			out = append(out, CommentPreviewRecipient{ActorSquad, id, r.squads[id].Name, outcome, reason})
		}
		if len(target.aliases) == 0 {
			squad := r.squads[target.squad.Bytes]
			if !r.comment.ReplyToID.Valid && target.trigger == "reply" && squad.ID != uuid.Nil {
				out = append(out, CommentPreviewRecipient{ActorSquad, squad.ID, squad.Name, outcome, reason})
			} else {
				out = append(out, CommentPreviewRecipient{ActorAgent, target.agent, r.agents[target.agent].Name, outcome, reason})
			}
		}
	}
	for _, recipient := range plan.skipped {
		name, reason := r.skippedPreviewRecipient(recipient)
		if name == "" {
			continue
		}
		if plan.suppression == commentPreviewNote {
			reason = plan.suppression
		}
		out = append(out, CommentPreviewRecipient{recipient.Type, recipient.ID, name, "skipped", reason})
	}
	return out, nil
}

func (r commentRoutingContext) skippedPreviewRecipient(recipient Actor) (string, string) {
	name, archived := r.archived[recipient]
	if recipient.Type == ActorSquad {
		if archived {
			return name, commentPreviewArchivedSquad
		}
		return r.squads[recipient.ID].Name, commentPreviewUnavailableLeader
	}
	if archived {
		return name, commentPreviewArchivedAgent
	}
	return r.agents[recipient.ID].Name, commentPreviewNote
}
