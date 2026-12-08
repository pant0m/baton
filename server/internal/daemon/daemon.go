package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/catalog"
	"baton/server/pkg/agent/warmpool"
	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

type Config struct {
	APIURL, PAT, WorkspaceID                                string
	DataDir, MachineName, BrowseRoot                        string
	MaxConcurrency                                          int
	AllowFileGitURLs                                        bool
	SkillScanDirs                                           []string
	LocalUserConfigDir                                      string
	WSHeartbeatInterval, RunHeartbeatInterval, PollInterval time.Duration
	Log                                                     io.Writer
	// Binaries overrides the executable of an engine kind from agent.Engines.
	Binaries map[string]string
	// DockerBinary optionally overrides the docker executable used for docker_worktree sandboxes.
	DockerBinary string
	// CLIs selects runtime kinds from agent.Engines. When empty, only kinds
	// with a binary override run, or every kind when no override is set.
	CLIs []string
	// CheckUpdate, when set, runs every UpdateInterval. Returning a non-empty
	// version signals that an updated binary has been verified and installed on
	// disk, so the daemon drains active runs and returns ErrRestartForUpdate.
	UpdateInterval time.Duration
	CheckUpdate    func(ctx context.Context) (string, error)
	// AllWorkspaces enables account-level multi-workspace mode, discovering
	// workspaces via GET /api/me and running an independent worker per workspace.
	AllWorkspaces bool
	// WorkspaceSyncInterval controls how often multi-workspace mode polls
	// GET /api/me for added or removed workspaces (default 30s).
	WorkspaceSyncInterval time.Duration
	// EnableRuntimeProfiles explicitly toggles custom runtime profile discovery.
	// When nil, profiles are fetched automatically unless Binaries restricts runtimes.
	EnableRuntimeProfiles *bool
	// ArtifactGCInterval overrides how often idle worktree build-artifact GC sweeps run.
	ArtifactGCInterval time.Duration
}

// ErrRestartForUpdate signals that an updated executable is in place and all
// active runs have finished, so the caller may re-exec into the new binary.
var ErrRestartForUpdate = errors.New("restart daemon for update")

type cachedSteerOutcome struct {
	status        string
	failureReason string
	acked         bool
}

type queuedSteer struct {
	runID   uuid.UUID
	inputID uuid.UUID
	text    string
}

type activeRun struct {
	cancel context.CancelFunc

	mu                 sync.Mutex
	session            agent.SteerableSession
	sessionReady       chan struct{}
	readyClosed        bool
	deliveryCtx        context.Context
	stopOnFence        func(error)
	redact             func(string) string
	fenceErr           error
	inFlight           map[uuid.UUID]struct{}
	outcomes           map[uuid.UUID]cachedSteerOutcome
	outcomeOrder       []uuid.UUID
	steerQueue         []queuedSteer
	steerNotify        chan struct{}
	steerWorkerStarted bool
	closed             bool
	wg                 sync.WaitGroup
}

func newActiveRun(cancel context.CancelFunc) *activeRun {
	return &activeRun{
		cancel:       cancel,
		sessionReady: make(chan struct{}),
		inFlight:     make(map[uuid.UUID]struct{}),
		outcomes:     make(map[uuid.UUID]cachedSteerOutcome),
		steerNotify:  make(chan struct{}, 1),
	}
}

func (ar *activeRun) attachSession(ss agent.SteerableSession, deliveryCtx context.Context, stopOnFence func(error), redact func(string) string) {
	ar.mu.Lock()
	defer ar.mu.Unlock()
	ar.session = ss
	ar.deliveryCtx = deliveryCtx
	ar.stopOnFence = stopOnFence
	ar.redact = redact
	if !ar.readyClosed {
		ar.readyClosed = true
		close(ar.sessionReady)
	}
}

func (ar *activeRun) closeSessionReady() {
	ar.mu.Lock()
	defer ar.mu.Unlock()
	if !ar.readyClosed {
		ar.readyClosed = true
		close(ar.sessionReady)
	}
}

func (ar *activeRun) recordFence(err error) {
	ar.mu.Lock()
	defer ar.mu.Unlock()
	if ar.fenceErr == nil {
		ar.fenceErr = err
	}
}

func (ar *activeRun) recordOutcome(inputID uuid.UUID, outcome cachedSteerOutcome) {
	ar.mu.Lock()
	defer ar.mu.Unlock()
	if _, exists := ar.outcomes[inputID]; !exists {
		ar.outcomeOrder = append(ar.outcomeOrder, inputID)
	}
	ar.outcomes[inputID] = outcome
}

func (ar *activeRun) markOutcomeAcked(inputID uuid.UUID) {
	ar.mu.Lock()
	defer ar.mu.Unlock()
	if outcome, exists := ar.outcomes[inputID]; exists {
		outcome.acked = true
		ar.outcomes[inputID] = outcome
	}
}

type pendingSteerAck struct {
	id      uuid.UUID
	outcome cachedSteerOutcome
}

func (ar *activeRun) unackedOutcomes() []pendingSteerAck {
	ar.mu.Lock()
	defer ar.mu.Unlock()
	var pending []pendingSteerAck
	for _, id := range ar.outcomeOrder {
		if outcome, ok := ar.outcomes[id]; ok && !outcome.acked {
			pending = append(pending, pendingSteerAck{id: id, outcome: outcome})
		}
	}
	return pending
}

func (ar *activeRun) clearQueuedSteers() {
	ar.mu.Lock()
	defer ar.mu.Unlock()
	for _, item := range ar.steerQueue {
		delete(ar.inFlight, item.inputID)
	}
	ar.steerQueue = nil
}

func (ar *activeRun) closeAndWait() error {
	ar.mu.Lock()
	ar.closed = true
	if !ar.readyClosed {
		ar.readyClosed = true
		close(ar.sessionReady)
	}
	select {
	case ar.steerNotify <- struct{}{}:
	default:
	}
	ar.mu.Unlock()
	ar.wg.Wait()
	ar.mu.Lock()
	defer ar.mu.Unlock()
	return ar.fenceErr
}

type daemon struct {
	cfg        Config
	client     *Client
	runtime    protocol.RegisteredRuntime
	adapter    agent.Adapter
	rpc        *rpcHandler
	rpcSlots   chan struct{}
	rpcWorkers sync.WaitGroup
	// locks serializes directories across all runtimes of one daemon.
	locks    *DirLocks
	skills   SkillManager
	warmPool *warmpool.Pool
	wakeup   chan struct{}
	draining *atomic.Bool
	// activity is shared by every runtime worker of the daemon process.
	activity              *runActivity
	mu                    sync.Mutex
	active                map[uuid.UUID]*activeRun
	logMu                 sync.Mutex
	missingChiefSkillOnce sync.Once
}

func (d *daemon) isDraining() bool {
	return d.draining != nil && d.draining.Load()
}

func prepareCommonConfig(cfg Config) (Config, error) {
	if cfg.MaxConcurrency < 1 || cfg.MaxConcurrency > 16 {
		return Config{}, errors.New("daemon max concurrency must be between 1 and 16")
	}
	if !strings.HasPrefix(cfg.PAT, "bat_") || strings.HasPrefix(cfg.PAT, "bat_run_") {
		return Config{}, errors.New("daemon requires a personal access token and workspace ID")
	}
	var err error
	cfg.DataDir, err = canonicalPath(cfg.DataDir)
	if err != nil {
		return Config{}, err
	}
	cfg.BrowseRoot, err = canonicalPath(cfg.BrowseRoot)
	if err != nil {
		return Config{}, err
	}
	browse, err := os.OpenRoot(cfg.BrowseRoot)
	if err != nil {
		return Config{}, fmt.Errorf("open daemon browse root: %w", err)
	}
	browse.Close()
	if cfg.SkillScanDirs == nil {
		home, err := os.UserHomeDir()
		if err != nil {
			return Config{}, err
		}
		cfg.SkillScanDirs = agent.DefaultSkillScanDirs(home)
	}
	if cfg.Log == nil {
		cfg.Log = io.Discard
	}
	if _, ok := cfg.Log.(*syncWriter); !ok {
		// Runtime workers share one log stream.
		cfg.Log = &syncWriter{w: cfg.Log}
	}
	if cfg.WSHeartbeatInterval <= 0 {
		cfg.WSHeartbeatInterval = 15 * time.Second
	}
	if cfg.RunHeartbeatInterval <= 0 {
		cfg.RunHeartbeatInterval = 15 * time.Second
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = 30 * time.Second
	}
	if cfg.WorkspaceSyncInterval <= 0 {
		cfg.WorkspaceSyncInterval = 30 * time.Second
	}
	return cfg, nil
}

func probeAvailableAdapters(ctx context.Context, cfg Config, redactor *agent.Redactor) ([]agent.Adapter, []agent.ProbeInfo, error) {
	adapters, err := resolveAdapters(cfg)
	if err != nil {
		return nil, nil, err
	}
	type probeOutcome struct {
		probe agent.ProbeInfo
		err   error
	}
	outcomes := make([]probeOutcome, len(adapters))
	var probeWG sync.WaitGroup
	for i, adapter := range adapters {
		probeWG.Go(func() {
			probe, probeErr := adapter.Probe(ctx)
			if probeErr == nil && !probe.Available {
				probeErr = fmt.Errorf("%s CLI reported it is unavailable", adapter.Kind())
			}
			outcomes[i] = probeOutcome{probe: probe, err: probeErr}
		})
	}
	probeWG.Wait()
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	var available []agent.Adapter
	var probes []agent.ProbeInfo
	var probeErrs []error
	for i, adapter := range adapters {
		res := outcomes[i]
		if res.err != nil {
			probeErrs = append(probeErrs, res.err)
			if len(adapters) > 1 {
				msg := fmt.Sprintf("skipping %s runtime: %v", adapter.Kind(), res.err)
				if redactor != nil {
					msg = redactor.RedactString(msg)
				}
				fmt.Fprintln(cfg.Log, msg)
			}
			continue
		}
		res.probe.CLIKind = adapter.Kind()
		available = append(available, adapter)
		probes = append(probes, res.probe)
	}
	if len(available) == 0 {
		if len(probeErrs) == 1 {
			return nil, nil, probeErrs[0]
		}
		return nil, nil, fmt.Errorf("no agent CLI is available: %w", errors.Join(probeErrs...))
	}
	var checks sync.WaitGroup
	for i, adapter := range available {
		checks.Go(func() {
			probes[i].ProviderStatus = probeProviderReadiness(ctx, adapter, cfg.LocalUserConfigDir)
		})
	}
	checks.Wait()
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	return available, probes, nil
}

func probeProviderReadiness(ctx context.Context, adapter agent.Adapter, configDir string) string {
	const timeout = 2 * time.Second
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	resp, err := adapter.ProviderStatus(ctx, agent.ProviderStatusOptions{LocalUserConfigDir: configDir, Timeout: timeout})
	if err != nil || ctx.Err() != nil || len(resp.Providers) == 0 {
		return ""
	}
	for _, provider := range resp.Providers {
		if provider.Status == "ready" {
			return "ready"
		}
	}
	return "not_ready"
}

func probeAvailableAdaptersWithProfiles(
	ctx context.Context,
	cfg Config,
	client *Client,
	id identity,
) ([]agent.Adapter, []agent.ProbeInfo, error) {
	var redactor *agent.Redactor
	if client != nil {
		redactor = client.redactor
	}
	builtInAdapters, builtInProbes, builtInErr := probeAvailableAdapters(ctx, cfg, redactor)
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	existing := make(map[string]bool, len(builtInProbes))
	for _, p := range builtInProbes {
		existing[p.CLIKind] = true
	}
	profAdapters, profProbes, profErr := probeRuntimeProfiles(ctx, cfg, client, id, existing)
	if profErr != nil {
		return nil, nil, profErr
	}
	allAdapters := append(slices.Clone(builtInAdapters), profAdapters...)
	allProbes := append(slices.Clone(builtInProbes), profProbes...)
	if len(allAdapters) == 0 {
		if builtInErr != nil {
			return nil, nil, builtInErr
		}
		return nil, nil, errors.New("no agent CLI is available")
	}
	return allAdapters, allProbes, nil
}

func newWorkspaceEnvironmentManager(client *Client, logFn func(error)) *EnvironmentManager {
	var redactor *agent.Redactor
	if client != nil {
		redactor = client.redactor
	}
	return NewEnvironmentManager(redactor, func(ctx context.Context, runtimeID uuid.UUID, generation int64, snap protocol.IssueEnvironmentSnapshot) {
		if client == nil || snap.IssueID == uuid.Nil {
			return
		}
		err := client.ReportIssueEnvironment(ctx, snap.IssueID, protocol.ReportIssueEnvironmentRequest{
			RuntimeID:   runtimeID,
			Generation:  generation,
			Environment: snap,
		})
		if err != nil && logFn != nil && ctx.Err() == nil {
			logFn(fmt.Errorf("report issue environment %s: %w", snap.LocalKey, err))
		}
	})
}

func runWorkspace(ctx context.Context, cfg Config, locks *DirLocks) error {
	if strings.TrimSpace(cfg.WorkspaceID) == "" {
		return errors.New("daemon requires a personal access token and workspace ID")
	}
	var err error
	cfg, err = prepareCommonConfig(cfg)
	if err != nil {
		return err
	}
	if locks == nil {
		locks = &DirLocks{}
	}
	id, err := loadIdentity(cfg.DataDir)
	if err != nil {
		return fmt.Errorf("load daemon identity: %w", err)
	}
	client, err := newClient(cfg, id.DaemonSecret)
	if err != nil {
		return err
	}
	available, probes, err := probeAvailableAdapters(ctx, cfg, client.redactor)
	if err != nil && !shouldResolveRuntimeProfiles(cfg) {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	var draining atomic.Bool
	return runWorkspaceWithEnv(ctx, cfg, id, available, probes, locks, SkillManager{DataDir: cfg.DataDir}, &draining, nil, nil)
}

func runWorkspaceWithEnv(
	ctx context.Context,
	cfg Config,
	id identity,
	available []agent.Adapter,
	probes []agent.ProbeInfo,
	locks *DirLocks,
	skills SkillManager,
	draining *atomic.Bool,
	activity *runActivity,
	onDaemons func([]*daemon),
) error {
	client, err := newClient(cfg, id.DaemonSecret)
	if err != nil {
		return err
	}
	existing := make(map[string]bool, len(probes))
	for _, p := range probes {
		existing[p.CLIKind] = true
	}
	profAdapters, profProbes, profErr := probeRuntimeProfiles(ctx, cfg, client, id, existing)
	if profErr != nil {
		if ctx.Err() != nil {
			return nil
		}
		return profErr
	}
	allAdapters := append(slices.Clone(available), profAdapters...)
	allProbes := append(slices.Clone(probes), profProbes...)
	if len(allAdapters) == 0 {
		return errors.New("no agent CLI is available")
	}
	runtimes, err := registerAll(ctx, client, cfg, id, allProbes)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	envMgr := newWorkspaceEnvironmentManager(client, func(err error) {
		if err != nil && cfg.Log != nil {
			fmt.Fprintln(cfg.Log, client.redactor.RedactString(err.Error()))
		}
	})
	defer envMgr.Close()
	daemons := make([]*daemon, 0, len(allAdapters))
	errs := make(chan error, len(allAdapters))
	for i, adapter := range allAdapters {
		d := &daemon{cfg: cfg, client: client, runtime: runtimes[i], adapter: adapter, skills: skills, locks: locks,
			wakeup: make(chan struct{}, 1), draining: draining, rpcSlots: make(chan struct{}, 4), activity: activity,
			active: make(map[uuid.UUID]*activeRun),
			rpc:    &rpcHandler{cfg: cfg, adapter: adapter, runtime: runtimes[i], envs: envMgr, models: newModelCatalog(adapter, cfg.LocalUserConfigDir)}}
		d.rpc.log = d.log
		daemons = append(daemons, d)
	}
	if onDaemons != nil {
		onDaemons(daemons)
	}
	for _, d := range daemons {
		go func() {
			err := d.loop(wctx)
			if err != nil {
				cancel()
			}
			errs <- err
		}()
	}
	var first error
	for range allAdapters {
		if err := <-errs; err != nil && first == nil {
			first = err
		}
	}
	return first
}

func Run(ctx context.Context, cfg Config) error {
	if cfg.AllWorkspaces {
		return RunMultiWorkspace(ctx, cfg)
	}
	if cfg.MaxConcurrency < 1 || cfg.MaxConcurrency > 16 {
		return errors.New("daemon max concurrency must be between 1 and 16")
	}
	if !strings.HasPrefix(cfg.PAT, "bat_") || strings.HasPrefix(cfg.PAT, "bat_run_") || strings.TrimSpace(cfg.WorkspaceID) == "" {
		return errors.New("daemon requires a personal access token and workspace ID")
	}
	var err error
	cfg, err = prepareCommonConfig(cfg)
	if err != nil {
		return err
	}
	lock, err := lockDaemon(cfg.DataDir)
	if err != nil {
		return err
	}
	defer lock.Close()
	activity, err := startRunActivity(cfg.DataDir, os.Getpid(), time.Now, cfg.Log)
	if err != nil {
		return err
	}
	defer activity.close()
	skills := SkillManager{DataDir: cfg.DataDir}
	if err := skills.sweepStagedSkills(); err != nil {
		return fmt.Errorf("recover staged daemon skills: %w", err)
	}
	sweepStaleChatWorkdirs(cfg.DataDir, time.Now())
	id, err := loadIdentity(cfg.DataDir)
	if err != nil {
		return fmt.Errorf("load daemon identity: %w", err)
	}
	docker := cfg.DockerBinary
	if docker == "" {
		docker = "docker"
	}
	ctx, err = catalog.RecoverInstallation(ctx, id.MachineID, cfg.DataDir, docker)
	if err != nil {
		return err
	}
	client, err := newClient(cfg, id.DaemonSecret)
	if err != nil {
		return err
	}
	available, probes, err := probeAvailableAdaptersWithProfiles(ctx, cfg, client, id)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	runtimes, err := registerAll(ctx, client, cfg, id, probes)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	locks := &DirLocks{}
	envMgr := newWorkspaceEnvironmentManager(client, func(err error) {
		if err != nil && cfg.Log != nil {
			fmt.Fprintln(cfg.Log, client.redactor.RedactString(err.Error()))
		}
	})
	defer envMgr.Close()
	gcDone := startArtifactGCLoop(ctx, ArtifactGCConfig{
		DataDir:      cfg.DataDir,
		Locks:        locks,
		Environments: envMgr,
		Log:          cfg.Log,
		Redactor:     client.redactor,
	}, cfg.ArtifactGCInterval)
	defer func() { <-gcDone }()
	var draining, restartForUpdate atomic.Bool
	daemons := make([]*daemon, 0, len(available))
	errs := make(chan error, len(available))
	for i, adapter := range available {
		d := &daemon{cfg: cfg, client: client, runtime: runtimes[i], adapter: adapter, skills: skills, locks: locks,
			wakeup: make(chan struct{}, 1), draining: &draining, rpcSlots: make(chan struct{}, 4), activity: activity,
			active: make(map[uuid.UUID]*activeRun),
			rpc:    &rpcHandler{cfg: cfg, adapter: adapter, runtime: runtimes[i], envs: envMgr, models: newModelCatalog(adapter, cfg.LocalUserConfigDir)}}
		d.rpc.log = d.log
		daemons = append(daemons, d)
	}
	for _, d := range daemons {
		go func() {
			err := d.loop(ctx)
			if err != nil {
				cancel()
			}
			errs <- err
		}()
	}
	updateDone := make(chan struct{})
	if cfg.CheckUpdate != nil {
		interval := cfg.UpdateInterval
		if interval <= 0 {
			interval = 30 * time.Minute
		}
		go func() {
			defer close(updateDone)
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
				nextVersion, updateErr := cfg.CheckUpdate(ctx)
				if updateErr != nil {
					if ctx.Err() == nil {
						fmt.Fprintln(cfg.Log, client.redactor.RedactString(fmt.Sprintf("auto-update check failed: %v", updateErr)))
					}
					continue
				}
				if nextVersion == "" {
					continue
				}
				draining.Store(true)
				drainTicker := time.NewTicker(50 * time.Millisecond)
				for {
					busy := false
					for _, d := range daemons {
						if len(d.activeIDs()) > 0 {
							busy = true
							break
						}
					}
					if !busy {
						break
					}
					select {
					case <-ctx.Done():
						drainTicker.Stop()
						return
					case <-drainTicker.C:
					}
				}
				drainTicker.Stop()
				fmt.Fprintln(cfg.Log, client.redactor.RedactString(fmt.Sprintf("auto-update to %s ready; restarting idle daemon", nextVersion)))
				restartForUpdate.Store(true)
				cancel()
				return
			}
		}()
	} else {
		close(updateDone)
	}
	var first error
	for range available {
		if err := <-errs; err != nil && first == nil {
			first = err
		}
	}
	<-updateDone
	if first == nil && restartForUpdate.Load() {
		return ErrRestartForUpdate
	}
	return first
}

type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

// resolveAdapters selects the runtimes to probe. Explicit CLIs win; otherwise
// binary overrides restrict the set, and with neither every engine is tried.
func resolveAdapters(cfg Config) ([]agent.Adapter, error) {
	engines := agent.Engines()
	binaries := make(map[string]string, len(cfg.Binaries))
	for kind, binary := range cfg.Binaries {
		if _, known := agent.LookupEngine(kind); !known {
			return nil, fmt.Errorf("unknown agent CLI %q for a binary override; expected %s", kind, strings.Join(agent.EngineKinds(), ", "))
		}
		if binary != "" && strings.ContainsRune(binary, os.PathSeparator) {
			abs, err := filepath.Abs(binary)
			if err != nil {
				return nil, err
			}
			binary = abs
		}
		if binary != "" {
			binaries[kind] = binary
		}
	}
	var kinds []string
	switch {
	case len(cfg.CLIs) > 0:
		seen := make(map[string]bool)
		hasProfile := false
		for _, raw := range cfg.CLIs {
			kind := strings.ToLower(strings.TrimSpace(raw))
			if kind == "" {
				continue
			}
			if strings.HasPrefix(kind, runtimeProfilePrefix) {
				hasProfile = true
				continue
			}
			if _, known := agent.LookupEngine(kind); !known {
				return nil, fmt.Errorf("unknown agent CLI %q; expected %s", raw, strings.Join(agent.EngineKinds(), ", "))
			}
			if !seen[kind] {
				seen[kind] = true
				kinds = append(kinds, kind)
			}
		}
		if len(kinds) == 0 && !hasProfile {
			return nil, errors.New("no agent CLI selected")
		}
	case len(binaries) > 0:
		for _, engine := range engines {
			if binaries[engine.Kind] != "" {
				kinds = append(kinds, engine.Kind)
			}
		}
	default:
		kinds = agent.EngineKinds()
	}
	adapters := make([]agent.Adapter, len(kinds))
	for i, kind := range kinds {
		adapter, err := catalog.New(kind, catalog.Options{Binary: binaries[kind], LocalUserConfigDir: cfg.LocalUserConfigDir})
		if err != nil {
			return nil, err
		}
		adapters[i] = adapter
	}
	return adapters, nil
}

// registerAll registers every probed runtime in one request and returns the
// registrations in probe order.
func registerAll(ctx context.Context, client *Client, cfg Config, id identity, probes []agent.ProbeInfo) ([]protocol.RegisteredRuntime, error) {
	dockerSandbox := probeDockerSandbox(ctx, cfg)
	specs := make([]protocol.RegisterRuntimeSpec, len(probes))
	for i, probe := range probes {
		specs[i] = protocol.RegisterRuntimeSpec{
			CLIKind: probe.CLIKind, CLIVersion: probe.Version, MaxConcurrency: cfg.MaxConcurrency,
			ProviderStatus: probe.ProviderStatus,
			Capabilities:   protocol.RuntimeCapabilities{LocalWorktree: true, MidRunInput: probe.MidRunInput, DockerSandbox: dockerSandbox},
		}
	}
	expectedGen := id.LastGeneration
	if cfg.AllWorkspaces {
		expectedGen = loadWorkspaceGeneration(cfg.DataDir, cfg.WorkspaceID)
	}
	req := protocol.RegisterRequest{MachineID: id.MachineID, MachineName: cfg.MachineName, BootID: uuid.New(),
		DaemonSecret: id.DaemonSecret, ExpectedGeneration: expectedGen, Runtimes: specs}
	out, err := client.Register(ctx, req)
	var stale *apiError
	if errors.As(err, &stale) && stale.code == "stale_generation" {
		expected := stale.expectedGeneration
		if expected == nil {
			generation, lookupErr := client.currentGeneration(ctx, id.MachineID, "")
			if lookupErr != nil {
				return nil, fmt.Errorf("recover daemon registration generation: %w", lookupErr)
			}
			expected = &generation
		}
		req.ExpectedGeneration = expected
		out, err = client.Register(ctx, req)
	}
	if err != nil {
		return nil, fmt.Errorf("register daemon: %w", err)
	}
	runtimes, err := matchRuntimes(probes, out.Runtimes)
	if err != nil {
		return nil, err
	}
	var generation int64
	for i := range runtimes {
		runtimes[i].MachineID, runtimes[i].CLIKind = id.MachineID, probes[i].CLIKind
		generation = max(generation, runtimes[i].Generation)
	}
	if cfg.AllWorkspaces {
		if err := saveWorkspaceGeneration(cfg.DataDir, cfg.WorkspaceID, generation); err != nil {
			return nil, fmt.Errorf("save daemon generation: %w", err)
		}
	} else {
		id.LastGeneration = &generation
		if err := writeJSONAtomic(filepath.Join(cfg.DataDir, "identity.json"), id); err != nil {
			return nil, fmt.Errorf("save daemon generation: %w", err)
		}
	}
	return runtimes, nil
}

func probeDockerSandbox(ctx context.Context, cfg Config) bool {
	binary := strings.TrimSpace(cfg.DockerBinary)
	if binary == "" {
		if len(cfg.Binaries) > 0 {
			return false
		}
		binary = "docker"
	}
	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, binary, "info", "--format", "{{.ServerVersion}}")
	if out, err := cmd.Output(); err == nil && strings.TrimSpace(string(out)) != "" {
		return true
	}
	if ctx.Err() != nil {
		return false
	}
	verCtx, cancelVer := context.WithTimeout(ctx, 2*time.Second)
	defer cancelVer()
	verCmd := exec.CommandContext(verCtx, binary, "--version")
	out, err := verCmd.Output()
	return err == nil && strings.TrimSpace(string(out)) != ""
}

func (d *daemon) dockerBinary() string {
	if b := strings.TrimSpace(d.cfg.DockerBinary); b != "" {
		return b
	}
	return "docker"
}

// matchRuntimes pairs server registrations with probes by CLI kind, falling
// back to request order for responses that omit the kind.
func matchRuntimes(probes []agent.ProbeInfo, registered []protocol.RegisteredRuntime) ([]protocol.RegisteredRuntime, error) {
	invalid := errors.New("server returned an invalid daemon runtime")
	if len(registered) != len(probes) {
		return nil, invalid
	}
	out := make([]protocol.RegisteredRuntime, len(probes))
	filled := make([]bool, len(probes))
	for i, runtime := range registered {
		if runtime.ID == uuid.Nil || runtime.Generation < 1 {
			return nil, invalid
		}
		index := i
		if runtime.CLIKind != "" {
			index = slices.IndexFunc(probes, func(p agent.ProbeInfo) bool { return p.CLIKind == runtime.CLIKind })
		}
		if index < 0 || filled[index] {
			return nil, invalid
		}
		out[index], filled[index] = runtime, true
	}
	return out, nil
}

func (d *daemon) dirLocks() *DirLocks {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.locks == nil {
		d.locks = &DirLocks{}
	}
	return d.locks
}

func (d *daemon) wake() {
	select {
	case d.wakeup <- struct{}{}:
	default:
	}
}

func (d *daemon) activeIDs() []uuid.UUID {
	d.mu.Lock()
	defer d.mu.Unlock()
	ids := make([]uuid.UUID, 0, len(d.active))
	for id := range d.active {
		ids = append(ids, id)
	}
	return ids
}

func (d *daemon) cancelRun(id uuid.UUID) {
	d.mu.Lock()
	ar := d.active[id]
	d.mu.Unlock()
	if ar != nil && ar.cancel != nil {
		ar.cancel()
	}
}

// An engine that confirms an input only when it takes it up may sit through a tool call first.
var steerTakeUpTimeout = 2 * time.Minute

func steerWait(ss agent.SteerableSession) time.Duration {
	if deferred, ok := ss.(agent.DeferredSteerAck); ok && deferred.AcksSteerOnTakeUp() {
		return steerTakeUpTimeout
	}
	return steerAckTimeout
}

const (
	steerAckTimeout            = 15 * time.Second
	maxSteerFailureReasonBytes = 1024
	maxFinishRequestBytes      = 500 << 10
)

func (d *daemon) steerRun(runID, inputID uuid.UUID, text string) {
	if runID == uuid.Nil || inputID == uuid.Nil {
		return
	}
	d.mu.Lock()
	ar := d.active[runID]
	d.mu.Unlock()
	if ar == nil {
		return
	}
	ar.mu.Lock()
	if ar.closed {
		ar.mu.Unlock()
		return
	}
	if _, busy := ar.inFlight[inputID]; busy {
		ar.mu.Unlock()
		return
	}
	if cached, hasCached := ar.outcomes[inputID]; hasCached {
		if cached.acked {
			ar.mu.Unlock()
			return
		}
		ar.inFlight[inputID] = struct{}{}
		sessionReady := ar.sessionReady
		ar.wg.Add(1)
		ar.mu.Unlock()
		go d.ackCachedSteer(ar, runID, inputID, cached, sessionReady)
		return
	}
	ar.inFlight[inputID] = struct{}{}
	ar.steerQueue = append(ar.steerQueue, queuedSteer{runID: runID, inputID: inputID, text: text})
	if !ar.steerWorkerStarted {
		ar.steerWorkerStarted = true
		ar.wg.Add(1)
		go d.runSteerQueue(ar)
	}
	select {
	case ar.steerNotify <- struct{}{}:
	default:
	}
	ar.mu.Unlock()
}

func (d *daemon) runSteerQueue(ar *activeRun) {
	defer ar.wg.Done()
	<-ar.sessionReady

	ar.mu.Lock()
	ss := ar.session
	deliveryCtx := ar.deliveryCtx
	stopOnFence := ar.stopOnFence
	redact := ar.redact
	ar.mu.Unlock()
	if deliveryCtx == nil {
		ar.clearQueuedSteers()
		return
	}
	if ss != nil {
		select {
		case <-ss.Ready():
		case <-deliveryCtx.Done():
			ar.clearQueuedSteers()
			return
		}
	}

	for {
		ar.mu.Lock()
		if len(ar.steerQueue) == 0 {
			if ar.closed {
				ar.mu.Unlock()
				return
			}
			ar.mu.Unlock()
			select {
			case <-ar.steerNotify:
				continue
			case <-deliveryCtx.Done():
				ar.clearQueuedSteers()
				return
			}
		}
		item := ar.steerQueue[0]
		ar.steerQueue = ar.steerQueue[1:]
		ar.mu.Unlock()

		if deliveryCtx.Err() != nil {
			ar.mu.Lock()
			delete(ar.inFlight, item.inputID)
			ar.mu.Unlock()
			ar.clearQueuedSteers()
			return
		}

		var outcome cachedSteerOutcome
		if ss == nil {
			outcome = cachedSteerOutcome{
				status:        string(agent.SteerFailed),
				failureReason: "run session is not steerable",
			}
		} else {
			steerCtx, cancelSteer := context.WithTimeout(deliveryCtx, steerWait(ss))
			steerOutcome, steerErr := ss.Steer(steerCtx, item.inputID.String(), item.text)
			cancelSteer()
			reason := ""
			if steerErr != nil {
				if redact != nil {
					reason = redact(steerErr.Error())
				} else {
					reason = sanitizeRunText(steerErr.Error(), d.client.redactor)
				}
				reason = truncateUTF8(reason, maxSteerFailureReasonBytes)
			}
			outcome = cachedSteerOutcome{
				status:        string(steerOutcome),
				failureReason: reason,
			}
		}
		ar.recordOutcome(item.inputID, outcome)
		ar.wg.Add(1)
		go d.deliverSteerAck(ar, item.runID, item.inputID, outcome, deliveryCtx, stopOnFence)
	}
}

func (d *daemon) ackCachedSteer(ar *activeRun, runID, inputID uuid.UUID, outcome cachedSteerOutcome, sessionReady <-chan struct{}) {
	<-sessionReady
	ar.mu.Lock()
	deliveryCtx := ar.deliveryCtx
	stopOnFence := ar.stopOnFence
	ar.mu.Unlock()
	if deliveryCtx == nil {
		ar.mu.Lock()
		delete(ar.inFlight, inputID)
		ar.mu.Unlock()
		ar.wg.Done()
		return
	}
	d.deliverSteerAck(ar, runID, inputID, outcome, deliveryCtx, stopOnFence)
}

func (d *daemon) deliverSteerAck(ar *activeRun, runID, inputID uuid.UUID, outcome cachedSteerOutcome,
	deliveryCtx context.Context, stopOnFence func(error),
) {
	defer func() {
		ar.mu.Lock()
		delete(ar.inFlight, inputID)
		ar.mu.Unlock()
		ar.wg.Done()
	}()
	ackErr := d.sendSteerAck(deliveryCtx, ar, runID, inputID, outcome, stopOnFence)
	if ackErr != nil && !terminalRuntimeError(ackErr) && !serverRunEnded(ackErr) && deliveryCtx.Err() == nil {
		d.log(ackErr)
	}
}

func (d *daemon) sendSteerAck(ctx context.Context, ar *activeRun, runID, inputID uuid.UUID,
	outcome cachedSteerOutcome, stopOnFence func(error),
) error {
	ackErr := retryDelivery(ctx, func() error {
		_, err := d.client.AckRunInput(ctx, runID, inputID, protocol.AckRunInputRequest{
			RuntimeID:     d.runtime.ID,
			Generation:    d.runtime.Generation,
			Status:        outcome.status,
			FailureReason: outcome.failureReason,
		})
		return err
	})
	if ackErr == nil {
		ar.markOutcomeAcked(inputID)
		return nil
	}
	if terminalRuntimeError(ackErr) || serverRunEnded(ackErr) {
		ar.recordFence(ackErr)
		if stopOnFence != nil {
			stopOnFence(ackErr)
		}
	}
	return ackErr
}

func (d *daemon) flushUnackedSteers(ctx context.Context, ar *activeRun, runID uuid.UUID, stopOnFence func(error)) error {
	for _, pending := range ar.unackedOutcomes() {
		err := d.sendSteerAck(ctx, ar, runID, pending.id, pending.outcome, stopOnFence)
		if err != nil {
			if terminalRuntimeError(err) || serverRunEnded(err) {
				return err
			}
			d.log(fmt.Errorf("acknowledge run input %s (%s) before finish: %w", pending.id, pending.outcome.status, err))
		}
	}
	return nil
}

func (d *daemon) log(err error) {
	if err != nil && d.cfg.Log != nil {
		d.logMu.Lock()
		defer d.logMu.Unlock()
		fmt.Fprintln(d.cfg.Log, d.client.redactor.RedactString(err.Error()))
	}
}

func (d *daemon) getWarmPool() *warmpool.Pool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.warmPool
}

func (d *daemon) loop(parent context.Context) error {
	ctx, cancel := context.WithCancel(parent)
	socketDone := make(chan struct{})
	fatal := make(chan error, 1)
	fail := func(err error) {
		select {
		case fatal <- err:
		default:
		}
		cancel()
	}
	go func() {
		defer close(socketDone)
		if err := d.websocketLoop(ctx); err != nil && ctx.Err() == nil {
			fail(err)
		}
	}()
	var workers sync.WaitGroup
	defer func() {
		cancel()
		workers.Wait()
		<-socketDone
		d.rpcWorkers.Wait()
	}()
	poll := time.NewTicker(d.cfg.PollInterval)
	defer poll.Stop()
	d.wake()
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			continue
		case <-poll.C:
		case <-d.wakeup:
		}
		for ctx.Err() == nil && !d.isDraining() && len(d.activeIDs()) < d.cfg.MaxConcurrency {
			claimTime := time.Now()
			bundle, err := d.client.Claim(ctx, d.runtime.ID, d.runtime.Generation)
			if terminalRuntimeError(err) {
				fail(err)
				break
			}
			if err != nil || bundle == nil {
				if ctx.Err() == nil {
					d.log(err)
				}
				break
			}
			runCtx, runCancel := context.WithCancel(ctx)
			runID := bundle.Run.ID
			d.mu.Lock()
			if d.active == nil {
				d.active = make(map[uuid.UUID]*activeRun)
			}
			d.active[runID] = newActiveRun(runCancel)
			d.mu.Unlock()
			d.activity.add(1)
			workers.Go(func() {
				defer func() {
					runCancel()
					d.mu.Lock()
					delete(d.active, runID)
					d.mu.Unlock()
					d.activity.add(-1)
					d.wake()
				}()
				d.execute(ctx, runCtx, bundle, claimTime.Add(runLease), fail)
			})
		}
	}
	select {
	case err := <-fatal:
		return err
	default:
		return nil
	}
}

const (
	runLease       = 3 * time.Minute
	deliveryWindow = 30 * time.Second
)

var errLeaseExpired = errors.New("run lease expired locally")

func serverRunEnded(err error) bool {
	var api *apiError
	return errors.As(err, &api) && (api.status == 404 || api.status == 409 &&
		(api.code == "run_not_active" || api.code == "run_already_finished"))
}

func (d *daemon) renewLease(ctx context.Context, runID uuid.UUID, deadline time.Time, stopRun context.CancelCauseFunc, fail func(error)) {
	ticker := time.NewTicker(d.cfg.RunHeartbeatInterval)
	defer ticker.Stop()
	expiry := time.NewTimer(time.Until(deadline))
	defer expiry.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-expiry.C:
			stopRun(errLeaseExpired)
			return
		case <-ticker.C:
			requestTime := time.Now()
			reqCtx, cancel := context.WithDeadline(ctx, deadline)
			out, err := d.client.HeartbeatRun(reqCtx, runID, d.runtime.ID, d.runtime.Generation)
			cancel()
			if terminalRuntimeError(err) {
				fail(err)
				stopRun(err)
				return
			}
			if serverRunEnded(err) {
				stopRun(err)
				return
			}
			if ctx.Err() != nil {
				return
			}
			if !time.Now().Before(deadline) {
				stopRun(errLeaseExpired)
				return
			}
			if err == nil && out.RunID == runID && out.CancelRequested {
				stopRun(context.Canceled)
				return
			}
			if err == nil && out.RunID == runID &&
				(out.Status == "claimed" || out.Status == "running") && !out.LeaseUntil.IsZero() {
				deadline = out.LeaseUntil
				if latest := requestTime.Add(runLease); latest.Before(deadline) {
					deadline = latest
				}
				if !time.Now().Before(deadline) {
					stopRun(errLeaseExpired)
					return
				}
				expiry.Reset(time.Until(deadline))
				for _, inp := range out.PendingInputs {
					if inp.ID != uuid.Nil {
						d.steerRun(runID, inp.ID, inp.Text)
					}
				}
			} else {
				if err == nil {
					err = errors.New("invalid run heartbeat acknowledgement")
				}
				d.log(err)
			}
		}
	}
}

func (d *daemon) execute(parent, ctx context.Context, bundle *protocol.RunExecutionBundle, leaseDeadline time.Time, fail func(error)) {
	runID := bundle.Run.ID
	ctx, stopRun := context.WithCancelCause(ctx)
	defer stopRun(nil)
	if !time.Now().Before(leaseDeadline) {
		return
	}
	d.mu.Lock()
	if d.active == nil {
		d.active = make(map[uuid.UUID]*activeRun)
	}
	ar := d.active[runID]
	ownedActive := false
	if ar == nil {
		ar = newActiveRun(func() { stopRun(context.Canceled) })
		d.active[runID] = ar
		ownedActive = true
	}
	d.mu.Unlock()
	if ownedActive {
		defer func() {
			d.mu.Lock()
			if d.active[runID] == ar {
				delete(d.active, runID)
			}
			d.mu.Unlock()
		}()
	}

	heartbeatCtx, stopHeartbeat := context.WithCancel(ctx)
	heartbeatsDone := make(chan struct{})
	go func() {
		defer close(heartbeatsDone)
		d.renewLease(heartbeatCtx, runID, leaseDeadline, stopRun, fail)
	}()
	var hold *warmpool.Hold
	if pool := d.getWarmPool(); pool != nil {
		hold = pool.NewHold()
		defer hold.Release(false)
	}
	result, release := d.runSession(parent, ctx, ar, bundle, hold, fail)
	if release != nil {
		defer release()
	}
	stopHeartbeat()
	<-heartbeatsDone
	if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) {
		d.log(cause)
		return
	}
	if parent.Err() != nil || result.Outcome == "" {
		return
	}
	finishCtx, stop := context.WithTimeout(parent, 5*time.Second)
	defer stop()
	// Report preparation failures locally because the server publishes generic failure text.
	if result.FailureMessage != "" {
		d.log(errors.New(result.FailureMessage))
	}
	in := protocol.FinishRunRequest{
		RuntimeID:       d.runtime.ID,
		Generation:      d.runtime.Generation,
		Outcome:         result.Outcome,
		FailureKind:     result.FailureKind,
		FailureCode:     result.FailureCode,
		FailureMessage:  result.FailureMessage,
		SessionID:       result.SessionID,
		PromptAccepted:  result.PromptAccepted,
		FinalText:       result.FinalText,
		BranchName:      result.BranchName,
		LeftoverRef:     result.LeftoverRef,
		UnmergedSources: result.UnmergedSources, UndeterminedSources: result.UndeterminedSources,
		PRURL:        result.PRURL,
		Verification: result.Verification,
		ChangedFiles: result.ChangedFiles,
	}
	in = fitFinishRunRequest(in, maxFinalTextBytes, maxFinishRequestBytes)
	var accepted protocol.FinishRunResponse
	err := retryDelivery(finishCtx, func() error {
		var err error
		accepted, err = d.client.FinishRun(finishCtx, runID, in)
		if terminalRuntimeError(err) {
			fail(err)
		}
		return err
	})
	if hold != nil {
		hold.Release(err == nil && accepted.Status == "completed" && accepted.KeepSession)
	}
	if err == nil && result.deliveredObject != "" && result.Outcome == "completed" && accepted.RunID == runID && accepted.Status == "completed" {
		err = result.worktree.publishDelivery(parent, result.deliveredObject, accepted)
	}
	d.log(err)
}

func fitFinishRunRequest(in protocol.FinishRunRequest, maxDecodedFinalText, maxEncodedBytes int) protocol.FinishRunRequest {
	in.FinalText = truncateUTF8(in.FinalText, maxDecodedFinalText)
	if raw, err := encodeJSON(in); err == nil && len(raw) <= maxEncodedBytes {
		return in
	}
	orig := in.FinalText
	lo, hi := 0, len(orig)
	best := ""
	for lo <= hi {
		mid := lo + (hi-lo)/2
		cand := truncateUTF8(orig, mid)
		trial := in
		trial.FinalText = cand
		raw, err := encodeJSON(trial)
		if err == nil && len(raw) <= maxEncodedBytes {
			best = cand
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	in.FinalText = best
	return in
}

func buildRunRedactor(client *Client, bundle *protocol.RunExecutionBundle, extraSecrets ...string) *agent.Redactor {
	var secrets []string
	if client != nil {
		secrets = append(secrets, client.secrets...)
	}
	secrets = append(secrets, extraSecrets...)
	for _, envKey := range []string{"GITHUB_TOKEN", "GH_TOKEN", "GITLAB_TOKEN"} {
		if v := strings.TrimSpace(os.Getenv(envKey)); v != "" {
			secrets = append(secrets, v)
		}
	}
	if bundle != nil {
		if bundle.RunToken != "" {
			secrets = append(secrets, bundle.RunToken)
		}
		for _, v := range bundle.Agent.EnvVars {
			if v != "" {
				secrets = append(secrets, v)
			}
		}
		secrets = append(secrets, agent.MCPSecrets(bundle.WorkspaceMCPServers, bundle.AgentPrivateMCPServers)...)
		for _, p := range bundle.Plugins {
			if parsed := parsePluginMCPServers(p.MCPJSON, ""); len(parsed) > 0 {
				secrets = append(secrets, agent.MCPSecrets(parsed)...)
			}
			for _, f := range p.Files {
				if f.RelPath == ".mcp.json" {
					if parsed := parsePluginMCPServers(json.RawMessage(f.Content), ""); len(parsed) > 0 {
						secrets = append(secrets, agent.MCPSecrets(parsed)...)
					}
				}
			}
		}
	}
	return agent.NewRedactor(secrets...)
}

func sanitizeRunText(s string, redactor *agent.Redactor) string {
	s = strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "\uFFFD")
	if redactor != nil {
		return redactor.RedactString(s)
	}
	return s
}

type runExecutionOutcome struct {
	worktree            *localWorktreeSession
	deliveredObject     string
	PromptAccepted      bool
	UndeterminedSources []string
	UnmergedSources     []string
	agent.Result
	FailureCode  string
	BranchName   string
	LeftoverRef  string
	PRURL        string
	Verification []protocol.VerificationCheckResult
	ChangedFiles []string
}

// checkRunModel refuses a run whose model or thinking level this runtime's CLI does not offer,
// before the CLI starts. A container run uses the CLI in its image, which the list from this
// machine does not describe.
func (d *daemon) checkRunModel(ctx context.Context, bundle *protocol.RunExecutionBundle, strategy string) error {
	if d.rpc == nil || strategy == "docker_worktree" {
		return nil
	}
	err := d.rpc.modelCatalog().checkRun(ctx, bundle.Agent.Model, bundle.Agent.ThinkingLevel, bundle.Agent.EnvVars)
	if err == nil {
		return nil
	}
	cli := d.adapter.Kind()
	if engine, ok := agent.LookupEngine(adapterEngineKind(d.adapter)); ok && engine.DisplayName != "" {
		cli = engine.DisplayName
	}
	return fmt.Errorf("%w (%s on %s)", err, cli, d.runtime.MachineName)
}

func safePreparationFailureCode(kind string) string {
	switch kind {
	case "invalid_path", "machine_mismatch", "invalid_repository", "repository_auth_required", "repository_lfs_failed", "incompatible_worktree", "invalid_ref",
		"worktree_not_git_repo", "worktree_no_commits", "worktree_untracked_limit",
		"worktree_branch_checked_out", "worktree_replay_failed", "worktree_unresolved_conflict", "worktree_delivery_refused":
		return kind
	default:
		return ""
	}
}

// maxContextAckSkills mirrors the server's bound on a reported staged skill count.
const maxContextAckSkills = 1000

func buildRunInstructions(bundle *protocol.RunExecutionBundle, scope string) string {
	instructions := strings.TrimSpace(bundle.Agent.Instructions + "\nA mention://doc/<id> link points to a workspace document. Read its current Markdown with baton doc get <id>. Use baton doc edit for a local change and baton doc update with the revision you read for a full rewrite. For multiline Markdown, use --new-file or --content-file with actual line breaks, or send the Markdown string directly to the corresponding MCP tool. If the document command is missing, upgrade the Baton CLI.")
	if scope != "chat" {
		if bundle.PlatformInstructions != nil {
			if section := strings.TrimSpace(bundle.PlatformInstructions.SystemSection); section != "" {
				instructions += "\n" + section
			}
		}
		return instructions
	}
	if bundle.Chat != nil && bundle.Chat.DocumentDiscussion {
		return instructions + "\nThis run was requested in a document discussion. Read the document and thread identified in the request, make the requested edit directly in the document, and describe the result in your final reply. Baton posts that reply to the same discussion. Keep issue and project data read-only."
	}
	chatType := "private chat"
	if bundle.Chat != nil && bundle.Chat.Visibility == "workspace" {
		chatType = "shared workspace topic"
	}
	if bundle.Chat != nil && bundle.Chat.IssueCreation {
		instructions += "\nThe member has delegated Baton issue creation to you. Turn their request into actionable issues with clear titles and descriptions. Create them using baton_create_issue or baton issue create. The server applies the project the member selected. Link each confirmed result as [ISSUE-ID](mention://issue/<issue UUID>). Ask for clarification if you lack essential details."
	} else if bundle.PlatformInstructions != nil && strings.TrimSpace(bundle.PlatformInstructions.SystemSection) != "" {
		instructions += "\n" + strings.TrimSpace(bundle.PlatformInstructions.SystemSection)
	} else if !bundle.Agent.IsChiefOfStaff {
		instructions += "\nThis " + chatType + " has read-only access to Baton issue and project data. You can edit workspace documents visible to the member who triggered this run. For a request to create a Baton issue, propose a draft and ask the member to confirm the message's create action. Harness task lists are private scratchpads and cannot provide a Baton issue number."
	}
	return instructions + chatModeInstructions(bundle)
}

type skillResolveFetchError struct {
	err error
}

func (e *skillResolveFetchError) Error() string { return e.err.Error() }
func (e *skillResolveFetchError) Unwrap() error { return e.err }

func (d *daemon) prepareRunSkills(ctx context.Context, runID uuid.UUID, workRoot *os.Root, bundle *protocol.RunExecutionBundle) ([]agent.StagedSkill, error) {
	if bundle != nil && bundle.Agent.IsChiefOfStaff && !claimHasBuiltinChiefSkill(bundle) {
		d.missingChiefSkillOnce.Do(func() {
			d.log(errors.New("chief-of-staff run claimed without server-delivered built-in skill; continuing without built-in chief skill"))
		})
	}
	if hasRunSkillRefs(bundle) {
		refs := collectRunSkillRefs(bundle)
		return d.skills.injectRefs(ctx, workRoot, refs, func(fetchCtx context.Context, missing []protocol.ResolveRunSkillRef) ([]protocol.SkillBundle, error) {
			resp, err := d.client.ResolveRunSkills(fetchCtx, runID, protocol.ResolveRunSkillsRequest{
				RuntimeID:  d.runtime.ID,
				Generation: d.runtime.Generation,
				Refs:       missing,
			})
			if err != nil {
				return nil, &skillResolveFetchError{err: err}
			}
			return resp.Skills, nil
		})
	}
	return d.skills.inject(ctx, runID, workRoot, collectRunSkills(bundle))
}

func isTransientSkillResolveError(err error) bool {
	if errors.Is(err, errSkillResolveMismatch) {
		return true
	}
	var api *apiError
	if errors.As(err, &api) {
		return !api.permanent() || api.code == "skill_not_found" || api.code == "skill_hash_mismatch"
	}
	var fetchErr *skillResolveFetchError
	return errors.As(err, &fetchErr)
}

func isSkillResolveRunEnded(err error) bool {
	var api *apiError
	return errors.As(err, &api) && ((api.status == http.StatusNotFound && api.code == "not_found") ||
		(api.status == http.StatusConflict && (api.code == "run_not_active" || api.code == "run_already_finished")))
}

func (d *daemon) runSession(parent, ctx context.Context, ar *activeRun, bundle *protocol.RunExecutionBundle, hold *warmpool.Hold, fail func(error)) (runExecutionOutcome, func()) {
	defer ar.closeSessionReady()
	runID := bundle.Run.ID
	runRedactor := buildRunRedactor(d.client, bundle, adapterSecretValues(d.adapter)...)
	redact := func(s string) string {
		return sanitizeRunText(s, runRedactor)
	}
	failed := func(err error, kind, code string) runExecutionOutcome {
		if ctx.Err() != nil {
			return runExecutionOutcome{Result: agent.Result{Outcome: "cancelled"}}
		}
		return runExecutionOutcome{
			Result:      agent.Result{Outcome: "failed", FailureKind: kind, FailureMessage: redact(err.Error())},
			FailureCode: code,
		}
	}
	work, release, err := prepareWorkspace(d.directoryWaitContext(ctx, runID), WorkspaceConfig{
		DataDir: d.cfg.DataDir, BrowseRoot: d.cfg.BrowseRoot, MachineID: d.runtime.MachineID, AllowFileGitURLs: d.cfg.AllowFileGitURLs,
	}, d.dirLocks(), bundle)
	if err != nil {
		var preparation *PreparationError
		kind := agent.FailureTransient
		code := ""
		if errors.As(err, &preparation) {
			kind = agent.FailurePermanent
			code = safePreparationFailureCode(preparation.FailureKind)
			if code == "repository_lfs_failed" {
				kind = agent.FailureTransient
			}
		}
		return failed(err, kind, code), nil
	}
	workDirPath := work.Name()
	if err := d.checkRunModel(ctx, bundle, work.strategy); err != nil {
		if work.localWorktree != nil {
			cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			work.localWorktree.discard(withDirectoryWait(cleanCtx, runID, nil))
			cancel()
		}
		code := ""
		if check := (*agent.ModelCheckError)(nil); errors.As(err, &check) {
			code = check.Code
		}
		return failed(err, agent.FailurePermanent, code), release
	}
	touchManagedWorktreeActivity(d.cfg.DataDir, workDirPath, time.Now())
	defer func() {
		touchManagedWorktreeActivity(d.cfg.DataDir, workDirPath, time.Now())
	}()
	discardWorktree := func() {
		if work.localWorktree != nil {
			if work.localWorktree.reusable && hold.Pool() != nil && bundle.Run.SessionID != "" {
				hold.Pool().Evict(warmpool.SessionKey(d.adapter.Kind(), bundle.Run.SessionID))
			}
			cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			work.localWorktree.discard(withDirectoryWait(cleanCtx, runID, nil))
		}
	}
	stagedSkills, err := d.prepareRunSkills(ctx, runID, work.Root, bundle)
	if err != nil {
		discardWorktree()
		if terminalRuntimeError(err) {
			fail(err)
			return runExecutionOutcome{}, release
		}
		if isSkillResolveRunEnded(err) {
			return runExecutionOutcome{}, release
		}
		kind := agent.FailurePermanent
		if isTransientSkillResolveError(err) {
			kind = agent.FailureTransient
		}
		return failed(err, kind, ""), release
	}
	stagedPlugins, err := d.skills.stagePlugins(ctx, bundle.Plugins)
	if err != nil {
		discardWorktree()
		return failed(err, agent.FailurePermanent, ""), release
	}
	skillsCleaned := false
	cleanupSkills := func() {
		if skillsCleaned {
			return
		}
		skillsCleaned = true
		d.log(d.skills.Cleanup(runID))
	}
	defer cleanupSkills()
	dir := filepath.Join(d.cfg.DataDir, "sessions", bundle.Run.AgentID.String())
	if err := os.MkdirAll(dir, 0700); err != nil {
		discardWorktree()
		return failed(err, agent.FailureTransient, ""), release
	}
	attachmentDir, err := os.MkdirTemp(dir, ".attachments-")
	if err != nil {
		discardWorktree()
		return failed(err, agent.FailureTransient, ""), release
	}
	defer func() { d.log(os.RemoveAll(attachmentDir)) }()
	sessionID := bundle.Run.SessionID
	// Engines with a private session store keep sessions in Baton's directory;
	// the others keep their own stores and resume by ID.
	engineKind := adapterEngineKind(d.adapter)
	engine, _ := agent.LookupEngine(engineKind)

	workspaceMCP := slices.Clone(bundle.WorkspaceMCPServers)
	if !engine.Capabilities.NativePlugins && len(stagedPlugins) > 0 {
		pluginSkills, pluginMCP, pluginErr := extractPluginFallbackAssets(ctx, stagedPlugins)
		if pluginErr != nil {
			discardWorktree()
			return failed(pluginErr, agent.FailurePermanent, ""), release
		}
		if len(pluginSkills) > 0 {
			seenDirs := make(map[string]bool, len(stagedSkills))
			for _, s := range stagedSkills {
				seenDirs[s.DirPath] = true
			}
			for _, ps := range pluginSkills {
				if !seenDirs[ps.DirPath] {
					seenDirs[ps.DirPath] = true
					stagedSkills = append(stagedSkills, ps)
				}
			}
		}
		if len(pluginMCP) > 0 {
			workspaceMCP = append(pluginMCP, workspaceMCP...)
		}
	}
	var pluginHooks extractedPluginHooks
	if len(stagedPlugins) > 0 {
		pluginHooks = extractPluginHooks(stagedPlugins, engine.Capabilities.NativeHooks)
	}
	skills := skillPathsOf(stagedSkills)

	resumed := agent.PrepareSessionResume(engineKind, dir, sessionID, work.Name(), work.localWorktree != nil, hasLocalSession)
	if !resumed {
		sessionID = ""
	}
	contextAck := &protocol.RunContextAck{
		WorkspaceStrategy: work.strategy,
		StagedSkillCount:  min(len(stagedSkills), maxContextAckSkills),
		SessionResumed:    resumed,
	}
	if work.localWorktree != nil {
		contextAck.WorktreeBranch = redact(work.localWorktree.branch)
	}
	ack, err := d.client.StartRun(ctx, runID, d.runtime.ID, d.runtime.Generation, false, contextAck)
	if err != nil {
		discardWorktree()
		if terminalRuntimeError(err) {
			fail(err)
			return runExecutionOutcome{}, release
		}
		if serverRunEnded(err) {
			return runExecutionOutcome{}, release
		}
		var api *apiError
		if errors.As(err, &api) && api.code == "run_not_startable" {
			return runExecutionOutcome{Result: agent.Result{Outcome: "cancelled"}}, release
		}
		return failed(err, agent.FailureTransient, ""), release
	}
	if ack.RunID != runID || ack.Status != "running" {
		discardWorktree()
		return failed(errors.New("invalid run start acknowledgement"), agent.FailureTransient, ""), release
	}

	mode := bundle.Run.RunMode
	if mode == "" {
		mode = "rpc"
	}
	scope := bundle.Run.Scope
	if scope == "" {
		scope = "issue"
	}

	instructions := buildRunInstructions(bundle, scope)
	if scope != "chat" {
		if hookBlock := formatPluginHookInstructions(pluginHooks); hookBlock != "" {
			if strings.TrimSpace(instructions) != "" {
				instructions += "\n\n" + hookBlock
			} else {
				instructions = hookBlock
			}
		}
	}
	var issueIDStr, chatIDStr string
	if bundle.Issue.ID != uuid.Nil {
		issueIDStr = bundle.Issue.ID.String()
	} else if bundle.Run.IssueID != uuid.Nil {
		issueIDStr = bundle.Run.IssueID.String()
	}
	if bundle.Chat != nil && bundle.Chat.ID != uuid.Nil {
		chatIDStr = bundle.Chat.ID.String()
	} else if bundle.Run.ChatID != nil && *bundle.Run.ChatID != uuid.Nil {
		chatIDStr = bundle.Run.ChatID.String()
	}
	toolScope := scope
	if bundle.Chat != nil && bundle.Chat.IssueCreation {
		toolScope = protocol.ChatIssueCreationToolScope
	}
	var wakeupIDStr string
	if bundle.Run.WakeupID != nil {
		wakeupIDStr = bundle.Run.WakeupID.String()
	}
	options := agent.RunOptions{
		RuntimeKind: d.adapter.Kind(),
		WorkDir:     work.Name(), SessionDir: dir, SessionID: sessionID,
		Prompt: buildRunPromptWithWorktree(bundle, resumed, work.localWorktree), SystemPrompt: instructions, Model: bundle.Agent.Model, ThinkingLevel: bundle.Agent.ThinkingLevel,
		WorkspaceMCP: workspaceMCP, AgentPrivateMCP: bundle.AgentPrivateMCPServers,
		EnvVars: bundle.Agent.EnvVars, CustomArgs: bundle.Agent.CustomArgs,
		SkillPaths: skills, Skills: stagedSkills, Plugins: stagedPlugins,
		LocalUserConfigDir: d.cfg.LocalUserConfigDir,
		Mode:               mode,
		// The pool comes from the hold taken when the run began. Reading the
		// daemon's pool again here could find one that appeared since (the
		// socket connected meanwhile), and a run with a pool but no hold parks
		// its process without waiting for the reply to FinishRun.
		WarmPool:         hold.Pool(),
		WarmHold:         hold,
		EphemeralWorkDir: work.localWorktree != nil && !work.localWorktree.reusable,
		BatonEnv: agent.BatonRunEnv{
			CLIPath: batonCLIPath(), AttachmentDir: attachmentDir,
			APIURL: d.cfg.APIURL, RunToken: bundle.RunToken, RunID: runID.String(),
			AgentID: bundle.Run.AgentID.String(), WorkspaceID: d.cfg.WorkspaceID,
			IssueID: issueIDStr, ChatID: chatIDStr, WakeupID: wakeupIDStr, Scope: toolScope,
			IsChiefOfStaff: bundle.Agent.IsChiefOfStaff,
			IsSquadLeader:  bundle.Squad != nil && bundle.Squad.Role == "leader" && !bundle.Squad.IsGuest,
		},
	}
	if resumed {
		options.FreshPrompt = func() string { return buildRunPromptWithWorktree(bundle, false, work.localWorktree) }
	}
	if work.strategy == "docker_worktree" {
		image := "ubuntu:24.04"
		if work.resource != nil && strings.TrimSpace(work.resource.DockerImage) != "" {
			image = strings.TrimSpace(work.resource.DockerImage)
		}
		hostWorkDir := work.Name()
		var mounts []agent.MountSpec
		if work.localWorktree != nil && work.localWorktree.worktreePath != "" && work.localWorktree.worktreePath != hostWorkDir {
			mounts = append(mounts, agent.MountSpec{
				HostPath:      work.localWorktree.worktreePath,
				ContainerPath: work.localWorktree.worktreePath,
			})
		}
		if dir != "" {
			mounts = append(mounts, agent.MountSpec{
				HostPath:      dir,
				ContainerPath: dir,
			})
		}
		seenRODirs := make(map[string]bool)
		addROMount := func(p string) {
			if p == "" {
				return
			}
			if _, inside := within(hostWorkDir, p); inside {
				return
			}
			if work.localWorktree != nil && work.localWorktree.worktreePath != "" {
				if _, inside := within(work.localWorktree.worktreePath, p); inside {
					return
				}
			}
			mountDir := p
			if filepath.Base(p) == "SKILL.md" {
				mountDir = filepath.Dir(p)
			}
			parentDir := filepath.Dir(mountDir)
			if parentDir != "" && parentDir != "/" {
				grandparent := filepath.Base(filepath.Dir(parentDir))
				if grandparent == runSkillsDir || grandparent == runPluginsDir {
					mountDir = parentDir
				}
			}
			if !seenRODirs[mountDir] {
				seenRODirs[mountDir] = true
				mounts = append(mounts, agent.MountSpec{
					HostPath:      mountDir,
					ContainerPath: mountDir,
					ReadOnly:      true,
				})
			}
		}
		for _, sp := range skills {
			addROMount(sp)
		}
		for _, p := range stagedPlugins {
			addROMount(p.DirPath)
		}
		options.Container = &agent.ContainerSpec{
			DockerBinary:     d.dockerBinary(),
			Image:            image,
			HostWorkDir:      hostWorkDir,
			ContainerWorkDir: hostWorkDir,
			Mounts:           mounts,
		}
	}
	if ctx.Err() != nil {
		discardWorktree()
		return runExecutionOutcome{Result: agent.Result{Outcome: "cancelled"}}, release
	}
	if err := work.verify(); err != nil {
		discardWorktree()
		return failed(err, agent.FailurePermanent, ""), release
	}
	// Baseline events come first, so the session's events continue this sequence.
	var eventSeq atomic.Int64
	doneCheckBaseline := d.runDoneCheckBaseline(parent, ctx, runID, work, bundle, options, runRedactor, &eventSeq)
	if ctx.Err() != nil {
		discardWorktree()
		return runExecutionOutcome{Result: agent.Result{Outcome: "cancelled"}}, release
	}
	session, err := d.adapter.Start(ctx, options)
	if err != nil {
		discardWorktree()
		return failed(err, agent.ClassifyFailure(err.Error()), ""), release
	}

	delivery, stopDelivery := context.WithCancel(parent)
	defer stopDelivery()
	settled := make(chan struct{})
	go func() {
		select {
		case <-settled:
		case <-ctx.Done():
			session.Cancel()
		case <-delivery.Done():
			return
		}
		if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) {
			stopDelivery()
			return
		}
		if waitContext(delivery, deliveryWindow) {
			stopDelivery()
		}
	}()
	stopOnFence := func(err error) {
		if terminalRuntimeError(err) {
			fail(err)
		} else if !serverRunEnded(err) {
			return
		}
		stopDelivery()
		session.Cancel()
	}

	ss, _ := session.(agent.SteerableSession)
	ar.attachSession(ss, delivery, stopOnFence, redact)
	guardrails := NewRunGuardrails(bundle.Agent, session, ss)

	upgradeCtx, stopUpgrade := context.WithCancel(ctx)
	defer stopUpgrade()
	stopUpgradeOnDelivery := context.AfterFunc(delivery, stopUpgrade)
	defer stopUpgradeOnDelivery()
	steerableErrCh := make(chan error, 1)
	if ss != nil {
		go func() {
			select {
			case <-ss.Settled():
				stopUpgrade()
			case <-upgradeCtx.Done():
			}
		}()
		go func() {
			var err error
			defer func() { steerableErrCh <- err }()
			select {
			case <-ss.Ready():
			case <-upgradeCtx.Done():
				return
			}
			if !ss.IsSteerable() || upgradeCtx.Err() != nil {
				return
			}
			err = retryRunDelivery(upgradeCtx, func(reqCtx context.Context) error {
				if !ss.IsSteerable() || reqCtx.Err() != nil {
					return nil
				}
				_, startErr := d.client.StartRun(reqCtx, runID, d.runtime.ID, d.runtime.Generation, true, nil)
				return startErr
			})
			if err != nil {
				stopOnFence(err)
				if !terminalRuntimeError(err) && !serverRunEnded(err) {
					if upgradeCtx.Err() == nil && ctx.Err() == nil {
						d.log(err)
					}
					err = nil
				}
			}
		}()
	} else {
		steerableErrCh <- nil
	}

	events := make(chan error, 1)
	usage := make(chan error, 1)
	type sessionUpdate struct {
		id  string
		err error
	}
	updated := make(chan sessionUpdate, 1)
	rawEvents := session.Events()
	go func() {
		err := d.sendEventsWithGuardrailsAndSeq(delivery, ctx, runID, rawEvents, runRedactor, guardrails, &eventSeq)
		if err != nil {
			stopOnFence(err)
			session.Cancel()
			for range rawEvents {
			}
		}
		events <- err
	}()
	go func() {
		var err error
		for snapshot := range session.Usage() {
			if err == nil {
				snapshot.Provider = runRedactor.RedactString(snapshot.Provider)
				snapshot.Model = runRedactor.RedactString(snapshot.Model)
				err = retryRunDelivery(delivery, func(ctx context.Context) error {
					return d.client.PostUsage(ctx, runID, protocol.UsageReportRequest{
						RuntimeID: d.runtime.ID, Generation: d.runtime.Generation, Usage: []protocol.UsageSnapshot{snapshot},
					})
				})
				stopOnFence(err)
			}
			guardrails.OnUsage(snapshot)
		}
		usage <- err
	}()
	go func() {
		var update sessionUpdate
		for id := range session.SessionID() {
			if update.err != nil || !validSessionID(id) || runRedactor.RedactString(id) != id {
				continue
			}
			update.err = retryRunDelivery(delivery, func(ctx context.Context) error {
				return d.client.PutSession(ctx, runID, protocol.SessionUpdateRequest{
					RuntimeID: d.runtime.ID, Generation: d.runtime.Generation, SessionID: id, MainTurn: new(true),
				})
			})
			if update.err == nil {
				update.id = id
			}
			stopOnFence(update.err)
		}
		updated <- update
	}()
	result, waitErr := session.Wait()
	close(settled)
	stopUpgrade()
	eventsErr, usageErr, update, steerableErr := <-events, <-usage, <-updated, <-steerableErrCh
	guardrails.Wait()
	steerFenceErr := ar.closeAndWait()
	var deliveryErr error
	checkWorktreeDelivery := func() {
		if work.localWorktree == nil || ctx.Err() != nil {
			return
		}
		if plan := work.localWorktree.checkDelivery(ctx); plan != nil {
			d.runWorktreeRepairTurn(ctx, options, plan)
		}
	}
	finalizeWorktree := func(out *runExecutionOutcome) {
		if work.localWorktree == nil {
			return
		}
		cleanupSkills()
		finCtx, cancelFin := context.WithTimeout(context.WithoutCancel(ctx), localWorktreeGitTimeout)
		defer cancelFin()
		wtOut, wtErr := work.localWorktree.finalizeGit(withDirectoryWait(finCtx, runID, nil))
		out.worktree, out.deliveredObject = work.localWorktree, wtOut.deliveredObject
		out.BranchName = wtOut.Branch
		out.LeftoverRef = wtOut.LeftoverRef
		out.UnmergedSources = wtOut.UnmergedSources
		if wtErr != nil {
			d.log(wtErr)
			if out.Outcome == "completed" {
				out.Outcome = "failed"
				out.FailureKind = agent.FailurePermanent
				out.FailureCode = wtOut.FailureCode
				out.FailureMessage = redact(wtErr.Error())
				out.FinalText = ""
			} else if out.FailureCode == "" {
				out.FailureCode = wtOut.FailureCode
			}
		}
	}

	for _, err := range []error{eventsErr, usageErr, update.err, steerableErr, steerFenceErr} {
		if terminalRuntimeError(err) || serverRunEnded(err) {
			var ignored runExecutionOutcome
			finalizeWorktree(&ignored)
			return runExecutionOutcome{}, release
		}
	}
	flushCtx, stopFlush := context.WithTimeout(parent, 15*time.Second)
	flushErr := d.flushUnackedSteers(flushCtx, ar, runID, stopOnFence)
	stopFlush()
	if flushErr != nil {
		if terminalRuntimeError(flushErr) || serverRunEnded(flushErr) {
			var ignored runExecutionOutcome
			finalizeWorktree(&ignored)
			return runExecutionOutcome{}, release
		}
	}
	for _, err := range []error{eventsErr, usageErr, update.err} {
		deliveryErr = errors.Join(deliveryErr, err)
	}
	outcome := runExecutionOutcome{Result: result}
	tripCode, tripMsg := guardrails.Tripped()
	switch {
	case ctx.Err() != nil:
		outcome = runExecutionOutcome{Result: agent.Result{Outcome: "cancelled"}}
	case tripCode != "":
		outcome = runExecutionOutcome{
			Result: agent.Result{
				Outcome:        "failed",
				FailureKind:    agent.FailurePermanent,
				FailureMessage: redact(tripMsg),
			},
			FailureCode: tripCode,
		}
	case deliveryErr != nil:
		outcome = failed(fmt.Errorf("deliver run output: %w", deliveryErr), agent.FailureTransient, "")
	case waitErr != nil:
		outcome = failed(waitErr, agent.FailureTransient, "")
	}
	outcome.SessionID = ""
	if validSessionID(update.id) {
		outcome.SessionID = update.id
		outcome.PromptAccepted = guardrails.promptAccepted
	}
	outcome.FailureMessage = redact(outcome.FailureMessage)
	if outcome.Outcome == "failed" && outcome.FailureCode == "" {
		outcome.FailureCode = agent.ClassifyFailureCode(outcome.FailureMessage)
	}
	if outcome.Outcome == "completed" {
		outcome.FinalText = truncateUTF8(redact(outcome.FinalText), maxFinalTextBytes)
	} else {
		outcome.FinalText = ""
	}
	if outcome.Outcome == "completed" && ctx.Err() == nil {
		checkWorktreeDelivery()
		if scope != "chat" {
			if pluginHooks.hasEnforcedPromptTurns() {
				if reviewed := d.runPluginHookReviewTurn(parent, ctx, runID, work, options, &outcome, pluginHooks, runRedactor, &eventSeq); reviewed {
					checkWorktreeDelivery()
				}
			}
			if effectivePolicy := withIssueDoneChecks(mergeVerificationPolicy(bundle.Verification, pluginHooks), bundle.DoneChecks); effectivePolicy != nil && len(effectivePolicy.Checks) > 0 {
				if repaired := d.runPreCompleteVerification(parent, ctx, runID, work, bundle, effectivePolicy, options, &outcome, runRedactor, &eventSeq); repaired {
					checkWorktreeDelivery()
				}
			}
			d.enforceRequiredEvidence(ctx, work, &outcome, pluginHooks, doneCheckBaseline, bundle.DoneChecks)
		}
	}
	outcome.Verification = withBaselineResults(doneCheckBaseline, outcome.Verification)
	finalizeWorktree(&outcome)
	if work.localWorktree != nil {
		for _, s := range work.localWorktree.sources {
			if s.status == uncertainDelivery && slices.Contains(outcome.UnmergedSources, s.issue.Identifier) {
				outcome.UndeterminedSources = append(outcome.UndeterminedSources, s.issue.Identifier)
			}
		}
	}
	if outcome.Outcome == "completed" && ctx.Err() == nil {
		cleanupSkills()
		shipCompletedRun(ctx, d.dirLocks(), work, bundle, &outcome, ShipOptions{
			AllowFileGitURLs: d.cfg.AllowFileGitURLs,
			Log:              d.log,
			Redact:           redact,
		})
	}
	if outcome.Outcome == "completed" && ctx.Err() == nil {
		d.captureAndUploadRunDiff(ctx, runID, work, bundle, &outcome, redact)
	}
	return outcome, release
}

func (d *daemon) runWorktreeRepairTurn(ctx context.Context, base agent.RunOptions, plan *deliveryRepairPlan) {
	repairCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	repairOpts := base
	repairOpts.SessionID = ""
	repairOpts.Prompt = buildWorktreeRepairPrompt(plan)
	repairOpts.Mode = "json"
	repairOpts.WarmPool = nil
	session, err := d.adapter.Start(repairCtx, repairOpts)
	if err != nil {
		d.log(fmt.Errorf("start worktree delivery repair turn: %w", err))
		return
	}
	var drain sync.WaitGroup
	drain.Add(3)
	go func() {
		defer drain.Done()
		for range session.Events() {
		}
	}()
	go func() {
		defer drain.Done()
		for range session.Usage() {
		}
	}()
	go func() {
		defer drain.Done()
		for range session.SessionID() {
		}
	}()
	if _, err := session.Wait(); err != nil {
		d.log(fmt.Errorf("worktree delivery repair turn failed: %w", err))
	}
	drain.Wait()
}

func validSessionID(id string) bool {
	return id != "" && len(id) <= 256 && utf8.ValidString(id) && !strings.ContainsFunc(id, unicode.IsControl)
}

func (d *daemon) sendEvents(ctx context.Context, runID uuid.UUID, source <-chan agent.Event) error {
	return d.sendEventsWithRedactor(ctx, runID, source, d.client.redactor)
}

func (d *daemon) sendEventsWithRedactor(ctx context.Context, runID uuid.UUID, source <-chan agent.Event, redactor *agent.Redactor) error {
	return d.sendEventsWithGuardrails(ctx, ctx, runID, source, redactor, nil)
}

func (d *daemon) sendEventsWithGuardrails(ctx, runCtx context.Context, runID uuid.UUID, source <-chan agent.Event, redactor *agent.Redactor, guardrails *RunGuardrails) error {
	var seq atomic.Int64
	return d.sendEventsWithGuardrailsAndSeq(ctx, runCtx, runID, source, redactor, guardrails, &seq)
}

func (d *daemon) sendEventsWithGuardrailsAndSeq(ctx, runCtx context.Context, runID uuid.UUID, source <-chan agent.Event, redactor *agent.Redactor, guardrails *RunGuardrails, seqCounter *atomic.Int64) error {
	const maxBatch = 950 << 10
	if redactor == nil {
		redactor = d.client.redactor
	}
	if seqCounter == nil {
		seqCounter = &atomic.Int64{}
	}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	var batch []protocol.RunEventItem
	bytes := 256
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		if err := retryRunDelivery(ctx, func(ctx context.Context) error {
			ack, err := d.client.PostEvents(ctx, runID, protocol.EventsBatchRequest{
				RuntimeID: d.runtime.ID, Generation: d.runtime.Generation, Events: batch,
			})
			if err == nil && ack.AckedSeq != batch[len(batch)-1].Seq {
				return errors.New("daemon API did not acknowledge the entire event batch")
			}
			return err
		}); err != nil {
			return err
		}
		batch, bytes = batch[:0], 256
		return nil
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if err := flush(); err != nil {
				return err
			}
		case event, open := <-source:
			if !open {
				return flush()
			}
			seq := seqCounter.Add(1)
			payload, redactErr := redactor.RedactRunEvent(event.Kind, event.Payload)
			item := protocol.RunEventItem{Seq: seq, Kind: event.Kind, CreatedAt: event.CreatedAt, Payload: payload}
			raw, err := json.Marshal(item)
			if redactErr != nil || err != nil || len(raw)+257 >= maxBatch {
				code := "event_too_large"
				if redactErr != nil || err != nil {
					code = "invalid_event"
				}
				item.Kind = "error"
				item.Payload, _ = json.Marshal(map[string]string{
					"code": code, "message": "Agent event payload was omitted",
				})
				raw, _ = json.Marshal(item)
			}
			if len(batch) == 50 || bytes+len(raw)+1 >= maxBatch {
				if err := flush(); err != nil {
					return err
				}
			}
			batch = append(batch, item)
			bytes += len(raw) + 1
			if guardrails != nil && guardrails.OnEvent(runCtx, event.Kind, event.Payload) {
				if err := flush(); err != nil {
					return err
				}
			}
		}
	}
}

func retryRunDelivery(parent context.Context, send func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(parent, deliveryWindow)
	defer cancel()
	return retryDelivery(ctx, func() error { return send(ctx) })
}

func retryDelivery(ctx context.Context, send func() error) error {
	for backoff := 100 * time.Millisecond; ctx.Err() == nil; backoff = min(2*backoff, 2*time.Second) {
		err := send()
		var api *apiError
		if err == nil || (errors.As(err, &api) && api.permanent()) {
			return err
		}
		if !waitContext(ctx, backoff) {
			break
		}
	}
	return ctx.Err()
}

func waitContext(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func batonCLIPath() string {
	if binary, err := os.Executable(); err == nil {
		name := filepath.Base(binary)
		if strings.EqualFold(name, "baton") || strings.EqualFold(name, "baton.exe") {
			return binary
		}
	}
	path, _ := exec.LookPath("baton")
	return path
}
