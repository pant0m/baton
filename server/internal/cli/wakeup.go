package cli

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

var wakeupColumns = []string{"ID", "STATUS", "KIND", "FIRE_AT", "TARGET", "AGENT_ID", "SUMMARY", "CONDITION", "FIRED_REASON", "OBSERVED", "PROMPT"}

type wakeupConditionPayload struct {
	Type            string   `json:"type"`
	Issue           string   `json:"issue,omitempty"`
	Statuses        []string `json:"statuses,omitempty"`
	PRStates        []string `json:"pr_states,omitempty"`
	RunID           string   `json:"run_id,omitempty"`
	MemberID        string   `json:"member_id,omitempty"`
	AgentID         string   `json:"agent_id,omitempty"`
	Outcomes        []string `json:"outcomes,omitempty"`
	AssigneeType    string   `json:"assignee_type,omitempty"`
	AssigneeID      string   `json:"assignee_id,omitempty"`
	LabelID         string   `json:"label_id,omitempty"`
	IntervalMinutes int      `json:"interval_minutes,omitempty"`
	DailyTime       string   `json:"daily_time,omitempty"`
	TimeZone        string   `json:"time_zone,omitempty"`
}

type wakeupRuleOptions struct {
	Summary        string `json:"summary,omitempty"`
	Mode           string `json:"mode,omitempty"`
	MaxFires       *int   `json:"max_fires,omitempty"`
	DeadlineAction string `json:"deadline_action,omitempty"`
}

func (opts wakeupRuleOptions) addTo(payload map[string]any) {
	if opts.Summary != "" {
		payload["summary"] = opts.Summary
	}
	if opts.Mode != "" {
		payload["mode"] = opts.Mode
	}
	if opts.MaxFires != nil {
		payload["max_fires"] = *opts.MaxFires
	}
	if opts.DeadlineAction != "" {
		payload["deadline_action"] = opts.DeadlineAction
	}
}

type wakeupConditionRow struct {
	wakeupConditionPayload
	IssueID         string `json:"issue_id"`
	IssueIdentifier string `json:"issue_identifier"`
}

func (row *wakeupConditionRow) label() string {
	if row == nil {
		return "-"
	}
	parts := []string{row.Type}
	if issue := cmp.Or(row.IssueIdentifier, row.IssueID); issue != "" {
		parts = append(parts, issue)
	}
	for _, value := range []string{strings.Join(row.Statuses, ","), strings.Join(row.PRStates, ","), row.RunID, row.MemberID, row.AgentID, strings.Join(row.Outcomes, ","), row.AssigneeType, row.AssigneeID, row.LabelID, row.DailyTime, row.TimeZone} {
		if value != "" {
			parts = append(parts, value)
		}
	}
	return strings.Join(parts, " ")
}

type wakeupRow struct {
	ID          string              `json:"id"`
	Status      string              `json:"status"`
	FireAt      time.Time           `json:"fire_at"`
	IssueID     *string             `json:"issue_id"`
	ChatID      *string             `json:"chat_id"`
	AgentID     string              `json:"agent_id"`
	Prompt      string              `json:"prompt"`
	Summary     string              `json:"summary"`
	Kind        string              `json:"kind"`
	Condition   *wakeupConditionRow `json:"condition"`
	FiredReason string              `json:"fired_reason"`
	Observed    string              `json:"observed"`
}

func (row wakeupRow) cells() []string {
	target := "-"
	if row.IssueID != nil && *row.IssueID != "" {
		target = "issue:" + *row.IssueID
	} else if row.ChatID != nil && *row.ChatID != "" {
		target = "chat:" + *row.ChatID
	}
	prompt := strings.Join(strings.Fields(row.Prompt), " ")
	if len([]rune(prompt)) > 60 {
		prompt = string([]rune(prompt)[:57]) + "..."
	}
	return []string{row.ID, row.Status, row.Kind, row.FireAt.UTC().Format(time.RFC3339), target, row.AgentID, row.Summary, row.Condition.label(), row.FiredReason, row.Observed, prompt}
}

func wakeupTargetPaths(cmd *cobra.Command, issueFlag, chatFlag string) (string, error) {
	issueChanged := cmd != nil && cmd.Flags().Changed("issue")
	chatChanged := cmd != nil && cmd.Flags().Changed("chat")
	if issueChanged && chatChanged {
		return "", usageError("specify at most one of --issue or --chat")
	}

	issueRef := strings.TrimSpace(issueFlag)
	chatRef := strings.TrimSpace(chatFlag)
	if !issueChanged && !chatChanged && issueRef == "" && chatRef == "" {
		re := loadRunEnv()
		issueRef = strings.TrimSpace(re.get("BATON_ISSUE_ID"))
		if issueRef == "" {
			chatRef = strings.TrimSpace(re.get("BATON_CHAT_ID"))
		}
	}

	if issueChanged || issueRef != "" {
		if issueRef == "" {
			return "", usageError("--issue requires a non-empty issue identifier or UUID")
		}
		return issuePath(issueRef) + "/wakeups", nil
	}
	if chatChanged || chatRef != "" {
		chatID, err := uuid.Parse(chatRef)
		if err != nil || chatID == uuid.Nil {
			return "", usageError("--chat must be a valid chat UUID")
		}
		return "/api/chats/" + url.PathEscape(chatID.String()) + "/wakeups", nil
	}
	return "", usageError("specify --issue <ref> or --chat <id> (or run with BATON_ISSUE_ID / BATON_CHAT_ID)")
}

func wakeupCommand(deps Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "wakeup",
		Short: "Schedule, list, and cancel deferred agent wakeups",
	}
	addOutputFlag(cmd)
	cmd.AddCommand(
		wakeupScheduleCommand(deps),
		wakeupListCommand(deps),
		wakeupUpdateCommand(deps),
		wakeupCancelCommand(deps),
		wakeupCheckinCommand(deps),
	)
	return cmd
}

func wakeupScheduleCommand(deps Deps) *cobra.Command {
	var (
		delayMinutes int
		fireAtRaw    string
		prompt       string
		issueRef     string
		chatRef      string
		agentIDRaw   string
		condition    wakeupConditionPayload
		options      wakeupRuleOptions
		maxFires     int
	)
	cmd := &cobra.Command{
		Use:   "schedule --prompt <text> [--delay-minutes <n> | --fire-at <rfc3339>] [--wait-for <type>] [--issue <ref> | --chat <id>]",
		Short: "Schedule a deferred wakeup for an issue or chat",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path, err := wakeupTargetPaths(cmd, issueRef, chatRef)
			if err != nil {
				return err
			}
			if strings.TrimSpace(prompt) == "" {
				return usageError("--prompt is required")
			}
			hasDelay := cmd.Flags().Changed("delay-minutes")
			hasFireAt := cmd.Flags().Changed("fire-at")
			rawWaitFor := strings.TrimSpace(condition.Type)
			condition.Type = strings.ReplaceAll(rawWaitFor, "-", "_")
			if condition.Type == "" {
				for _, name := range []string{"wait-for", "wait-issue", "wait-status", "wait-pr-state", "wait-run", "wait-member",
					"wait-agent", "wait-outcome", "wait-assignee-type", "wait-assignee", "wait-label", "interval-minutes", "daily-time", "time-zone",
					"mode", "max-fires", "deadline-action"} {
					if cmd.Flags().Changed(name) {
						rawVal := cmd.Flag(name).Value.String()
						if vals, arrErr := cmd.Flags().GetStringArray(name); arrErr == nil && len(vals) > 0 {
							rawVal = strings.Join(vals, ",")
						}
						got := truncateRejected(rawVal)
						if name == "wait-for" {
							return usageErrorf(
								"--wait-for is required for condition wakeups: got %q; expected one of issue-status, issue-assignee, issue-label, children-done, pull-request, run-finished, member-comment, review-decided, or periodic (for example --wait-for issue-status --wait-status done)",
								got,
							)
						}
						return usageErrorf(
							"--wait-for is required for condition wakeups when --%s=%q is set; pass --wait-for <type> with one of issue-status, issue-assignee, issue-label, children-done, pull-request, run-finished, member-comment, review-decided, or periodic (for example --wait-for issue-status --wait-status done)",
							name, got,
						)
					}
				}
				if !hasDelay && !hasFireAt {
					return usageError("provide --delay-minutes <n>, --fire-at <rfc3339>, or --wait-for <type>")
				}
			}
			if hasDelay && delayMinutes <= 0 {
				return usageError("--delay-minutes must be a positive integer")
			}

			payload := map[string]any{
				"prompt": prompt,
			}
			if condition.Type != "" {
				payload["condition"] = condition
			}
			if cmd.Flags().Changed("max-fires") {
				options.MaxFires = &maxFires
			}
			options.addTo(payload)
			if hasDelay {
				payload["delay_minutes"] = delayMinutes
			}
			if hasFireAt {
				parsedTime, parseErr := time.Parse(time.RFC3339, strings.TrimSpace(fireAtRaw))
				if parseErr != nil {
					return usageError("--fire-at must be a valid RFC3339 timestamp")
				}
				payload["fire_at"] = parsedTime.UTC().Format(time.RFC3339Nano)
			}
			if trimmedAgent := strings.TrimSpace(agentIDRaw); trimmedAgent != "" {
				aid, parseErr := uuid.Parse(trimmedAgent)
				if parseErr != nil || aid == uuid.Nil {
					return usageError("--agent-id must be a valid UUID")
				}
				payload["agent_id"] = aid.String()
			}

			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPost, path, payload, &raw); err != nil {
				return translateWakeupWaitForError(err, rawWaitFor)
			}
			return printResource(cmd, client, raw, tablePrinter[wakeupRow](cmd, wakeupColumns))
		},
	}
	cmd.Flags().IntVar(&delayMinutes, "delay-minutes", 0, "Minutes until the scheduled time or condition deadline")
	cmd.Flags().StringVar(&fireAtRaw, "fire-at", "", "RFC3339 scheduled time, condition deadline, or required periodic end time")
	cmd.Flags().StringVar(&condition.Type, "wait-for", "", "Condition: issue-status, issue-assignee, issue-label, children-done, pull-request, run-finished, member-comment, review-decided, or periodic")
	cmd.Flags().StringVar(&condition.Issue, "wait-issue", "", "Watched issue identifier or UUID (defaults to the issue target)")
	cmd.Flags().StringArrayVar(&condition.Statuses, "wait-status", nil, "Issue status key to wait for (repeatable)")
	cmd.Flags().StringArrayVar(&condition.PRStates, "wait-pr-state", nil, "Pull request state to wait for: merged, closed, or checks_finished (repeatable)")
	cmd.Flags().StringVar(&condition.RunID, "wait-run", "", "Optional specific run UUID; otherwise wait for a run on the watched issue")
	cmd.Flags().StringVar(&condition.MemberID, "wait-member", "", "Optional workspace member user UUID to watch for comments")
	cmd.Flags().StringVar(&condition.AgentID, "wait-agent", "", "Optional agent UUID for run-finished on an issue")
	cmd.Flags().StringArrayVar(&condition.Outcomes, "wait-outcome", nil, "Run outcome: completed, failed, or cancelled (repeatable)")
	cmd.Flags().StringVar(&condition.AssigneeType, "wait-assignee-type", "", "Watched assignee type: member, agent, or squad")
	cmd.Flags().StringVar(&condition.AssigneeID, "wait-assignee", "", "Watched assignee UUID for issue-assignee")
	cmd.Flags().StringVar(&condition.LabelID, "wait-label", "", "Watched label UUID for issue-label")
	cmd.Flags().IntVar(&condition.IntervalMinutes, "interval-minutes", 0, "Periodic interval in minutes (1 to 10080)")
	cmd.Flags().StringVar(&condition.DailyTime, "daily-time", "", "Daily periodic check, HH:mm")
	cmd.Flags().StringVar(&condition.TimeZone, "time-zone", "", "IANA time zone for a daily check (defaults to member's timezone for Chief of Staff runs, otherwise UTC)")
	cmd.Flags().StringVar(&options.Mode, "mode", "", "Event rule mode: once or repeat")
	cmd.Flags().IntVar(&maxFires, "max-fires", 0, "Maximum firings for repeat rules (default 20, hard cap 200)")
	cmd.Flags().StringVar(&options.DeadlineAction, "deadline-action", "", "At the deadline: wake the agent or end quietly")
	cmd.Flags().StringVar(&prompt, "prompt", "", "Wakeup prompt delivered when fired")
	cmd.Flags().StringVar(&options.Summary, "summary", "", "One-line summary shown in chat (up to 160 characters)")
	cmd.Flags().StringVar(&issueRef, "issue", "", "Target issue identifier or UUID (defaults to BATON_ISSUE_ID)")
	cmd.Flags().StringVar(&chatRef, "chat", "", "Target chat UUID (defaults to BATON_CHAT_ID)")
	cmd.Flags().StringVar(&agentIDRaw, "agent-id", "", "Optional agent UUID override for issue wakeups")
	return cmd
}

func translateWakeupWaitForError(err error, rawWaitFor string) error {
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Field != "condition.type" {
		return err
	}
	rewritten := *apiErr
	rewritten.Field = "--wait-for"
	const allowedMarker = "; allowed values: "
	if _, allowedRaw, ok := strings.Cut(apiErr.Message, allowedMarker); ok {
		parts := strings.Split(allowedRaw, ", ")
		for i, part := range parts {
			parts[i] = strings.ReplaceAll(part, "_", "-")
		}
		rewritten.Message = fmt.Sprintf(
			"invalid --wait-for %q; allowed values: %s",
			truncateRejected(rawWaitFor), strings.Join(parts, ", "),
		)
	} else {
		rewritten.Message = strings.ReplaceAll(apiErr.Message, "condition.type", "--wait-for")
	}
	return &rewritten
}

func wakeupListCommand(deps Deps) *cobra.Command {
	var issueRef, chatRef string
	cmd := &cobra.Command{
		Use:   "list [--issue <ref> | --chat <id>]",
		Short: "List wakeups for an issue or chat",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path, err := wakeupTargetPaths(cmd, issueRef, chatRef)
			if err != nil {
				return err
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var result struct {
				Wakeups json.RawMessage `json:"wakeups"`
			}
			if err := client.Do(cmd.Context(), http.MethodGet, path, nil, &result); err != nil {
				return err
			}
			return printCollection(cmd, client, result.Wakeups, tablePrinter[wakeupRow](cmd, wakeupColumns))
		},
	}
	cmd.Flags().StringVar(&issueRef, "issue", "", "Target issue identifier or UUID (defaults to BATON_ISSUE_ID)")
	cmd.Flags().StringVar(&chatRef, "chat", "", "Target chat UUID (defaults to BATON_CHAT_ID)")
	return cmd
}

func wakeupUpdateCommand(deps Deps) *cobra.Command {
	var (
		delayMinutes int
		fireAtRaw    string
		prompt       string
		wakeNow      bool
	)
	cmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Reschedule, edit prompt, or immediately trigger a pending wakeup",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := uuid.Parse(strings.TrimSpace(args[0]))
			if err != nil || id == uuid.Nil {
				return usageError("wakeup id must be a valid UUID")
			}
			payload := map[string]any{}
			if cmd.Flags().Changed("prompt") {
				if strings.TrimSpace(prompt) == "" {
					return usageError("--prompt must be non-empty")
				}
				payload["prompt"] = prompt
			}
			if cmd.Flags().Changed("delay-minutes") {
				if delayMinutes <= 0 {
					return usageError("--delay-minutes must be a positive integer")
				}
				payload["delay_minutes"] = delayMinutes
			}
			if cmd.Flags().Changed("fire-at") {
				parsedTime, parseErr := time.Parse(time.RFC3339, strings.TrimSpace(fireAtRaw))
				if parseErr != nil {
					return usageError("--fire-at must be a valid RFC3339 timestamp")
				}
				payload["fire_at"] = parsedTime.UTC().Format(time.RFC3339Nano)
			}
			if cmd.Flags().Changed("wake-now") {
				payload["wake_now"] = wakeNow
			}
			if len(payload) == 0 {
				return usageError("provide at least one of --prompt, --delay-minutes, --fire-at, or --wake-now")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPatch, "/api/wakeups/"+url.PathEscape(id.String()), payload, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, tablePrinter[wakeupRow](cmd, wakeupColumns))
		},
	}
	cmd.Flags().StringVar(&prompt, "prompt", "", "Updated wakeup prompt")
	cmd.Flags().IntVar(&delayMinutes, "delay-minutes", 0, "Reschedule to N minutes from now")
	cmd.Flags().StringVar(&fireAtRaw, "fire-at", "", "Reschedule to an RFC3339 timestamp")
	cmd.Flags().BoolVar(&wakeNow, "wake-now", false, "Trigger this wakeup immediately")
	return cmd
}

func wakeupCancelCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "cancel <id>",
		Short: "Cancel a wakeup and withdraw any runs it started that are still queued",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := uuid.Parse(strings.TrimSpace(args[0]))
			if err != nil || id == uuid.Nil {
				return usageError("wakeup id must be a valid UUID")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPatch, "/api/wakeups/"+url.PathEscape(id.String()), map[string]any{
				"status": "cancelled",
			}, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, tablePrinter[wakeupRow](cmd, wakeupColumns))
		},
	}
}

func wakeupCheckinPath(wakeupRef string) (string, error) {
	wakeupRef = strings.TrimSpace(wakeupRef)
	if wakeupRef == "" {
		re := loadRunEnv()
		if re.err != nil {
			return "", re.err
		}
		wakeupRef = strings.TrimSpace(re.get("BATON_WAKEUP_ID"))
		if wakeupRef == "" {
			if re.RunToken() != "" {
				return "/api/wakeups/current/checkin", nil
			}
			return "", usageError("wakeup id is required outside a wakeup run")
		}
	}
	if wakeupRef == "current" {
		return "/api/wakeups/current/checkin", nil
	}
	id, err := uuid.Parse(wakeupRef)
	if err != nil || id == uuid.Nil {
		return "", usageError("wakeup id must be a valid UUID or 'current'")
	}
	return "/api/wakeups/" + url.PathEscape(id.String()) + "/checkin", nil
}

func wakeupCheckinCommand(deps Deps) *cobra.Command {
	var note string
	cmd := &cobra.Command{
		Use:   "checkin [wakeup-id]",
		Short: "Record a silent check-in for the active wakeup run so quiet checks leave no chat clutter",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var ref string
			if len(args) == 1 {
				ref = args[0]
			}
			path, err := wakeupCheckinPath(ref)
			if err != nil {
				return err
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			payload := map[string]any{}
			if strings.TrimSpace(note) != "" {
				payload["note"] = note
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPost, path, payload, &raw); err != nil {
				return err
			}
			return printJSON(cmd, client, raw)
		},
	}
	cmd.Flags().StringVar(&note, "note", "", "Optional audit note recorded on the wakeup run")
	return cmd
}
