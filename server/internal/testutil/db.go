// Package testutil provides helpers shared by tests that need a real database.
package testutil

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/fnv"
	"io/fs"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"baton/server/internal/migrations"
	schema "baton/server/migrations"
)

// defaultAdminURL matches the database started by `make db-up`, so that a
// plain `go test` works without any environment set up.
const defaultAdminURL = "postgres://baton:baton@127.0.0.1:5433/postgres?sslmode=disable"

const (
	adminTimeout      = 30 * time.Second
	templateTimeout   = 2 * time.Minute
	minTestPoolConns  = 12
	templateSlotCount = 4
	templatePrefix    = "baton_test_tpl_"
)

// NewDB returns a pool on a freshly created database with every migration
// applied. The database is dropped when the test finishes. Every pool from
// NewDB and NewEmptyDB fails the test when a transaction takes row locks out
// of the order lockRanks defines.
//
// Databases are cloned from a small pool of pre-migrated template databases
// keyed by the SHA-256 of the embedded migration files, avoiding replaying
// every migration per test while keeping full per-test database isolation.
func NewDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	adminURL := testAdminURL()
	env := getAdminEnv(t, adminURL)
	releaseSlot := env.acquireTestSlot(t)
	t.Cleanup(releaseSlot)

	env.ensureTemplates(t)
	name := "baton_test_" + randomSuffix(t)
	env.cloneFromTemplate(t, name)
	return openTestPool(t, env, name)
}

// NewEmptyDB returns a pool on a freshly created database without any
// migration applied. The database is dropped when the test finishes.
func NewEmptyDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	adminURL := testAdminURL()
	env := getAdminEnv(t, adminURL)
	releaseSlot := env.acquireTestSlot(t)
	t.Cleanup(releaseSlot)

	name := "baton_test_" + randomSuffix(t)
	quotedName := pgx.Identifier{name}.Sanitize()
	env.execAdmin(t, "CREATE DATABASE "+quotedName)
	return openTestPool(t, env, name)
}

func testAdminURL() string {
	if u := os.Getenv("BATON_TEST_DATABASE_URL"); u != "" {
		return u
	}
	return defaultAdminURL
}

func openTestPool(t *testing.T, env *adminEnv, name string) *pgxpool.Pool {
	t.Helper()
	quotedName := pgx.Identifier{name}.Sanitize()
	t.Cleanup(func() {
		env.dropDatabase(t, quotedName)
	})

	cfg, err := pgxpool.ParseConfig(env.adminURL)
	if err != nil {
		t.Fatalf("parse BATON_TEST_DATABASE_URL: %v", err)
	}
	cfg.ConnConfig.Database = name
	// The default pool size follows the CPU count. Tests that hold several
	// transactions open at once need the same room on every machine.
	cfg.MaxConns = max(cfg.MaxConns, minTestPoolConns)
	cfg.MaxConnIdleTime = 2 * time.Second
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

type adminEnv struct {
	adminURL string
	pool     *pgxpool.Pool

	tplOnce sync.Once
	tplErr  error

	// Re-entrant semaphore keyed by root test name so parallel tests stay
	// comfortably inside PostgreSQL's max_connections (default 100) while a
	// single test calling NewDB multiple times never deadlocks.
	sem      chan struct{}
	activeMu sync.Mutex
	active   map[string]int
}

var (
	adminEnvsMu sync.Mutex
	adminEnvs   = map[string]*adminEnv{}

	schemaHashOnce sync.Once
	schemaHashVal  string
	schemaHashErr  error
)

func getAdminEnv(t *testing.T, adminURL string) *adminEnv {
	t.Helper()
	adminEnvsMu.Lock()
	defer adminEnvsMu.Unlock()
	if env, ok := adminEnvs[adminURL]; ok {
		return env
	}

	cfg, err := pgxpool.ParseConfig(adminURL)
	if err != nil {
		t.Fatalf("parse BATON_TEST_DATABASE_URL: %v", err)
	}
	cfg.MaxConns = 4
	cfg.MinConns = 0
	cfg.MaxConnIdleTime = 250 * time.Millisecond

	ctx, cancel := context.WithTimeout(context.Background(), adminTimeout)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("connect to the test database server: %v\nstart it with `make db-up` first, or point BATON_TEST_DATABASE_URL at a running PostgreSQL", err)
	}

	maxConns := 100
	var maxConnsStr string
	if err := pool.QueryRow(ctx, "SHOW max_connections").Scan(&maxConnsStr); err != nil {
		pool.Close()
		t.Fatalf("connect to the test database server: %v\nstart it with `make db-up` first, or point BATON_TEST_DATABASE_URL at a running PostgreSQL", err)
	}
	if n, err := strconv.Atoi(maxConnsStr); err == nil && n > 0 {
		maxConns = n
	}

	slots := computeDBConcurrency(maxConns, runtime.NumCPU(), os.Getenv("BATON_TEST_DB_CONCURRENCY"))
	env := &adminEnv{
		adminURL: adminURL,
		pool:     pool,
		sem:      make(chan struct{}, slots),
		active:   map[string]int{},
	}
	adminEnvs[adminURL] = env
	return env
}

func computeDBConcurrency(pgMaxConns, cpus int, override string) int {
	if override != "" {
		if n, err := strconv.Atoi(override); err == nil && n > 0 {
			return n
		}
	}
	if cpus < 2 {
		cpus = 2
	}
	// Multiple `go test` package binaries share one PostgreSQL server.
	// Keep each package modest when running against default max_connections=100.
	if pgMaxConns <= 150 {
		return min(4, cpus)
	}
	return min(10, cpus)
}

func rootTestName(t *testing.T) string {
	name := t.Name()
	if i := strings.IndexByte(name, '/'); i >= 0 {
		return name[:i]
	}
	return name
}

func (e *adminEnv) acquireTestSlot(t *testing.T) func() {
	t.Helper()
	root := rootTestName(t)
	release := func() {
		releaseSem := false
		e.activeMu.Lock()
		e.active[root]--
		if e.active[root] <= 0 {
			delete(e.active, root)
			releaseSem = true
		}
		e.activeMu.Unlock()
		if releaseSem {
			<-e.sem
		}
	}

	e.activeMu.Lock()
	if e.active[root] > 0 {
		e.active[root]++
		e.activeMu.Unlock()
		return release
	}
	e.activeMu.Unlock()

	e.sem <- struct{}{}
	e.activeMu.Lock()
	if e.active[root] > 0 {
		// Another subtest in the same root test acquired a slot concurrently.
		e.active[root]++
		e.activeMu.Unlock()
		<-e.sem
	} else {
		e.active[root] = 1
		e.activeMu.Unlock()
	}
	return release
}

func migrationsSchemaHash() (string, error) {
	schemaHashOnce.Do(func() {
		entries, err := fs.ReadDir(schema.FS, ".")
		if err != nil {
			schemaHashErr = fmt.Errorf("read migrations fs: %w", err)
			return
		}
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".up.sql") {
				names = append(names, entry.Name())
			}
		}
		slices.Sort(names)
		h := sha256.New()
		h.Write([]byte("baton-tpl-v1\n"))
		for _, name := range names {
			body, err := fs.ReadFile(schema.FS, name)
			if err != nil {
				schemaHashErr = fmt.Errorf("read migration %s: %w", name, err)
				return
			}
			h.Write([]byte(name))
			h.Write([]byte{0})
			h.Write(body)
			h.Write([]byte{0})
		}
		schemaHashVal = hex.EncodeToString(h.Sum(nil))[:12]
	})
	return schemaHashVal, schemaHashErr
}

func templateDBName(hash string, slot int) string {
	return fmt.Sprintf("%s%s_%d", templatePrefix, hash, slot)
}

func advisoryLockKey(label string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(label))
	return int64(h.Sum64())
}

func (e *adminEnv) ensureTemplates(t *testing.T) {
	t.Helper()
	e.tplOnce.Do(func() {
		e.tplErr = e.initTemplates()
	})
	if e.tplErr != nil {
		t.Fatalf("prepare test template database: %v", e.tplErr)
	}
}

func (e *adminEnv) initTemplates() error {
	hash, err := migrationsSchemaHash()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), templateTimeout)
	defer cancel()

	// Fast path: check without taking the build lock if all template slots already exist.
	allReady, err := e.allTemplatesExist(ctx, hash)
	if err != nil {
		return err
	}
	if allReady {
		return nil
	}

	conn, err := e.pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("acquire admin conn: %w", err)
	}
	defer conn.Release()

	buildKey := advisoryLockKey("baton_tpl_build:" + hash)
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", buildKey); err != nil {
		return fmt.Errorf("acquire template build lock: %w", err)
	}
	defer func() {
		unlockCtx, unlockCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer unlockCancel()
		if _, err := conn.Exec(unlockCtx, "SELECT pg_advisory_unlock($1)", buildKey); err != nil {
			_ = conn.Conn().Close(unlockCtx)
		}
	}()

	slot0 := templateDBName(hash, 0)
	exists0, err := databaseExists(ctx, conn, slot0)
	if err != nil {
		return err
	}
	if !exists0 {
		stageName := "baton_test_stage_" + randomHex(8)
		quotedStage := pgx.Identifier{stageName}.Sanitize()
		if _, err := conn.Exec(ctx, "CREATE DATABASE "+quotedStage); err != nil {
			return fmt.Errorf("create staging template %s: %w", stageName, err)
		}

		if err := e.migrateDatabase(ctx, stageName); err != nil {
			_, _ = conn.Exec(ctx, "DROP DATABASE IF EXISTS "+quotedStage+" WITH (FORCE)")
			return fmt.Errorf("migrate staging template %s: %w", stageName, err)
		}

		// Ensure no backend lingers on the staging database before renaming it.
		_, _ = conn.Exec(ctx, "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = $1 AND pid <> pg_backend_pid()", stageName)
		quotedSlot0 := pgx.Identifier{slot0}.Sanitize()
		if err := retryObjectInUse(ctx, func() error {
			_, err := conn.Exec(ctx, "ALTER DATABASE "+quotedStage+" RENAME TO "+quotedSlot0)
			return err
		}); err != nil {
			_, _ = conn.Exec(ctx, "DROP DATABASE IF EXISTS "+quotedStage+" WITH (FORCE)")
			return fmt.Errorf("promote staging template %s -> %s: %w", stageName, slot0, err)
		}

		// Best-effort cleanup of stale templates from older schema hashes.
		e.dropStaleTemplates(ctx, conn, hash)
	}

	quotedSlot0 := pgx.Identifier{slot0}.Sanitize()
	slot0Key := advisoryLockKey("baton_tpl_slot:" + hash + ":0")
	for slot := 1; slot < templateSlotCount; slot++ {
		slotName := templateDBName(hash, slot)
		exists, err := databaseExists(ctx, conn, slotName)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		quotedSlot := pgx.Identifier{slotName}.Sanitize()
		if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", slot0Key); err != nil {
			return fmt.Errorf("lock template slot 0: %w", err)
		}
		cloneErr := retryObjectInUse(ctx, func() error {
			_, err := conn.Exec(ctx, "CREATE DATABASE "+quotedSlot+" WITH TEMPLATE "+quotedSlot0)
			return err
		})
		_, _ = conn.Exec(ctx, "SELECT pg_advisory_unlock($1)", slot0Key)
		if cloneErr != nil {
			return fmt.Errorf("clone template slot %d: %w", slot, cloneErr)
		}
	}
	return nil
}

func (e *adminEnv) allTemplatesExist(ctx context.Context, hash string) (bool, error) {
	var count int
	pattern := templatePrefix + hash + "_%"
	if err := e.pool.QueryRow(ctx, "SELECT count(*) FROM pg_database WHERE datname LIKE $1", pattern).Scan(&count); err != nil {
		return false, fmt.Errorf("check template databases: %w", err)
	}
	return count >= templateSlotCount, nil
}

func databaseExists(ctx context.Context, conn *pgxpool.Conn, name string) (bool, error) {
	var exists bool
	if err := conn.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)", name).Scan(&exists); err != nil {
		return false, fmt.Errorf("check database %s: %w", name, err)
	}
	return exists, nil
}

func (e *adminEnv) migrateDatabase(ctx context.Context, dbName string) error {
	cfg, err := pgxpool.ParseConfig(e.adminURL)
	if err != nil {
		return err
	}
	cfg.ConnConfig.Database = dbName
	cfg.MaxConns = 4
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	_, err = migrations.Up(ctx, pool, schema.FS)
	return err
}

func (e *adminEnv) dropStaleTemplates(ctx context.Context, conn *pgxpool.Conn, currentHash string) {
	rows, err := conn.Query(ctx,
		"SELECT datname FROM pg_database WHERE datname LIKE $1 AND datname NOT LIKE $2",
		templatePrefix+"%", templatePrefix+currentHash+"_%")
	if err != nil {
		return
	}
	stale, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return
	}
	for _, name := range stale {
		_, _ = conn.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
	}
}

func (e *adminEnv) cloneFromTemplate(t *testing.T, name string) {
	t.Helper()
	hash, err := migrationsSchemaHash()
	if err != nil {
		t.Fatalf("hash migrations: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), adminTimeout)
	defer cancel()

	conn, err := e.pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire admin connection: %v", err)
	}
	defer conn.Release()

	start := int(randomUint64() % templateSlotCount)
	slot := -1
	var lockKey int64
	for offset := 0; offset < templateSlotCount; offset++ {
		cand := (start + offset) % templateSlotCount
		key := advisoryLockKey(fmt.Sprintf("baton_tpl_slot:%s:%d", hash, cand))
		var locked bool
		if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", key).Scan(&locked); err != nil {
			t.Fatalf("try lock template slot %d: %v", cand, err)
		}
		if locked {
			slot = cand
			lockKey = key
			break
		}
	}
	if slot < 0 {
		slot = start
		lockKey = advisoryLockKey(fmt.Sprintf("baton_tpl_slot:%s:%d", hash, slot))
		if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", lockKey); err != nil {
			t.Fatalf("lock template slot %d: %v", slot, err)
		}
	}
	defer func() {
		unlockCtx, unlockCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer unlockCancel()
		if _, err := conn.Exec(unlockCtx, "SELECT pg_advisory_unlock($1)", lockKey); err != nil {
			_ = conn.Conn().Close(unlockCtx)
		}
	}()

	quotedDst := pgx.Identifier{name}.Sanitize()
	quotedSrc := pgx.Identifier{templateDBName(hash, slot)}.Sanitize()
	sql := "CREATE DATABASE " + quotedDst + " WITH TEMPLATE " + quotedSrc
	if err := retryObjectInUse(ctx, func() error {
		_, err := conn.Exec(ctx, sql)
		return err
	}); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func (e *adminEnv) execAdmin(t *testing.T, sql string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), adminTimeout)
	defer cancel()
	if _, err := e.pool.Exec(ctx, sql); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func (e *adminEnv) dropDatabase(t *testing.T, quotedName string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), adminTimeout)
	defer cancel()
	sql := "DROP DATABASE IF EXISTS " + quotedName + " WITH (FORCE)"
	if _, err := e.pool.Exec(ctx, sql); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func retryObjectInUse(ctx context.Context, fn func() error) error {
	deadline := time.Now().Add(5 * time.Second)
	for {
		err := fn()
		if err == nil {
			return nil
		}
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "55006" || time.Now().After(deadline) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(20 * time.Millisecond):
		}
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

func randomHex(nBytes int) string {
	buf := make([]byte, nBytes)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

func randomUint64() uint64 {
	var buf [8]byte
	_, _ = rand.Read(buf[:])
	return binary.LittleEndian.Uint64(buf[:])
}
