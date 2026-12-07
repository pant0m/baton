package service

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

const (
	runtimeRPCCacheFreshFor = time.Minute
	runtimeRPCCacheServeFor = 24 * time.Hour
)

type runtimeRPCSnapshot[T any] struct {
	generation int64
	fetchedAt  time.Time
	response   T
}

type runtimeRPCProbe[T any] struct {
	target protocol.RuntimeTarget
	// refresh asks the daemon to skip its own cache; a probe started for a forced request has it.
	refresh  bool
	done     chan struct{}
	response T
	err      error
}

// runtimeRPCCache serves a per-runtime daemon RPC result for a minute, keeps serving a stale
// result for a day while one deduplicated probe refreshes it, and drops results from earlier
// daemon generations.
type runtimeRPCCache[T any] struct {
	mu        sync.Mutex
	snapshots map[db.GetRuntimeParams]runtimeRPCSnapshot[T]
	inFlight  map[db.GetRuntimeParams]*runtimeRPCProbe[T]
	probes    sync.WaitGroup
	probe     func(context.Context, *DaemonRPCService, protocol.RuntimeTarget, bool) (T, error)
	clone     func(T) T
}

func newRuntimeRPCCache[T any](probe func(context.Context, *DaemonRPCService, protocol.RuntimeTarget, bool) (T, error), clone func(T) T) runtimeRPCCache[T] {
	return runtimeRPCCache[T]{
		snapshots: make(map[db.GetRuntimeParams]runtimeRPCSnapshot[T]),
		inFlight:  make(map[db.GetRuntimeParams]*runtimeRPCProbe[T]),
		probe:     probe,
		clone:     clone,
	}
}

func (c *runtimeRPCCache[T]) get(ctx context.Context, s *DaemonRPCService, wsID, runtimeID uuid.UUID, refresh bool) (T, error) {
	var zero T
	key := db.GetRuntimeParams{WorkspaceID: wsID, ID: runtimeID}
	for {
		target, err := s.onlineDaemonTarget(ctx, key)
		if err != nil {
			if errors.Is(err, ErrRuntimeNotFound) {
				c.mu.Lock()
				delete(c.snapshots, key)
				c.mu.Unlock()
			}
			return zero, err
		}
		if !s.hub.IsConnected(target) {
			return zero, ErrRuntimeOffline
		}
		response, probe := c.lookup(ctx, s, key, target, refresh)
		if probe != nil {
			select {
			case <-ctx.Done():
				return zero, ctx.Err()
			case <-probe.done:
			}
			if err := ctx.Err(); err != nil {
				return zero, err
			}
			// A probe from before a reboot must finish before the new generation can probe.
			if probe.target != target {
				continue
			}
			response, err = probe.response, probe.err
		}
		return c.clone(response), err
	}
}

func (c *runtimeRPCCache[T]) lookup(ctx context.Context, s *DaemonRPCService, key db.GetRuntimeParams, target protocol.RuntimeTarget, refresh bool) (T, *runtimeRPCProbe[T]) {
	var zero T
	c.mu.Lock()
	defer c.mu.Unlock()
	now := s.now()
	for key, snapshot := range c.snapshots {
		if now.Sub(snapshot.fetchedAt) >= runtimeRPCCacheServeFor {
			delete(c.snapshots, key)
		}
	}
	snapshot, exists := c.snapshots[key]
	usable := !refresh && exists && snapshot.generation == target.Generation
	if usable && now.Sub(snapshot.fetchedAt) < runtimeRPCCacheFreshFor {
		return snapshot.response, nil
	}
	probe := c.inFlight[key]
	if probe == nil {
		probe = &runtimeRPCProbe[T]{target: target, refresh: refresh, done: make(chan struct{})}
		c.inFlight[key] = probe
		c.probes.Add(1)
		go c.refresh(context.WithoutCancel(ctx), s, key, probe)
	}
	if usable {
		return snapshot.response, nil
	}
	return zero, probe
}

func (c *runtimeRPCCache[T]) refresh(ctx context.Context, s *DaemonRPCService, key db.GetRuntimeParams, probe *runtimeRPCProbe[T]) {
	defer c.probes.Done()
	ctx, cancel := context.WithTimeout(ctx, daemonRPCTimeout)
	defer cancel()
	probe.response, probe.err = c.probe(ctx, s, probe.target, probe.refresh)
	if errors.Is(probe.err, context.DeadlineExceeded) {
		probe.err = ErrRPCTimeout
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case probe.err == nil:
		c.snapshots[key] = runtimeRPCSnapshot[T]{probe.target.Generation, s.now(), probe.response}
	case errors.Is(probe.err, ErrRuntimeNotFound):
		delete(c.snapshots, key)
	}
	delete(c.inFlight, key)
	close(probe.done)
}
