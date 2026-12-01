package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
)

type issueTypeWorkflowChange struct {
	old, next uuid.UUID
}

type issueTypeWorkflowGroup struct {
	ids     []uuid.UUID
	missing map[string][]uuid.UUID
}

func (s *IssueService) changeIssueTypeIssues(ctx context.Context, tx pgx.Tx, q *db.Queries, before, after db.IssueType, remap map[string]string) (workflowIssueMoves, []uuid.UUID, error) {
	var moves workflowIssueMoves
	removed, err := retiredIssueTypeFields(before.Fields, after.Fields)
	if err != nil {
		return moves, nil, err
	}
	changesFields := len(removed) > 0 || before.Key != after.Key
	if before.WorkflowID == after.WorkflowID && !changesFields {
		return moves, nil, nil
	}
	wsID := before.WorkspaceID
	placements, err := q.ListIssueTypePlacements(ctx, db.ListIssueTypePlacementsParams{WorkspaceID: wsID, Key: before.Key})
	if err != nil || len(placements) == 0 {
		return moves, nil, err
	}
	var lockIDs []uuid.UUID
	if changesFields {
		for _, issue := range placements {
			lockIDs = append(lockIDs, issue.ID)
		}
	}
	if before.WorkflowID != after.WorkflowID {
		moves, err = s.migrateIssueTypeWorkflow(ctx, tx, q, before, after, placements, remap, lockIDs)
	} else {
		_, err = q.LockIssueSet(ctx, db.LockIssueSetParams{WorkspaceID: wsID, Ids: lockIDs})
	}
	if err != nil || !changesFields {
		return moves, nil, err
	}
	ids, err := q.UpdateIssuesForTypeChange(ctx, db.UpdateIssuesForTypeChangeParams{
		WorkspaceID: wsID, OldKey: before.Key, NewKey: after.Key, RemovedKeys: removed, UpdatedAt: s.now(),
	})
	return moves, ids, err
}

func retiredIssueTypeFields(before, after []byte) ([]string, error) {
	var oldFields, newFields []IssueTypeField
	if err := json.Unmarshal(before, &oldFields); err != nil {
		return nil, fmt.Errorf("decode previous issue type fields: %w", err)
	}
	if err := json.Unmarshal(after, &newFields); err != nil {
		return nil, fmt.Errorf("decode next issue type fields: %w", err)
	}
	removed := make([]string, 0)
	for _, field := range oldFields {
		if !slices.ContainsFunc(newFields, func(next IssueTypeField) bool { return next.Key == field.Key }) {
			removed = append(removed, field.Key)
		}
	}
	return removed, nil
}

func (s *IssueService) migrateIssueTypeWorkflow(ctx context.Context, tx pgx.Tx, q *db.Queries, before, after db.IssueType, issues []db.ListIssueTypePlacementsRow, remap map[string]string, lockIDs []uuid.UUID) (workflowIssueMoves, error) {
	wsID := before.WorkspaceID
	oldOverride, err := activeIssueTypeWorkflowID(ctx, q, wsID, before.Key)
	if err != nil {
		return workflowIssueMoves{}, err
	}
	var newOverride uuid.UUID
	if after.WorkflowID.Valid {
		newOverride = after.WorkflowID.Bytes
	}
	if before.ID != after.ID {
		newOverride, err = activeIssueTypeWorkflowID(ctx, q, wsID, after.Key)
		if err != nil {
			return workflowIssueMoves{}, err
		}
	}
	fallback, err := defaultWorkflowID(ctx, q, wsID)
	if err != nil {
		return workflowIssueMoves{}, err
	}
	groups := make(map[issueTypeWorkflowChange]*issueTypeWorkflowGroup)
	workflowIDs := make(map[uuid.UUID]struct{})
	for _, issue := range issues {
		projectWorkflow := fallback
		if issue.ProjectWorkflowID.Valid {
			projectWorkflow = issue.ProjectWorkflowID.Bytes
		}
		change := issueTypeWorkflowChange{old: oldOverride, next: newOverride}
		if change.old == uuid.Nil {
			change.old = projectWorkflow
		}
		if change.next == uuid.Nil {
			change.next = projectWorkflow
		}
		if change.old == change.next {
			continue
		}
		if groups[change] == nil {
			groups[change] = &issueTypeWorkflowGroup{missing: make(map[string][]uuid.UUID)}
		}
		group := groups[change]
		group.ids = append(group.ids, issue.ID)
		group.missing[issue.StatusKey] = append(group.missing[issue.StatusKey], issue.ID)
		workflowIDs[change.old], workflowIDs[change.next] = struct{}{}, struct{}{}
		lockIDs = append(lockIDs, issue.ID)
	}
	ids := sortUUIDs(slices.Collect(maps.Keys(workflowIDs)))
	steps, err := loadWorkflowSteps(ctx, q, wsID, ids)
	if err != nil {
		return workflowIssueMoves{}, err
	}
	missing := make(map[string]int)
	var missingMapping ErrStepsInUse
	applicable := make(map[string]string)
	var movedIDs []uuid.UUID
	for change, group := range groups {
		for key, issueIDs := range group.missing {
			if _, ok := findIssueStep(steps[change.next], key); ok {
				delete(group.missing, key)
				continue
			}
			missing[key] += len(issueIDs)
			movedIDs = append(movedIDs, issueIDs...)
		}
	}
	sources := make([]StepUsage, 0, len(missing))
	for _, key := range slices.Sorted(maps.Keys(missing)) {
		sources = append(sources, StepUsage{StatusKey: key, IssueCount: missing[key]})
	}
	if err := sortRemapSources(ctx, q, wsID, sources); err != nil {
		return workflowIssueMoves{}, err
	}
	for _, source := range sources {
		if _, ok := remap[source.StatusKey]; !ok {
			missingMapping.Statuses = append(missingMapping.Statuses, source)
		}
	}
	if len(missingMapping.Statuses) > 0 {
		return workflowIssueMoves{}, missingMapping
	}
	for change, group := range groups {
		var required []StepUsage
		for _, source := range sources {
			if count := len(group.missing[source.StatusKey]); count > 0 {
				required = append(required, StepUsage{StatusKey: source.StatusKey, IssueCount: count})
			}
		}
		mapping, err := validateWorkflowRemap(required, steps[change.next], remap)
		if err != nil {
			return workflowIssueMoves{}, err
		}
		maps.Copy(applicable, mapping)
	}
	for _, key := range slices.Sorted(maps.Keys(groupRemapSources(sources, applicable))) {
		if err := s.lockIssueStatus(ctx, tx, wsID, key); err != nil {
			var validation ErrValidation
			if errors.As(err, &validation) {
				return workflowIssueMoves{}, ErrValidation{Field: "remap", Message: fmt.Sprintf("target status %q must be active in this workspace", key)}
			}
			return workflowIssueMoves{}, err
		}
	}
	for _, id := range ids {
		if _, err := lockWorkflow(ctx, q, wsID, id); err != nil {
			return workflowIssueMoves{}, err
		}
	}
	now := s.now()
	migrateReviews := func() error {
		for change, group := range groups {
			mapping := make(map[string]string, len(group.missing))
			for key := range group.missing {
				mapping[key] = applicable[key]
			}
			if err := applyReviewMigration(ctx, q, wsID, workflowIssueScope{issueIDs: group.ids}, steps[change.old], steps[change.next], change.old, change.next, mapping, now); err != nil {
				return err
			}
		}
		return nil
	}
	return moveWorkflowIssues(ctx, q, wsID, workflowIssueScope{issueIDs: movedIDs}, sources, applicable, now, IssueActivityReasonWorkflowSwitch, lockIDs, migrateReviews)
}
