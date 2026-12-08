package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

func TestAgentArchiveHookAndNameReuse(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	s := service.NewAgentService(f.pool, q, statusClock)
	agent, err := s.Create(t.Context(), f.ws, f.owner, service.AgentInput{Name: new("Reviewer")})
	if err != nil {
		t.Fatal(err)
	}
	failed := errors.New("could not cancel runs")
	s.OnAgentArchived = []service.AgentArchivedHook{func(ctx context.Context, tx pgx.Tx, archived db.Agent) error {
		row, err := q.WithTx(tx).GetAgent(ctx, db.GetAgentParams{WorkspaceID: f.ws, ID: agent.ID})
		if err != nil || archived.ID != agent.ID || !archived.ArchivedAt.Valid || !row.ArchivedAt.Valid {
			t.Fatalf("hook did not see archive inside transaction: %v", err)
		}
		return failed
	}}
	if _, err := s.Archive(t.Context(), f.ws, agent.ID); !errors.Is(err, failed) {
		t.Fatalf("archive with failed hook = %v", err)
	}
	got, err := s.Get(t.Context(), f.ws, agent.ID)
	if err != nil || got.ArchivedAt != nil {
		t.Fatalf("failed hook left committed changes: %+v, %v", got, err)
	}
	s.OnAgentArchived = nil
	if _, err := s.Archive(t.Context(), f.ws, agent.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Archive(t.Context(), f.ws, agent.ID); !errors.Is(err, service.ErrAgentAlreadyArchived) {
		t.Fatalf("archive again = %v", err)
	}
	other, err := s.Create(t.Context(), f.ws, f.owner, service.AgentInput{Name: new("reviewer")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Restore(t.Context(), f.ws, agent.ID); !errors.Is(err, service.ErrAgentNameConflict) {
		t.Fatalf("restore with reused name = %v", err)
	}
	if _, err := s.Update(t.Context(), f.ws, other.ID, service.AgentInput{Name: new("Alternate")}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Restore(t.Context(), f.ws, agent.ID); err != nil || got.ArchivedAt != nil {
		t.Fatalf("restore = %+v, %v", got, err)
	}
	if _, err := s.Restore(t.Context(), f.ws, agent.ID); !errors.Is(err, service.ErrAgentNotArchived) {
		t.Fatalf("restore again = %v", err)
	}
}

func TestAgentEnvironmentMergeAndRuntimeWorkspace(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	s := service.NewAgentService(f.pool, q, statusClock)
	other, err := service.NewWorkspaceService(f.pool, q, statusClock).Create(t.Context(), f.owner, service.CreateWorkspaceInput{Name: "Other", Slug: "other"})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := service.NewRuntimeService(f.pool, q, statusClock).Register(t.Context(), other.ID, f.owner, runtimeInput())
	if err != nil {
		t.Fatal(err)
	}
	in := service.AgentInput{Name: new("Agent"), RuntimeID: new(pgconv.UUID(runtime.Runtimes[0].ID))}
	_, err = s.Create(t.Context(), f.ws, f.owner, in)
	requireStatusValidation(t, err, "runtime_id")
	in.RuntimeID = nil
	in.EnvVars = map[string]*string{"C": new("keep"), "A": new("remove"), "B": new("old")}
	agent, err := s.Create(t.Context(), f.ws, f.owner, in)
	if err != nil || !slices.Equal(agent.EnvVarKeys, []string{"A", "B", "C"}) {
		t.Fatalf("create response = %+v, %v", agent, err)
	}
	got, err := s.Update(t.Context(), f.ws, agent.ID, service.AgentInput{EnvVars: map[string]*string{"A": nil, "B": new("new"), "D": new("")}})
	if err != nil || !slices.Equal(got.EnvVarKeys, []string{"B", "C", "D"}) {
		t.Fatalf("patch response = %+v, %v", got, err)
	}
	stored, err := q.GetAgent(t.Context(), db.GetAgentParams{WorkspaceID: f.ws, ID: agent.ID})
	var env map[string]string
	if err != nil || json.Unmarshal(stored.EnvVars, &env) != nil || !maps.Equal(env, map[string]string{
		"B": service.SecretPlaceholderV1,
		"C": service.SecretPlaceholderV1,
		"D": service.SecretPlaceholderV1,
	}) {
		t.Fatalf("stored environment did not merge patch placeholders: %+v, %v", env, err)
	}
	secrets, err := q.ListAgentSecrets(t.Context(), db.ListAgentSecretsParams{WorkspaceID: f.ws, AgentID: agent.ID})
	if err != nil || len(secrets) != 3 || secrets[0].EnvKey != "B" || secrets[1].EnvKey != "C" || secrets[2].EnvKey != "D" {
		t.Fatalf("stored encrypted agent_secrets = %+v, %v", secrets, err)
	}

	tooMany := make(map[string]*string)
	for i := range 62 {
		tooMany[fmt.Sprintf("VAR_%d", i)] = new("x")
	}
	_, err = s.Update(t.Context(), f.ws, agent.ID, service.AgentInput{EnvVars: tooMany})
	requireStatusValidation(t, err, "env_vars")
}
