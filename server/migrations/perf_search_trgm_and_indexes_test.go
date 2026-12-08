package migrations_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
)

func TestPerfSearchTrgmAndIndexesMigration113RoundTrips(t *testing.T) {
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	if _, err := migrations.Up(ctx, pool, migrationsThrough(t, 112)); err != nil {
		t.Fatalf("migrate to 112: %v", err)
	}
	through113 := migrationsThrough(t, 113)
	if applied, err := migrations.Up(ctx, pool, through113); err != nil || !slices.Equal(applied, []string{"113_perf_search_trgm_and_indexes"}) {
		t.Fatalf("Up(113) = %v, %v", applied, err)
	}

	var hasTrgm bool
	if err := pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'pg_trgm')").Scan(&hasTrgm); err != nil || !hasTrgm {
		t.Fatalf("pg_trgm extension installed = %v, %v", hasTrgm, err)
	}

	expectedIndexes := []string{
		"issues_title_trgm_idx",
		"issues_description_trgm_idx",
		"comments_body_trgm_idx",
		"docs_title_trgm_idx",
		"docs_content_trgm_idx",
		"projects_name_trgm_idx",
		"projects_description_trgm_idx",
		"chat_messages_body_trgm_idx",
		"chats_title_trgm_idx",
		"runs_workspace_created_idx",
		"run_usage_workspace_run_idx",
		"issues_property_values_gin_idx",
		"issues_workspace_status_pos_created_idx",
		"issues_workspace_updated_desc_idx",
		"issues_workspace_created_desc_idx",
	}
	checkIndexes := func(want bool) {
		t.Helper()
		for _, idx := range expectedIndexes {
			var exists bool
			if err := pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", "public."+idx).Scan(&exists); err != nil {
				t.Fatalf("check index %s: %v", idx, err)
			}
			if exists != want {
				t.Fatalf("index %s exists = %v, want %v", idx, exists, want)
			}
		}
	}
	checkIndexes(true)

	// Verify PostgreSQL uses the trigram index for ILIKE search on a populated table.
	ws := uuid.New()
	if _, err := pool.Exec(ctx, `
		INSERT INTO issues (workspace_id, number, title, description, status_key, priority, position, creator_type, creator_id, created_at, updated_at)
		SELECT $1, g, 'Routine backlog task number ' || g, 'Generic body content for issue ' || g, 'todo', 'medium', g::double precision, 'member', $2, now() - (g || ' seconds')::interval, now() - (g || ' seconds')::interval
		FROM generate_series(1, 2000) AS g
	`, ws, uuid.New()); err != nil {
		t.Fatalf("seed issues: %v", err)
	}
	if _, err := pool.Exec(ctx, `VACUUM ANALYZE issues`); err != nil {
		t.Fatalf("vacuum analyze issues: %v", err)
	}

	planOf := func(query string, args ...any) string {
		t.Helper()
		rows, err := pool.Query(ctx, "EXPLAIN "+query, args...)
		if err != nil {
			t.Fatalf("explain %s: %v", query, err)
		}
		defer rows.Close()
		var lines []string
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				t.Fatal(err)
			}
			lines = append(lines, line)
		}
		return strings.Join(lines, "\n")
	}

	searchPlan := planOf(`
		SELECT id FROM issues
		WHERE workspace_id = $1
		  AND (
		      (plainto_tsquery('simple', $2::text) <> ''::tsquery AND to_tsvector('simple', coalesce(title, '') || ' ' || coalesce(description, '')) @@ plainto_tsquery('simple', $2::text))
		      OR title ILIKE $3
		      OR description ILIKE $3
		  )
	`, ws, "needle", "%needle%")
	if !strings.Contains(searchPlan, "issues_title_trgm_idx") || !strings.Contains(searchPlan, "issues_description_trgm_idx") {
		t.Fatalf("expected trigram indexes in hybrid search plan, got:\n%s", searchPlan)
	}

	boardPlan := planOf(`
		SELECT id FROM issues
		WHERE workspace_id = $1 AND status_key = 'todo'
		ORDER BY position ASC, created_at DESC, id ASC
		LIMIT 50
	`, ws)
	if !strings.Contains(boardPlan, "issues_workspace_status_pos_created_idx") {
		t.Fatalf("expected issues_workspace_status_pos_created_idx in board plan, got:\n%s", boardPlan)
	}

	updatedPlan := planOf(`
		SELECT id FROM issues
		WHERE workspace_id = $1
		ORDER BY updated_at DESC, id ASC
		LIMIT 50
	`, ws)
	if !strings.Contains(updatedPlan, "issues_workspace_updated_desc_idx") {
		t.Fatalf("expected issues_workspace_updated_desc_idx in updated plan, got:\n%s", updatedPlan)
	}

	if _, err := pool.Exec(ctx, `DELETE FROM issues WHERE workspace_id = $1`, ws); err != nil {
		t.Fatalf("cleanup seeded issues: %v", err)
	}

	if reverted, err := migrations.Down(ctx, pool, through113, 1); err != nil || !slices.Equal(reverted, []string{"113_perf_search_trgm_and_indexes"}) {
		t.Fatalf("Down(113) = %v, %v", reverted, err)
	}
	checkIndexes(false)

	if applied, err := migrations.Up(ctx, pool, through113); err != nil || !slices.Equal(applied, []string{"113_perf_search_trgm_and_indexes"}) {
		t.Fatalf("re-apply Up(113) = %v, %v", applied, err)
	}
	checkIndexes(true)
}
