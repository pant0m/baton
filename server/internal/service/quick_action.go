package service

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

var ErrQuickActionNotFound = errors.New("quick action not found")

type QuickActionView struct {
	ID              uuid.UUID  `json:"id"`
	WorkspaceID     uuid.UUID  `json:"workspace_id"`
	Name            string     `json:"name"`
	Description     string     `json:"description"`
	Prompt          string     `json:"prompt"`
	TargetAgentID   *uuid.UUID `json:"target_agent_id"`
	TargetSquadID   *uuid.UUID `json:"target_squad_id"`
	TargetStatusKey string     `json:"target_status_key"`
	UseCount        int32      `json:"use_count"`
	CreatedBy       uuid.UUID  `json:"created_by"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

type CreateQuickActionInput struct {
	Name            string
	Description     string
	Prompt          string
	TargetAgentID   *uuid.UUID
	TargetSquadID   *uuid.UUID
	TargetStatusKey string
}

type UpdateQuickActionInput struct {
	Name            *string
	Description     *string
	Prompt          *string
	TargetAgentID   *pgtype.UUID
	TargetSquadID   *pgtype.UUID
	TargetStatusKey *string
}

type RunQuickActionResult struct {
	CommentID      uuid.UUID `json:"comment_id"`
	MovedStatusKey string    `json:"moved_status_key"`
}

type QuickActionService struct {
	pool     *pgxpool.Pool
	q        *db.Queries
	comments *CommentService
	issues   *IssueService
	now      func() time.Time
}

func NewQuickActionService(pool *pgxpool.Pool, q *db.Queries, comments *CommentService, issues *IssueService, now func() time.Time) *QuickActionService {
	if now == nil {
		now = time.Now
	}
	return &QuickActionService{pool: pool, q: q, comments: comments, issues: issues, now: now}
}

func toQuickActionView(row db.QuickAction) QuickActionView {
	return QuickActionView{
		ID:              row.ID,
		WorkspaceID:     row.WorkspaceID,
		Name:            row.Name,
		Description:     row.Description,
		Prompt:          row.Prompt,
		TargetAgentID:   pgconv.PtrUUID(row.TargetAgentID),
		TargetSquadID:   pgconv.PtrUUID(row.TargetSquadID),
		TargetStatusKey: row.TargetStatusKey,
		UseCount:        row.UseCount,
		CreatedBy:       row.CreatedBy,
		CreatedAt:       row.CreatedAt,
		UpdatedAt:       row.UpdatedAt,
	}
}

var (
	quickActionFencedCodeRe  = regexp.MustCompile("(?s)```[^`]*```")
	quickActionInlineCodeRe  = regexp.MustCompile("`[^`\r\n]+`")
	quickActionTemplateVarRe = regexp.MustCompile(`\{\{[^{}\r\n]+\}\}`)
	quickActionMentionURIRe  = regexp.MustCompile(`(?i)mention://(?:agent|squad|member|all)/`)
)

func validateQuickActionPrompt(prompt string) error {
	if quickActionMentionURIRe.MatchString(prompt) {
		return ErrValidation{
			Field:   "prompt",
			Message: "prompt must not embed mention:// links; use target_agent_id or target_squad_id instead",
		}
	}
	stripped := quickActionFencedCodeRe.ReplaceAllString(prompt, "")
	stripped = quickActionInlineCodeRe.ReplaceAllString(stripped, "")
	if quickActionTemplateVarRe.MatchString(stripped) {
		return ErrValidation{
			Field:   "prompt",
			Message: "prompt does not support {{...}} template placeholders; remove them or quote code examples in backticks",
		}
	}
	return nil
}

func validateQuickActionFields(ctx context.Context, q *db.Queries, wsID uuid.UUID, name, desc, prompt string, agentID, squadID pgtype.UUID, statusKey string) (string, string, string, string, error) {
	cleanName, err := validateDisplayName(name)
	if err != nil {
		return "", "", "", "", err
	}
	if utf8.RuneCountInString(desc) > 500 || strings.ContainsRune(desc, 0) {
		return "", "", "", "", ErrValidation{Field: "description", Message: "description must be at most 500 characters without NUL"}
	}
	cleanDesc := strings.TrimSpace(desc)
	cleanPrompt := strings.TrimSpace(prompt)
	if cleanPrompt == "" || utf8.RuneCountInString(cleanPrompt) > 16000 || strings.ContainsRune(cleanPrompt, 0) {
		return "", "", "", "", ErrValidation{Field: "prompt", Message: "prompt must be 1 to 16000 characters without NUL"}
	}
	if err := validateQuickActionPrompt(cleanPrompt); err != nil {
		return "", "", "", "", err
	}
	if agentID.Valid && squadID.Valid {
		return "", "", "", "", ErrValidation{Field: "target_squad_id", Message: "cannot target both an agent and a squad"}
	}
	if agentID.Valid {
		agent, err := q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: agentID.Bytes})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && (agent.ArchivedAt.Valid || agent.Visibility == AgentVisibilityPrivate)) {
			return "", "", "", "", ErrValidation{Field: "target_agent_id", Message: "target_agent_id must be an active workspace-visible agent"}
		}
		if err != nil {
			return "", "", "", "", fmt.Errorf("check quick action target agent: %w", err)
		}
	}
	if squadID.Valid {
		squad, err := q.GetSquad(ctx, db.GetSquadParams{WorkspaceID: wsID, ID: squadID.Bytes})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && squad.ArchivedAt.Valid) {
			return "", "", "", "", ErrValidation{Field: "target_squad_id", Message: "target_squad_id must be an active squad in this workspace"}
		}
		if err != nil {
			return "", "", "", "", fmt.Errorf("check quick action target squad: %w", err)
		}
	}
	cleanStatus := strings.TrimSpace(statusKey)
	if cleanStatus != "" {
		if _, err := q.GetIssueStatusCategory(ctx, db.GetIssueStatusCategoryParams{WorkspaceID: wsID, Key: cleanStatus}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return "", "", "", "", ErrValidation{Field: "target_status_key", Message: "target_status_key must be a status in this workspace"}
			}
			return "", "", "", "", fmt.Errorf("check quick action target status: %w", err)
		}
	}
	return cleanName, cleanDesc, cleanPrompt, cleanStatus, nil
}

func (s *QuickActionService) List(ctx context.Context, wsID uuid.UUID) ([]QuickActionView, error) {
	rows, err := s.q.ListQuickActions(ctx, wsID)
	if err != nil {
		return nil, fmt.Errorf("list quick actions: %w", err)
	}
	out := make([]QuickActionView, 0, len(rows))
	for _, r := range rows {
		out = append(out, toQuickActionView(r))
	}
	return out, nil
}

func (s *QuickActionService) Create(ctx context.Context, wsID, actorID uuid.UUID, in CreateQuickActionInput) (QuickActionView, error) {
	agentID := pgconv.UUIDPtr(in.TargetAgentID)
	squadID := pgconv.UUIDPtr(in.TargetSquadID)
	name, desc, prompt, statusKey, err := validateQuickActionFields(ctx, s.q, wsID, in.Name, in.Description, in.Prompt, agentID, squadID, in.TargetStatusKey)
	if err != nil {
		return QuickActionView{}, err
	}
	row, err := s.q.CreateQuickAction(ctx, db.CreateQuickActionParams{
		WorkspaceID:     wsID,
		Name:            name,
		Description:     desc,
		Prompt:          prompt,
		TargetAgentID:   agentID,
		TargetSquadID:   squadID,
		TargetStatusKey: statusKey,
		CreatedBy:       actorID,
		CreatedAt:       s.now(),
	})
	if err != nil {
		return QuickActionView{}, fmt.Errorf("create quick action: %w", err)
	}
	return toQuickActionView(row), nil
}

func (s *QuickActionService) Update(ctx context.Context, wsID, id uuid.UUID, in UpdateQuickActionInput) (QuickActionView, error) {
	existing, err := s.q.GetQuickAction(ctx, db.GetQuickActionParams{WorkspaceID: wsID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return QuickActionView{}, ErrQuickActionNotFound
	}
	if err != nil {
		return QuickActionView{}, fmt.Errorf("get quick action: %w", err)
	}
	name, desc, prompt, statusKey := existing.Name, existing.Description, existing.Prompt, existing.TargetStatusKey
	agentID, squadID := existing.TargetAgentID, existing.TargetSquadID
	if in.Name != nil {
		name = *in.Name
	}
	if in.Description != nil {
		desc = *in.Description
	}
	if in.Prompt != nil {
		prompt = *in.Prompt
	}
	if in.TargetAgentID != nil {
		agentID = *in.TargetAgentID
	}
	if in.TargetSquadID != nil {
		squadID = *in.TargetSquadID
	}
	if in.TargetStatusKey != nil {
		statusKey = *in.TargetStatusKey
	}
	name, desc, prompt, statusKey, err = validateQuickActionFields(ctx, s.q, wsID, name, desc, prompt, agentID, squadID, statusKey)
	if err != nil {
		return QuickActionView{}, err
	}
	updated, err := s.q.UpdateQuickAction(ctx, db.UpdateQuickActionParams{
		Name:            name,
		Description:     desc,
		Prompt:          prompt,
		TargetAgentID:   agentID,
		TargetSquadID:   squadID,
		TargetStatusKey: statusKey,
		UpdatedAt:       s.now(),
		WorkspaceID:     wsID,
		ID:              id,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return QuickActionView{}, ErrQuickActionNotFound
	}
	if err != nil {
		return QuickActionView{}, fmt.Errorf("update quick action: %w", err)
	}
	return toQuickActionView(updated), nil
}

func (s *QuickActionService) Delete(ctx context.Context, wsID, id uuid.UUID) error {
	affected, err := s.q.DeleteQuickAction(ctx, db.DeleteQuickActionParams{WorkspaceID: wsID, ID: id})
	if err != nil {
		return fmt.Errorf("delete quick action: %w", err)
	}
	if affected == 0 {
		return ErrQuickActionNotFound
	}
	return nil
}

func safeMentionLabel(name string) string {
	r := strings.NewReplacer("[", "", "]", "", "\r", "", "\n", "")
	clean := strings.TrimSpace(r.Replace(name))
	if clean == "" {
		return "Target"
	}
	return clean
}

func (s *QuickActionService) Run(ctx context.Context, wsID uuid.UUID, issueRef string, qaID uuid.UUID, actor Actor) (RunQuickActionResult, error) {
	qa, err := s.q.GetQuickAction(ctx, db.GetQuickActionParams{WorkspaceID: wsID, ID: qaID})
	if errors.Is(err, pgx.ErrNoRows) {
		return RunQuickActionResult{}, ErrQuickActionNotFound
	}
	if err != nil {
		return RunQuickActionResult{}, fmt.Errorf("get quick action for run: %w", err)
	}

	body := qa.Prompt
	switch {
	case qa.TargetAgentID.Valid:
		label := "Agent"
		if agent, err := s.q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: qa.TargetAgentID.Bytes}); err == nil {
			label = safeMentionLabel(agent.Name)
		}
		body = fmt.Sprintf("[@%s](mention://agent/%s)\n\n%s", label, uuid.UUID(qa.TargetAgentID.Bytes).String(), qa.Prompt)
	case qa.TargetSquadID.Valid:
		label := "Squad"
		if squad, err := s.q.GetSquad(ctx, db.GetSquadParams{WorkspaceID: wsID, ID: qa.TargetSquadID.Bytes}); err == nil {
			label = safeMentionLabel(squad.Name)
		}
		body = fmt.Sprintf("[@%s](mention://squad/%s)\n\n%s", label, uuid.UUID(qa.TargetSquadID.Bytes).String(), qa.Prompt)
	}

	commentRes, err := s.comments.CreateWithRouting(ctx, wsID, issueRef, actor, CreateCommentInput{Body: body})
	if err != nil {
		return RunQuickActionResult{}, err
	}

	movedStatusKey := ""
	if qa.TargetStatusKey != "" {
		commentID := commentRes.Comment.ID
		if _, err := s.issues.Move(ctx, wsID, issueRef, IssueMoveInput{
			StatusKey: qa.TargetStatusKey,
			Delivery:  ReviewDelivery{CommentID: &commentID},
		}); err != nil {
			return RunQuickActionResult{}, err
		}
		movedStatusKey = qa.TargetStatusKey
	}

	_ = s.q.IncrementQuickActionUseCount(ctx, db.IncrementQuickActionUseCountParams{
		UpdatedAt:   s.now(),
		WorkspaceID: wsID,
		ID:          qaID,
	})
	return RunQuickActionResult{
		CommentID:      commentRes.Comment.ID,
		MovedStatusKey: movedStatusKey,
	}, nil
}
