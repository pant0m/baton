package migrations_test

import (
	"errors"
	"io/fs"
	"strconv"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
	schema "baton/server/migrations"
)

func TestAutopilotRunOnlyMigrationRoundTrip(t *testing.T) {
	t.Parallel()
	files, err := fs.Glob(schema.FS, "*_autopilot_run_only.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("find autopilot run-only migration: %v, %v", files, err)
	}
	version, err := strconv.Atoi(migrationName.FindStringSubmatch(files[0])[1])
	if err != nil {
		t.Fatal(err)
	}

	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	if _, err := migrations.Up(ctx, pool, migrationsThrough(t, version-1)); err != nil {
		t.Fatal(err)
	}

	ws, creator, agent, apID, chatID, runID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO autopilots (id, workspace_id, name, trigger_kind, cron_expression, created_by)
VALUES ($1, $2, 'Legacy Autopilot', 'schedule', '0 9 * * *', $3)`, apID, ws, creator); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO chats (id, workspace_id, owner_user_id, agent_id, title, created_at, updated_at)
VALUES ($1, $2, $3, $4, 'Legacy Autopilot', now(), now())`, chatID, ws, creator, agent); err != nil {
		t.Fatal(err)
	}

	through := migrationsThrough(t, version)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}

	// Existing autopilots default to create_issue with NULL run_chat_id.
	var mode string
	var runChatID *uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT execution_mode, run_chat_id FROM autopilots WHERE workspace_id = $1 AND id = $2`, ws, apID).Scan(&mode, &runChatID); err != nil {
		t.Fatal(err)
	}
	if mode != "create_issue" || runChatID != nil {
		t.Fatalf("existing autopilot execution_mode=%q run_chat_id=%v, want create_issue, nil", mode, runChatID)
	}

	// Invalid execution_mode rejected by check constraint.
	if _, err := pool.Exec(ctx, `UPDATE autopilots SET execution_mode = 'invalid' WHERE id = $1`, apID); err == nil {
		t.Fatal("expected invalid execution_mode to fail check constraint")
	} else {
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23514" || pgErr.ConstraintName != "autopilots_execution_mode_check" {
			t.Fatalf("unexpected error for invalid execution_mode: %v", err)
		}
	}

	// Valid run_only update with run_chat_id succeeds.
	if _, err := pool.Exec(ctx, `UPDATE autopilots SET execution_mode = 'run_only', run_chat_id = $2 WHERE id = $1`, apID, chatID); err != nil {
		t.Fatalf("update to run_only: %v", err)
	}

	// autopilot_runs enforces mutually exclusive issue vs chat/run targets and paired chat_id/run_id.
	for name, sql := range map[string]string{
		"chat without run":    `INSERT INTO autopilot_runs (workspace_id, autopilot_id, source, trigger_source, status, chat_id) VALUES ($1, $2, 'manual', 'manual', 'completed', $3)`,
		"run without chat":    `INSERT INTO autopilot_runs (workspace_id, autopilot_id, source, trigger_source, status, run_id) VALUES ($1, $2, 'manual', 'manual', 'completed', $3)`,
		"issue with chat/run": `INSERT INTO autopilot_runs (workspace_id, autopilot_id, source, trigger_source, status, issue_id, chat_id, run_id) VALUES ($1, $2, 'manual', 'manual', 'completed', gen_random_uuid(), $3, $4)`,
	} {
		var execErr error
		switch name {
		case "chat without run":
			_, execErr = pool.Exec(ctx, sql, ws, apID, chatID)
		case "run without chat":
			_, execErr = pool.Exec(ctx, sql, ws, apID, runID)
		default:
			_, execErr = pool.Exec(ctx, sql, ws, apID, chatID, runID)
		}
		var pgErr *pgconn.PgError
		if !errors.As(execErr, &pgErr) || pgErr.Code != "23514" || pgErr.ConstraintName != "autopilot_runs_target_check" {
			t.Errorf("%s: expected autopilot_runs_target_check, got %v", name, execErr)
		}
	}

	// Valid run_only autopilot_runs row succeeds.
	if _, err := pool.Exec(ctx, `INSERT INTO autopilot_runs (workspace_id, autopilot_id, source, trigger_source, status, chat_id, run_id)
VALUES ($1, $2, 'manual', 'manual', 'completed', $3, $4)`, ws, apID, chatID, runID); err != nil {
		t.Fatalf("insert run_only autopilot_run: %v", err)
	}

	// chat_messages allows author_type = 'autopilot' and rejects invalid values.
	if _, err := pool.Exec(ctx, `INSERT INTO chat_messages (workspace_id, chat_id, turn_seq, role, author_type, author_id, body, status, created_at, updated_at)
VALUES ($1, $2, 1, 'user', 'autopilot', $3, 'Run nightly audit', 'committed', now(), now())`, ws, chatID, apID); err != nil {
		t.Fatalf("insert autopilot chat_message: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO chat_messages (workspace_id, chat_id, turn_seq, role, author_type, author_id, body, status, created_at, updated_at)
VALUES ($1, $2, 2, 'user', 'invalid', $3, 'Bad', 'committed', now(), now())`, ws, chatID, apID); err == nil {
		t.Fatal("expected invalid chat_messages.author_type to fail")
	}

	// runs allows trigger_kind = 'autopilot'.
	if _, err := pool.Exec(ctx, `INSERT INTO runs (id, workspace_id, chat_id, chat_turn_seq, agent_id, trigger_kind, triggered_by_type, triggered_by_id, status, created_at, updated_at)
VALUES ($1, $2, $3, 1, $4, 'autopilot', 'member', $5, 'queued', now(), now())`, runID, ws, chatID, agent, creator); err != nil {
		t.Fatalf("insert autopilot chat run: %v", err)
	}

	// Revert migration cleanly even with autopilot chat messages and runs present.
	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatalf("down migration: %v", err)
	}
	var cols int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns
WHERE (table_name = 'autopilots' AND column_name IN ('execution_mode', 'run_chat_id'))
   OR (table_name = 'autopilot_runs' AND column_name IN ('chat_id', 'run_id'))`).Scan(&cols); err != nil || cols != 0 {
		t.Fatalf("columns remaining after down = %d, err = %v", cols, err)
	}

	// Re-apply cleanly.
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatalf("re-up migration: %v", err)
	}
}
