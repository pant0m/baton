package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

var commentColumns = []string{"ID", "AUTHOR", "REPLY TO", "BODY"}

type commentRow struct {
	ID        string
	Author    *apiPerson
	ReplyToID string `json:"reply_to_id"`
	Body      string
}

func printCommentTable(cmd *cobra.Command, rows []commentRow, names *actorNames) error {
	return printTable(cmd, commentColumns, rows, func(comment commentRow) []string {
		return []string{comment.ID, names.label(comment.Author), comment.ReplyToID, comment.Body}
	})
}

func commentCommand(deps Deps) *cobra.Command {
	cmd := &cobra.Command{Use: "comment", Short: "Manage issue comments"}
	var attachmentValues []string
	add := &cobra.Command{
		Use:   "add <id|identifier> (--body <text>|--body-file <path>|-) [--attachment <path|uuid>]...",
		Short: "Add an issue comment",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			body, err := readTextSource(cmd, "body", args[1:], true)
			if err != nil {
				return err
			}
			attachments, err := parseAttachmentArgs(attachmentValues)
			if err != nil {
				return err
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			if err := publishMarkdown(cmd.Context(), client, "comment", body, attachments, nil, attachLocalFilesHint); err != nil {
				return err
			}
			input := map[string]any{"body": *body}
			if ids := attachments.ids(); len(ids) > 0 {
				input["attachment_ids"] = ids
			}
			if cmd.Flags().Changed("reply-to") {
				input["reply_to_id"] = cmd.Flag("reply-to").Value.String()
			}
			if cmd.Flags().Changed("steer") {
				input["steer_agent_id"] = cmd.Flag("steer").Value.String()
			}
			if topLevel, _ := cmd.Flags().GetBool("top-level"); topLevel {
				input["top_level"] = true
			}
			var response json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPost, issuePath(args[0])+"/comments", input, &response); err != nil {
				return err
			}
			if jsonOutput(cmd) {
				return printJSON(cmd, client, response)
			}
			var envelope struct {
				Comment       json.RawMessage `json:"comment"`
				TriggeredRuns *[]struct {
					ID     string `json:"id"`
					Status string `json:"status"`
				} `json:"triggered_runs"`
				RunInputs *[]struct {
					ID     string `json:"id"`
					RunID  string `json:"run_id"`
					Kind   string `json:"kind"`
					Status string `json:"status"`
				} `json:"run_inputs"`
				Delivery string `json:"delivery"`
			}
			isEnvelope := json.Unmarshal(response, &envelope) == nil && len(envelope.Comment) > 0 && envelope.Comment[0] == '{'
			if isEnvelope {
				response = envelope.Comment
			}
			if err := printResource(cmd, client, response, func(rows []commentRow) error {
				return printCommentTable(cmd, rows, client.actorNames(cmd.Context()))
			}); err != nil {
				return err
			}
			if isEnvelope {
				hasRuns := envelope.TriggeredRuns != nil && len(*envelope.TriggeredRuns) > 0
				hasInputs := envelope.RunInputs != nil && len(*envelope.RunInputs) > 0
				if hasRuns {
					parts := make([]string, 0, len(*envelope.TriggeredRuns))
					for _, run := range *envelope.TriggeredRuns {
						label := terminalText(client.redact(run.ID))
						if run.Status != "" {
							label += " (" + terminalText(client.redact(run.Status)) + ")"
						}
						parts = append(parts, label)
					}
					if _, err := fmt.Fprintln(cmd.OutOrStdout(), "Triggered runs:", strings.Join(parts, ", ")); err != nil {
						return err
					}
				}
				if hasInputs {
					parts := make([]string, 0, len(*envelope.RunInputs))
					for _, in := range *envelope.RunInputs {
						kind := in.Kind
						if kind == "" {
							kind = "input"
						}
						label := terminalText(client.redact(kind)) + " for run " + terminalText(client.redact(in.RunID))
						if in.Status != "" {
							label += " (" + terminalText(client.redact(in.Status)) + ")"
						}
						parts = append(parts, label)
					}
					if _, err := fmt.Fprintln(cmd.OutOrStdout(), "Run inputs:", strings.Join(parts, ", ")); err != nil {
						return err
					}
				}
				if !hasRuns && !hasInputs && (envelope.TriggeredRuns != nil || envelope.RunInputs != nil) && envelope.Delivery == "" {
					if _, err := fmt.Fprintln(cmd.OutOrStdout(), "Triggered runs: none"); err != nil {
						return err
					}
				}
			}
			if envelope.Delivery != "" {
				_, err := fmt.Fprintln(cmd.OutOrStdout(), "Delivery:", terminalText(client.redact(envelope.Delivery)))
				return err
			}
			return nil
		},
	}
	add.Flags().String("body", "", "Comment body")
	add.Flags().String("body-file", "", "Read the comment from a file")
	add.Flags().String("reply-to", "", "UUID of the comment to reply to")
	add.Flags().String("steer", "", "Address an agent by name or UUID and steer their current run. Queue if unavailable.")
	add.Flags().Bool("top-level", false, "Post outside the comment thread that started this run")
	add.Flags().StringArrayVar(&attachmentValues, "attachment", nil, "Attach a local file or an uploaded attachment UUID; inline links naming the file point at the upload (repeatable)")
	add.MarkFlagsMutuallyExclusive("reply-to", "top-level")
	cmd.AddCommand(add, &cobra.Command{
		Use:   "list <id|identifier>",
		Short: "List issue comments",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var result struct {
				Comments json.RawMessage `json:"comments"`
			}
			var headers http.Header
			if err := client.do(cmd.Context(), http.MethodGet, issuePath(args[0])+"/comments", nil, &result, &headers); err != nil {
				return err
			}
			if err := printCollection(cmd, client, result.Comments, func(rows []commentRow) error {
				return printCommentTable(cmd, rows, client.actorNames(cmd.Context()))
			}); err != nil {
				return err
			}
			if headers.Get("X-Baton-Truncated") == "true" {
				_, err := fmt.Fprintln(cmd.ErrOrStderr(), "The server truncated the comment list.")
				return err
			}
			return nil
		},
	}, commentResolveCommand(deps), commentPinCommand(deps))
	return cmd
}

func commentResolveCommand(deps Deps) *cobra.Command {
	var unresolve bool
	cmd := &cobra.Command{
		Use:   "resolve <issue> <comment-id>",
		Short: "Resolve (or unresolve) an issue comment thread",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			commentID, err := uuid.Parse(args[1])
			if err != nil || commentID == uuid.Nil {
				return usageError("comment-id must be a valid UUID")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPatch, issuePath(args[0])+"/comments/"+commentID.String()+"/resolve", map[string]any{
				"resolved": !unresolve,
			}, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, func(rows []commentRow) error {
				return printCommentTable(cmd, rows, client.actorNames(cmd.Context()))
			})
		},
	}
	cmd.Flags().BoolVar(&unresolve, "unresolve", false, "Mark the comment as unresolved instead of resolved")
	return cmd
}

func commentPinCommand(deps Deps) *cobra.Command {
	var unpin bool
	cmd := &cobra.Command{
		Use:   "pin <issue> <comment-id>",
		Short: "Pin (or unpin) an issue comment at the top of the issue",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			commentID, err := uuid.Parse(args[1])
			if err != nil || commentID == uuid.Nil {
				return usageError("comment-id must be a valid UUID")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPatch, issuePath(args[0])+"/comments/"+commentID.String()+"/pin", map[string]any{
				"pinned": !unpin,
			}, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, func(rows []commentRow) error {
				return printCommentTable(cmd, rows, client.actorNames(cmd.Context()))
			})
		},
	}
	cmd.Flags().BoolVar(&unpin, "unpin", false, "Unpin the comment instead of pinning it")
	return cmd
}
