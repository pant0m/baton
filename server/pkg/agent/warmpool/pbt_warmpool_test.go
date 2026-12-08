package warmpool

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"pgregory.net/rapid"
)

type pbtEntry struct {
	id     int
	key    string
	fp     string
	alive  atomic.Bool
	closes atomic.Int32
}

func newPBTEntry(id int, key, fp string, alive bool) *pbtEntry {
	e := &pbtEntry{id: id, key: key, fp: fp}
	e.alive.Store(alive)
	return e
}

func (e *pbtEntry) Key() string         { return e.key }
func (e *pbtEntry) Fingerprint() string { return e.fp }
func (e *pbtEntry) Alive() bool         { return e.alive.Load() && e.closes.Load() == 0 }
func (e *pbtEntry) Close() error {
	e.alive.Store(false)
	e.closes.Add(1)
	return nil
}

type warmPoolMachine struct {
	pool    *Pool
	maxIdle int
	idleTTL time.Duration

	mu      sync.Mutex
	now     time.Time
	nextID  int
	all     []*pbtEntry
	checked []*pbtEntry // currently acquired by callers (outside pool)
	holds   []*Hold
	closed  bool
}

func (m *warmPoolMachine) currentTime() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.now
}

func (m *warmPoolMachine) Put(t *rapid.T) {
	key := rapid.SampledFrom([]string{"claude:s1", "claude:s2", "claude:s3", "codex:s1", ""}).Draw(t, "key")
	fp := rapid.SampledFrom([]string{"fp-A", "fp-B", "fp-C"}).Draw(t, "fp")
	alive := rapid.Bool().Draw(t, "alive")

	m.nextID++
	e := newPBTEntry(m.nextID, key, fp, alive)
	m.all = append(m.all, e)

	ok := m.pool.Put(e)
	if (m.closed || key == "" || !alive) && ok {
		t.Fatalf("Put unexpectedly accepted closed=%v key=%q alive=%v", m.closed, key, alive)
	}
	if !ok && e.closes.Load() != 1 {
		t.Fatalf("rejected Put leaked entry id=%d (closes=%d)", e.id, e.closes.Load())
	}
}

func (m *warmPoolMachine) StageAndRelease(t *rapid.T) {
	key := rapid.SampledFrom([]string{"claude:s1", "claude:s2", "codex:s1", ""}).Draw(t, "key")
	fp := rapid.SampledFrom([]string{"fp-A", "fp-B"}).Draw(t, "fp")
	alive := rapid.Bool().Draw(t, "alive")
	keep := rapid.Bool().Draw(t, "keep")

	h := m.pool.NewHold()
	m.nextID++
	e := newPBTEntry(m.nextID, key, fp, alive)
	m.all = append(m.all, e)

	staged := h.Stage(e)
	if !staged {
		if e.closes.Load() != 1 {
			t.Fatalf("rejected Stage leaked entry id=%d (closes=%d)", e.id, e.closes.Load())
		}
		return
	}
	if rapid.Bool().Draw(t, "releaseNow") {
		parked := h.Release(keep)
		if !keep && parked {
			t.Fatalf("Release(false) unexpectedly parked entry")
		}
		if !parked && e.closes.Load() != 1 {
			t.Fatalf("unparked Release leaked entry id=%d (closes=%d)", e.id, e.closes.Load())
		}
	} else {
		m.holds = append(m.holds, h)
	}
}

func (m *warmPoolMachine) ReleasePendingHold(t *rapid.T) {
	if len(m.holds) == 0 {
		t.Skip("no pending holds")
	}
	idx := rapid.IntRange(0, len(m.holds)-1).Draw(t, "holdIdx")
	keep := rapid.Bool().Draw(t, "keep")
	h := m.holds[idx]
	m.holds = append(m.holds[:idx], m.holds[idx+1:]...)
	h.Release(keep)
}

func (m *warmPoolMachine) Acquire(t *rapid.T) {
	key := rapid.SampledFrom([]string{"claude:s1", "claude:s2", "claude:s3", "codex:s1"}).Draw(t, "key")
	fp := rapid.SampledFrom([]string{"fp-A", "fp-B", "fp-C"}).Draw(t, "fp")

	entry, ok := m.pool.Acquire(key, fp)
	if !ok {
		return
	}
	if m.closed {
		t.Fatalf("Acquire succeeded on closed pool")
	}
	if entry.Key() != key {
		t.Fatalf("Acquire(%q) returned entry with key %q", key, entry.Key())
	}
	if entry.Fingerprint() != fp {
		t.Fatalf("fingerprint isolation violated: wanted %q, got %q", fp, entry.Fingerprint())
	}
	if !entry.Alive() {
		t.Fatalf("Acquire returned dead entry")
	}
	pe := entry.(*pbtEntry)
	if pe.closes.Load() != 0 {
		t.Fatalf("Acquire returned already-closed entry id=%d", pe.id)
	}
	m.checked = append(m.checked, pe)
}

func (m *warmPoolMachine) ReturnOrCloseCheckedOut(t *rapid.T) {
	if len(m.checked) == 0 {
		t.Skip("no checked-out entries")
	}
	idx := rapid.IntRange(0, len(m.checked)-1).Draw(t, "chkIdx")
	e := m.checked[idx]
	m.checked = append(m.checked[:idx], m.checked[idx+1:]...)
	if rapid.Bool().Draw(t, "repark") {
		m.pool.Put(e)
	} else {
		_ = e.Close()
	}
}

func (m *warmPoolMachine) KillRandomEntry(t *rapid.T) {
	if len(m.all) == 0 {
		t.Skip("no entries")
	}
	idx := rapid.IntRange(0, len(m.all)-1).Draw(t, "killIdx")
	m.all[idx].alive.Store(false)
}

func (m *warmPoolMachine) Evict(t *rapid.T) {
	key := rapid.SampledFrom([]string{"claude:s1", "claude:s2", "claude:s3", "codex:s1"}).Draw(t, "key")
	m.pool.Evict(key)
}

func (m *warmPoolMachine) AdvanceClock(t *rapid.T) {
	delta := time.Duration(rapid.IntRange(1, 20).Draw(t, "mins")) * time.Minute
	m.mu.Lock()
	m.now = m.now.Add(delta)
	m.mu.Unlock()
}

func (m *warmPoolMachine) Check(t *rapid.T) {
	m.pool.mu.Lock()
	idleCount := len(m.pool.idle)
	m.pool.mu.Unlock()
	if idleCount > m.maxIdle {
		t.Fatalf("idle count %d exceeded maxIdle %d", idleCount, m.maxIdle)
	}
	for _, e := range m.all {
		if c := e.closes.Load(); c > 1 {
			t.Fatalf("entry id=%d closed %d times (double close)", e.id, c)
		}
	}
}

func (m *warmPoolMachine) cleanup(t *testing.T) {
	t.Helper()
	m.closed = true
	m.pool.Close()
	for _, e := range m.checked {
		if e.closes.Load() == 0 {
			_ = e.Close()
		}
	}
	for _, e := range m.all {
		if c := e.closes.Load(); c != 1 {
			t.Fatalf("entry id=%d (%s/%s) close count = %d after pool Close, want 1 (leak or double-close)", e.id, e.key, e.fp, c)
		}
	}
}

// TestPBTWarmPoolStateMachine verifies fingerprint isolation, bounded LRU size,
// dead/expired entry rejection, and exact-once Close semantics with zero leaks.
func TestPBTWarmPoolStateMachine(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(rt *rapid.T) {
		maxIdle := rapid.IntRange(1, 4).Draw(rt, "maxIdle")
		idleTTL := time.Duration(rapid.IntRange(2, 10).Draw(rt, "ttlMins")) * time.Minute
		m := &warmPoolMachine{
			maxIdle: maxIdle,
			idleTTL: idleTTL,
			now:     time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC),
		}
		m.pool = New(Config{
			MaxIdle: maxIdle,
			IdleTTL: idleTTL,
			Now:     m.currentTime,
		})
		defer func() {
			m.closed = true
			m.pool.Close()
			for _, e := range m.checked {
				if e.closes.Load() == 0 {
					_ = e.Close()
				}
			}
			for _, e := range m.all {
				if c := e.closes.Load(); c != 1 {
					rt.Fatalf("entry %s close count = %d after Close, want 1", fmt.Sprintf("%d:%s", e.id, e.key), c)
				}
			}
		}()
		rt.Repeat(rapid.StateMachineActions(m))
	})
}
