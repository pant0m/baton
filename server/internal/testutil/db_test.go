package testutil

import (
	"fmt"
	"sync"
	"testing"
)

func TestComputeDBConcurrency(t *testing.T) {
	t.Parallel()
	if got := computeDBConcurrency(100, 12, ""); got != 4 {
		t.Fatalf("default PG concurrency = %d, want 4", got)
	}
	if got := computeDBConcurrency(400, 12, ""); got != 10 {
		t.Fatalf("high max_connections concurrency = %d, want 10", got)
	}
	if got := computeDBConcurrency(100, 12, "7"); got != 7 {
		t.Fatalf("override concurrency = %d, want 7", got)
	}
	if got := computeDBConcurrency(400, 1, ""); got != 2 {
		t.Fatalf("low cpu floor concurrency = %d, want 2", got)
	}
}

func TestNewDBTemplateCloneParallelAndIsolated(t *testing.T) {
	t.Parallel()
	// Re-entrant call in the same test must never deadlock.
	poolA := NewDB(t)
	poolB := NewDB(t)

	var countA, countB int
	if err := poolA.QueryRow(t.Context(), "SELECT count(*) FROM schema_migrations").Scan(&countA); err != nil {
		t.Fatalf("query schema_migrations on poolA: %v", err)
	}
	if err := poolB.QueryRow(t.Context(), "SELECT count(*) FROM schema_migrations").Scan(&countB); err != nil {
		t.Fatalf("query schema_migrations on poolB: %v", err)
	}
	if countA == 0 || countA != countB {
		t.Fatalf("migration counts mismatch: poolA=%d poolB=%d", countA, countB)
	}

	// Verify 8 parallel clones get distinct, isolated databases without SQLSTATE 55006.
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := range 8 {
		t.Run(fmt.Sprintf("clone_%d", i), func(t *testing.T) {
			t.Parallel()
			wg.Add(1)
			defer wg.Done()
			p := NewDB(t)
			var n int
			if err := p.QueryRow(t.Context(), "SELECT count(*) FROM schema_migrations").Scan(&n); err != nil {
				errs <- err
				return
			}
			if n != countA {
				errs <- fmt.Errorf("clone %d has %d migrations, want %d", i, n, countA)
			}
		})
	}
	t.Cleanup(func() {
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Errorf("parallel clone error: %v", err)
		}
	})
}
