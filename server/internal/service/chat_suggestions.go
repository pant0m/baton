package service

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

type ChatSuggestion struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Prompt string `json:"prompt"`
}

func (s *ChatService) Suggestions(ctx context.Context, wsID, userID, chatID uuid.UUID) ([]ChatSuggestion, error) {
	var followUps []string

	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := chatMember(ctx, q, wsID, userID); err != nil {
			return err
		}
		_, err := q.GetChat(ctx, db.GetChatParams{
			WorkspaceID: wsID,
			OwnerUserID: userID,
			ID:          chatID,
		})
		if err != nil {
			return chatLookupError(err)
		}
		unfinished, err := q.ListUnfinishedChatRuns(ctx, db.ListUnfinishedChatRunsParams{
			WorkspaceID: wsID,
			ChatID:      pgconv.UUID(chatID),
		})
		if err != nil {
			return err
		}
		if len(unfinished) > 0 {
			return nil
		}

		msgs, err := q.ListChatMessages(ctx, db.ListChatMessagesParams{
			WorkspaceID:   wsID,
			OwnerUserID:   userID,
			ID:            chatID,
			BeforeTurnSeq: pgtype.Int8{},
			PageSize:      10,
		})
		if err != nil {
			return err
		}
		if len(msgs) == 0 {
			return nil
		}
		// ListChatMessages orders DESC by turn_seq, created_at, id.
		// Within the same turn_seq, user and assistant messages may share the same timestamp;
		// locate the committed assistant reply on the latest turn_seq.
		latestTurnSeq := msgs[0].TurnSeq
		for _, m := range msgs {
			if m.TurnSeq != latestTurnSeq {
				break
			}
			if m.Role == "assistant" {
				if m.Status == "committed" {
					followUps = m.FollowUps
				}
				break
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	suggestions := make([]ChatSuggestion, 0, len(followUps))
	for i, question := range followUps {
		suggestions = append(suggestions, ChatSuggestion{ID: "followup-" + strconv.Itoa(i+1), Label: question, Prompt: question})
	}
	return suggestions, nil
}

var followUpListPrefix = regexp.MustCompile(`^(?:[-*]|[0-9]+\.)(?:[ \t]+|$)|^[0-9]+\)`)

func splitChatFollowUps(body string) (string, []string) {
	const startTag, endTag = "<baton-followups>", "</baton-followups>"
	const maxFollowUps, maxQuestionRunes = 3, 200

	start := strings.LastIndex(body, startTag)
	if start < 0 {
		return body, nil
	}
	block, trailing, closed := strings.Cut(body[start+len(startTag):], endTag)
	if closed && strings.TrimSpace(trailing) != "" {
		return body, nil
	}
	clean := strings.TrimRightFunc(body[:start], unicode.IsSpace)
	if !closed {
		return clean, nil
	}

	followUps := make([]string, 0, maxFollowUps)
	for line := range strings.SplitSeq(block, "\n") {
		question := strings.TrimSpace(followUpListPrefix.ReplaceAllString(strings.TrimSpace(line), ""))
		if question == "" {
			continue
		}
		runes := []rune(question)
		if len(runes) > maxQuestionRunes {
			question = string(runes[:maxQuestionRunes])
		}
		if slices.Contains(followUps, question) {
			continue
		}
		followUps = append(followUps, question)
		if len(followUps) == maxFollowUps {
			break
		}
	}
	return clean, followUps
}
