package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "baton/server/pkg/db/generated"
)

// ApplicableIssueSteps resolves the project's workflow, falling back to Default.
// A reference write calls this with the workspace row locked to stabilize the workflow.
func ApplicableIssueSteps(ctx context.Context, q *db.Queries, wsID uuid.UUID, projectID pgtype.UUID) ([]Step, error) {
	var workflowID uuid.UUID
	if projectID.Valid {
		row, err := q.GetProject(ctx, db.GetProjectParams{WorkspaceID: wsID, ID: projectID.Bytes})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrValidation{Field: "project_id", Message: "project must exist in this workspace"}
		}
		if err != nil {
			return nil, fmt.Errorf("load issue project: %w", err)
		}
		if row.WorkflowID.Valid {
			workflowID = row.WorkflowID.Bytes
		}
	}
	if workflowID == uuid.Nil {
		var err error
		workflowID, err = defaultWorkflowID(ctx, q, wsID)
		if err != nil {
			return nil, err
		}
	}
	byWorkflow, err := loadWorkflowSteps(ctx, q, wsID, []uuid.UUID{workflowID})
	if err != nil {
		return nil, err
	}
	steps := byWorkflow[workflowID]
	if len(steps) == 0 {
		return nil, ErrWorkflowNotFound
	}
	resolveStepNext(steps)
	return steps, nil
}

func (s *IssueService) lockIssueStatus(ctx context.Context, tx pgx.Tx, wsID uuid.UUID, key string) error {
	if len(key) == 0 || len(key) > maxStatusKeyLength || !utf8.ValidString(key) || strings.ContainsRune(key, 0) {
		return ErrValidation{Field: "status_key", Message: "status must be active in this workspace"}
	}
	_, err := s.statuses.LockForUse(ctx, tx, wsID, key)
	if errors.Is(err, ErrStatusNotFound) {
		return ErrValidation{Field: "status_key", Message: "status must be active in this workspace"}
	}
	return err
}

func (s *IssueService) issueUpdateStatus(ctx context.Context, tx pgx.Tx, q *db.Queries, row db.Issue, in IssueInput) (string, Step, bool, error) {
	projectID, target := row.ProjectID, row.StatusKey
	if in.ProjectID != nil {
		projectID = *in.ProjectID
	}
	movesProject := projectID != row.ProjectID
	if in.StatusKey != nil {
		target = *in.StatusKey
		if err := s.lockIssueStatus(ctx, tx, row.WorkspaceID, target); err != nil {
			return "", Step{}, false, err
		}
	}
	if !movesProject && target == row.StatusKey {
		return target, Step{}, false, nil
	}
	steps, err := ApplicableIssueSteps(ctx, q, row.WorkspaceID, projectID)
	if err != nil {
		return "", Step{}, false, err
	}
	step, found := findIssueStep(steps, target)
	if found {
		return target, step, movesProject, nil
	}
	if in.StatusKey != nil {
		return "", Step{}, false, ErrStatusNotInWorkflow
	}
	category, err := q.GetIssueStatusCategory(ctx, db.GetIssueStatusCategoryParams{WorkspaceID: row.WorkspaceID, Key: row.StatusKey})
	if err != nil {
		return "", Step{}, false, fmt.Errorf("load previous issue status category: %w", err)
	}
	target = remapIssueStatus(steps, category)
	if err := s.lockIssueStatus(ctx, tx, row.WorkspaceID, target); err != nil {
		return "", Step{}, false, err
	}
	if step, ok := findIssueStep(steps, target); ok && step.RequiresReview {
		return target, step, true, nil
	}
	return target, Step{}, true, nil
}

func findIssueStep(steps []Step, key string) (Step, bool) {
	for _, step := range steps {
		if step.StatusKey == key {
			return step, true
		}
	}
	return Step{}, false
}

func remapIssueStatus(steps []Step, category string) string {
	for _, step := range steps {
		if step.Category == category {
			return step.StatusKey
		}
	}
	return "todo"
}
