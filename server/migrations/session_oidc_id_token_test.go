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

func TestSessionOIDCIDTokenMigration(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	files, err := fs.Glob(schema.FS, "???_session_oidc_id_token.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("locate session ID token migration: %v (%v)", files, err)
	}
	version, err := strconv.Atoi(files[0][:3])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Up(ctx, pool, migrationsThrough(t, version-1)); err != nil {
		t.Fatal(err)
	}
	var userID string
	if err := pool.QueryRow(ctx, "INSERT INTO users (email, name) VALUES ('session-token@example.test', 'Member') RETURNING id").Scan(&userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO user_sessions (user_id, auth_method, user_agent, ip_address, created_at, last_seen_at, expires_at)
		VALUES ($1, 'email', '', '', now(), now(), now() + interval '1 day')`, userID); err != nil {
		t.Fatal(err)
	}
	through := migrationsThrough(t, version)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}
	var token sql.NullString
	if err := pool.QueryRow(ctx, "SELECT oidc_id_token FROM user_sessions WHERE user_id = $1", userID).Scan(&token); err != nil || token.Valid {
		t.Fatalf("existing session ID token = %+v, err = %v; want NULL", token, err)
	}
	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "SELECT oidc_id_token FROM user_sessions"); err == nil {
		t.Fatal("down migration kept the ID token column")
	}
}
