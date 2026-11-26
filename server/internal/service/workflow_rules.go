package service

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

type StepHandler struct {
	Type string
	ID   *uuid.UUID
}

type Step struct {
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
	if len(steps) > 50 {
		return ErrValidation{Field: "steps", Message: "a workflow may have at most 50 steps"}
	}
	if err := validateStepKeys(steps); err != nil {
		return err
	}
	keys := make(map[string]bool, len(steps))
	for _, step := range steps {
		if keys[step.StatusKey] {
			return ErrValidation{Field: "status_key", Message: fmt.Sprintf("duplicate status key %q", step.StatusKey)}
		}
		keys[step.StatusKey] = true
	}
	for _, key := range []string{"todo", "done", "cancelled"} {
		if !keys[key] {
			return ErrValidation{Field: "steps", Message: fmt.Sprintf("steps must include %q", key)}
		}
	}
	for _, step := range steps {
		switch step.Handler.Type {
		case "agent", "squad":
			return ErrNotSupportedYet
		case "none":
			if step.Handler.ID != nil {
				return ErrValidation{Field: "handler_id", Message: "none handlers must have a null ID"}
			}
		case "member":
			switch step.StatusKey {
			case "backlog", "done", "cancelled":
				return ErrValidation{Field: "handler_type", Message: fmt.Sprintf("%s requires a none handler", step.StatusKey)}
			}
			if step.Handler.ID == nil {
				return ErrValidation{Field: "handler_id", Message: "member handler requires a workspace member ID"}
			}
		default:
			return ErrValidation{Field: "handler_type", Message: "handler type must be none or member"}
		}
		if utf8.RuneCountInString(step.Instructions) > 8000 || strings.ContainsRune(step.Instructions, 0) {
			return ErrValidation{Field: "instructions", Message: "instructions must be at most 8000 characters and contain no null characters"}
		}
		for _, target := range []struct {
			field string
			key   *string
		}{{"next_status_key", step.NextStatusKey}, {"back_status_key", step.BackStatusKey}} {
			if target.key != nil && (*target.key == step.StatusKey || !keys[*target.key]) {
				return ErrValidation{Field: target.field, Message: "target must be another step in the workflow"}
			}
		}
	}
	return nil
}

func validateStepKeys(steps []Step) error {
	for _, step := range steps {
		for _, key := range []struct {
			field string
			value *string
		}{{"status_key", &step.StatusKey}, {"next_status_key", step.NextStatusKey}, {"back_status_key", step.BackStatusKey}} {
			if key.value != nil && strings.ContainsFunc(*key.value, unicode.IsControl) {
				return ErrValidation{Field: key.field, Message: "status keys must not contain control characters"}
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
