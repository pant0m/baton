package service_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
)

func agentPromptSources(t *testing.T, s *service.AgentService, ctx context.Context, ws, id uuid.UUID) (service.AgentPromptRevisionList, []string) {
	t.Helper()
	list, err := s.ListPromptRevisions(ctx, ws, id)
	if err != nil {
		t.Fatal(err)
	}
	sources := make([]string, 0, len(list.Revisions))
	for i, item := range list.Revisions {
		if want := int32(len(list.Revisions) - i); item.Revision != want {
			t.Fatalf("revision order = %+v, want newest first without gaps", list.Revisions)
		}
		sources = append(sources, item.SourceKind)
	}
	return list, sources
}

func TestAgentPromptRevisionsRecordPromptEditsAndRollback(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	s := service.NewAgentService(f.pool, q, statusClock)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	agent, err := s.Create(ctx, f.ws, f.owner, service.AgentInput{
		Name: new("Reviewer"), Description: new("Reviews pull requests"), Instructions: new("Be thorough."),
	})
	if err != nil {
		t.Fatal(err)
	}
	list, sources := agentPromptSources(t, s, ctx, f.ws, agent.ID)
	if !slices.Equal(sources, []string{service.RevisionSourceCreate}) || list.CurrentSHA256 != list.Revisions[0].ContentSHA256 ||
		list.Revisions[0].CreatedByID != f.owner || list.Revisions[0].Description != "Reviews pull requests" {
		t.Fatalf("history after create = %+v", list)
	}

	if _, err := s.Update(ctx, f.ws, agent.ID, service.AgentInput{Model: new("gpt-5"), MaxConcurrency: new(int32(2)), Name: new("Code reviewer")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(ctx, f.ws, agent.ID, service.AgentInput{Instructions: new("Be thorough.")}); err != nil {
		t.Fatal(err)
	}
	if _, sources := agentPromptSources(t, s, ctx, f.ws, agent.ID); len(sources) != 1 {
		t.Fatalf("edits outside the prompt recorded revisions: %v", sources)
	}
	if _, err := s.Update(ctx, f.ws, agent.ID, service.AgentInput{Instructions: new("Be thorough.\nFlag missing tests.")}); err != nil {
		t.Fatal(err)
	}
	starters := []service.ConversationStarter{{Label: "Review", Prompt: "Review the latest pull request"}}
	if _, err := s.Update(ctx, f.ws, agent.ID, service.AgentInput{ConversationStarters: &starters}); err != nil {
		t.Fatal(err)
	}
	list, sources = agentPromptSources(t, s, ctx, f.ws, agent.ID)
	if !slices.Equal(sources, []string{service.RevisionSourceUpdate, service.RevisionSourceUpdate, service.RevisionSourceCreate}) ||
		list.Revisions[0].ConversationStarterCount != 1 || list.CurrentSHA256 != list.Revisions[0].ContentSHA256 {
		t.Fatalf("history after prompt edits = %v, %+v", sources, list)
	}

	second, err := s.PromptRevision(ctx, f.ws, agent.ID, 2)
	if err != nil || second.Instructions != "Be thorough.\nFlag missing tests." || len(second.ConversationStarters) != 0 ||
		second.SourceKind != service.RevisionSourceUpdate {
		t.Fatalf("revision 2 = %+v, %v", second, err)
	}
	if _, err := s.PromptRevision(ctx, f.ws, agent.ID, 99); !errors.Is(err, service.ErrAgentPromptRevisionNotFound) {
		t.Fatalf("missing revision = %v", err)
	}

	restored, err := s.RollbackPrompt(ctx, f.ws, agent.ID, 1)
	if err != nil || restored.Instructions != "Be thorough." || restored.Description != "Reviews pull requests" ||
		len(restored.ConversationStarters) != 0 || restored.Model != "gpt-5" || restored.Name != "Code reviewer" || restored.MaxConcurrency != 2 {
		t.Fatalf("rollback = %+v, %v", restored, err)
	}
	list, sources = agentPromptSources(t, s, ctx, f.ws, agent.ID)
	if len(sources) != 4 || sources[0] != service.RevisionSourceRollback || list.Revisions[0].ContentSHA256 != list.Revisions[3].ContentSHA256 {
		t.Fatalf("history after rollback = %v, %+v", sources, list)
	}
	if _, err := s.RollbackPrompt(ctx, f.ws, agent.ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, sources := agentPromptSources(t, s, ctx, f.ws, agent.ID); len(sources) != 4 {
		t.Fatalf("rolling back to the current prompt recorded a revision: %v", sources)
	}
	if _, err := s.RollbackPrompt(ctx, f.ws, agent.ID, 99); !errors.Is(err, service.ErrAgentPromptRevisionNotFound) {
		t.Fatalf("rollback to a missing revision = %v", err)
	}

	chief := uuid.New()
	runCtx := service.WithRunPrincipal(t.Context(), service.RunPrincipal{
		WorkspaceID: f.ws, AgentID: chief, IsChiefOfStaff: true, TriggerUserID: f.owner, TriggerUserRole: service.RoleOwner,
	}, "baton_run_prompt_history")
	restored, err = s.RollbackPrompt(runCtx, f.ws, agent.ID, 3)
	if err != nil || len(restored.ConversationStarters) != 1 {
		t.Fatalf("Chief of Staff rollback = %+v, %v", restored, err)
	}
	list, _ = agentPromptSources(t, s, ctx, f.ws, agent.ID)
	if latest := list.Revisions[0]; latest.CreatedByType != service.ActorAgent || latest.CreatedByID != chief {
		t.Fatalf("a Chief of Staff rollback is credited to %s %s", latest.CreatedByType, latest.CreatedByID)
	}
}

func TestAgentPromptRevisionBaselineAndPrivateAgents(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	s := service.NewAgentService(f.pool, q, statusClock)
	ownerCtx := service.WithMemberActor(t.Context(), f.owner)
	admin := createWorkspaceUser(t, q, "prompt-history-admin@example.com")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, admin, "admin")
	adminCtx := service.WithMemberActor(t.Context(), admin)

	var legacy uuid.UUID
	if err := f.pool.QueryRow(t.Context(), `INSERT INTO agents (workspace_id, name, description, instructions, conversation_starters, created_by, created_at, updated_at)
		VALUES ($1, 'Legacy', 'Old description', 'Old instructions', '[{"label":"Hi","prompt":"Say hi"}]', $2, $3, $3) RETURNING id`,
		f.ws, f.owner, statusNow.Add(-24*time.Hour)).Scan(&legacy); err != nil {
		t.Fatal(err)
	}
	moved, err := s.Update(adminCtx, f.ws, legacy, service.AgentInput{Model: new("sonnet")})
	if err != nil {
		t.Fatal(err)
	}
	if list, _ := agentPromptSources(t, s, adminCtx, f.ws, legacy); len(list.Revisions) != 0 {
		t.Fatalf("an edit outside the prompt started history: %+v", list)
	}
	if _, err := s.Update(adminCtx, f.ws, legacy, service.AgentInput{Instructions: new("New instructions")}); err != nil {
		t.Fatal(err)
	}
	list, sources := agentPromptSources(t, s, adminCtx, f.ws, legacy)
	if !slices.Equal(sources, []string{service.RevisionSourceUpdate, service.RevisionSourceBaseline}) {
		t.Fatalf("history = %v", sources)
	}
	baseline, edit := list.Revisions[1], list.Revisions[0]
	if baseline.CreatedByID != f.owner || baseline.CreatedByType != service.ActorMember || !baseline.CreatedAt.Equal(moved.UpdatedAt) ||
		baseline.ConversationStarterCount != 1 || edit.CreatedByID != admin {
		t.Fatalf("baseline = %+v, edit = %+v", baseline, edit)
	}
	restored, err := s.RollbackPrompt(adminCtx, f.ws, legacy, 1)
	if err != nil || restored.Instructions != "Old instructions" || len(restored.ConversationStarters) != 1 ||
		restored.ConversationStarters[0].Prompt != "Say hi" || restored.Model != "sonnet" {
		t.Fatalf("rollback to the baseline = %+v, %v", restored, err)
	}

	private, err := s.Create(ownerCtx, f.ws, f.owner, service.AgentInput{Name: new("Private helper"), Instructions: new("Secret role"), Visibility: new(service.AgentVisibilityPrivate)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(ownerCtx, f.ws, private.ID, service.AgentInput{Instructions: new("Updated secret role")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListPromptRevisions(adminCtx, f.ws, private.ID); !errors.Is(err, service.ErrAgentNotFound) {
		t.Fatalf("another member listed a private agent's history: %v", err)
	}
	if _, err := s.PromptRevision(adminCtx, f.ws, private.ID, 1); !errors.Is(err, service.ErrAgentNotFound) {
		t.Fatalf("another member read a private agent's revision: %v", err)
	}
	if _, err := s.RollbackPrompt(adminCtx, f.ws, private.ID, 1); !errors.Is(err, service.ErrAgentNotFound) {
		t.Fatalf("another member rolled back a private agent: %v", err)
	}
	if list, sources := agentPromptSources(t, s, ownerCtx, f.ws, private.ID); len(sources) != 2 || list.Revisions[0].CreatedByID != f.owner {
		t.Fatalf("owner history = %v, %+v", sources, list)
	}
	if got, err := s.RollbackPrompt(ownerCtx, f.ws, private.ID, 1); err != nil || got.Instructions != "Secret role" {
		t.Fatalf("owner rollback = %+v, %v", got, err)
	}
}

func TestWorkspaceChiefOfStaffStartsPromptHistory(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	s := service.NewAgentService(f.pool, q, statusClock)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	chief, err := q.GetWorkspaceChiefOfStaff(t.Context(), f.ws)
	if err != nil {
		t.Fatal(err)
	}
	if _, sources := agentPromptSources(t, s, ctx, f.ws, chief.ID); !slices.Equal(sources, []string{service.RevisionSourceCreate}) {
		t.Fatalf("Chief of Staff history = %v", sources)
	}
}
