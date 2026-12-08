package service

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	db "baton/server/pkg/db/generated"
)

func TestWakeupFollowupBodyGuidance(t *testing.T) {
	t.Parallel()
	id := uuid.New()
	createdAt := time.Date(2026, 6, 1, 9, 0, 0, 0, time.UTC)

	t.Run("deadline refuses silent checkin and includes wakeup id and confirmation guard", func(t *testing.T) {
		body := wakeupFollowupBody(db.Wakeup{
			ID:        id,
			Kind:      "condition",
			Mode:      "once",
			Prompt:    "Check deploy result",
			CreatedAt: createdAt,
		}, wakeupDispatch{
			reason: "deadline",
			wakeupObservation: wakeupObservation{
				awaited: "BAT-1 moves to done",
				seen:    "still in_progress",
			},
		})
		for _, want := range []string{
			"Wakeup ID: " + id.String(),
			"Fired because: deadline",
			"irreversible actions without explicit user confirmation",
			"do not check in silently",
			"Check deploy result",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("deadline body missing %q:\n%s", want, body)
			}
		}
	})

	t.Run("periodic repeat includes silent checkin and cancel command with wakeup id", func(t *testing.T) {
		body := wakeupFollowupBody(db.Wakeup{
			ID:            id,
			Kind:          "condition",
			ConditionType: "periodic",
			Mode:          "repeat",
			Prompt:        "Watch staging health",
			CreatedAt:     createdAt,
		}, wakeupDispatch{
			reason: "periodic",
			wakeupObservation: wakeupObservation{
				awaited: "Periodic check",
				seen:    "scheduled check",
			},
		})
		for _, want := range []string{
			"Wakeup ID: " + id.String(),
			"baton wakeup checkin",
			"baton wakeup cancel " + id.String(),
			"Watch staging health",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("periodic body missing %q:\n%s", want, body)
			}
		}
	})
}
