package service

import (
	"context"
	"fmt"
	"slices"

	"github.com/google/uuid"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

// The caller holds the chat row lock, which serializes scheduling, retries and dispatch.
func matchingPendingChatCondition(ctx context.Context, q *db.Queries, candidate db.Wakeup) (db.Wakeup, error) {
	rows, err := q.ListPendingChatConditionWakeups(ctx, db.ListPendingChatConditionWakeupsParams{
		WorkspaceID: candidate.WorkspaceID, ChatID: candidate.ChatID.Bytes,
	})
	if err != nil {
		return db.Wakeup{}, fmt.Errorf("list pending chat conditions: %w", err)
	}
	for _, row := range rows {
		if row.ConditionType == candidate.ConditionType &&
			row.WatchedIssueID == candidate.WatchedIssueID && row.WatchedRunID == candidate.WatchedRunID &&
			row.WatchedMemberID == candidate.WatchedMemberID && row.WatchedAssigneeType == candidate.WatchedAssigneeType &&
			row.WatchedAssigneeID == candidate.WatchedAssigneeID && row.WatchedLabelID == candidate.WatchedLabelID &&
			row.WatchedAgentID == candidate.WatchedAgentID && row.IntervalMinutes == candidate.IntervalMinutes &&
			row.DailyTime == candidate.DailyTime && row.TimeZone == candidate.TimeZone &&
			sameWakeupValues(row.WatchedStatuses, candidate.WatchedStatuses) &&
			sameWakeupValues(row.WatchedPrStates, candidate.WatchedPrStates) &&
			sameWakeupValues(row.WatchedOutcomes, candidate.WatchedOutcomes) {
			return row, nil
		}
	}
	return db.Wakeup{}, nil
}

func sameWakeupValues(a, b []string) bool {
	return !slices.ContainsFunc(a, func(value string) bool { return !slices.Contains(b, value) }) &&
		!slices.ContainsFunc(b, func(value string) bool { return !slices.Contains(a, value) })
}

func rescheduleMatchingChatWakeup(ctx context.Context, q *db.Queries, p db.CreateWakeupParams, actor Actor) (db.Wakeup, error) {
	row, err := matchingPendingChatCondition(ctx, q, db.Wakeup{
		WorkspaceID: p.WorkspaceID, ChatID: p.ChatID, ConditionType: p.ConditionType,
		WatchedIssueID: p.WatchedIssueID, WatchedRunID: p.WatchedRunID, WatchedMemberID: p.WatchedMemberID,
		WatchedAssigneeType: p.WatchedAssigneeType, WatchedAssigneeID: p.WatchedAssigneeID, WatchedLabelID: p.WatchedLabelID,
		WatchedAgentID: p.WatchedAgentID, WatchedStatuses: p.WatchedStatuses, WatchedPrStates: p.WatchedPrStates,
		WatchedOutcomes: p.WatchedOutcomes, IntervalMinutes: p.IntervalMinutes, DailyTime: p.DailyTime, TimeZone: p.TimeZone,
	})
	if err != nil || row.ID == uuid.Nil {
		return row, err
	}
	if err := checkWakeupEditor(ctx, q, row, wakeupDestination{}, actor); err != nil {
		return db.Wakeup{}, err
	}
	if p.MaxFires <= row.FireCount {
		return db.Wakeup{}, ErrValidation{Field: "max_fires", Message: "max_fires must exceed the number of firings already used"}
	}
	if row.ConditionType == "periodic" && row.NextFireAt.Valid {
		next, err := rescheduleWakeupSlot(row, p.Now, p.FireAt)
		if err != nil {
			return db.Wakeup{}, err
		}
		p.NextFireAt = pgconv.Timestamptz(next)
	}
	updated, err := q.RescheduleChatWakeup(ctx, db.RescheduleChatWakeupParams{
		WorkspaceID: p.WorkspaceID, ChatID: p.ChatID.Bytes, ID: row.ID, FireAt: p.FireAt, Prompt: p.Prompt, Summary: p.Summary,
		Mode: p.Mode, MaxFires: p.MaxFires, DeadlineAction: p.DeadlineAction, NextFireAt: p.NextFireAt,
		WatchedIssueIdentifier: p.WatchedIssueIdentifier, WatchedIssueTitle: p.WatchedIssueTitle, UpdatedAt: p.Now,
	})
	if err != nil {
		return db.Wakeup{}, fmt.Errorf("reschedule pending chat condition: %w", err)
	}
	return updated, nil
}

func checkWakeupRetryCondition(ctx context.Context, q *db.Queries, row db.Wakeup) error {
	if !row.ChatID.Valid || row.Kind != "condition" {
		return nil
	}
	existing, err := matchingPendingChatCondition(ctx, q, row)
	if err != nil {
		return err
	}
	if existing.ID != uuid.Nil {
		return ErrValidation{Field: "status", Message: "an equivalent condition is already pending in this chat"}
	}
	return nil
}
