package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

type IssueSummon struct {
	ID              uuid.UUID  `json:"id"`
	IssueID         uuid.UUID  `json:"issue_id"`
	ChatID          uuid.UUID  `json:"chat_id"`
	ChatTitle       string     `json:"chat_title"`
	Target          Actor      `json:"target"`
	SummonedBy      uuid.UUID  `json:"summoned_by"`
	PromptPreview   string     `json:"prompt_preview"`
	InitialRunID    *uuid.UUID `json:"initial_run_id"`
	LatestRunID     *uuid.UUID `json:"latest_run_id"`
	LatestRunStatus string     `json:"latest_run_status"`
	CreatedAt       time.Time  `json:"created_at"`
}

func presentIssueSummon(row db.IssueSummon, title string, runID *uuid.UUID, status string) IssueSummon {
	return IssueSummon{
		ID: row.ID, IssueID: row.IssueID, ChatID: row.ChatID, ChatTitle: title,
		Target: Actor{Type: row.TargetType, ID: row.TargetID}, SummonedBy: row.SummonedBy,
		PromptPreview: row.PromptPreview, InitialRunID: pgconv.PtrUUID(row.InitialRunID),
		LatestRunID: runID, LatestRunStatus: status, CreatedAt: row.CreatedAt,
	}
}

func (s *IssueService) ListSummons(ctx context.Context, wsID, viewerID uuid.UUID, ref string) ([]IssueSummon, error) {
	workspace, err := issueWorkspace(ctx, s.queries, wsID)
	if err != nil {
		return nil, err
	}
	issue, err := LoadIssue(ctx, s.queries, workspace, ref)
	if err != nil {
		return nil, err
	}
	rows, err := s.queries.ListIssueSummons(ctx, db.ListIssueSummonsParams{WorkspaceID: wsID, IssueID: issue.ID, ViewerID: pgconv.NonNilUUID(viewerID)})
	if err != nil {
		return nil, fmt.Errorf("list issue summons: %w", err)
	}
	out := make([]IssueSummon, 0, len(rows))
	for _, row := range rows {
		out = append(out, presentIssueSummon(row.IssueSummon, row.ChatTitle, pgconv.PtrUUID(row.LatestRunID), row.LatestRunStatus))
	}
	return out, nil
}

func (s *IssueService) Summon(ctx context.Context, chats *ChatService, wsID, userID uuid.UUID, ref string, target Actor, prompt string) (IssueSummon, error) {
	if _, run := RunPrincipalFrom(ctx); run {
		return IssueSummon{}, RunForbidden("run tokens cannot summon collaborators; use peer asks (\"baton peer ask\") from an issue run or sign in as a workspace member")
	}
	prompt = strings.TrimSpace(strings.ReplaceAll(prompt, "\x00", ""))
	if prompt == "" || utf8.RuneCountInString(prompt) > 100_000 {
		return IssueSummon{}, ErrValidation{Field: "prompt", Message: "prompt must contain text and be at most 100000 characters"}
	}
	var chat db.Chat
	var sent SendChatMessageResult
	var out IssueSummon
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		workspace, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		issue, err := LoadIssue(ctx, q, workspace, ref)
		if err != nil {
			return err
		}
		issue, err = q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: wsID, ID: issue.ID})
		if err != nil {
			return issueLookupError("lock issue for summon", err)
		}
		agentID, targetName, err := summonRecipient(ctx, q, wsID, target)
		if err != nil {
			return err
		}
		identifier := FormatIssueIdentifier(workspace.IssuePrefix, issue.Number)
		body := fmt.Sprintf("关联任务 %s（%s）\n\n%s", identifier, issue.Title, prompt)
		if _, err := validateCommentBody(body); err != nil {
			return ErrValidation{Field: "prompt", Message: "prompt and task context must fit in one chat message"}
		}
		chat, sent, err = chats.startChat(ctx, q, wsID, userID, CreateChatInput{
			AgentID: agentID, Title: fmt.Sprintf("[%s] 协助：%s", identifier, targetName), Visibility: ChatVisibilityWorkspace,
		}, body)
		if err != nil {
			var validation ErrValidation
			if errors.As(err, &validation) && validation.Field == "agent_id" {
				return ErrValidation{Field: "target", Message: "target agent or squad leader must be active in this workspace"}
			}
			return err
		}
		runes := []rune(prompt)
		row, err := q.CreateIssueSummon(ctx, db.CreateIssueSummonParams{
			WorkspaceID: wsID, IssueID: issue.ID, ChatID: chat.ID, InitialRunID: pgconv.UUID(sent.Run.ID),
			TargetType: target.Type, TargetID: target.ID, SummonedBy: userID,
			PromptPreview: string(runes[:min(len(runes), 200)]), CreatedAt: sent.Message.CreatedAt,
		})
		if err != nil {
			return fmt.Errorf("record issue summon: %w", err)
		}
		out = presentIssueSummon(row, chat.Title, &sent.Run.ID, sent.Run.Status)
		changes, err := json.Marshal([]IssueActivityChange{{Action: "issue_summoned", Details: map[string]any{
			"summon_id": row.ID, "target_type": target.Type, "target_id": target.ID,
		}}})
		if err != nil {
			return err
		}
		return q.InsertIssueActivities(ctx, db.InsertIssueActivitiesParams{
			WorkspaceID: wsID, IssueIds: []uuid.UUID{issue.ID}, ActorType: ActorMember, ActorID: userID,
			Changes: changes, CreatedAt: row.CreatedAt,
		})
	})
	if err != nil {
		return IssueSummon{}, err
	}
	chats.publishSentMessage(chat, userID, sent)
	s.publish(wsID, Actor{Type: ActorMember, ID: userID}, EventActivityCreated, out.IssueID)
	return out, nil
}

func summonRecipient(ctx context.Context, q *db.Queries, wsID uuid.UUID, target Actor) (uuid.UUID, string, error) {
	invalid := ErrValidation{Field: "target", Message: "target must be an active agent or squad in this workspace"}
	switch target.Type {
	case ActorAgent:
		agent, err := q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: target.ID})
		if errors.Is(err, pgx.ErrNoRows) || agent.ArchivedAt.Valid {
			return uuid.Nil, "", invalid
		}
		if err != nil {
			return uuid.Nil, "", fmt.Errorf("read summon agent: %w", err)
		}
		return agent.ID, agent.Name, nil
	case ActorSquad:
		rows, err := q.LockActiveSquadsForUse(ctx, db.LockActiveSquadsForUseParams{WorkspaceID: wsID, Ids: []uuid.UUID{target.ID}})
		if err != nil {
			return uuid.Nil, "", fmt.Errorf("read summon squad: %w", err)
		}
		if len(rows) != 1 {
			return uuid.Nil, "", invalid
		}
		return rows[0].LeaderAgentID, rows[0].Name, nil
	default:
		return uuid.Nil, "", invalid
	}
}
