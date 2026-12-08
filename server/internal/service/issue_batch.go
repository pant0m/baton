package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

const maxBatchIssueIDs = 100

type BatchIssuesInput struct {
	IssueIDs       []uuid.UUID `json:"issue_ids"`
	Action         string      `json:"action"`
	StatusKey      *string     `json:"status_key"`
	DeferStart     bool        `json:"defer_start"`
	Priority       *string     `json:"priority"`
	AssigneeType   *string     `json:"assignee_type"`
	AssigneeID     *uuid.UUID  `json:"assignee_id"`
	ClearAssignee  bool        `json:"clear_assignee"`
	OwnerID        *uuid.UUID  `json:"owner_id"`
	ClearOwner     bool        `json:"clear_owner"`
	ProjectID      *uuid.UUID  `json:"project_id"`
	ClearProject   bool        `json:"clear_project"`
	AddLabelIDs    []uuid.UUID `json:"add_label_ids"`
	RemoveLabelIDs []uuid.UUID `json:"remove_label_ids"`
	ClearLabels    bool        `json:"clear_labels"`
	StartDate      *string     `json:"start_date"`
	ClearStartDate bool        `json:"clear_start_date"`
	DueDate        *string     `json:"due_date"`
	ClearDueDate   bool        `json:"clear_due_date"`
	ParentID       *uuid.UUID  `json:"parent_id"`
	ClearParent    bool        `json:"clear_parent"`
}

type BatchSkippedIssue struct {
	ID         uuid.UUID `json:"id"`
	Identifier string    `json:"identifier"`
	Reason     string    `json:"reason"`
	// Code and Field use the vocabulary of error responses, so a client can say why in its own language.
	Code  string `json:"code"`
	Field string `json:"field,omitempty"`
}

func newBatchSkippedIssue(id uuid.UUID, identifier string, err error) BatchSkippedIssue {
	out := BatchSkippedIssue{ID: id, Identifier: identifier, Reason: err.Error()}
	var invalid ErrValidation
	switch {
	case errors.As(err, &invalid):
		out.Code, out.Field = "validation", invalid.Field
	case errors.Is(err, ErrParentCycle):
		out.Code = "parent_cycle"
	case errors.Is(err, ErrProjectArchived):
		out.Code = "project_archived"
	case errors.Is(err, ErrStatusNotInWorkflow):
		out.Code = "status_not_in_workflow"
	case errors.Is(err, ErrReviewRequired):
		out.Code = "review_required"
	case errors.Is(err, ErrIssueNotFound):
		out.Code = "not_found"
	case errors.Is(err, ErrIssueDeleteForbidden):
		out.Code = "forbidden"
	case errors.Is(err, errIssueHasActiveRun):
		out.Code = "issue_has_active_run"
	}
	return out
}

type BatchIssuesResult struct {
	UpdatedIDs []uuid.UUID         `json:"updated_ids"`
	DeletedIDs []uuid.UUID         `json:"deleted_ids"`
	Skipped    []BatchSkippedIssue `json:"skipped"`
}

func (s *IssueService) Batch(ctx context.Context, wsID uuid.UUID, actor Actor, role string, in BatchIssuesInput) (BatchIssuesResult, error) {
	if err := DenyChatRunPrincipal(ctx); err != nil {
		return BatchIssuesResult{}, err
	}
	if principal, fromRun := RunPrincipalFrom(ctx); fromRun && !principal.IsChiefOfStaff {
		return BatchIssuesResult{}, RunForbidden("only workspace members or the Chief of Staff agent may batch-update issues; update your assigned issue directly instead")
	}
	if actor.Type == "" || actor.ID == uuid.Nil {
		return BatchIssuesResult{}, errMissingActor
	}
	if len(in.IssueIDs) < 1 || len(in.IssueIDs) > maxBatchIssueIDs {
		return BatchIssuesResult{}, ErrValidation{Field: "issue_ids", Message: "issue_ids must contain 1 to 100 UUIDs"}
	}
	dedupIDs := make([]uuid.UUID, 0, len(in.IssueIDs))
	seen := make(map[uuid.UUID]struct{}, len(in.IssueIDs))
	for _, id := range in.IssueIDs {
		if id == uuid.Nil {
			return BatchIssuesResult{}, ErrValidation{Field: "issue_ids", Message: "issue_ids must contain valid non-nil UUIDs"}
		}
		if _, dup := seen[id]; !dup {
			seen[id] = struct{}{}
			dedupIDs = append(dedupIDs, id)
		}
	}

	action := strings.TrimSpace(in.Action)
	if action != "update" && action != "delete" {
		return BatchIssuesResult{}, ErrValidation{Field: "action", Message: "action must be update or delete"}
	}
	if in.DeferStart && (action != "update" || in.StatusKey == nil) {
		return BatchIssuesResult{}, ErrValidation{Field: "defer_start", Message: "defer_start requires a status update; pass action=\"update\" with \"status_key\" (--status)"}
	}
	if _, run := RunPrincipalFrom(ctx); run && (in.DeferStart || action == "delete") {
		if action == "delete" {
			return BatchIssuesResult{}, RunForbidden("run tokens cannot batch-delete issues; only workspace members may delete issues in batch")
		}
		return BatchIssuesResult{}, RunForbidden("run token cannot set field \"defer_start\" on batch updates; omit defer_start")
	}

	out := BatchIssuesResult{
		UpdatedIDs: []uuid.UUID{},
		DeletedIDs: []uuid.UUID{},
		Skipped:    []BatchSkippedIssue{},
	}

	if action == "delete" {
		for _, id := range dedupIDs {
			skipped, err := s.batchDeleteOne(ctx, wsID, id, actor, role)
			if err != nil {
				return BatchIssuesResult{}, err
			}
			if skipped != nil {
				out.Skipped = append(out.Skipped, *skipped)
			} else {
				out.DeletedIDs = append(out.DeletedIDs, id)
			}
		}
		return out, nil
	}

	updateSpec, addLabelIDs, err := s.validateBatchUpdateInput(ctx, wsID, actor, in)
	if err != nil {
		return BatchIssuesResult{}, err
	}

	workspace, err := issueWorkspace(ctx, s.queries, wsID)
	if err != nil {
		return BatchIssuesResult{}, err
	}
	visible, err := visibleIssueFilter(ctx, s.queries, wsID, dedupIDs)
	if err != nil {
		return BatchIssuesResult{}, fmt.Errorf("filter batch issue identifiers: %w", err)
	}
	numRows, err := s.queries.ListIssueNumbersByIDs(ctx, db.ListIssueNumbersByIDsParams{
		WorkspaceID: wsID,
		Ids:         dedupIDs,
	})
	if err != nil {
		return BatchIssuesResult{}, fmt.Errorf("list batch issue identifiers: %w", err)
	}
	identByID := make(map[uuid.UUID]string, len(numRows))
	for _, r := range numRows {
		if visible != nil && !visible[r.ID] {
			continue
		}
		identByID[r.ID] = FormatIssueIdentifier(workspace.IssuePrefix, r.Number)
	}

	for _, id := range dedupIDs {
		spec := updateSpec
		spec.AddLabelIDs = addLabelIDs
		_, updateErr := s.update(ctx, wsID, id.String(), spec, true)
		if updateErr != nil {
			out.Skipped = append(out.Skipped, newBatchSkippedIssue(id, identByID[id], updateErr))
			continue
		}
		out.UpdatedIDs = append(out.UpdatedIDs, id)
	}
	return out, nil
}

func (s *IssueService) validateBatchUpdateInput(ctx context.Context, wsID uuid.UUID, actor Actor, in BatchIssuesInput) (IssueInput, []uuid.UUID, error) {
	if in.ClearAssignee && (in.AssigneeID != nil || (in.AssigneeType != nil && strings.TrimSpace(*in.AssigneeType) != "")) {
		return IssueInput{}, nil, ErrValidation{Field: "assignee_id", Message: "cannot specify assignee with clear_assignee"}
	}
	if in.ClearOwner && in.OwnerID != nil {
		return IssueInput{}, nil, ErrValidation{Field: "owner_id", Message: "cannot specify owner_id with clear_owner"}
	}
	if in.ClearProject && in.ProjectID != nil {
		return IssueInput{}, nil, ErrValidation{Field: "project_id", Message: "cannot specify project_id with clear_project"}
	}
	if in.ClearParent && in.ParentID != nil {
		return IssueInput{}, nil, ErrValidation{Field: "parent_id", Message: "cannot specify parent_id with clear_parent"}
	}
	if in.ClearLabels && (len(in.AddLabelIDs) > 0 || len(in.RemoveLabelIDs) > 0) {
		return IssueInput{}, nil, ErrValidation{Field: "clear_labels", Message: "cannot add or remove labels with clear_labels"}
	}

	spec := IssueInput{DeferStart: in.DeferStart}
	hasMutation := false

	if in.StatusKey != nil {
		key := strings.TrimSpace(*in.StatusKey)
		statuses, err := s.queries.ListIssueStatuses(ctx, wsID)
		if err != nil {
			return IssueInput{}, nil, fmt.Errorf("list statuses for batch: %w", err)
		}
		if key == "" || !slices.ContainsFunc(statuses, func(st db.IssueStatus) bool { return st.Key == key }) {
			validKeys := make([]string, 0, len(statuses))
			for _, st := range statuses {
				validKeys = append(validKeys, st.Key)
			}
			return IssueInput{}, nil, InvalidWorkspaceEnumError("status_key", key, validKeys, workspaceEnumListCap, "baton status list")
		}
		spec.StatusKey = &key
		hasMutation = true
	}

	if in.Priority != nil {
		p := strings.TrimSpace(*in.Priority)
		if !ValidPriority(p) {
			return IssueInput{}, nil, InvalidEnumError("priority", p, AllowedIssuePriorities...)
		}
		spec.Priority = &p
		hasMutation = true
	}

	if in.ClearAssignee {
		spec.SetAssignee = true
		spec.Assignee = nil
		hasMutation = true
	} else if in.AssigneeType != nil || in.AssigneeID != nil {
		aType := ""
		if in.AssigneeType != nil {
			aType = strings.TrimSpace(*in.AssigneeType)
		}
		if aType == "none" && in.AssigneeID == nil {
			spec.SetAssignee = true
			spec.Assignee = nil
			hasMutation = true
		} else {
			if !ValidAssigneeActorType(aType) {
				return IssueInput{}, nil, ErrValidation{Field: "assignee_type", Message: "assignee type must be member, agent or squad"}
			}
			if in.AssigneeID == nil || *in.AssigneeID == uuid.Nil {
				return IssueInput{}, nil, ErrValidation{Field: "assignee_id", Message: "assignee_id is required"}
			}
			switch aType {
			case ActorMember:
				ok, err := isIssueMember(ctx, s.queries, wsID, *in.AssigneeID)
				if err != nil {
					return IssueInput{}, nil, err
				}
				if !ok {
					return IssueInput{}, nil, ErrValidation{Field: "assignee_id", Message: "assignee must belong to this workspace"}
				}
			case ActorAgent:
				ag, err := s.queries.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: *in.AssigneeID})
				if errors.Is(err, pgx.ErrNoRows) || (err == nil && ag.ArchivedAt.Valid) {
					return IssueInput{}, nil, ErrValidation{Field: "assignee_id", Message: "assignee agent must be active in this workspace"}
				}
				if err != nil {
					return IssueInput{}, nil, fmt.Errorf("read batch assignee agent: %w", err)
				}
				if err := requireAgentAccess(ctx, s.queries, ag, agentRequester(ctx, actor), ErrValidation{Field: "assignee_id", Message: "assignee agent must be active in this workspace"}); err != nil {
					return IssueInput{}, nil, err
				}
			case ActorSquad:
				sq, err := s.queries.GetSquad(ctx, db.GetSquadParams{WorkspaceID: wsID, ID: *in.AssigneeID})
				if errors.Is(err, pgx.ErrNoRows) || (err == nil && sq.ArchivedAt.Valid) {
					return IssueInput{}, nil, ErrValidation{Field: "assignee_id", Message: "assignee squad must be active in this workspace"}
				}
				if err != nil {
					return IssueInput{}, nil, fmt.Errorf("read batch assignee squad: %w", err)
				}
			}
			spec.SetAssignee = true
			spec.Assignee = &Actor{Type: aType, ID: *in.AssigneeID}
			hasMutation = true
		}
	}

	if in.ClearOwner {
		empty := pgtype.UUID{}
		spec.OwnerID = &empty
		hasMutation = true
	} else if in.OwnerID != nil {
		if *in.OwnerID == uuid.Nil {
			return IssueInput{}, nil, ErrValidation{Field: "owner_id", Message: "owner must be a workspace member"}
		}
		ok, err := isIssueMember(ctx, s.queries, wsID, *in.OwnerID)
		if err != nil {
			return IssueInput{}, nil, err
		}
		if !ok {
			return IssueInput{}, nil, ErrValidation{Field: "owner_id", Message: "owner must be a workspace member"}
		}
		val := pgconv.UUID(*in.OwnerID)
		spec.OwnerID = &val
		hasMutation = true
	}

	if in.ClearProject {
		empty := pgtype.UUID{}
		spec.ProjectID = &empty
		hasMutation = true
	} else if in.ProjectID != nil {
		if *in.ProjectID == uuid.Nil {
			return IssueInput{}, nil, ErrValidation{Field: "project_id", Message: "project must belong to this workspace"}
		}
		project, err := s.queries.GetProject(ctx, db.GetProjectParams{WorkspaceID: wsID, ID: *in.ProjectID})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return IssueInput{}, nil, ErrValidation{Field: "project_id", Message: "project must belong to this workspace"}
			}
			return IssueInput{}, nil, fmt.Errorf("read batch project: %w", err)
		}
		if err := projectAcceptsIssuesFrom(ctx, s.queries, project, ErrValidation{Field: "project_id", Message: "project must belong to this workspace"}); err != nil {
			return IssueInput{}, nil, err
		}
		val := pgconv.UUID(*in.ProjectID)
		spec.ProjectID = &val
		hasMutation = true
	}

	for _, date := range []struct {
		field string
		value *string
		clear bool
		into  **pgtype.Date
	}{
		{"start_date", in.StartDate, in.ClearStartDate, &spec.StartDate},
		{"due_date", in.DueDate, in.ClearDueDate, &spec.DueDate},
	} {
		if date.clear && date.value != nil {
			return IssueInput{}, nil, ErrValidation{Field: date.field, Message: "cannot specify a date with its clear flag"}
		}
		if date.clear {
			*date.into = &pgtype.Date{}
			hasMutation = true
		} else if date.value != nil {
			parsed, err := time.Parse(time.DateOnly, *date.value)
			if err != nil || parsed.Year() <= 0 || parsed.Format(time.DateOnly) != *date.value {
				return IssueInput{}, nil, ErrValidation{Field: date.field, Message: "expected a YYYY-MM-DD date"}
			}
			*date.into = &pgtype.Date{Time: parsed, Valid: true}
			hasMutation = true
		}
	}

	// Each issue checks the parent again under the workspace lock, as a single update does.
	if in.ClearParent {
		spec.ParentID = &pgtype.UUID{}
		hasMutation = true
	} else if in.ParentID != nil {
		if *in.ParentID == uuid.Nil {
			return IssueInput{}, nil, ErrValidation{Field: "parent_id", Message: "parent must be an issue in this workspace"}
		}
		spec.ParentID = new(pgconv.UUID(*in.ParentID))
		hasMutation = true
	}

	if in.ClearLabels {
		spec.SetLabels = true
		hasMutation = true
	}
	if len(in.RemoveLabelIDs) > 0 {
		ids, err := normalizeBatchLabelIDs("remove_label_ids", in.RemoveLabelIDs)
		if err != nil {
			return IssueInput{}, nil, err
		}
		if slices.ContainsFunc(in.AddLabelIDs, func(id uuid.UUID) bool { return slices.Contains(ids, id) }) {
			return IssueInput{}, nil, ErrValidation{Field: "remove_label_ids", Message: "a label cannot be added and removed together"}
		}
		spec.RemoveLabelIDs = ids
		hasMutation = true
	}

	var normalizedAddLabels []uuid.UUID
	if len(in.AddLabelIDs) > 0 {
		ids, err := normalizeBatchLabelIDs("add_label_ids", in.AddLabelIDs)
		if err != nil {
			return IssueInput{}, nil, err
		}
		err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			locked, lockErr := s.queries.WithTx(tx).LockLabelsForShare(ctx, db.LockLabelsForShareParams{
				WorkspaceID: wsID,
				Ids:         ids,
			})
			if lockErr != nil {
				return fmt.Errorf("verify batch labels: %w", lockErr)
			}
			if len(locked) != len(ids) {
				return invalidWorkspaceLabelError(ctx, s.queries.WithTx(tx), wsID, "add_label_ids", ids, locked)
			}
			return nil
		})
		if err != nil {
			return IssueInput{}, nil, err
		}
		normalizedAddLabels = ids
		hasMutation = true
	}

	if !hasMutation {
		return IssueInput{}, nil, ErrValidation{Field: "action", Message: "update batch requires at least one field to modify"}
	}
	return spec, normalizedAddLabels, nil
}

func normalizeBatchLabelIDs(field string, raw []uuid.UUID) ([]uuid.UUID, error) {
	if slices.Contains(raw, uuid.Nil) {
		return nil, ErrValidation{Field: field, Message: fmt.Sprintf("invalid label ID %q in %s; pass non-nil label UUIDs (run \"baton label list\")", uuid.Nil, field)}
	}
	ids, err := normalizeIssueLabelIDs(raw)
	if err != nil {
		return nil, ErrValidation{Field: field, Message: fmt.Sprintf("invalid label IDs in %s (got %d unique IDs, max %d; first ID %s)", field, len(raw), maxIssueLabels, raw[0])}
	}
	return ids, nil
}

func (s *IssueService) batchDeleteOne(ctx context.Context, wsID, issueID uuid.UUID, actor Actor, role string) (*BatchSkippedIssue, error) {
	var (
		skipped             *BatchSkippedIssue
		ident               string
		deletedID           uuid.UUID
		deletedProjectID    pgtype.UUID
		parentID            pgtype.UUID
		dependents          []uuid.UUID
		dependencyNeighbors []uuid.UUID
		cancelled           []db.Run
		children            []db.ClearIssueParentsRow
		childIDs            []uuid.UUID
	)

	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := lockIssueWorkspace(ctx, q, wsID); err != nil {
			return err
		}
		workspace, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		row, err := q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: wsID, ID: issueID})
		if errors.Is(err, pgx.ErrNoRows) {
			missing := newBatchSkippedIssue(issueID, "", ErrIssueNotFound)
			skipped = &missing
			return nil
		}
		if err != nil {
			return fmt.Errorf("load batch delete issue: %w", err)
		}
		if err := checkIssueVisible(ctx, q, wsID, row); err != nil {
			if errors.Is(err, ErrIssueNotFound) {
				missing := newBatchSkippedIssue(issueID, "", ErrIssueNotFound)
				skipped = &missing
				return nil
			}
			return err
		}
		ident = FormatIssueIdentifier(workspace.IssuePrefix, row.Number)
		_, fromRun := RunPrincipalFrom(ctx)
		if (row.CreatorType != actor.Type || row.CreatorID != actor.ID) && (fromRun || !CanAdministerWorkspace(role)) {
			denied := newBatchSkippedIssue(row.ID, ident, ErrIssueDeleteForbidden)
			skipped = &denied
			return nil
		}
		if _, err := q.LockIssueAndChildren(ctx, db.LockIssueAndChildrenParams{WorkspaceID: wsID, ID: row.ID}); err != nil {
			return fmt.Errorf("lock issue and children for batch delete: %w", err)
		}

		var errExec error
		cancelled, children, childIDs, dependents, dependencyNeighbors, errExec = s.executeIssueDeleteTx(ctx, tx, q, wsID, row, actor, true)
		if errExec != nil {
			return errExec
		}
		deletedID = row.ID
		deletedProjectID = row.ProjectID
		parentID = row.ParentID
		return nil
	})
	if errors.Is(err, errIssueHasActiveRun) {
		busy := newBatchSkippedIssue(issueID, ident, errIssueHasActiveRun)
		return &busy, nil
	}
	if err != nil {
		return nil, err
	}
	if skipped != nil {
		return skipped, nil
	}
	s.Runs.reconcileParent(ctx, wsID, parentID.Bytes, actor)
	s.publishIssueDeletedEffects(ctx, wsID, actor, deletedID, pgconv.PtrUUID(deletedProjectID), dependents, dependencyNeighbors, cancelled, children, childIDs)
	return nil, nil
}
