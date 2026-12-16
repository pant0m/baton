package handler

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

func TestNeutralizeCommentForWebhook(t *testing.T) {
	wsID := uuid.New()
	issueID := uuid.New()
	commentID := uuid.New()
	authorID := uuid.New()
	runID := uuid.New()
	reactorID := uuid.New()
	now := time.Now().UTC().Truncate(time.Second)

	comment := service.Comment{
		Comment: db.Comment{
			ID:          commentID,
			WorkspaceID: wsID,
			IssueID:     issueID,
			SourceRunID: pgconv.UUID(runID),
			AuthorType:  "agent",
			AuthorID:    authorID,
			Body:        "Completed root-cause analysis",
			Revision:    1,
			CreatedAt:   now,
			UpdatedAt:   now,
		},
		Reactions: []service.CommentReactionSummary{
			{
				Emoji:       "👍",
				Count:       1,
				ReactedByMe: true,
				UserIDs:     []uuid.UUID{reactorID},
			},
		},
	}

	neutral := neutralizeCommentForWebhook(comment)
	if neutral.SourceRunID.Valid {
		t.Fatalf("expected webhook-neutral comment SourceRunID to be cleared, got %+v", neutral.SourceRunID)
	}
	if len(neutral.Reactions) != 1 || neutral.Reactions[0].ReactedByMe {
		t.Fatalf("expected webhook-neutral comment reactions to clear ReactedByMe, got %+v", neutral.Reactions)
	}
	if !comment.SourceRunID.Valid || !comment.Reactions[0].ReactedByMe {
		t.Fatalf("expected original comment struct not to be mutated in place")
	}

	payload, err := realtimePayload(service.Event{
		Type:        service.EventCommentCreated,
		WorkspaceID: wsID,
		Value:       neutral,
	})
	if err != nil {
		t.Fatalf("realtimePayload: %v", err)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if _, exists := decoded["source_run_id"]; exists {
		t.Fatalf("expected serialized neutral comment payload to omit source_run_id, got %s", string(raw))
	}
}
