package migrations_test

import (
	"fmt"
	"io/fs"
	"testing"
	"testing/fstest"

	schema "baton/server/migrations"
)

// migrationNumberProblems reports numbers used by more than one migration name and gaps in the sequence.
// Branches that each add "max + 1" merge without a textual conflict, so this is the check that catches it.
func migrationNumberProblems(fsys fs.FS) ([]string, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, err
	}
	names := map[string]map[string]bool{}
	for _, entry := range entries {
		parts := migrationName.FindStringSubmatch(entry.Name())
		if parts == nil {
			continue
		}
		if names[parts[1]] == nil {
			names[parts[1]] = map[string]bool{}
		}
		names[parts[1]][parts[2]] = true
	}
	var problems []string
	for number := 1; number <= len(names); number++ {
		key := fmt.Sprintf("%03d", number)
		switch got := names[key]; {
		case got == nil:
			problems = append(problems, "missing "+key)
		case len(got) > 1:
			problems = append(problems, "duplicate "+key)
		}
	}
	return problems, nil
}

func TestMigrationNumbersAreUniqueAndContiguous(t *testing.T) {
	t.Parallel()
	problems, err := migrationNumberProblems(schema.FS)
	if err != nil {
		t.Fatal(err)
	}
	if len(problems) != 0 {
		t.Fatalf("migration numbers: %v; renumber the newest migration to the current maximum plus one", problems)
	}
}

func TestMigrationNumberCheckFindsCollisions(t *testing.T) {
	t.Parallel()
	fsys := fstest.MapFS{
		"001_init.up.sql": {}, "001_init.down.sql": {},
		"002_alpha.up.sql": {}, "002_alpha.down.sql": {},
		"002_beta.up.sql": {}, "002_beta.down.sql": {},
		"004_skipped.up.sql": {}, "004_skipped.down.sql": {},
	}
	problems, err := migrationNumberProblems(fsys)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"duplicate 002", "missing 003"}
	if len(problems) != len(want) || problems[0] != want[0] || problems[1] != want[1] {
		t.Fatalf("problems = %v, want %v", problems, want)
	}
}
