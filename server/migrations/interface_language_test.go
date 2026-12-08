package migrations_test

import (
	"io/fs"
	"strconv"
	"testing"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
	schema "baton/server/migrations"
)

func TestUserInterfaceLanguageMigration(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	files, err := fs.Glob(schema.FS, "???_user_interface_language.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("locate user interface language migration: %v (%v)", files, err)
	}
	version, err := strconv.Atoi(files[0][:3])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Up(ctx, pool, migrationsThrough(t, version-1)); err != nil {
		t.Fatal(err)
	}
	const email = "existing@example.test"
	if _, err := pool.Exec(ctx, "INSERT INTO users (email, name) VALUES ($1, 'Existing member')", email); err != nil {
		t.Fatal(err)
	}
	through := migrationsThrough(t, version)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}
	var preference string
	if err := pool.QueryRow(ctx, "SELECT interface_language FROM users WHERE email = $1", email).Scan(&preference); err != nil || preference != "" {
		t.Fatalf("existing interface language = %q, err = %v", preference, err)
	}
	if _, err := pool.Exec(ctx, "UPDATE users SET interface_language = 'fr' WHERE email = $1", email); err == nil {
		t.Fatal("migration accepted an unsupported language")
	}
	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatal(err)
	}
}
