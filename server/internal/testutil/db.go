// Package testutil provides helpers shared by tests that need a real database.
package testutil

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"baton/server/internal/migrations"
	schema "baton/server/migrations"
)

// defaultAdminURL matches the database started by `make db-up`, so that a
// plain `go test` works without any environment set up.
const defaultAdminURL = "postgres://baton:baton@127.0.0.1:5433/postgres?sslmode=disable"

const adminTimeout = 30 * time.Second

// NewDB returns a pool on a freshly created database with every migration
// applied. The database is dropped when the test finishes. Every pool from
// NewDB and NewEmptyDB fails the test when a transaction takes row locks out
// of the order lockRanks defines.
func NewDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := NewEmptyDB(t)
	if _, err := migrations.Up(t.Context(), pool, schema.FS); err != nil {
		t.Fatalf("migrate test database: %v", err)
	}
	return pool
}

// NewEmptyDB returns a pool on a freshly created database without any
// migration applied. The database is dropped when the test finishes.
const minTestPoolConns = 12

func NewEmptyDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	adminURL := os.Getenv("BATON_TEST_DATABASE_URL")
	if adminURL == "" {
		adminURL = defaultAdminURL
	}
	name := "baton_test_" + randomSuffix(t)
	quotedName := pgx.Identifier{name}.Sanitize()

	execAdmin(t, adminURL, "CREATE DATABASE "+quotedName)
	t.Cleanup(func() {
		execAdmin(t, adminURL, "DROP DATABASE IF EXISTS "+quotedName+" WITH (FORCE)")
	})

	cfg, err := pgxpool.ParseConfig(adminURL)
	if err != nil {
		t.Fatalf("parse BATON_TEST_DATABASE_URL: %v", err)
	}
	cfg.ConnConfig.Database = name
	// The default pool size follows the CPU count. Tests that hold several
	// transactions open at once need the same room on every machine.
	cfg.MaxConns = max(cfg.MaxConns, minTestPoolConns)
	locks := newLockOrderTracer()
	cfg.ConnConfig.Tracer = locks
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatalf("open test database %s: %v", name, err)
	}
	// Runs after pool.Close below, once no statement can still be in flight.
	t.Cleanup(func() { locks.report(t) })
	// Registered after the drop, so it runs first and the drop finds no
	// connections of ours left.
	t.Cleanup(pool.Close)
	return pool
}

// execAdmin runs one statement against the server BATON_TEST_DATABASE_URL
// points at. It does not use t.Context(), which is already cancelled by the
// time cleanup functions run.
func execAdmin(t *testing.T, adminURL, sql string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), adminTimeout)
	defer cancel()

	conn, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatalf("connect to the test database server: %v\nstart it with `make db-up` first, or point BATON_TEST_DATABASE_URL at a running PostgreSQL", err)
	}
	defer conn.Close(ctx)

	if _, err := conn.Exec(ctx, sql); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func randomSuffix(t *testing.T) string {
	t.Helper()
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		t.Fatalf("generate database name: %v", err)
	}
	return hex.EncodeToString(buf)
}
