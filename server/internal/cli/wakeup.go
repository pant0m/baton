package cli

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

var wakeupColumns = []string{"ID", "STATUS", "FIRE_AT", "TARGET", "AGENT_ID", "PROMPT"}

type wakeupRow struct {
	ID      string    `json:"id"`
	Status  string    `json:"status"`
	FireAt  time.Time `json:"fire_at"`
	IssueID *string   `json:"issue_id"`
	ChatID  *string   `json:"chat_id"`
	AgentID string    `json:"agent_id"`
	Prompt  string    `json:"prompt"`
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
	return []string{row.ID, row.Status, row.FireAt.UTC().Format(time.RFC3339), target, row.AgentID, prompt}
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
		wakeupCancelCommand(deps),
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
	)
	cmd := &cobra.Command{
		Use:   "schedule --delay-minutes <minutes> --prompt <text> [--issue <ref> | --chat <id>]",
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
			if !hasDelay && !hasFireAt {
				return usageError("provide --delay-minutes <n> or --fire-at <rfc3339>")
			}
			if hasDelay && delayMinutes <= 0 {
				return usageError("--delay-minutes must be a positive integer")
			}

			payload := map[string]any{
				"prompt": prompt,
			}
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
				return err
			}
			return printResource(cmd, client, raw, tablePrinter[wakeupRow](cmd, wakeupColumns))
		},
	}
	cmd.Flags().IntVar(&delayMinutes, "delay-minutes", 0, "Minutes from now to fire the wakeup")
	cmd.Flags().StringVar(&fireAtRaw, "fire-at", "", "Explicit RFC3339 timestamp to fire the wakeup")
	cmd.Flags().StringVar(&prompt, "prompt", "", "Wakeup prompt delivered when fired")
	cmd.Flags().StringVar(&issueRef, "issue", "", "Target issue identifier or UUID (defaults to BATON_ISSUE_ID)")
	cmd.Flags().StringVar(&chatRef, "chat", "", "Target chat UUID (defaults to BATON_CHAT_ID)")
	cmd.Flags().StringVar(&agentIDRaw, "agent-id", "", "Optional agent UUID override for issue wakeups")
	return cmd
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

func wakeupCancelCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "cancel <id>",
		Short: "Cancel a pending wakeup",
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
