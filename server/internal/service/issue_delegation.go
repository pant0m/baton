package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

type DelegateIssueCreationInput struct {
	AgentID   uuid.UUID
	ProjectID *uuid.UUID
	Prompt    string
}

type DelegatedIssueCreation struct {
	ChatID uuid.UUID `json:"chat_id"`
	RunID  uuid.UUID `json:"run_id"`
}

func CheckIssueCreationPrincipal(ctx context.Context) error {
	if run, ok := RunPrincipalFrom(ctx); ok && run.IssueCreation {
		return nil
	}
	return DenyChatRunPrincipal(ctx)
}

func (s *ChatService) DelegateIssueCreation(ctx context.Context, wsID, userID uuid.UUID, in DelegateIssueCreationInput) (DelegatedIssueCreation, error) {
	prompt, err := validateCommentBody(in.Prompt)
	if err != nil {
		var validation ErrValidation
		if errors.As(err, &validation) {
			validation.Field = "prompt"
			return DelegatedIssueCreation{}, validation
		}
		return DelegatedIssueCreation{}, err
	}
	if in.ProjectID != nil && *in.ProjectID == uuid.Nil {
		return DelegatedIssueCreation{}, ErrValidation{Field: "project_id", Message: "project must be accessible in this workspace"}
	}
	var chat db.Chat
	var sent SendChatMessageResult
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if in.ProjectID != nil {
			if err := validateDelegatedProject(ctx, q, wsID, *in.ProjectID); err != nil {
				return err
			}
		}
		title := strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, strings.SplitN(prompt, "\n", 2)[0])
		chat, sent, err = s.startChat(ctx, q, wsID, userID, CreateChatInput{
			AgentID: in.AgentID, Title: truncateInboxText(title, 72), Visibility: ChatVisibilityPrivate,
			issueCreation: true, issueCreationProjectID: pgconv.UUIDPtr(in.ProjectID),
		}, prompt)
		return err
	})
	if err != nil {
		return DelegatedIssueCreation{}, err
	}
	s.publishSentMessage(chat, userID, sent)
	return DelegatedIssueCreation{ChatID: chat.ID, RunID: sent.Run.ID}, nil
}

func validateDelegatedProject(ctx context.Context, q *db.Queries, wsID, projectID uuid.UUID) error {
	project, err := visibleProject(ctx, q, wsID, projectID)
	if err != nil {
		if errors.Is(err, ErrProjectNotFound) {
			return ErrValidation{Field: "project_id", Message: "project must be accessible in this workspace"}
		}
		return fmt.Errorf("validate delegated issue project: %w", err)
	}
	if project.ArchivedAt.Valid {
		return projectArchivedError(project)
	}
	return nil
}
