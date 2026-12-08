package migrations_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
)

func TestWorkspaceDeletedAtMigrationRoundTrip(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	through := migrationsThrough(t, 79)
	if _, err := migrations.Up(ctx, pool, migrationsThrough(t, 78)); err != nil {
		t.Fatal(err)
	}

	insert := func(id uuid.UUID, slug string) error {
		_, err := pool.Exec(ctx, "INSERT INTO workspaces (id, name, slug, issue_prefix) VALUES ($1, 'Acme', $2, 'ACM')", id, slug)
		return err
	}
	assertConflict := func() {
		t.Helper()
		var conflict *pgconn.PgError
		if err := insert(uuid.New(), "acme"); !errors.As(err, &conflict) || conflict.ConstraintName != "workspaces_slug_key" {
			t.Fatalf("duplicate active slug: %v", err)
		}
	}

	first, second := uuid.New(), uuid.New()
	if err := insert(first, "acme"); err != nil {
		t.Fatal(err)
	}
	assertConflict()
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}
	assertConflict()
	if _, err := pool.Exec(ctx, "UPDATE workspaces SET deleted_at = now() WHERE id = $1", first); err != nil {
		t.Fatal(err)
	}
	if err := insert(second, "acme"); err != nil {
		t.Fatalf("reuse soft-deleted slug: %v", err)
	}
	assertConflict()

	if _, err := migrations.Down(ctx, pool, through, 1); err == nil || !strings.Contains(err.Error(), "awaiting purge") {
		t.Fatalf("downgrade while a tombstone exists: %v", err)
	}
	// This schema stops at 079, so clear the tombstone directly: the purge service targets the current schema.
	if _, err := pool.Exec(ctx, "DELETE FROM workspaces WHERE id = $1", first); err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatal(err)
	}
	var activeSlug string
	if err := pool.QueryRow(ctx, "SELECT slug FROM workspaces WHERE id=$1", second).Scan(&activeSlug); err != nil || activeSlug != "acme" {
		t.Fatalf("active workspace slug after downgrade: %q, %v", activeSlug, err)
	}
	assertConflict()
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}
	assertConflict()
}
