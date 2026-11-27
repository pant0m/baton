package migrations_test

import (
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5/pgxpool"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
	schema "baton/server/migrations"
)

func sqlFile(sql string) *fstest.MapFile {
	return &fstest.MapFile{Data: []byte(sql)}
}

func tableExists(t *testing.T, pool *pgxpool.Pool, table string) bool {
	t.Helper()
	var exists bool
	err := pool.QueryRow(t.Context(), "select to_regclass($1) is not null", "public."+table).Scan(&exists)
	if err != nil {
		t.Fatalf("look up table %s: %v", table, err)
	}
	return exists
}

func recordedVersions(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	rows, err := pool.Query(t.Context(), "select version from schema_migrations order by version")
	if err != nil {
		t.Fatalf("query schema_migrations: %v", err)
	}
	defer rows.Close()
	versions := []string{}
	for rows.Next() {
		var version string
		if err := rows.Scan(&version); err != nil {
			t.Fatalf("scan schema_migrations: %v", err)
		}
		versions = append(versions, version)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read schema_migrations: %v", err)
	}
	return versions
}

func TestUpAppliesInNumericOrderAndSkipsApplied(t *testing.T) {
	pool := testutil.NewEmptyDB(t)
	fsys := fstest.MapFS{
		"002_b.up.sql": sqlFile("create table b(id int);"),
		"001_a.up.sql": sqlFile("create table a(id int);"),
	}

	applied, err := migrations.Up(t.Context(), pool, fsys)
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if want := []string{"001_a", "002_b"}; !slices.Equal(applied, want) {
		t.Fatalf("first Up applied %v, want %v", applied, want)
	}

	applied, err = migrations.Up(t.Context(), pool, fsys)
	if err != nil {
		t.Fatalf("second Up: %v", err)
	}
	if len(applied) != 0 {
		t.Fatalf("second Up applied %v, want nothing", applied)
	}

	for _, table := range []string{"a", "b"} {
		if !tableExists(t, pool, table) {
			t.Errorf("table %s does not exist", table)
		}
	}
	if got, want := recordedVersions(t, pool), []string{"001_a", "002_b"}; !slices.Equal(got, want) {
		t.Errorf("schema_migrations has %v, want %v", got, want)
	}
}

func TestUpRollsBackFailingFile(t *testing.T) {
	pool := testutil.NewEmptyDB(t)
	fsys := fstest.MapFS{
		"001_a.up.sql":   sqlFile("create table a(id int);"),
		"002_bad.up.sql": sqlFile("create table c(id int); select nope();"),
	}

	_, err := migrations.Up(t.Context(), pool, fsys)
	if err == nil {
		t.Fatal("Up succeeded, want an error")
	}
	if !strings.Contains(err.Error(), "002_bad") {
		t.Errorf("error %q does not name 002_bad", err)
	}

	if got, want := recordedVersions(t, pool), []string{"001_a"}; !slices.Equal(got, want) {
		t.Errorf("schema_migrations has %v, want %v", got, want)
	}
	if !tableExists(t, pool, "a") {
		t.Error("table a does not exist")
	}
	if tableExists(t, pool, "c") {
		t.Error("table c exists, want the failing file rolled back")
	}
}

// A multi-statement file is atomic on its own under the simple protocol, so
// this drives the failure through the bookkeeping row instead: only a
// transaction shared by the file and its row undoes the file here.
func TestUpRollsBackFileWhenRecordingFails(t *testing.T) {
	pool := testutil.NewEmptyDB(t)
	fsys := fstest.MapFS{
		"001_a.up.sql": sqlFile("create table a(id int); insert into schema_migrations (version) values ('001_a');"),
	}

	_, err := migrations.Up(t.Context(), pool, fsys)
	if err == nil {
		t.Fatal("Up succeeded, want an error")
	}
	if !strings.Contains(err.Error(), "001_a") {
		t.Errorf("error %q does not name 001_a", err)
	}

	if tableExists(t, pool, "a") {
		t.Error("table a exists, want the file rolled back with its row")
	}
	if got := recordedVersions(t, pool); len(got) != 0 {
		t.Errorf("schema_migrations has %v, want nothing", got)
	}
}

func TestUpRejectsDuplicateNumber(t *testing.T) {
	pool := testutil.NewEmptyDB(t)
	fsys := fstest.MapFS{
		"001_a.up.sql": sqlFile("create table a(id int);"),
		"001_b.up.sql": sqlFile("create table b(id int);"),
	}

	applied, err := migrations.Up(t.Context(), pool, fsys)
	if err == nil {
		t.Fatal("Up succeeded, want an error")
	}
	if !strings.Contains(err.Error(), "001") {
		t.Errorf("error %q does not mention 001", err)
	}
	if len(applied) != 0 {
		t.Errorf("Up applied %v, want nothing", applied)
	}
	for _, table := range []string{"a", "b"} {
		if tableExists(t, pool, table) {
			t.Errorf("table %s exists, want nothing applied", table)
		}
	}
}

func TestUpRejectsMalformedFileName(t *testing.T) {
	pool := testutil.NewEmptyDB(t)
	fsys := fstest.MapFS{
		"1_a.up.sql": sqlFile("create table a(id int);"),
	}

	_, err := migrations.Up(t.Context(), pool, fsys)
	if err == nil {
		t.Fatal("Up succeeded, want an error")
	}
	if !strings.Contains(err.Error(), "1_a.up.sql") {
		t.Errorf("error %q does not name 1_a.up.sql", err)
	}
	if tableExists(t, pool, "a") {
		t.Error("table a exists, want nothing applied")
	}
}

func TestDownRevertsLatestFirst(t *testing.T) {
	pool := testutil.NewEmptyDB(t)
	fsys := fstest.MapFS{
		"001_a.up.sql":   sqlFile("create table a(id int);"),
		"001_a.down.sql": sqlFile("drop table a;"),
		"002_b.up.sql":   sqlFile("create table b(id int);"),
		"002_b.down.sql": sqlFile("drop table b;"),
	}
	if _, err := migrations.Up(t.Context(), pool, fsys); err != nil {
		t.Fatalf("Up: %v", err)
	}

	reverted, err := migrations.Down(t.Context(), pool, fsys, 1)
	if err != nil {
		t.Fatalf("Down: %v", err)
	}
	if want := []string{"002_b"}; !slices.Equal(reverted, want) {
		t.Fatalf("Down reverted %v, want %v", reverted, want)
	}

	if tableExists(t, pool, "b") {
		t.Error("table b exists, want it dropped")
	}
	if !tableExists(t, pool, "a") {
		t.Error("table a does not exist")
	}
	if got, want := recordedVersions(t, pool), []string{"001_a"}; !slices.Equal(got, want) {
		t.Errorf("schema_migrations has %v, want %v", got, want)
	}
}

func TestRuntimesAndAgentsMigrateUpDownUp(t *testing.T) {
	pool := testutil.NewEmptyDB(t)
	fsys := fstest.MapFS{}
	for _, version := range []string{"017_runtimes", "018_agents"} {
		for _, direction := range []string{"up", "down"} {
			name := version + "." + direction + ".sql"
			body, err := fs.ReadFile(schema.FS, name)
			if err != nil {
				t.Fatal(err)
			}
			fsys[name] = &fstest.MapFile{Data: body}
		}
	}
	for _, up := range []bool{true, false, true} {
		if up {
			applied, err := migrations.Up(t.Context(), pool, fsys)
			if err != nil || !slices.Equal(applied, []string{"017_runtimes", "018_agents"}) {
				t.Fatalf("Up = %v, %v", applied, err)
			}
		} else {
			reverted, err := migrations.Down(t.Context(), pool, fsys, 2)
			if err != nil || !slices.Equal(reverted, []string{"018_agents", "017_runtimes"}) {
				t.Fatalf("Down = %v, %v", reverted, err)
			}
		}
		for _, table := range []string{"runtimes", "agents"} {
			if tableExists(t, pool, table) != up {
				t.Fatalf("presence of %s after migration, want %t", table, up)
			}
		}
	}
}

func TestSkillsMigrateUpDownUp(t *testing.T) {
	pool := testutil.NewEmptyDB(t)
	fsys := fstest.MapFS{}
	for _, suffix := range []string{".up.sql", ".down.sql"} {
		name := "019_skills" + suffix
		body, err := fs.ReadFile(schema.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		fsys[name] = &fstest.MapFile{Data: body}
	}
	for _, up := range []bool{true, false, true} {
		var versions []string
		var err error
		if up {
			versions, err = migrations.Up(t.Context(), pool, fsys)
		} else {
			versions, err = migrations.Down(t.Context(), pool, fsys, 1)
		}
		if err != nil || !slices.Equal(versions, []string{"019_skills"}) {
			t.Fatalf("migration up=%t applied %v: %v", up, versions, err)
		}
		for _, table := range []string{"skills", "skill_files", "agent_skills"} {
			if tableExists(t, pool, table) != up {
				t.Fatalf("presence of %s after migration, want %t", table, up)
			}
		}
	}
}

func TestMCPServersMigrateUpDownUp(t *testing.T) {
	pool := testutil.NewEmptyDB(t)
	fsys := fstest.MapFS{}
	for _, suffix := range []string{".up.sql", ".down.sql"} {
		name := "020_mcp_servers" + suffix
		body, err := fs.ReadFile(schema.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		fsys[name] = &fstest.MapFile{Data: body}
	}
	for _, up := range []bool{true, false, true} {
		var versions []string
		var err error
		if up {
			versions, err = migrations.Up(t.Context(), pool, fsys)
		} else {
			versions, err = migrations.Down(t.Context(), pool, fsys, 1)
		}
		if err != nil || !slices.Equal(versions, []string{"020_mcp_servers"}) {
			t.Fatalf("migration up=%t applied %v: %v", up, versions, err)
		}
		for _, table := range []string{"mcp_servers", "agent_mcp_servers", "agent_private_mcp_servers"} {
			if tableExists(t, pool, table) != up {
				t.Fatalf("presence of %s after migration, want %t", table, up)
			}
		}
	}
}

func TestRunsMigrateUpDownUp(t *testing.T) {
	pool := testutil.NewDB(t)
	tables := []string{"runs", "run_events", "run_usage", "run_tokens", "agent_issue_sessions"}
	check := func(want bool) {
		t.Helper()
		for _, table := range tables {
			if tableExists(t, pool, table) != want {
				t.Fatalf("presence of %s after migration, want %t", table, want)
			}
		}
	}
	check(true)
	versions, err := migrations.Down(t.Context(), pool, schema.FS, 1)
	if err != nil || !slices.Equal(versions, []string{"021_runs"}) {
		t.Fatalf("Down = %v, %v", versions, err)
	}
	check(false)
	versions, err = migrations.Up(t.Context(), pool, schema.FS)
	if err != nil || !slices.Equal(versions, []string{"021_runs"}) {
		t.Fatalf("Up = %v, %v", versions, err)
	}
	check(true)
}
