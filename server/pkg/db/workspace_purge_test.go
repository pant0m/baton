package db_test

import (
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"

	"baton/server/internal/testutil"
	dbpkg "baton/server/pkg/db"
)

func TestWorkspacePurgeStepsCoverEveryWorkspaceTable(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewDB(t)

	rows, err := pool.Query(ctx, `SELECT c.table_name FROM information_schema.columns c
		JOIN information_schema.tables t
		  ON t.table_schema = c.table_schema AND t.table_name = c.table_name
		WHERE c.table_schema = 'public' AND t.table_type = 'BASE TABLE'
		  AND c.column_name = 'workspace_id'
		  AND c.table_name NOT IN ('attachments', 'attachment_file_deletions')
		ORDER BY c.table_name`)
	if err != nil {
		t.Fatal(err)
	}
	schemaTables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}

	covered := make([]string, 0, len(dbpkg.WorkspacePurgeSteps))
	seen := map[string]bool{}
	for _, step := range dbpkg.WorkspacePurgeSteps {
		if seen[step.Table] {
			t.Errorf("duplicate table %q in WorkspacePurgeSteps", step.Table)
		}
		seen[step.Table] = true
		covered = append(covered, step.Table)
	}
	slices.Sort(covered)
	if !slices.Equal(covered, schemaTables) {
		var missing, extra []string
		for _, tbl := range schemaTables {
			if !seen[tbl] {
				missing = append(missing, tbl)
			}
		}
		schemaSet := map[string]bool{}
		for _, tbl := range schemaTables {
			schemaSet[tbl] = true
		}
		for _, tbl := range covered {
			if !schemaSet[tbl] {
				extra = append(extra, tbl)
			}
		}
		t.Fatalf("WorkspacePurgeSteps mismatch: missing=%v extra=%v", missing, extra)
	}
}
