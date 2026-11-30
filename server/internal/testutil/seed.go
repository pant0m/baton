package testutil

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// SeedRun describes a run row inserted directly for analytics and runtime tests.
// Exactly one of IssueID or ChatID should be set; a zero IssueID with no ChatID gets a random issue ID.
type SeedRun struct {
	WorkspaceID uuid.UUID
	AgentID     uuid.UUID
	IssueID     uuid.UUID
	ChatID      uuid.UUID
	RuntimeID   uuid.UUID
	Status      string
	CreatedAt   time.Time
	StartedAt   *time.Time
	FinishedAt  *time.Time
}

func InsertRun(t *testing.T, pool *pgxpool.Pool, in SeedRun) uuid.UUID {
	t.Helper()
	if in.Status == "" {
		in.Status = "completed"
	}
	if in.AgentID == uuid.Nil {
		in.AgentID = uuid.New()
	}
	var issueID, chatID, runtimeID *uuid.UUID
	var turn *int64
	switch {
	case in.ChatID != uuid.Nil:
		chatID = &in.ChatID
		seq := int64(1)
		turn = &seq
	case in.IssueID != uuid.Nil:
		issueID = &in.IssueID
	default:
		id := uuid.New()
		issueID = &id
	}
	if in.RuntimeID != uuid.Nil {
		runtimeID = &in.RuntimeID
	}
	triggerKind := "assign"
	if chatID != nil {
		triggerKind = "chat"
	}
	var id uuid.UUID
	err := pool.QueryRow(t.Context(), `
		INSERT INTO runs (workspace_id, issue_id, chat_id, chat_turn_seq, agent_id, runtime_id, trigger_kind,
			triggered_by_type, triggered_by_id, status, started_at, finished_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, 'member', $8, $9, $10, $11, $12, $12)
		RETURNING id`,
		in.WorkspaceID, issueID, chatID, turn, in.AgentID, runtimeID, triggerKind, uuid.New(), in.Status, in.StartedAt, in.FinishedAt, in.CreatedAt,
	).Scan(&id)
	if err != nil {
		t.Fatalf("insert run: %v", err)
	}
	return id
}

type SeedUsage struct {
	Provider, Model                                                     string
	InputTokens, OutputTokens, CacheReadTokens, CacheWriteTokens, Total int64
	CostUSD                                                             *float64
}

func InsertRunUsage(t *testing.T, pool *pgxpool.Pool, wsID, runID uuid.UUID, in SeedUsage) {
	t.Helper()
	_, err := pool.Exec(t.Context(), `
		INSERT INTO run_usage (workspace_id, run_id, provider, model, input_tokens, output_tokens,
			cache_read_tokens, cache_write_tokens, total_tokens, cost_usd, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, now())`,
		wsID, runID, in.Provider, in.Model, in.InputTokens, in.OutputTokens, in.CacheReadTokens, in.CacheWriteTokens, in.Total, in.CostUSD,
	)
	if err != nil {
		t.Fatalf("insert run usage: %v", err)
	}
}

func InsertChat(t *testing.T, pool *pgxpool.Pool, wsID, ownerUserID, agentID uuid.UUID) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := pool.QueryRow(t.Context(), `
		INSERT INTO chats (workspace_id, owner_user_id, agent_id, title, created_at, updated_at)
		VALUES ($1, $2, $3, 'Private chat', now(), now())
		RETURNING id`, wsID, ownerUserID, agentID,
	).Scan(&id)
	if err != nil {
		t.Fatalf("insert chat: %v", err)
	}
	return id
}

func InsertRuntime(t *testing.T, pool *pgxpool.Pool, wsID, ownerUserID uuid.UUID, lastHeartbeat time.Time) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := pool.QueryRow(t.Context(), `
		INSERT INTO runtimes (workspace_id, owner_user_id, machine_id, machine_name, cli_kind, daemon_secret_hash,
			boot_id, last_heartbeat_at, created_at, updated_at)
		VALUES ($1, $2, $3, 'Seeded machine', 'test-cli', 'hash', $4, $5, $5, $5)
		RETURNING id`, wsID, ownerUserID, "machine-"+uuid.NewString(), uuid.New(), lastHeartbeat,
	).Scan(&id)
	if err != nil {
		t.Fatalf("insert runtime: %v", err)
	}
	return id
}

// InsertAgent binds a new agent to runtimeID (uuid.Nil leaves it unbound); archived marks it archived.
func InsertAgent(t *testing.T, pool *pgxpool.Pool, wsID, createdBy, runtimeID uuid.UUID, name string, archived bool) uuid.UUID {
	t.Helper()
	var runtime *uuid.UUID
	if runtimeID != uuid.Nil {
		runtime = &runtimeID
	}
	var archivedAt *time.Time
	if archived {
		at := time.Now().UTC()
		archivedAt = &at
	}
	var id uuid.UUID
	err := pool.QueryRow(t.Context(), `
		INSERT INTO agents (workspace_id, runtime_id, name, created_by, archived_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, now(), now())
		RETURNING id`, wsID, runtime, name, createdBy, archivedAt,
	).Scan(&id)
	if err != nil {
		t.Fatalf("insert agent: %v", err)
	}
	return id
}
