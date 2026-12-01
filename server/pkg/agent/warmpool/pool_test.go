package warmpool

import (
	"errors"
	"sync"
	"testing"
	"time"
)

type fakeEntry struct {
	key         string
	fingerprint string
	alive       bool
	closeErr    error

	mu     sync.Mutex
	closes int
}

func newEntry(key, fingerprint string) *fakeEntry {
	return &fakeEntry{key: key, fingerprint: fingerprint, alive: true}
}

func (e *fakeEntry) Key() string         { return e.key }
func (e *fakeEntry) Fingerprint() string { return e.fingerprint }
func (e *fakeEntry) Alive() bool         { return e.alive }

func (e *fakeEntry) Close() error {
	e.mu.Lock()
	e.closes++
	e.alive = false
	e.mu.Unlock()
	return e.closeErr
}

func (e *fakeEntry) closed() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.closes != 0
}

func TestAcquireReturnsLiveMatchingEntry(t *testing.T) {
	p := New(Config{})
	defer p.Close()

	entry := newEntry("claude:s1", "fp")
	if !p.Put(entry) {
		t.Fatal("Put rejected a live entry")
	}
	if p.Len() != 1 {
		t.Fatalf("Len = %d, want 1", p.Len())
	}
	got, ok := p.Acquire("claude:s1", "fp")
	if !ok || got != entry {
		t.Fatalf("Acquire = %v, %v", got, ok)
	}
	if p.Len() != 0 {
		t.Fatalf("acquired entry stayed in the pool")
	}
	if entry.closed() {
		t.Fatal("a matching acquire closed the entry")
	}
	if _, ok := p.Acquire("claude:s1", "fp"); ok {
		t.Fatal("Acquire returned an entry twice")
	}
}

func TestAcquireRejectsFingerprintDeadOrExpiredEntries(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	p := New(Config{IdleTTL: time.Minute, Now: func() time.Time { return now }})
	defer p.Close()

	mismatch := newEntry("claude:a", "old")
	p.Put(mismatch)
	if _, ok := p.Acquire("claude:a", "new"); ok || !mismatch.closed() {
		t.Fatalf("fingerprint mismatch: ok = %v closed = %v", ok, mismatch.closed())
	}

	dead := newEntry("claude:b", "fp")
	p.Put(dead)
	dead.alive = false
	if _, ok := p.Acquire("claude:b", "fp"); ok || !dead.closed() {
		t.Fatalf("dead entry: ok = %v closed = %v", ok, dead.closed())
	}

	expired := newEntry("claude:c", "fp")
	p.Put(expired)
	now = now.Add(time.Minute)
	if _, ok := p.Acquire("claude:c", "fp"); ok || !expired.closed() {
		t.Fatalf("expired entry: ok = %v closed = %v", ok, expired.closed())
	}
}

func TestPutEvictsLeastRecentlyParkedEntry(t *testing.T) {
	p := New(Config{MaxIdle: 2})
	defer p.Close()

	first := newEntry("claude:1", "fp")
	second := newEntry("claude:2", "fp")
	third := newEntry("claude:3", "fp")
	p.Put(first)
	p.Put(second)
	p.Put(third)

	if p.Len() != 2 {
		t.Fatalf("Len = %d, want 2", p.Len())
	}
	if !first.closed() {
		t.Fatal("least recently parked entry was not evicted")
	}
	if second.closed() || third.closed() {
		t.Fatal("a retained entry was closed")
	}
}

func TestPutReplacesSameKey(t *testing.T) {
	p := New(Config{})
	defer p.Close()

	old := newEntry("claude:s", "fp1")
	fresh := newEntry("claude:s", "fp2")
	p.Put(old)
	p.Put(fresh)

	if !old.closed() {
		t.Fatal("replaced entry was not closed")
	}
	if p.Len() != 1 {
		t.Fatalf("Len = %d, want 1", p.Len())
	}
}

func TestPutRejectsClosedPoolDeadAndUnkeyedEntries(t *testing.T) {
	entry := newEntry("claude:s", "fp")
	entry.alive = false
	p := New(Config{})
	if p.Put(entry) || !entry.closed() {
		t.Fatal("dead entry was parked")
	}

	unkeyed := newEntry("", "fp")
	if p.Put(unkeyed) || !unkeyed.closed() {
		t.Fatal("unkeyed entry was parked")
	}
	_ = p.Close()

	late := newEntry("claude:x", "fp")
	if p.Put(late) || !late.closed() {
		t.Fatal("entry was parked in a closed pool")
	}
}

func TestEvictClosesEntry(t *testing.T) {
	p := New(Config{})
	defer p.Close()

	entry := newEntry("claude:s", "fp")
	p.Put(entry)
	p.Evict("claude:s")
	if !entry.closed() || p.Len() != 0 {
		t.Fatalf("Evict: closed = %v len = %d", entry.closed(), p.Len())
	}
}

func TestCloseDrainsAndReportsErrors(t *testing.T) {
	p := New(Config{})
	failing := newEntry("claude:fail", "fp")
	failing.closeErr = errors.New("close failed")
	ok := newEntry("claude:ok", "fp")
	p.Put(failing)
	p.Put(ok)

	err := p.Close()
	if !errors.Is(err, failing.closeErr) {
		t.Fatalf("Close error = %v", err)
	}
	if !failing.closed() || !ok.closed() {
		t.Fatal("Close left an entry open")
	}
	if err := p.Close(); err != nil {
		t.Fatalf("second Close = %v", err)
	}
}

func TestReaperExpiresIdleEntries(t *testing.T) {
	p := New(Config{IdleTTL: 20 * time.Millisecond})
	defer p.Close()

	entry := newEntry("claude:s", "fp")
	p.Put(entry)

	deadline := time.Now().Add(time.Second)
	for p.Len() != 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if p.Len() != 0 || !entry.closed() {
		t.Fatalf("reaper did not expire entry: len = %d closed = %v", p.Len(), entry.closed())
	}
}
