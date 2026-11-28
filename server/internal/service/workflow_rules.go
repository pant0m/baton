package service

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"baton/server/pkg/db/pgconv"
)

type StepHandler struct {
	Type string
	ID   *uuid.UUID
}

type Step struct {
	RequiresReview         bool
	StatusKey              string
	Category               string
	Position               int32
	Handler                StepHandler
	Instructions           string
	NextStatusKey          *string
	BackStatusKey          *string
	EffectiveNextStatusKey *string
}

func NormalizeSteps(steps []Step) []Step {
	normalized := slices.Clone(steps)
	rank := func(key string) int {
		switch key {
		case "backlog":
			return 0
		case "todo":
			return 1
		case "blocked":
			return 3
		case "done":
			return 4
		case "cancelled":
			return 5
		default:
			return 2
		}
	}
	slices.SortStableFunc(normalized, func(a, b Step) int {
		return rank(a.StatusKey) - rank(b.StatusKey)
	})
	for i := range normalized {
		normalized[i].Position = int32(i)
	}
	return normalized
}

func ValidateSteps(steps []Step) error {
	return validateSteps(steps, nil)
}

func unchangedStepHandler(step Step, previous []Step) bool {
	for _, stored := range previous {
		if stored.StatusKey == step.StatusKey {
			return stored.Handler.Type == step.Handler.Type && pgconv.UUIDPtr(stored.Handler.ID) == pgconv.UUIDPtr(step.Handler.ID)
		}
	}
	return false
}

func stepValidation(index int, field, message string) ErrValidation {
	return ErrValidation{Field: fmt.Sprintf("steps[%d].%s", index, field), Message: message}
}

func validateSteps(steps, previous []Step) error {
	if len(steps) > 50 {
		return ErrValidation{Field: "steps", Message: "a workflow may have at most 50 steps"}
	}
	if err := validateStepKeys(steps); err != nil {
		return err
	}
	keys := make(map[string]bool, len(steps))
	for _, step := range steps {
		if keys[step.StatusKey] {
			return ErrValidation{Field: "steps", Message: fmt.Sprintf("duplicate status key %q", step.StatusKey)}
		}
		keys[step.StatusKey] = true
	}
	for _, key := range []string{"todo", "done", "cancelled"} {
		if !keys[key] {
			return ErrValidation{Field: "steps", Message: fmt.Sprintf("steps must include %q", key)}
		}
	}
	for i, step := range steps {
		if step.RequiresReview && (step.Handler.Type != ActorMember || step.Handler.ID == nil || step.StatusKey == "todo" || step.StatusKey == "blocked") {
			return stepValidation(i, "requires_review", "review requires a dedicated step with a member handler")
		}
		if step.Handler.Type != "none" && (step.StatusKey == "backlog" || step.StatusKey == "done" || step.StatusKey == "cancelled") {
			return stepValidation(i, "handler_type", fmt.Sprintf("%s requires a none handler", step.StatusKey))
		}
		if !unchangedStepHandler(step, previous) {
			switch step.Handler.Type {
			case "none":
				if step.Handler.ID != nil {
					return stepValidation(i, "handler_id", "none handlers must have a null ID")
				}
			case ActorMember, ActorAgent, ActorSquad:
				if step.Handler.ID == nil || *step.Handler.ID == uuid.Nil {
					return stepValidation(i, "handler_id", fmt.Sprintf("%s handler requires an ID", step.Handler.Type))
				}
			default:
				return stepValidation(i, "handler_type", "handler type must be none, member, agent or squad")
			}
		}
		if utf8.RuneCountInString(step.Instructions) > 8000 || strings.ContainsRune(step.Instructions, 0) {
			return stepValidation(i, "instructions", "instructions must be at most 8000 characters and contain no null characters")
		}
		for _, target := range []struct {
			field string
			key   *string
		}{{"next_status_key", step.NextStatusKey}, {"back_status_key", step.BackStatusKey}} {
			if target.key != nil && (*target.key == step.StatusKey || !keys[*target.key]) {
				return stepValidation(i, target.field, "target must be another step in the workflow")
			}
		}
	}
	return nil
}

func validateStepKeys(steps []Step) error {
	for i, step := range steps {
		for _, key := range []struct {
			field string
			value *string
		}{{"status_key", &step.StatusKey}, {"next_status_key", step.NextStatusKey}, {"back_status_key", step.BackStatusKey}} {
			if key.value != nil && strings.ContainsFunc(*key.value, unicode.IsControl) {
				return stepValidation(i, key.field, "status keys must not contain control characters")
			}
		}
	}
	return nil
}

// DefaultNext takes steps in board order. Explicit next targets are handled by the caller.
func DefaultNext(steps []Step, key string) (string, bool) {
	index := slices.IndexFunc(steps, func(step Step) bool { return step.StatusKey == key })
	if index < 0 {
		return "", false
	}
	return defaultNextAt(steps, index)
}

func defaultNextAt(steps []Step, index int) (string, bool) {
	if steps[index].Category == "done" || steps[index].Category == "closed" {
		return "", false
	}
	for _, next := range steps[index+1:] {
		if next.StatusKey != "blocked" && next.Category != "closed" {
			return next.StatusKey, true
		}
	}
	return "", false
}
