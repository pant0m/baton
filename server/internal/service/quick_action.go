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

const (
	QuickActionVisibilityWorkspace = "workspace"
	QuickActionVisibilityPrivate   = "private"
)

var (
	ErrQuickActionNotFound  = errors.New("quick action not found")
	ErrQuickActionForbidden = errors.New("only workspace owners and admins can manage workspace quick actions")
)

type QuickActionView struct {
	ID              uuid.UUID  `json:"id"`
	WorkspaceID     uuid.UUID  `json:"workspace_id"`
	Name            string     `json:"name"`
	Description     string     `json:"description"`
	Prompt          string     `json:"prompt"`
	TargetAgentID   *uuid.UUID `json:"target_agent_id"`
	TargetSquadID   *uuid.UUID `json:"target_squad_id"`
	TargetStatusKey string     `json:"target_status_key"`
	Visibility      string     `json:"visibility"`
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
	Visibility      string
}

type UpdateQuickActionInput struct {
	Name            *string
	Description     *string
	Prompt          *string
	TargetAgentID   *pgtype.UUID
	TargetSquadID   *pgtype.UUID
	TargetStatusKey *string
	Visibility      *string
}

type RunQuickActionResult struct {
	CommentID      uuid.UUID     `json:"comment_id"`
	MovedStatusKey string        `json:"moved_status_key"`
	TriggeredRuns  []db.Run      `json:"-"`
	RunInputs      []db.RunInput `json:"-"`
}

type QuickActionService struct {
	eventSource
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
	visibility := row.Visibility
	if visibility == "" {
		visibility = QuickActionVisibilityWorkspace
	}
	return QuickActionView{
		ID:              row.ID,
		WorkspaceID:     row.WorkspaceID,
		Name:            row.Name,
		Description:     row.Description,
		Prompt:          row.Prompt,
		TargetAgentID:   pgconv.PtrUUID(row.TargetAgentID),
		TargetSquadID:   pgconv.PtrUUID(row.TargetSquadID),
		TargetStatusKey: row.TargetStatusKey,
		Visibility:      visibility,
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
	quickActionMentionURIRe  = regexp.MustCompile(`(?i)mention://(?:(?:agent|squad|member)/|all(?:[^a-z0-9_-]|$))`)
)

func validateQuickActionVisibility(raw string, allowEmpty bool) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" && allowEmpty {
		return QuickActionVisibilityWorkspace, nil
	}
	switch v {
	case QuickActionVisibilityWorkspace, QuickActionVisibilityPrivate:
		return v, nil
	default:
		return "", ErrValidation{Field: "visibility", Message: "visibility must be workspace or private"}
	}
}

func validateQuickActionPrompt(prompt string) error {
	if quickActionMentionURIRe.MatchString(prompt) {
		return ErrValidation{
			Field:   "prompt",
			Message: "prompts cannot mention members, agents, squads, or @all. Choose an execution target with target_agent_id or target_squad_id. Issue and document references are allowed",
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

func validateQuickActionFields(ctx context.Context, q *db.Queries, wsID, actorID uuid.UUID, visibility, name, desc, prompt string, agentID, squadID pgtype.UUID, statusKey string) (string, string, string, string, error) {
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
		agent, err := q.LockAgentForRun(ctx, db.LockAgentForRunParams{WorkspaceID: wsID, ID: agentID.Bytes})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && agent.ArchivedAt.Valid) {
			return "", "", "", "", ErrValidation{Field: "target_agent_id", Message: "target_agent_id must be an active agent in this workspace"}
		}
		if err != nil {
			return "", "", "", "", fmt.Errorf("check quick action target agent: %w", err)
		}
		if visibility == QuickActionVisibilityWorkspace {
			if agent.Visibility != AgentVisibilityWorkspace {
				return "", "", "", "", ErrValidation{Field: "target_agent_id", Message: "target_agent_id must be an active workspace-visible agent"}
			}
		} else if err := requireAgentAccess(ctx, q, agent, actorID, ErrValidation{Field: "target_agent_id", Message: "target_agent_id must be an active agent you can access"}); err != nil {
			return "", "", "", "", err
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

func (s *QuickActionService) publishQuickActionChange(wsID, actorID, qaID uuid.UUID, workspaceWide bool) {
	actor := Actor{Type: ActorMember, ID: actorID}
	if workspaceWide {
		s.publish(wsID, actor, EventQuickActionChanged, qaID)
		return
	}
	audience := actorID
	s.publishScoped(wsID, actor, &audience, EventQuickActionChanged, qaID)
}

func (s *QuickActionService) List(ctx context.Context, wsID, viewerUserID uuid.UUID) ([]QuickActionView, error) {
	rows, err := s.q.ListQuickActions(ctx, db.ListQuickActionsParams{
		WorkspaceID:  wsID,
		ViewerUserID: pgconv.NonNilUUID(viewerUserID),
	})
	if err != nil {
		return nil, fmt.Errorf("list quick actions: %w", err)
	}
	out := make([]QuickActionView, 0, len(rows))
	for _, r := range rows {
		out = append(out, toQuickActionView(r))
	}
	return out, nil
}

func (s *QuickActionService) Create(ctx context.Context, wsID, actorID uuid.UUID, actorRole string, in CreateQuickActionInput) (QuickActionView, error) {
	if actorID == uuid.Nil {
		return QuickActionView{}, ErrQuickActionForbidden
	}
	visibility, err := validateQuickActionVisibility(in.Visibility, true)
	if err != nil {
		return QuickActionView{}, err
	}
	if visibility == QuickActionVisibilityWorkspace && !CanAdministerWorkspace(actorRole) {
		return QuickActionView{}, ErrQuickActionForbidden
	}
	agentID := pgconv.UUIDPtr(in.TargetAgentID)
	squadID := pgconv.UUIDPtr(in.TargetSquadID)
	var row db.QuickAction
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := lockActiveMember(ctx, q, wsID, actorID); err != nil {
			return err
		}
		name, desc, prompt, statusKey, err := validateQuickActionFields(ctx, q, wsID, actorID, visibility, in.Name, in.Description, in.Prompt, agentID, squadID, in.TargetStatusKey)
		if err != nil {
			return err
		}
		row, err = q.CreateQuickAction(ctx, db.CreateQuickActionParams{
			WorkspaceID:     wsID,
			Name:            name,
			Description:     desc,
			Prompt:          prompt,
			TargetAgentID:   agentID,
			TargetSquadID:   squadID,
			TargetStatusKey: statusKey,
			Visibility:      visibility,
			CreatedBy:       actorID,
			CreatedAt:       s.now(),
		})
		if err != nil {
			return fmt.Errorf("create quick action: %w", err)
		}
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return QuickActionView{}, ErrNotMember
	}
	if err != nil {
		return QuickActionView{}, err
	}
	s.publishQuickActionChange(wsID, actorID, row.ID, visibility == QuickActionVisibilityWorkspace)
	return toQuickActionView(row), nil
}

func (s *QuickActionService) Update(ctx context.Context, wsID, id, actorID uuid.UUID, actorRole string, in UpdateQuickActionInput) (QuickActionView, error) {
	if actorID == uuid.Nil {
		return QuickActionView{}, ErrQuickActionForbidden
	}
	var workspaceWide bool
	var updated db.QuickAction
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		existing, err := q.LockQuickAction(ctx, db.LockQuickActionParams{WorkspaceID: wsID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrQuickActionNotFound
		}
		if err != nil {
			return fmt.Errorf("get quick action: %w", err)
		}
		if existing.Visibility == QuickActionVisibilityPrivate && existing.CreatedBy != actorID {
			return ErrQuickActionNotFound
		}
		visibility := existing.Visibility
		if in.Visibility != nil {
			visibility, err = validateQuickActionVisibility(*in.Visibility, false)
			if err != nil {
				return err
			}
		}
		if (existing.Visibility == QuickActionVisibilityWorkspace || visibility == QuickActionVisibilityWorkspace) && !CanAdministerWorkspace(actorRole) {
			return ErrQuickActionForbidden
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
		name, desc, prompt, statusKey, err = validateQuickActionFields(ctx, q, wsID, actorID, visibility, name, desc, prompt, agentID, squadID, statusKey)
		if err != nil {
			return err
		}
		updated, err = q.UpdateQuickAction(ctx, db.UpdateQuickActionParams{
			Name:            name,
			Description:     desc,
			Prompt:          prompt,
			TargetAgentID:   agentID,
			TargetSquadID:   squadID,
			TargetStatusKey: statusKey,
			Visibility:      visibility,
			UpdatedAt:       s.now(),
			WorkspaceID:     wsID,
			ID:              id,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrQuickActionNotFound
		}
		if err != nil {
			return fmt.Errorf("update quick action: %w", err)
		}
		workspaceWide = existing.Visibility == QuickActionVisibilityWorkspace || visibility == QuickActionVisibilityWorkspace
		return nil
	})
	if err != nil {
		return QuickActionView{}, err
	}
	s.publishQuickActionChange(wsID, actorID, updated.ID, workspaceWide)
	return toQuickActionView(updated), nil
}

func (s *QuickActionService) Delete(ctx context.Context, wsID, id, actorID uuid.UUID, actorRole string) error {
	if actorID == uuid.Nil {
		return ErrQuickActionForbidden
	}
	existing, err := s.q.GetQuickAction(ctx, db.GetQuickActionParams{WorkspaceID: wsID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrQuickActionNotFound
	}
	if err != nil {
		return fmt.Errorf("get quick action for delete: %w", err)
	}
	if existing.Visibility == QuickActionVisibilityPrivate {
		if existing.CreatedBy != actorID {
			return ErrQuickActionNotFound
		}
	} else if !CanAdministerWorkspace(actorRole) {
		return ErrQuickActionForbidden
	}
	affected, err := s.q.DeleteQuickAction(ctx, db.DeleteQuickActionParams{WorkspaceID: wsID, ID: id})
	if err != nil {
		return fmt.Errorf("delete quick action: %w", err)
	}
	if affected == 0 {
		return ErrQuickActionNotFound
	}
	s.publishQuickActionChange(wsID, actorID, id, existing.Visibility == QuickActionVisibilityWorkspace)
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

func (s *QuickActionService) Run(ctx context.Context, wsID uuid.UUID, issueRef string, qaID, viewerUserID uuid.UUID, actor Actor) (RunQuickActionResult, error) {
	qa, err := s.q.GetQuickAction(ctx, db.GetQuickActionParams{WorkspaceID: wsID, ID: qaID})
	if errors.Is(err, pgx.ErrNoRows) {
		return RunQuickActionResult{}, ErrQuickActionNotFound
	}
	if err != nil {
		return RunQuickActionResult{}, fmt.Errorf("get quick action for run: %w", err)
	}
	if qa.Visibility == QuickActionVisibilityPrivate && (viewerUserID == uuid.Nil || qa.CreatedBy != viewerUserID) {
		return RunQuickActionResult{}, ErrQuickActionNotFound
	}

	body := qa.Prompt
	switch {
	case qa.TargetAgentID.Valid:
		unavailable := ErrValidation{Field: "target_agent_id", Message: "the target agent is no longer available"}
		agent, err := s.q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: qa.TargetAgentID.Bytes})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && agent.ArchivedAt.Valid) {
			return RunQuickActionResult{}, unavailable
		}
		if err != nil {
			return RunQuickActionResult{}, fmt.Errorf("read quick action target: %w", err)
		}
		if err := requireAgentAccess(ctx, s.q, agent, agentRequester(ctx, actor), unavailable); err != nil {
			return RunQuickActionResult{}, err
		}
		body = fmt.Sprintf("[@%s](mention://agent/%s)\n\n%s", safeMentionLabel(agent.Name), uuid.UUID(qa.TargetAgentID.Bytes).String(), qa.Prompt)
	case qa.TargetSquadID.Valid:
		label := "Squad"
		if squad, err := s.q.GetSquad(ctx, db.GetSquadParams{WorkspaceID: wsID, ID: qa.TargetSquadID.Bytes}); err == nil {
			label = safeMentionLabel(squad.Name)
		}
		body = fmt.Sprintf("[@%s](mention://squad/%s)\n\n%s", label, uuid.UUID(qa.TargetSquadID.Bytes).String(), qa.Prompt)
	}

	// An issue already in the target status only gets the comment: moving it to
	// where it is would be read as signing its review.
	move := qa.TargetStatusKey != ""
	if move {
		current, err := s.issues.Get(ctx, wsID, issueRef)
		if err != nil {
			return RunQuickActionResult{}, err
		}
		move = current.StatusKey != qa.TargetStatusKey
	}

	commentRes, err := s.comments.CreateWithRouting(ctx, wsID, issueRef, actor, CreateCommentInput{Body: body})
	if err != nil {
		return RunQuickActionResult{}, err
	}

	movedStatusKey := ""
	if move {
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
		TriggeredRuns:  commentRes.TriggeredRuns,
		RunInputs:      commentRes.RunInputs,
	}, nil
}
