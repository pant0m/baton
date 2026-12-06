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

// ApplicableIssueSteps prefers the issue type, then the project, then the workspace default.
func ApplicableIssueSteps(ctx context.Context, q *db.Queries, wsID uuid.UUID, projectID pgtype.UUID, typeKey string) ([]Step, error) {
	workflowID, err := applicableIssueWorkflowID(ctx, q, wsID, projectID, typeKey)
	if err != nil {
		return nil, err
	}
	return issueWorkflowSteps(ctx, q, wsID, workflowID)
}

func applicableIssueWorkflowID(ctx context.Context, q *db.Queries, wsID uuid.UUID, projectID pgtype.UUID, typeKey string) (uuid.UUID, error) {
	var projectWorkflow uuid.UUID
	if projectID.Valid {
		row, err := q.GetProject(ctx, db.GetProjectParams{WorkspaceID: wsID, ID: projectID.Bytes})
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, ErrValidation{Field: "project_id", Message: "project must exist in this workspace"}
		}
		if err != nil {
			return uuid.Nil, fmt.Errorf("load issue project: %w", err)
		}
		projectWorkflow = row.WorkflowID
	}
	typeWorkflow, err := activeIssueTypeWorkflowID(ctx, q, wsID, typeKey)
	if err != nil || typeWorkflow != uuid.Nil {
		return typeWorkflow, err
	}
	if projectID.Valid {
		return projectWorkflow, nil
	}
	return defaultWorkflowID(ctx, q, wsID)
}

func activeIssueTypeWorkflowID(ctx context.Context, q *db.Queries, wsID uuid.UUID, typeKey string) (uuid.UUID, error) {
	if typeKey == "" {
		return uuid.Nil, nil
	}
	id, err := q.GetIssueTypeWorkflow(ctx, db.GetIssueTypeWorkflowParams{WorkspaceID: wsID, Key: typeKey})
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, nil
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("read issue type workflow: %w", err)
	}
	return id, nil
}

// The built-in fallback alone does not opt projectless issues into workflow handoff.
func issueHasScopedWorkflow(ctx context.Context, q *db.Queries, issue db.Issue) (bool, error) {
	if issue.ProjectID.Valid {
		return true, nil
	}
	id, err := activeIssueTypeWorkflowID(ctx, q, issue.WorkspaceID, issue.IssueTypeKey)
	return id != uuid.Nil, err
}

func issueWorkflowSteps(ctx context.Context, q *db.Queries, wsID, workflowID uuid.UUID) ([]Step, error) {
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
	projectID, target, typeKey := row.ProjectID, row.StatusKey, row.IssueTypeKey
	if in.IssueTypeKey != nil {
		typeKey = *in.IssueTypeKey
	}
	if in.ProjectID != nil {
		projectID = *in.ProjectID
	}
	movesProject := projectID != row.ProjectID
	if movesProject {
		if err := ensureProjectAcceptsIssues(ctx, q, row.WorkspaceID, projectID); err != nil {
			return "", Step{}, false, err
		}
	}
	if in.StatusKey != nil {
		target = *in.StatusKey
		if err := s.lockIssueStatus(ctx, tx, row.WorkspaceID, target); err != nil {
			return "", Step{}, false, err
		}
	}
	if !movesProject && target == row.StatusKey && typeKey == row.IssueTypeKey {
		return target, Step{}, false, nil
	}
	workflowID, err := applicableIssueWorkflowID(ctx, q, row.WorkspaceID, projectID, typeKey)
	if err != nil {
		return "", Step{}, false, err
	}
	steps, err := issueWorkflowSteps(ctx, q, row.WorkspaceID, workflowID)
	if err != nil {
		return "", Step{}, false, err
	}
	step, found := findIssueStep(steps, target)
	if found {
		if target == row.StatusKey {
			if !step.RequiresReview {
				return target, Step{}, movesProject, nil
			}
			previousID, err := applicableIssueWorkflowID(ctx, q, row.WorkspaceID, row.ProjectID, row.IssueTypeKey)
			if err != nil {
				return "", Step{}, false, err
			}
			if workflowID == previousID {
				return target, Step{}, movesProject, nil
			}
		}
		return target, step, movesProject, nil
	}
	if in.StatusKey != nil {
		return "", Step{}, false, statusNotInWorkflowError(target, steps)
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
		return target, step, movesProject, nil
	}
	return target, Step{}, movesProject, nil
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
