package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

func getWakeup(ctx context.Context, q *db.Queries, wsID, id uuid.UUID) (db.Wakeup, error) {
	row, err := q.GetWakeup(ctx, db.GetWakeupParams{WorkspaceID: wsID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.Wakeup{}, ErrWakeupNotFound
	}
	if err != nil {
		return db.Wakeup{}, fmt.Errorf("read wakeup: %w", err)
	}
	return row, nil
}

func checkWakeupEditor(ctx context.Context, q *db.Queries, row db.Wakeup, dest wakeupDestination, actor Actor) error {
	if row.ChatID.Valid {
		if _, err := loadAccessibleWakeupChat(ctx, q, row.WorkspaceID, row.ChatID.Bytes, false); err != nil {
			return err
		}
	} else {
		if dest.issue.ID == uuid.Nil {
			return ErrWakeupNotFound
		}
		if err := checkIssueVisible(ctx, q, row.WorkspaceID, dest.issue); err != nil {
			if errors.Is(err, ErrIssueNotFound) {
				return ErrWakeupNotFound
			}
			return err
		}
	}
	if principal, ok := RunPrincipalFrom(ctx); ok {
		if principal.WorkspaceID != row.WorkspaceID {
			return runWorkspaceForbidden(principal.WorkspaceID)
		}
		if actor.Type != ActorAgent || actor.ID != principal.AgentID || row.CreatedByType != actor.Type || row.CreatedByID != actor.ID {
			return RunForbidden(fmt.Sprintf("run token may only update or cancel wakeups created by its own agent (%s)", principal.AgentID))
		}
	} else if actor.Type != ActorMember {
		return errMissingActor
	}
	if row.ChatID.Valid {
		return nil
	}
	return checkIssueWakeupAccess(ctx, row.WorkspaceID, dest.issue.ID)
}

func (s *WakeupService) lockWakeupRuns(ctx context.Context, q *db.Queries, wsID uuid.UUID, ids []uuid.UUID) ([]db.Run, error) {
	auth, fromRun := ctx.Value(runPrincipalContextKey{}).(runAuthentication)
	if fromRun {
		ids = append(ids, auth.principal.RunID)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	runs, err := q.LockRunsByID(ctx, db.LockRunsByIDParams{WorkspaceID: wsID, Ids: ids})
	if err != nil {
		return nil, fmt.Errorf("lock wakeup runs: %w", err)
	}
	if fromRun {
		p := auth.principal
		for _, run := range runs {
			if run.ID == p.RunID && run.AgentID == p.AgentID && p.WorkspaceID == wsID && activeRun(run.Status) {
				return runs, checkRunWriteToken(ctx, q, p, auth.tokenHash, s.now)
			}
		}
		return nil, ErrRunTokenRevoked
	}
	return runs, nil
}

type wakeupEdit struct {
	row     db.Wakeup
	dest    wakeupDestination
	runs    []db.Run
	inputs  []db.RunInput
	removed bool
}

func (s *WakeupService) lockWakeupEdit(ctx context.Context, q *db.Queries, wsID, id uuid.UUID, actor Actor, withdraw bool) (wakeupEdit, error) {
	var edit wakeupEdit
	initial, err := getWakeup(ctx, q, wsID, id)
	if err != nil {
		return edit, err
	}
	edit.dest, err = lockWakeupDestination(ctx, q, initial)
	if err != nil && !isWakeupUnavailable(err) {
		return edit, err
	}
	if err := checkWakeupEditor(ctx, q, initial, edit.dest, actor); err != nil {
		return edit, err
	}
	var ids []uuid.UUID
	if withdraw {
		ids, err = q.ListQueuedWakeupRunIDs(ctx, db.ListQueuedWakeupRunIDsParams{WorkspaceID: wsID, WakeupID: pgconv.UUID(id)})
		if err != nil {
			return edit, fmt.Errorf("list queued wakeup runs: %w", err)
		}
	}
	edit.runs, err = s.lockWakeupRuns(ctx, q, wsID, ids)
	if err != nil {
		return edit, err
	}
	return edit, nil
}

func (e *wakeupEdit) withdrawQueued(ctx context.Context, q *db.Queries, wsID, wakeupID uuid.UUID, now time.Time) error {
	var ids []uuid.UUID
	kept := e.runs[:0]
	for _, run := range e.runs {
		if run.Status != "queued" || !run.WakeupID.Valid || run.WakeupID.Bytes != wakeupID {
			continue
		}
		cancelled, err := cancelRunTx(ctx, q, run, now)
		if err != nil {
			return err
		}
		if run.ChatID.Valid {
			if _, err := q.WithdrawUnansweredChatMessagesForRun(ctx, db.WithdrawUnansweredChatMessagesForRunParams{
				WorkspaceID: wsID, ChatID: run.ChatID.Bytes, RunID: run.ID, UpdatedAt: pgconv.Timestamptz(now),
			}); err != nil {
				return fmt.Errorf("withdraw queued wakeup message: %w", err)
			}
		}
		kept = append(kept, cancelled)
		ids = append(ids, run.ID)
	}
	e.runs = kept
	if len(ids) > 0 {
		inputs, err := q.TerminalizePendingRunInputs(ctx, db.TerminalizePendingRunInputsParams{
			WorkspaceID: wsID, RunIds: ids, Status: "superseded", FailureReason: "wakeup_withdrawn", UpdatedAt: now,
		})
		if err != nil {
			return fmt.Errorf("withdraw queued wakeup inputs: %w", err)
		}
		e.inputs = inputs
	}
	return nil
}

func (s *WakeupService) Update(ctx context.Context, wsID, id uuid.UUID, actor Actor, in UpdateWakeupInput) (Wakeup, error) {
	if actor.Type == "" || actor.ID == uuid.Nil {
		return Wakeup{}, errMissingActor
	}
	hasTime := in.FireAt != nil && !in.FireAt.IsZero() || in.DelayMinutes != nil
	hasUpdate := hasTime || in.Prompt != nil || in.Status != nil || in.IntervalMinutes != nil
	if in.WakeNow {
		if hasUpdate {
			return Wakeup{}, ErrValidation{Field: "wake_now", Message: "wake_now must be used on its own"}
		}
		candidate, err := getWakeup(ctx, s.queries, wsID, id)
		if err != nil {
			return Wakeup{}, err
		}
		eff, err := s.processWakeupCandidate(ctx, candidate, s.now(), &actor)
		if err != nil {
			return Wakeup{}, err
		}
		s.publishWakeupFire(eff)
		return eff.wakeup, nil
	}
	if !hasUpdate {
		return Wakeup{}, ErrValidation{Field: "wakeup", Message: "provide fire_at, delay_minutes, prompt, status, interval_minutes, or wake_now"}
	}
	if in.IntervalMinutes != nil && (*in.IntervalMinutes < 1 || *in.IntervalMinutes > maxWakeupIntervalMinutes) {
		return Wakeup{}, ErrValidation{Field: "interval_minutes", Message: "interval_minutes must be between 1 and 10080"}
	}
	var prompt string
	if in.Prompt != nil {
		var err error
		prompt, err = validateWakeupPrompt(*in.Prompt)
		if err != nil {
			return Wakeup{}, err
		}
	}
	var status string
	if in.Status != nil {
		status = *in.Status
		if status != "cancelled" && status != "pending" {
			return Wakeup{}, ErrValidation{Field: "status", Message: "status must be cancelled or pending"}
		}
	}
	now := s.now()
	var edit wakeupEdit
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		var err error
		edit, err = s.lockWakeupEdit(ctx, q, wsID, id, actor, status == "cancelled")
		if err != nil {
			return err
		}
		if status == "cancelled" {
			if err := edit.withdrawQueued(ctx, q, wsID, id, now); err != nil {
				return err
			}
		} else {
			edit.runs = nil
		}
		row, err := q.LockWakeupForUpdate(ctx, db.LockWakeupForUpdateParams{WorkspaceID: wsID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrWakeupNotFound
		}
		if err != nil {
			return fmt.Errorf("lock wakeup to update: %w", err)
		}
		retry := row.Status == "failed" && status == "pending"
		cancel := status == "cancelled" && (row.Status == "pending" || len(edit.runs) > 0)
		if row.Status != "pending" && !retry && !cancel {
			return wakeupNotPendingError(row.ID, row.Status)
		}
		if retry {
			if edit.dest.chat.ArchivedAt.Valid {
				return ErrChatArchived
			}
			if err := checkWakeupRetryCondition(ctx, q, row); err != nil {
				return err
			}
			creator := Actor{Type: row.CreatedByType, ID: row.CreatedByID}
			if err := checkWakeupLimits(ctx, q, wsID, row.IssueID, row.ChatID, creator); err != nil {
				return err
			}
		}
		p := db.UpdateWakeupParams{
			WorkspaceID: wsID, ID: id, FireAt: row.FireAt, Prompt: row.Prompt, Status: row.Status, NextFireAt: row.NextFireAt,
			IntervalMinutes: row.IntervalMinutes, UpdatedAt: now,
		}
		if hasTime {
			p.FireAt, err = resolveWakeupFireAt(now, in.FireAt, in.DelayMinutes, row.Kind == "condition")
			if err != nil {
				return err
			}
		}
		if in.IntervalMinutes != nil {
			if row.ConditionType != "periodic" || row.IntervalMinutes <= 0 {
				return ErrValidation{Field: "interval_minutes", Message: "only a periodic wakeup that checks at an interval has one to change"}
			}
			// The new interval counts from now, like the first check of a new periodic wakeup.
			p.IntervalMinutes = int32(*in.IntervalMinutes)
			next := now.Add(time.Duration(p.IntervalMinutes) * time.Minute).UTC()
			if !next.Before(p.FireAt) {
				return ErrValidation{Field: "fire_at", Message: "the end time must follow the next periodic check"}
			}
			p.NextFireAt = pgconv.Timestamptz(next)
		} else if row.ConditionType == "periodic" && (hasTime || retry) {
			next, err := rescheduleWakeupSlot(row, now, p.FireAt)
			if err != nil {
				return err
			}
			p.NextFireAt = pgconv.Timestamptz(next)
		}
		if in.Prompt != nil {
			p.Prompt = prompt
		}
		if status != "" {
			p.Status = status
		}
		edit.row, err = q.UpdateWakeup(ctx, p)
		if err != nil {
			return fmt.Errorf("update wakeup: %w", err)
		}
		if cancel && row.IssueID.Valid {
			edit.removed = true
			return recordWakeupActivity(ctx, q, edit.row, actor, "wakeup_removed", now)
		}
		return nil
	})
	if err != nil {
		return Wakeup{}, err
	}
	s.publishWakeupEdit(edit, actor)
	return toWakeup(edit.row), nil
}

func (s *WakeupService) Delete(ctx context.Context, wsID, id uuid.UUID, actor Actor) error {
	if actor.Type == "" || actor.ID == uuid.Nil {
		return errMissingActor
	}
	var edit wakeupEdit
	now := s.now()
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		var err error
		edit, err = s.lockWakeupEdit(ctx, q, wsID, id, actor, true)
		if err != nil {
			return err
		}
		if err := edit.withdrawQueued(ctx, q, wsID, id, now); err != nil {
			return err
		}
		edit.row, err = q.LockWakeupForUpdate(ctx, db.LockWakeupForUpdateParams{WorkspaceID: wsID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrWakeupNotFound
		}
		if err != nil {
			return fmt.Errorf("lock wakeup for delete: %w", err)
		}
		if _, err := q.DeleteWakeup(ctx, db.DeleteWakeupParams{WorkspaceID: wsID, ID: id}); err != nil {
			return fmt.Errorf("delete wakeup: %w", err)
		}
		if edit.row.IssueID.Valid && edit.row.Status != "cancelled" {
			edit.removed = true
			return recordWakeupActivity(ctx, q, edit.row, actor, "wakeup_removed", now)
		}
		return nil
	})
	if err == nil {
		s.publishWakeupEdit(edit, actor)
	}
	return err
}

func (s *WakeupService) publishWakeupEdit(edit wakeupEdit, actor Actor) {
	var audience *uuid.UUID
	if edit.dest.chat.ID != uuid.Nil {
		audience = chatAudience(edit.dest.chat)
	}
	row := edit.row
	if edit.removed {
		s.publish(row.WorkspaceID, actor, EventActivityCreated, uuid.UUID(row.IssueID.Bytes))
	}
	for _, run := range edit.runs {
		s.runs.publishCancelled(actor, run, audience)
		for _, input := range edit.inputs {
			if input.RunID == run.ID {
				s.runs.publishRunInput(actor, run, input, audience)
			}
		}
	}
	s.publishScoped(row.WorkspaceID, actor, audience, EventWakeupChanged, WakeupChanged{
		ID: row.ID, IssueID: pgconv.PtrUUID(row.IssueID), ChatID: pgconv.PtrUUID(row.ChatID),
	})
}

func recordWakeupActivity(ctx context.Context, q *db.Queries, row db.Wakeup, actor Actor, action string, now time.Time) error {
	details := struct {
		Kind      string           `json:"kind"`
		Condition *WakeupCondition `json:"condition"`
		AgentID   uuid.UUID        `json:"agent_id"`
	}{row.Kind, wakeupCondition(row), row.AgentID}
	// The activity belongs to the destination issue's audience.
	if details.Condition != nil && row.WatchedIssueID != row.IssueID {
		details.Condition.IssueID = nil
		details.Condition.IssueIdentifier, details.Condition.IssueTitle = "", ""
		details.Condition.RunID = nil
	}
	payload, err := json.Marshal([]IssueActivityChange{{Action: action, Details: details}})
	if err != nil {
		return fmt.Errorf("encode wakeup activity: %w", err)
	}
	if err := q.InsertIssueActivities(ctx, db.InsertIssueActivitiesParams{
		WorkspaceID: row.WorkspaceID, IssueIds: []uuid.UUID{row.IssueID.Bytes}, ActorType: actor.Type, ActorID: actor.ID, Changes: payload, CreatedAt: now,
	}); err != nil {
		return fmt.Errorf("record wakeup activity: %w", err)
	}
	return nil
}
