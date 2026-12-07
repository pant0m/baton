package service

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/google/uuid"

	db "baton/server/pkg/db/generated"
)

var (
	AllowedIssuePriorities       = []string{"none", "low", "medium", "high", "urgent"}
	AllowedIssueSorts            = []string{"position", "updated", "created", "number", "priority"}
	AllowedProjectStatuses       = []string{"planned", "in_progress", "paused", "completed", "cancelled"}
	AllowedRunStatuses           = []string{"queued", "claimed", "running", "completed", "failed", "cancelled"}
	AllowedThinkingLevels        = []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}
	AllowedFallbackErrorCodes    = []string{"quota_exceeded", "auth_failed", "transient", "runtime_offline", "heartbeat_expired", "model_unavailable", "thinking_level_unsupported"}
	AllowedWakeupConditionTypes  = []string{"issue_status", "issue_assignee", "issue_label", "children_done", "pull_request", "run_finished", "member_comment", "periodic", "review_decided"}
	AllowedSkillSources          = []string{"manual", "upload", "github", "runtime"}
	AllowedFilterRuleFields      = []string{"status_key", "priority", "type_key", "project_id", "project_status", "assignee", "assignee_type", "creator", "label_id", "agent_status", "read_state", "subscribed", "self_completed", "relation", "due", "q"}
	AllowedAssigneeTypeFilters   = []string{"member", "agent", "squad", "unassigned"}
	AllowedAgentStatusFilters    = []string{"running", "waiting", "failed", "idle"}
	AllowedReadStateFilters      = []string{"unread", "read"}
	AllowedRelationFilters       = []string{"blocking", "blocked", "has_subtasks", "duplicate"}
	AllowedDueFilters            = []string{"overdue", "today", "week", "none"}
)

const workspaceEnumListCap = 12

func sanitizeErrorValue(raw string) string {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, raw)
	runes := []rune(cleaned)
	if len(runes) > 64 {
		return string(runes[:64]) + "..."
	}
	return cleaned
}

// InvalidEnumError builds a validation error naming the field, the rejected
// value, and the closed set of allowed values.
func InvalidEnumError(field, got string, allowed ...string) ErrValidation {
	return InvalidNamedEnumError(field, field, got, allowed...)
}

// InvalidNamedEnumError builds a validation error for field when the value
// label differs from the outer JSON field (for example a rule inside filter_rules).
func InvalidNamedEnumError(field, label, got string, allowed ...string) ErrValidation {
	return ErrValidation{
		Field:   field,
		Message: fmt.Sprintf("invalid %s %q; allowed values: %s", label, sanitizeErrorValue(got), strings.Join(allowed, ", ")),
	}
}

// InvalidWorkspaceEnumError builds a validation error for workspace-defined
// sets (status keys, issue type keys, label IDs), listing all values up to cap
// and pointing to listCommand when capped or empty.
func InvalidWorkspaceEnumError(field, got string, valid []string, cap int, listCommand string) ErrValidation {
	if cap <= 0 {
		cap = workspaceEnumListCap
	}
	val := sanitizeErrorValue(got)
	switch {
	case len(valid) == 0:
		return ErrValidation{
			Field:   field,
			Message: fmt.Sprintf("invalid %s %q; run %q to list valid values in this workspace", field, val, listCommand),
		}
	case len(valid) <= cap:
		return ErrValidation{
			Field:   field,
			Message: fmt.Sprintf("invalid %s %q; valid values in this workspace: %s (or run %q)", field, val, strings.Join(valid, ", "), listCommand),
		}
	default:
		return ErrValidation{
			Field:   field,
			Message: fmt.Sprintf("invalid %s %q; valid values include %s (%d more; run %q to list all)", field, val, strings.Join(valid[:cap], ", "), len(valid)-cap, listCommand),
		}
	}
}

func invalidWorkspaceStatusError(ctx context.Context, q *db.Queries, wsID uuid.UUID, got string) ErrValidation {
	var keys []string
	if q != nil {
		keys, _ = q.ListIssueStatusKeys(ctx, wsID)
	}
	return InvalidWorkspaceEnumError("status_key", got, keys, workspaceEnumListCap, "baton status list")
}

func invalidWorkspaceIssueTypeError(ctx context.Context, q *db.Queries, wsID uuid.UUID, field, got string) ErrValidation {
	var keys []string
	if q != nil {
		if rows, err := q.ListIssueTypes(ctx, wsID); err == nil {
			keys = make([]string, 0, len(rows))
			for _, r := range rows {
				keys = append(keys, r.Key)
			}
		}
	}
	return InvalidWorkspaceEnumError(field, got, keys, workspaceEnumListCap, "baton issue-type list")
}

func invalidWorkspaceLabelError(ctx context.Context, q *db.Queries, wsID uuid.UUID, field string, requested, locked []uuid.UUID) ErrValidation {
	missing := ""
	for _, id := range requested {
		if !slices.Contains(locked, id) {
			missing = id.String()
			break
		}
	}
	var valid []string
	if q != nil {
		if rows, err := q.ListLabels(ctx, db.ListLabelsParams{WorkspaceID: wsID, PageSize: 20}); err == nil {
			valid = make([]string, 0, len(rows))
			for _, r := range rows {
				valid = append(valid, fmt.Sprintf("%s (%s)", r.ID, r.Name))
			}
		}
	}
	return InvalidWorkspaceEnumError(field, missing, valid, 10, "baton label list")
}

type sentinelReasonError struct {
	sentinel error
	message  string
}

func (e sentinelReasonError) Error() string { return e.message }
func (e sentinelReasonError) Unwrap() error { return e.sentinel }

func wrapSentinelReason(sentinel error, message string) error {
	return sentinelReasonError{sentinel: sentinel, message: message}
}
