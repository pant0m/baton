package migrations_test

import (
	"database/sql"
	"io/fs"
	"strconv"
	"testing"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
	schema "baton/server/migrations"
)

func TestUserTimezoneMigration(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	files, err := fs.Glob(schema.FS, "???_user_timezone.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("locate user timezone migration: %v (%v)", files, err)
	}
	version, err := strconv.Atoi(files[0][:3])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Up(ctx, pool, migrationsThrough(t, version-1)); err != nil {
		t.Fatal(err)
	}
	const email = "existing-tz@example.test"
	if _, err := pool.Exec(ctx, "INSERT INTO users (email, name) VALUES ($1, 'Existing member')", email); err != nil {
		t.Fatal(err)
	}
	through := migrationsThrough(t, version)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}
	var tz sql.NullString
	if err := pool.QueryRow(ctx, "SELECT timezone FROM users WHERE email = $1", email).Scan(&tz); err != nil || tz.Valid {
		t.Fatalf("existing timezone = %+v, err = %v; want NULL", tz, err)
	}
	if _, err := pool.Exec(ctx, "UPDATE users SET timezone = 'Asia/Shanghai' WHERE email = $1", email); err != nil {
		t.Fatalf("set valid timezone: %v", err)
	}
	for _, invalid := range []string{"", "   ", "Local"} {
		if _, err := pool.Exec(ctx, "UPDATE users SET timezone = $1 WHERE email = $2", invalid, email); err == nil {
			t.Fatalf("migration accepted invalid timezone %q", invalid)
		}
	}
	if _, err := pool.Exec(ctx, "UPDATE users SET timezone = NULL WHERE email = $1", email); err != nil {
		t.Fatalf("clear timezone to NULL: %v", err)
	}
	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatal(err)
	}
}
