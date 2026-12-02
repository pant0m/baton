package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

var peerAskColumns = []string{"ID", "STATUS", "ASKER", "TARGET", "DEPTH", "QUESTION"}

type peerAskRow struct {
	ID              string `json:"id"`
	Status          string `json:"status"`
	Resolution      string `json:"resolution"`
	AskerAgentID    string `json:"asker_agent_id"`
	AskerAgentName  string `json:"asker_agent_name"`
	TargetAgentID   string `json:"target_agent_id"`
	TargetAgentName string `json:"target_agent_name"`
	Depth           int    `json:"depth"`
	QuestionBody    string `json:"question_body"`
	Body            string `json:"body"`
	AskBody         string `json:"ask_body"`
}

func (row peerAskRow) questionText() string {
	for _, candidate := range []string{row.QuestionBody, row.Body, row.AskBody} {
		if collapsed := strings.Join(strings.Fields(candidate), " "); collapsed != "" {
			runes := []rune(collapsed)
			if len(runes) > 60 {
				return string(runes[:57]) + "..."
			}
			return collapsed
		}
	}
	return "-"
}

func (row peerAskRow) cells() []string {
	asker := row.AskerAgentName
	if asker == "" {
		asker = row.AskerAgentID
	}
	if asker == "" {
		asker = "-"
	}
	target := row.TargetAgentName
	if target == "" {
		target = row.TargetAgentID
	}
	if target == "" {
		target = "-"
	}
	status := row.Status
	if status == "" {
		status = "-"
	}
	return []string{
		row.ID,
		status,
		asker,
		target,
		strconv.Itoa(row.Depth),
		row.questionText(),
	}
}

func wantJSONOutput(cmd *cobra.Command) bool {
	if cmd == nil {
		return false
	}
	if f := cmd.Flags().Lookup("json"); f != nil && f.Value.String() == "true" {
		return true
	}
	if f := cmd.Flags().Lookup("output"); f != nil && f.Value.String() == "json" {
		return true
	}
	return false
}

func decodePeerAskResponse(raw json.RawMessage) (peerAskRow, error) {
	if len(raw) == 0 || raw[0] != '{' {
		return peerAskRow{}, errors.New("expected a JSON object from the API")
	}
	var envelope struct {
		PeerAsk json.RawMessage `json:"peer_ask"`
	}
	target := raw
	if err := json.Unmarshal(raw, &envelope); err == nil && len(envelope.PeerAsk) > 0 && envelope.PeerAsk[0] == '{' {
		target = envelope.PeerAsk
	}
	var row peerAskRow
	if err := json.Unmarshal(target, &row); err != nil {
		return peerAskRow{}, errors.New("invalid peer_ask fields in the API response")
	}
	return row, nil
}

// resolveTargetAgentID resolves an agent UUID, agent:<uuid>, or case-insensitive
// agent name (with optional leading '@') via GET /api/agents.
func resolveTargetAgentID(ctx context.Context, client *Client, raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", usageError("target agent is required")
	}
	if rest, ok := strings.CutPrefix(trimmed, "agent:"); ok {
		id, err := uuid.Parse(strings.TrimSpace(rest))
		if err != nil || id == uuid.Nil {
			return "", usageError("agent:<uuid> must contain a valid UUID")
		}
		return id.String(), nil
	}
	if id, err := uuid.Parse(trimmed); err == nil {
		if id == uuid.Nil {
			return "", usageError("target agent UUID must not be nil")
		}
		return id.String(), nil
	}

	lookupName := strings.TrimSpace(strings.TrimPrefix(trimmed, "@"))
	if lookupName == "" {
		return "", usageError("target agent name must not be empty")
	}

	var resp struct {
		Agents []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"agents"`
	}
	if err := client.Do(ctx, http.MethodGet, agentsPath, nil, &resp); err != nil {
		return "", err
	}

	var matches []string
	for _, a := range resp.Agents {
		if strings.EqualFold(strings.TrimSpace(a.Name), lookupName) {
			matches = append(matches, a.ID)
		}
	}
	if len(matches) == 0 {
		return "", notFoundErrorf("agent %q not found", trimmed)
	}
	if len(matches) > 1 {
		return "", usageErrorf("agent name %q is ambiguous (matching IDs: %s); specify an agent UUID", trimmed, strings.Join(matches, ", "))
	}
	if id, err := uuid.Parse(matches[0]); err == nil && id != uuid.Nil {
		return id.String(), nil
	}
	return matches[0], nil
}

func newPeerCmd(deps Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "peer",
		Short: "Ask, reply, list, and cancel cooperative teammate questions on an issue",
	}
	addOutputFlag(cmd)
	cmd.PersistentFlags().Bool("json", false, "Output raw JSON")
	cmd.AddCommand(
		peerListCommand(deps),
		peerAskCommand(deps),
		peerReplyCommand(deps),
		peerCancelCommand(deps),
	)
	return cmd
}

func peerListCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "list <issue-id-or-identifier>",
		Short: "List peer questions on an issue",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref := strings.TrimSpace(args[0])
			if ref == "" {
				return usageError("issue identifier or UUID is required")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodGet, issuePath(ref)+"/peer-asks", nil, &raw); err != nil {
				return err
			}
			var envelope struct {
				PeerAsks []peerAskRow `json:"peer_asks"`
			}
			if err := json.Unmarshal(raw, &envelope); err != nil {
				return errors.New("invalid peer_asks response from the API")
			}
			if wantJSONOutput(cmd) {
				return printJSON(cmd, client, raw)
			}
			return printTable(cmd, peerAskColumns, envelope.PeerAsks, func(row peerAskRow) []string {
				return row.cells()
			})
		},
	}
}

func peerAskCommand(deps Deps) *cobra.Command {
	var (
		toFlag string
		ttl    int
	)
	cmd := &cobra.Command{
		Use:   "ask <issue-id-or-identifier> --to <agent-id-or-name> (--body <text>|--body-file <file>|-)",
		Short: "Ask a teammate agent a question on an issue without transferring ownership",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref := strings.TrimSpace(args[0])
			if ref == "" {
				return usageError("issue identifier or UUID is required")
			}
			if cmd.Flags().Changed("ttl") && ttl <= 0 {
				return usageError("--ttl must be a positive integer")
			}
			body, err := readTextSource(cmd, "body", args[1:], true)
			if err != nil {
				return err
			}
			if strings.TrimSpace(*body) == "" {
				return usageError("body must not be empty")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			targetID, err := resolveTargetAgentID(cmd.Context(), client, toFlag)
			if err != nil {
				return err
			}
			payload := map[string]any{
				"target_agent_id": targetID,
				"body":            *body,
			}
			if cmd.Flags().Changed("ttl") {
				payload["ttl_seconds"] = ttl
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPost, issuePath(ref)+"/peer-asks", payload, &raw); err != nil {
				return err
			}
			ask, err := decodePeerAskResponse(raw)
			if err != nil {
				return err
			}
			if wantJSONOutput(cmd) {
				return printJSON(cmd, client, raw)
			}
			status := ask.Status
			if status == "" {
				status = "pending"
			}
			_, err = fmt.Fprintf(
				cmd.OutOrStdout(),
				"Peer question sent (ask %s, status=%s). If you need the answer to proceed, end this turn and leave the issue open. Baton will auto-resume your run when the reply arrives.\n",
				tableText(ask.ID),
				tableText(status),
			)
			return err
		},
	}
	cmd.Flags().StringVar(&toFlag, "to", "", "Target agent UUID or name")
	_ = cmd.MarkFlagRequired("to")
	cmd.Flags().String("body", "", "Question Markdown body")
	cmd.Flags().String("body-file", "", "Read question body from a file")
	cmd.Flags().IntVar(&ttl, "ttl", 0, "Question time-to-live in seconds")
	return cmd
}

func peerReplyCommand(deps Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "reply <issue-id-or-identifier> <ask-id> (--body <text>|--body-file <file>|-)",
		Short: "Reply to a pending peer question on an issue",
		Args:  cobra.RangeArgs(2, 3),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref := strings.TrimSpace(args[0])
			if ref == "" {
				return usageError("issue identifier or UUID is required")
			}
			askID, err := uuid.Parse(strings.TrimSpace(args[1]))
			if err != nil || askID == uuid.Nil {
				return usageError("ask-id must be a valid UUID")
			}
			body, err := readTextSource(cmd, "body", args[2:], true)
			if err != nil {
				return err
			}
			if strings.TrimSpace(*body) == "" {
				return usageError("body must not be empty")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			path := issuePath(ref) + "/peer-asks/" + url.PathEscape(askID.String()) + "/reply"
			if err := client.Do(cmd.Context(), http.MethodPost, path, map[string]string{"body": *body}, &raw); err != nil {
				return err
			}
			ask, err := decodePeerAskResponse(raw)
			if err != nil {
				return err
			}
			if wantJSONOutput(cmd) {
				return printJSON(cmd, client, raw)
			}
			status := ask.Status
			if status == "" {
				status = "answered"
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Peer reply sent (ask %s, status=%s).\n", tableText(ask.ID), tableText(status))
			return err
		},
	}
	cmd.Flags().String("body", "", "Reply Markdown body")
	cmd.Flags().String("body-file", "", "Read reply body from a file")
	return cmd
}

func peerCancelCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "cancel <issue-id-or-identifier> <ask-id>",
		Short: "Cancel a pending peer question on an issue",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref := strings.TrimSpace(args[0])
			if ref == "" {
				return usageError("issue identifier or UUID is required")
			}
			askID, err := uuid.Parse(strings.TrimSpace(args[1]))
			if err != nil || askID == uuid.Nil {
				return usageError("ask-id must be a valid UUID")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			path := issuePath(ref) + "/peer-asks/" + url.PathEscape(askID.String()) + "/cancel"
			if err := client.Do(cmd.Context(), http.MethodPost, path, map[string]any{}, &raw); err != nil {
				return err
			}
			ask, err := decodePeerAskResponse(raw)
			if err != nil {
				return err
			}
			if wantJSONOutput(cmd) {
				return printJSON(cmd, client, raw)
			}
			status := ask.Status
			if status == "" {
				status = "cancelled"
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Peer question cancelled (ask %s, status=%s).\n", tableText(ask.ID), tableText(status))
			return err
		},
	}
}
