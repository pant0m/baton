package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/daemonws"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

const (
	runtimeModelsFreshFor = time.Minute
	runtimeModelsServeFor = 24 * time.Hour
)

type runtimeModelsSnapshot struct {
	generation int64
	fetchedAt  time.Time
	response   protocol.ListModelsResponse
}

type runtimeModelsProbe struct {
	target   daemonws.Target
	done     chan struct{}
	response protocol.ListModelsResponse
	err      error
}

type runtimeModelsCache struct {
	mu        sync.Mutex
	snapshots map[db.GetRuntimeParams]runtimeModelsSnapshot
	inFlight  map[db.GetRuntimeParams]*runtimeModelsProbe
	probes    sync.WaitGroup
}

func newRuntimeModelsCache() runtimeModelsCache {
	return runtimeModelsCache{
		snapshots: make(map[db.GetRuntimeParams]runtimeModelsSnapshot),
		inFlight:  make(map[db.GetRuntimeParams]*runtimeModelsProbe),
	}
}

func (s *DaemonRPCService) RuntimeModels(ctx context.Context, wsID, runtimeID uuid.UUID, refresh bool) (protocol.ListModelsResponse, error) {
	key := db.GetRuntimeParams{WorkspaceID: wsID, ID: runtimeID}
	for {
		target, err := s.onlineDaemonTarget(ctx, key)
		if err != nil {
			if errors.Is(err, ErrRuntimeNotFound) {
				s.models.mu.Lock()
				delete(s.models.snapshots, key)
				s.models.mu.Unlock()
			}
			return protocol.ListModelsResponse{}, err
		}
		if !s.hub.IsConnected(target) {
			return protocol.ListModelsResponse{}, daemonws.ErrRuntimeOffline
		}
		response, probe := s.lookupRuntimeModels(ctx, key, target, refresh)
		if probe != nil {
			select {
			case <-ctx.Done():
				return protocol.ListModelsResponse{}, ctx.Err()
			case <-probe.done:
			}
			if err := ctx.Err(); err != nil {
				return protocol.ListModelsResponse{}, err
			}
			// A probe from before a reboot must finish before the new generation can probe.
			if probe.target != target {
				continue
			}
			response, err = probe.response, probe.err
		}
		response.Models = slices.Clone(response.Models)
		return response, err
	}
}

func (s *DaemonRPCService) lookupRuntimeModels(ctx context.Context, key db.GetRuntimeParams, target daemonws.Target, refresh bool) (protocol.ListModelsResponse, *runtimeModelsProbe) {
	cache := &s.models
	cache.mu.Lock()
	defer cache.mu.Unlock()
	now := s.now()
	for key, snapshot := range cache.snapshots {
		if now.Sub(snapshot.fetchedAt) >= runtimeModelsServeFor {
			delete(cache.snapshots, key)
		}
	}
	snapshot, exists := cache.snapshots[key]
	usable := !refresh && exists && snapshot.generation == target.Generation
	if usable && now.Sub(snapshot.fetchedAt) < runtimeModelsFreshFor {
		return snapshot.response, nil
	}
	probe := cache.inFlight[key]
	if probe == nil {
		probe = &runtimeModelsProbe{target: target, done: make(chan struct{})}
		cache.inFlight[key] = probe
		cache.probes.Add(1)
		go s.refreshRuntimeModels(context.WithoutCancel(ctx), key, probe)
	}
	if usable {
		return snapshot.response, nil
	}
	return protocol.ListModelsResponse{}, probe
}

func (s *DaemonRPCService) refreshRuntimeModels(ctx context.Context, key db.GetRuntimeParams, probe *runtimeModelsProbe) {
	cache := &s.models
	defer cache.probes.Done()
	ctx, cancel := context.WithTimeout(ctx, daemonRPCTimeout)
	defer cancel()
	probe.response, probe.err = s.probeRuntimeModels(ctx, probe.target)
	if errors.Is(probe.err, context.DeadlineExceeded) {
		probe.err = daemonws.ErrRPCTimeout
	}

	cache.mu.Lock()
	defer cache.mu.Unlock()
	switch {
	case probe.err == nil:
		cache.snapshots[key] = runtimeModelsSnapshot{probe.target.Generation, s.now(), probe.response}
	case errors.Is(probe.err, ErrRuntimeNotFound):
		delete(cache.snapshots, key)
	}
	delete(cache.inFlight, key)
	close(probe.done)
}

func (s *DaemonRPCService) probeRuntimeModels(ctx context.Context, target daemonws.Target) (protocol.ListModelsResponse, error) {
	out, err := callDaemonTarget[protocol.ListModelsResponse](ctx, s, target, protocol.RPCListModels, nil, daemonRPCTimeout)
	if err != nil {
		return out, err
	}
	for _, model := range out.Models {
		if strings.TrimSpace(model.ID) == "" {
			return protocol.ListModelsResponse{}, ErrInvalidDaemonResponse
		}
	}
	if out.Models == nil {
		out.Models = []protocol.RuntimeModel{}
	}
	return out, nil
}
