package cli

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

var chatMessageColumns = []string{"TURN", "ROLE", "AUTHOR", "CREATED_AT", "BODY"}

type chatHistoryMessageRow struct {
	ID         string    `json:"id"`
	TurnSeq    int64     `json:"turn_seq"`
	Role       string    `json:"role"`
	AuthorName string    `json:"author_name"`
	Body       string    `json:"body"`
	CreatedAt  time.Time `json:"created_at"`
}

func (row chatHistoryMessageRow) cells() []string {
	body := strings.Join(strings.Fields(row.Body), " ")
	if len([]rune(body)) > 80 {
		body = string([]rune(body)[:77]) + "..."
	}
	return []string{strconv.FormatInt(row.TurnSeq, 10), row.Role, row.AuthorName, row.CreatedAt.UTC().Format(time.RFC3339), body}
}

func chatCommand(deps Deps) *cobra.Command {
	cmd := &cobra.Command{Use: "chat", Short: "Inspect chat history and set the current chat's title"}
	addOutputFlag(cmd)
	cmd.AddCommand(chatHistoryCommand(deps), chatSetTitleCommand(deps))
	return cmd
}

type chatSetTitleInput struct {
	Title string `json:"title"`
}

func chatSetTitlePath() (string, error) {
	run := loadRunEnv()
	id, err := uuid.Parse(run.ChatID(nil))
	if run.err != nil || run.RunToken() == "" || err != nil || id == uuid.Nil {
		return "", authError("setting an automatic chat title requires the current chat run")
	}
	return "/api/chats/" + id.String() + "/auto-title", nil
}

func chatSetTitleCommand(deps Deps) *cobra.Command {
	var input chatSetTitleInput
	cmd := &cobra.Command{
		Use:   "set-title",
		Short: "Set the current chat's title while it is automatic (at most 20 characters)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path, err := chatSetTitlePath()
			if err != nil {
				return err
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var result json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPatch, path, input, &result); err != nil {
				return err
			}
			return printJSON(cmd, client, result)
		},
	}
	cmd.Flags().StringVar(&input.Title, "title", "", "A short title in the user's language")
	_ = cmd.MarkFlagRequired("title")
	return cmd
}

func chatHistoryPath(chatRef string, limit int, beforeTurnSeq int64) (string, error) {
	chatRef = strings.TrimSpace(chatRef)
	if chatRef == "" {
		re := loadRunEnv()
		if re.err != nil {
			return "", re.err
		}
		chatRef = strings.TrimSpace(re.get("BATON_CHAT_ID"))
	}
	id, err := uuid.Parse(chatRef)
	if err != nil || id == uuid.Nil {
		return "", usageError("chat id must be a valid UUID (or run with BATON_CHAT_ID)")
	}
	q := url.Values{}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if beforeTurnSeq > 0 {
		q.Set("before_turn_seq", strconv.FormatInt(beforeTurnSeq, 10))
	}
	path := "/api/chats/" + url.PathEscape(id.String()) + "/messages"
	if encoded := q.Encode(); encoded != "" {
		path += "?" + encoded
	}
	return path, nil
}

func chatHistoryCommand(deps Deps) *cobra.Command {
	var chatRef string
	var limit int
	var beforeTurnSeq int64
	cmd := &cobra.Command{
		Use:   "history [chat-id]",
		Short: "Read paginated message history for a chat (defaults to BATON_CHAT_ID)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref := chatRef
			if len(args) == 1 {
				if cmd.Flags().Changed("chat") {
					return usageError("specify chat id as an argument or --chat, not both")
				}
				ref = args[0]
			}
			if cmd.Flags().Changed("limit") && (limit < 1 || limit > 200) {
				return usageError("--limit must be between 1 and 200")
			}
			if cmd.Flags().Changed("before-turn-seq") && beforeTurnSeq <= 0 {
				return usageError("--before-turn-seq must be positive")
			}
			path, err := chatHistoryPath(ref, limit, beforeTurnSeq)
			if err != nil {
				return err
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodGet, path, nil, &raw); err != nil {
				return err
			}
			if jsonOutput(cmd) {
				return printJSON(cmd, client, raw)
			}
			var env struct {
				Messages json.RawMessage `json:"messages"`
			}
			if err := json.Unmarshal(raw, &env); err != nil {
				return err
			}
			return printCollection(cmd, client, env.Messages, tablePrinter[chatHistoryMessageRow](cmd, chatMessageColumns))
		},
	}
	cmd.Flags().StringVar(&chatRef, "chat", "", "Chat UUID (defaults to BATON_CHAT_ID)")
	cmd.Flags().IntVar(&limit, "limit", 0, "Maximum number of turns to return (1 to 200)")
	cmd.Flags().Int64Var(&beforeTurnSeq, "before-turn-seq", 0, "Return turns strictly before this turn sequence")
	return cmd
}
