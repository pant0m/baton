package migrations_test

import (
	"io/fs"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
	schema "baton/server/migrations"
)

// grandfatheredForeignKeys lists merged migrations that predate the no
// foreign key rule. Migrations are never edited after merge, so each entry
// must be undone by a later migration instead (028 by 036).
var grandfatheredForeignKeys = []string{"028_usage_budgets.up.sql"}

var (
	migrationName   = regexp.MustCompile(`^([0-9]{3})_([a-z0-9_]+)\.(up|down)\.sql$`)
	sqlLineComment  = regexp.MustCompile(`--[^\n]*`)
	sqlBlockComment = regexp.MustCompile(`(?s)/\*.*?\*/`)
	forbiddenSchema = map[string]*regexp.Regexp{
		"REFERENCES":        regexp.MustCompile(`(?i)\breferences\b`),
		"FOREIGN KEY":       regexp.MustCompile(`(?i)\bforeign\s+key\b`),
		"ON DELETE CASCADE": regexp.MustCompile(`(?i)\bon\s+delete\s+cascade\b`),
		"ON UPDATE CASCADE": regexp.MustCompile(`(?i)\bon\s+update\s+cascade\b`),
	}
)

const foreignKeyCatalogSQL = `SELECT conrelid::regclass::text || '.' || conname FROM pg_constraint
WHERE contype = 'f' AND connamespace = 'public'::regnamespace ORDER BY 1`

func TestMigratedSchemaHasNoForeignKeys(t *testing.T) {
	ctx := t.Context()
	pool := testutil.NewDB(t)
	foreignKeys := func() []string {
		t.Helper()
		rows, err := pool.Query(ctx, foreignKeyCatalogSQL)
		if err != nil {
			t.Fatalf("list foreign keys: %v", err)
		}
		names, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatalf("list foreign keys: %v", err)
		}
		return names
	}
	if got := foreignKeys(); len(got) != 0 {
		t.Fatalf("foreign keys after all migrations = %v, want none (AGENTS.md: no foreign keys, no cascades)", got)
	}

	// 036 must revert cleanly so `make migrate-down` stays symmetric.
	if reverted, err := migrations.Down(ctx, pool, schema.FS, 1); err != nil || !slices.Equal(reverted, []string{"036_drop_usage_budget_fk"}) {
		t.Fatalf("Down(1) = %v, %v", reverted, err)
	}
	if got := foreignKeys(); !slices.Equal(got, []string{"workspace_usage_budgets.workspace_usage_budgets_workspace_id_fkey"}) {
		t.Fatalf("foreign keys after reverting 036 = %v", got)
	}
	if applied, err := migrations.Up(ctx, pool, schema.FS); err != nil || !slices.Equal(applied, []string{"036_drop_usage_budget_fk"}) {
		t.Fatalf("re-apply 036 = %v, %v", applied, err)
	}
	if got := foreignKeys(); len(got) != 0 {
		t.Fatalf("foreign keys after re-applying 036 = %v, want none", got)
	}
}

func TestMigrationFilesDeclareNoForeignKeys(t *testing.T) {
	entries, err := fs.ReadDir(schema.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".up.sql") || slices.Contains(grandfatheredForeignKeys, name) {
			continue
		}
		body, err := fs.ReadFile(schema.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		sql := sqlLineComment.ReplaceAllString(sqlBlockComment.ReplaceAllString(string(body), ""), "")
		for label, pattern := range forbiddenSchema {
			if pattern.MatchString(sql) {
				t.Errorf("%s contains %s; relations are checked in application code (AGENTS.md: no foreign keys, no cascades)", name, label)
			}
		}
	}
}

func TestMigrationFilesAreSequentialPairs(t *testing.T) {
	entries, err := fs.ReadDir(schema.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	type pair struct{ base, up, down string }
	byNumber := map[int]*pair{}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".sql") {
			continue
		}
		match := migrationName.FindStringSubmatch(name)
		if match == nil {
			t.Errorf("%s does not look like NNN_name.up.sql or NNN_name.down.sql", name)
			continue
		}
		number, _ := strconv.Atoi(match[1])
		p := byNumber[number]
		if p == nil {
			p = &pair{base: match[1] + "_" + match[2]}
			byNumber[number] = p
		}
		if base := match[1] + "_" + match[2]; base != p.base {
			t.Errorf("migration %03d has two names: %s and %s", number, p.base, base)
		}
		if match[3] == "up" {
			p.up = name
		} else {
			p.down = name
		}
	}
	if len(byNumber) == 0 {
		t.Fatal("no migration files embedded")
	}
	for number := 1; number <= len(byNumber); number++ {
		p := byNumber[number]
		if p == nil {
			t.Errorf("migration %03d is missing; numbers must run 001..%03d without gaps", number, len(byNumber))
			continue
		}
		if p.up == "" || p.down == "" {
			t.Errorf("migration %s needs both .up.sql and .down.sql, have up=%q down=%q", p.base, p.up, p.down)
		}
	}
}
