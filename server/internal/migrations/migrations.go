// Package migrations applies and reverts the SQL files of a migration set.
package migrations

import (
	"context"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	directionUp   = "up"
	directionDown = "down"
)

var fileNamePattern = regexp.MustCompile(`^([0-9]{3})_[a-z0-9_]+\.(up|down)\.sql$`)

type migration struct {
	version string
	sql     string
}

// Up applies every migration in fsys that is not recorded in schema_migrations,
// in ascending order. Each file runs in its own transaction together with its
// schema_migrations row, so a failing file leaves no trace. On error the
// returned slice still lists the versions applied before the failure.
func Up(ctx context.Context, pool *pgxpool.Pool, fsys fs.FS) (applied []string, err error) {
	pending, err := load(fsys, directionUp)
	if err != nil {
		return nil, err
	}
	if err := ensureTable(ctx, pool); err != nil {
		return nil, err
	}
	recorded, err := recordedVersions(ctx, pool)
	if err != nil {
		return nil, err
	}

	for _, m := range pending {
		if slices.Contains(recorded, m.version) {
			continue
		}
		err := runInTx(ctx, pool, m, directionUp, "INSERT INTO schema_migrations (version) VALUES ($1)")
		if err != nil {
			return applied, fmt.Errorf("apply migration %s: %w", m.version, err)
		}
		applied = append(applied, m.version)
	}
	return applied, nil
}

// Down reverts up to steps recorded migrations, latest first. Each down file
// runs in its own transaction together with the removal of its
// schema_migrations row. On error the returned slice still lists the versions
// reverted before the failure.
func Down(ctx context.Context, pool *pgxpool.Pool, fsys fs.FS, steps int) (reverted []string, err error) {
	if steps < 1 {
		return nil, fmt.Errorf("revert migrations: steps must be at least 1, got %d", steps)
	}
	available, err := load(fsys, directionDown)
	if err != nil {
		return nil, err
	}
	if err := ensureTable(ctx, pool); err != nil {
		return nil, err
	}
	recorded, err := recordedVersions(ctx, pool)
	if err != nil {
		return nil, err
	}

	slices.Reverse(recorded)
	for _, version := range recorded[:min(steps, len(recorded))] {
		i := slices.IndexFunc(available, func(m migration) bool { return m.version == version })
		if i < 0 {
			return reverted, fmt.Errorf("revert migration %s: no %s.down.sql file", version, version)
		}
		err := runInTx(ctx, pool, available[i], directionDown, "DELETE FROM schema_migrations WHERE version = $1")
		if err != nil {
			return reverted, fmt.Errorf("revert migration %s: %w", version, err)
		}
		reverted = append(reverted, version)
	}
	return reverted, nil
}

// load returns the migrations of one direction sorted by version. A .sql file
// that does not follow the naming scheme is an error rather than being
// skipped, because a skipped migration would go unnoticed.
func load(fsys fs.FS, direction string) ([]migration, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, fmt.Errorf("list migration files: %w", err)
	}

	var found []migration
	fileByNumber := map[string]string{}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".sql") {
			continue
		}
		match := fileNamePattern.FindStringSubmatch(name)
		if match == nil {
			return nil, fmt.Errorf("migration file %s: name must look like NNN_name.up.sql or NNN_name.down.sql", name)
		}
		number, fileDirection := match[1], match[2]
		if fileDirection != direction {
			continue
		}
		if other, ok := fileByNumber[number]; ok {
			return nil, fmt.Errorf("migration number %s is used by both %s and %s", number, other, name)
		}
		fileByNumber[number] = name

		sql, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, fmt.Errorf("read migration file %s: %w", name, err)
		}
		found = append(found, migration{
			version: strings.TrimSuffix(name, "."+direction+".sql"),
			sql:     string(sql),
		})
	}

	slices.SortFunc(found, func(a, b migration) int { return strings.Compare(a.version, b.version) })
	return found, nil
}

func ensureTable(ctx context.Context, pool *pgxpool.Pool) error {
	_, err := pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version text PRIMARY KEY,
		applied_at timestamptz NOT NULL DEFAULT now()
	)`)
	if err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}
	return nil
}

func recordedVersions(ctx context.Context, pool *pgxpool.Pool) ([]string, error) {
	rows, err := pool.Query(ctx, "SELECT version FROM schema_migrations ORDER BY version")
	if err != nil {
		return nil, fmt.Errorf("read schema_migrations: %w", err)
	}
	versions, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("read schema_migrations: %w", err)
	}
	return versions, nil
}

// runInTx executes the migration's SQL and recordSQL, which takes the version
// as its only parameter, in one transaction.
func runInTx(ctx context.Context, pool *pgxpool.Pool, m migration, direction, recordSQL string) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	// After a successful Commit this is a no-op, and when it fails the pool
	// discards the connection, so the error carries nothing to act on.
	defer func() { _ = tx.Rollback(ctx) }()

	mcpSecrets := strings.HasSuffix(m.version, "_mcp_secret_storage")
	if mcpSecrets && direction == directionDown {
		if _, err := tx.Exec(ctx, "LOCK TABLE mcp_servers, agent_private_mcp_servers IN ACCESS EXCLUSIVE MODE"); err != nil {
			return err
		}
		if err := migrateMCPCredentials(ctx, tx, false); err != nil {
			return err
		}
	}
	// Without arguments pgx sends the text over the simple protocol, which is
	// what lets one file hold several statements.
	if _, err := tx.Exec(ctx, m.sql); err != nil {
		return err
	}
	if mcpSecrets && direction == directionUp {
		if err := migrateMCPCredentials(ctx, tx, true); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, recordSQL, m.version); err != nil {
		return fmt.Errorf("update schema_migrations: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}
