package migrations_test

import (
	"io/fs"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
	schema "baton/server/migrations"
)

func TestSkillAndAgentPromptRevisionsMigrationRoundTrip(t *testing.T) {
	t.Parallel()
	files, err := fs.Glob(schema.FS, "*_skill_and_agent_prompt_revisions.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("find revisions migration: %v, %v", files, err)
	}
	version, err := strconv.Atoi(migrationName.FindStringSubmatch(files[0])[1])
	if err != nil {
		t.Fatal(err)
	}

	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	through := migrationsThrough(t, version)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}
	ws, skill, agent, author := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	hash := strings.Repeat("0", 64)
	insertSkill := `INSERT INTO skill_revisions (workspace_id, skill_id, revision, source_kind, name, content, files, content_sha256, created_by_type, created_by_id)
		VALUES ($1, $2, $3, $4, 'review', '# Review', $5, $6, $7, $8)`
	if _, err := pool.Exec(ctx, insertSkill, ws, skill, 1, "baseline", `[{"rel_path":"a.md","content":"a"}]`, hash, "member", author); err != nil {
		t.Fatalf("insert skill revision: %v", err)
	}
	var storedFiles, description string
	if err := pool.QueryRow(ctx, `SELECT files::text, description FROM skill_revisions WHERE skill_id = $1`, skill).Scan(&storedFiles, &description); err != nil ||
		storedFiles != `[{"content": "a", "rel_path": "a.md"}]` || description != "" {
		t.Fatalf("stored skill revision = %q, %q, %v", storedFiles, description, err)
	}
	for _, bad := range []struct {
		revision         int
		source, files    string
		hash, authorType string
	}{
		{1, "update", `[]`, hash, "member"},
		{0, "update", `[]`, hash, "member"},
		{2, "edited", `[]`, hash, "member"},
		{2, "update", `{}`, hash, "member"},
		{2, "update", `[]`, "ABC", "member"},
		{2, "update", `[]`, hash, "squad"},
	} {
		if _, err := pool.Exec(ctx, insertSkill, ws, skill, bad.revision, bad.source, bad.files, bad.hash, bad.authorType, author); err == nil {
			t.Errorf("migration accepted skill revision %+v", bad)
		}
	}

	insertPrompt := `INSERT INTO agent_prompt_revisions (workspace_id, agent_id, revision, source_kind, conversation_starters, content_sha256, created_by_type, created_by_id)
		VALUES ($1, $2, $3, $4, $5, $6, 'agent', $7)`
	if _, err := pool.Exec(ctx, insertPrompt, ws, agent, 1, "create", `[]`, hash, author); err != nil {
		t.Fatalf("insert agent prompt revision: %v", err)
	}
	for _, bad := range []struct {
		revision int
		source   string
	}{{1, "update"}, {2, "import"}, {2, "refresh"}} {
		if _, err := pool.Exec(ctx, insertPrompt, ws, agent, bad.revision, bad.source, `[]`, hash, author); err == nil {
			t.Errorf("migration accepted agent prompt revision %+v", bad)
		}
	}

	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatal(err)
	}
	var tables int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables
		WHERE table_name IN ('skill_revisions', 'agent_prompt_revisions')`).Scan(&tables); err != nil || tables != 0 {
		t.Fatalf("revision tables after down = %d, err = %v", tables, err)
	}
}
