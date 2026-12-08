package migrations_test

import (
	"io/fs"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
	schema "baton/server/migrations"
)

func TestRunPrivacyAndTranscriptPurgeMigration(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	files, err := fs.Glob(schema.FS, "???_run_privacy_and_transcript_purge.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("locate run privacy migration: %v (%v)", files, err)
	}
	version, err := strconv.Atoi(files[0][:3])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Up(ctx, pool, migrationsThrough(t, version-1)); err != nil {
		t.Fatal(err)
	}
	ws, owner, agent := uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO agents (id, workspace_id, created_by, name, created_at, updated_at)
		VALUES ($1, $2, $3, 'Existing agent', now(), now())`, agent, ws, owner); err != nil {
		t.Fatal(err)
	}
	run := testutil.InsertRun(t, pool, testutil.SeedRun{WorkspaceID: ws, AgentID: agent, CreatedAt: time.Now()})

	through := migrationsThrough(t, version)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}
	var visibility string
	if err := pool.QueryRow(ctx, "SELECT tool_details_visibility FROM agents WHERE workspace_id = $1 AND id = $2", ws, agent).Scan(&visibility); err != nil || visibility != "everyone" {
		t.Fatalf("existing agent tool_details_visibility = %q: %v", visibility, err)
	}
	if _, err := pool.Exec(ctx, "UPDATE agents SET tool_details_visibility = 'restricted' WHERE workspace_id = $1 AND id = $2", ws, agent); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE agents SET tool_details_visibility = 'owner' WHERE workspace_id = $1 AND id = $2", ws, agent); err == nil {
		t.Fatal("agents accepted an unknown tool_details_visibility")
	}

	var purged bool
	if err := pool.QueryRow(ctx, "SELECT transcript_purged_at IS NOT NULL OR transcript_purged_by IS NOT NULL FROM runs WHERE workspace_id = $1 AND id = $2", ws, run).Scan(&purged); err != nil || purged {
		t.Fatalf("existing run purge marker = %v: %v", purged, err)
	}
	for _, half := range []string{"transcript_purged_at = now()", "transcript_purged_by = gen_random_uuid()"} {
		if _, err := pool.Exec(ctx, "UPDATE runs SET "+half+" WHERE workspace_id = $1 AND id = $2", ws, run); err == nil {
			t.Fatalf("runs accepted half a purge marker: %s", half)
		}
	}
	if _, err := pool.Exec(ctx, "UPDATE runs SET transcript_purged_at = now(), transcript_purged_by = $3 WHERE workspace_id = $1 AND id = $2", ws, run, owner); err != nil {
		t.Fatal(err)
	}

	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatal(err)
	}
	var status string
	if err := pool.QueryRow(ctx, "SELECT status FROM runs WHERE workspace_id = $1 AND id = $2", ws, run).Scan(&status); err != nil || status != "completed" {
		t.Fatalf("run after downgrade = %q: %v", status, err)
	}
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatalf("re-apply run privacy migration: %v", err)
	}
}
