// Package warmpool keeps idle agent processes alive between runs so a follow-up
// turn in the same workspace can reuse the already started CLI instead of
// paying its startup cost again. The pool owns idleness, not the process
// protocol: an entry reports whether it is still usable and how to close it.
package warmpool

import (
	"errors"
	"sync"
	"time"
)

// WarmEntry is one parked process.
type WarmEntry interface {
	// Key identifies the entry, such as "claude:<session-id>".
	Key() string
	// Fingerprint is the immutable configuration the process was started with.
	// A different fingerprint for the same key must not be reused.
	Fingerprint() string
	// Alive reports whether the process can still take another turn.
	Alive() bool
	// Close stops the process and releases everything it owns.
	Close() error
}

// Config tunes a Pool. The zero value uses the defaults of eight idle entries
// and a fifteen minute idle lifetime.
type Config struct {
	MaxIdle int
	IdleTTL time.Duration
	Now     func() time.Time
}

const (
	defaultMaxIdle = 8
	defaultIdleTTL = 15 * time.Minute
)

func (c Config) normalized() Config {
	if c.MaxIdle <= 0 {
		c.MaxIdle = defaultMaxIdle
	}
	if c.IdleTTL <= 0 {
		c.IdleTTL = defaultIdleTTL
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	return c
}

type node struct {
	entry    WarmEntry
	parkedAt time.Time
	prev     *node
	next     *node
}

// Pool is a bounded, thread-safe LRU of idle warm entries. A reaper thread
// removes entries that sat idle past IdleTTL even if they are never acquired.
type Pool struct {
	mu     sync.Mutex
	cfg    Config
	idle   map[string]*node
	head   *node // most recently parked
	tail   *node // least recently parked
	closed bool
	stop   chan struct{}
	done   chan struct{}
}

// New starts a pool with cfg. Close must be called to stop its reaper.
func New(cfg Config) *Pool {
	p := &Pool{
		cfg:  cfg.normalized(),
		idle: make(map[string]*node),
		stop: make(chan struct{}),
		done: make(chan struct{}),
	}
	go p.reap()
	return p
}

// Acquire removes the idle entry for key and hands it to a caller when it is
// still alive, still fresh, and was started with the same fingerprint. A
// rejected entry is closed, because it can never satisfy a later run.
func (p *Pool) Acquire(key, fingerprint string) (WarmEntry, bool) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, false
	}
	n := p.idle[key]
	if n == nil {
		p.mu.Unlock()
		return nil, false
	}
	p.remove(n)
	delete(p.idle, key)
	p.mu.Unlock()

	entry := n.entry
	if !entry.Alive() || p.cfg.Now().Sub(n.parkedAt) >= p.cfg.IdleTTL || entry.Fingerprint() != fingerprint {
		_ = entry.Close()
		return nil, false
	}
	return entry, true
}

// Put parks entry at the front of the LRU. It reports false when the pool is
// closed or the entry is already dead or unkeyed; in every false case the entry
// is closed so its process is never leaked. A newer entry with the same key
// replaces and closes the older one, and the least recently parked entries are
// evicted beyond MaxIdle.
func (p *Pool) Put(entry WarmEntry) bool {
	if entry == nil {
		return false
	}
	key := entry.Key()
	if key == "" || !entry.Alive() {
		_ = entry.Close()
		return false
	}

	var replaced WarmEntry
	var evicted []WarmEntry

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		_ = entry.Close()
		return false
	}
	if old := p.idle[key]; old != nil {
		p.remove(old)
		delete(p.idle, key)
		if old.entry != entry {
			replaced = old.entry
		}
	}
	n := &node{entry: entry, parkedAt: p.cfg.Now()}
	p.pushFront(n)
	p.idle[key] = n
	for len(p.idle) > p.cfg.MaxIdle {
		oldest := p.tail
		p.remove(oldest)
		delete(p.idle, oldest.entry.Key())
		evicted = append(evicted, oldest.entry)
	}
	p.mu.Unlock()

	if replaced != nil {
		_ = replaced.Close()
	}
	for _, stale := range evicted {
		_ = stale.Close()
	}
	return true
}

// Evict removes and closes the idle entry for key, if any.
func (p *Pool) Evict(key string) {
	p.mu.Lock()
	n := p.idle[key]
	if n != nil {
		p.remove(n)
		delete(p.idle, key)
	}
	p.mu.Unlock()
	if n != nil {
		_ = n.entry.Close()
	}
}

// Close stops the reaper, drains every idle entry, and closes each one. It is
// safe to call more than once.
func (p *Pool) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		<-p.done
		return nil
	}
	p.closed = true
	close(p.stop)
	var entries []WarmEntry
	for _, n := range p.idle {
		entries = append(entries, n.entry)
	}
	p.idle = make(map[string]*node)
	p.head, p.tail = nil, nil
	p.mu.Unlock()

	<-p.done

	var errs []error
	for _, entry := range entries {
		if err := entry.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Len reports how many entries are currently idle.
func (p *Pool) Len() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.idle)
}

func (p *Pool) reap() {
	defer close(p.done)
	interval := p.cfg.IdleTTL / 2
	if interval <= 0 {
		interval = p.cfg.IdleTTL
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-p.stop:
			return
		case <-ticker.C:
			p.expire()
		}
	}
}

func (p *Pool) expire() {
	now := p.cfg.Now()
	var expired []WarmEntry
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	for _, n := range p.idle {
		if now.Sub(n.parkedAt) >= p.cfg.IdleTTL {
			p.remove(n)
			delete(p.idle, n.entry.Key())
			expired = append(expired, n.entry)
		}
	}
	p.mu.Unlock()
	for _, entry := range expired {
		_ = entry.Close()
	}
}

func (p *Pool) pushFront(n *node) {
	n.prev, n.next = nil, p.head
	if p.head != nil {
		p.head.prev = n
	}
	p.head = n
	if p.tail == nil {
		p.tail = n
	}
}

func (p *Pool) remove(n *node) {
	if n.prev != nil {
		n.prev.next = n.next
	} else if p.head == n {
		p.head = n.next
	}
	if n.next != nil {
		n.next.prev = n.prev
	} else if p.tail == n {
		p.tail = n.prev
	}
	n.prev, n.next = nil, nil
}
