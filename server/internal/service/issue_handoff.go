package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "baton/server/pkg/db/generated"
)

type HandoffInput struct {
	Creating, StatusChanged, HasProject, SetsAssignee, ChangesProject bool
}

func ShouldHandoff(in HandoffInput, handler StepHandler, handlerIsMember bool) bool {
	return in.HasProject && !in.SetsAssignee && (in.Creating || in.StatusChanged && !in.ChangesProject) &&
		handler.Type == "member" && handler.ID != nil && handlerIsMember
}

func (s *IssueService) applyHandoff(ctx context.Context, q *db.Queries, row *db.Issue, step Step, in HandoffInput) (*Actor, error) {
	in.HasProject = row.ProjectID.Valid
	if !ShouldHandoff(in, step.Handler, true) {
		return nil, nil
	}
	member, err := isIssueMember(ctx, q, row.WorkspaceID, *step.Handler.ID)
	if err != nil || !member {
		return nil, err
	}
	assignee := &Actor{Type: "member", ID: *step.Handler.ID}
	setIssueAssignee(row, assignee)
	return assignee, nil
}

func validateIssueAssignee(ctx context.Context, q *db.Queries, wsID uuid.UUID, assignee *Actor) error {
	if assignee == nil {
		return nil
	}
	if assignee.Type == "agent" {
		ids, err := q.LockActiveAgentsForUse(ctx, db.LockActiveAgentsForUseParams{WorkspaceID: wsID, Ids: []uuid.UUID{assignee.ID}})
		if err != nil {
			return fmt.Errorf("validate issue assignee: %w", err)
		}
		if len(ids) == 0 {
			return ErrValidation{Field: "assignee", Message: "assignee must be an active agent in this workspace"}
		}
		return nil
	}
	member, err := isIssueMember(ctx, q, wsID, assignee.ID)
	if err != nil {
		return err
	}
	if !member {
		return ErrValidation{Field: "assignee", Message: "assignee must be a member of this workspace"}
	}
	return nil
}

func isIssueMember(ctx context.Context, q *db.Queries, wsID, id uuid.UUID) (bool, error) {
	_, err := q.GetMember(ctx, db.GetMemberParams{WorkspaceID: wsID, UserID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check issue member: %w", err)
	}
	return true, nil
}

func setIssueAssignee(row *db.Issue, assignee *Actor) {
	if assignee == nil {
		row.AssigneeType, row.AssigneeID = pgtype.Text{}, pgtype.UUID{}
		return
	}
	row.AssigneeType, row.AssigneeID = pgtype.Text{String: assignee.Type, Valid: true}, issueUUID(assignee.ID)
}
