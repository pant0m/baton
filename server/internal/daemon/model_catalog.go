package daemon

import (
	"context"
	"sync"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
)

// A model list changes only when the CLI is upgraded, signed in to another account or
// reconfigured, while listing can take seconds (Claude Code starts a whole session for it).
// Ten minutes keeps runs and the model picker from starting the CLI again and again, yet shows
// such a change soon; the refresh button skips the cache at once. Until the maximum age a
// stale list still answers at once while one background discovery replaces it, so a run never
// waits for discovery once a list exists. A list nobody asked for in six hours is dropped
// rather than trusted. After a failed discovery, run checks treat the list as unknown for a
// minute instead of starting the CLI before every run.
const (
	modelCatalogFreshFor         = 10 * time.Minute
	modelCatalogMaxAge           = 6 * time.Hour
	modelCatalogFailureBackoff   = time.Minute
	modelCatalogDiscoveryTimeout = 15 * time.Second
)

// modelCatalog keeps one runtime's ListModels answer in memory.
type modelCatalog struct {
	adapter   agent.Adapter
	configDir string
	now       func() time.Time

	mu        sync.Mutex
	answer    protocol.ListModelsResponse
	fetchedAt time.Time // zero while no answer is kept
	probe     *catalogProbe
	failedAt  time.Time
	probes    sync.WaitGroup
}

type catalogProbe struct {
	done      chan struct{}
	answer    protocol.ListModelsResponse
	err       error
	fetchedAt time.Time
}

func newModelCatalog(adapter agent.Adapter, localUserConfigDir string) *modelCatalog {
	return &modelCatalog{adapter: adapter, configDir: localUserConfigDir, now: time.Now}
}

// Get returns the cached list, or waits for a discovery when none is kept or refresh is set.
// A failed or empty discovery is returned to the caller but never kept.
func (c *modelCatalog) Get(ctx context.Context, refresh bool) (protocol.ListModelsResponse, error) {
	answer, _, err := c.get(ctx, refresh, false)
	return answer, err
}

// get also reports when the returned list was discovered. With skipAfterFailure it answers
// unknown instead of waiting while a recent discovery failed and no list is kept.
func (c *modelCatalog) get(ctx context.Context, refresh, skipAfterFailure bool) (protocol.ListModelsResponse, time.Time, error) {
	c.mu.Lock()
	now := c.now()
	if !c.fetchedAt.IsZero() && now.Sub(c.fetchedAt) >= modelCatalogMaxAge {
		c.answer, c.fetchedAt = protocol.ListModelsResponse{}, time.Time{}
	}
	if !refresh && !c.fetchedAt.IsZero() {
		answer, fetchedAt := cloneModels(c.answer), c.fetchedAt
		if now.Sub(fetchedAt) >= modelCatalogFreshFor {
			c.startProbeLocked()
		}
		c.mu.Unlock()
		return answer, fetchedAt, nil
	}
	if !refresh && skipAfterFailure && c.probe == nil && !c.failedAt.IsZero() && now.Sub(c.failedAt) < modelCatalogFailureBackoff {
		c.mu.Unlock()
		return protocol.ListModelsResponse{}, time.Time{}, nil
	}
	probe := c.startProbeLocked()
	c.mu.Unlock()
	select {
	case <-probe.done:
		return cloneModels(probe.answer), probe.fetchedAt, probe.err
	case <-ctx.Done():
		return protocol.ListModelsResponse{}, time.Time{}, ctx.Err()
	}
}

// startProbeLocked starts one discovery, or returns the one already running. It runs on its own
// deadline so a caller that gives up does not cancel it for the others.
func (c *modelCatalog) startProbeLocked() *catalogProbe {
	if c.probe != nil {
		return c.probe
	}
	probe := &catalogProbe{done: make(chan struct{})}
	c.probe = probe
	c.probes.Add(1)
	go func() {
		defer c.probes.Done()
		ctx, cancel := context.WithTimeout(context.Background(), modelCatalogDiscoveryTimeout)
		defer cancel()
		probe.answer, probe.err = c.adapter.ListModels(ctx, agent.ListModelsOptions{LocalUserConfigDir: c.configDir, Timeout: modelCatalogDiscoveryTimeout})
		c.mu.Lock()
		probe.fetchedAt = c.now()
		switch {
		case probe.err == nil && len(probe.answer.Models) > 0:
			c.answer, c.fetchedAt, c.failedAt = cloneModels(probe.answer), probe.fetchedAt, time.Time{}
		default:
			c.failedAt = probe.fetchedAt
		}
		c.probe = nil
		c.mu.Unlock()
		close(probe.done)
	}()
	return probe
}

// wait returns once no discovery is running; tests use it.
func (c *modelCatalog) wait() { c.probes.Wait() }

// checkRun compares a run's model and thinking level with this runtime's list. It refuses only
// with a list the CLI itself answered for this kind of run; an unknown list lets the run start.
func (c *modelCatalog) checkRun(ctx context.Context, model, level string, envVars map[string]string) error {
	checker, ok := c.adapter.(agent.ModelChecker)
	if !ok {
		return nil
	}
	cliModel, cliLevel, ok := checker.ModelCheckForm(model, level, envVars)
	if !ok || cliModel == "" && cliLevel == "" {
		return nil
	}
	answer, fetchedAt, err := c.get(ctx, false, true)
	if err != nil {
		return nil
	}
	refusal := agent.CheckModel(answer, cliModel, cliLevel)
	if refusal != nil && c.now().Sub(fetchedAt) >= modelCatalogFreshFor {
		// A stale list may predate a CLI upgrade; only a fresh one refuses a run.
		if answer, _, err = c.get(ctx, true, false); err != nil {
			return nil
		}
		refusal = agent.CheckModel(answer, cliModel, cliLevel)
	}
	return refusal
}

func cloneModels(in protocol.ListModelsResponse) protocol.ListModelsResponse {
	out := in
	if in.Models != nil {
		out.Models = make([]protocol.RuntimeModel, len(in.Models))
		for i, m := range in.Models {
			m.ThinkingLevels = append([]string(nil), m.ThinkingLevels...)
			out.Models[i] = m
		}
	}
	if in.Unavailable != nil {
		out.Unavailable = append([]protocol.UnavailableModel(nil), in.Unavailable...)
	}
	return out
}
