package daemon

import (
	"baton/server/pkg/agent/catalog"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

type workspaceWorker struct {
	cancel  context.CancelFunc
	done    chan struct{}
	mu      sync.Mutex
	daemons []*daemon
}

func (w *workspaceWorker) hasActiveRuns() bool {
	w.mu.Lock()
	ds := w.daemons
	w.mu.Unlock()
	for _, d := range ds {
		if len(d.activeIDs()) > 0 {
			return true
		}
	}
	return false
}

// RunMultiWorkspace discovers all workspaces belonging to cfg.PAT via GET /api/me,
// runs an independent cancellable worker per workspace sharing one DirLocks, and
// periodically re-syncs /api/me every WorkspaceSyncInterval to start newly created
// workspaces and stop removed ones automatically.
func RunMultiWorkspace(ctx context.Context, cfg Config) error {
	cfg.AllWorkspaces = true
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
	accountClient, err := newClient(Config{APIURL: cfg.APIURL, PAT: cfg.PAT}, id.DaemonSecret)
	if err != nil {
		return err
	}

	initialWorkspaces, err := accountClient.ListWorkspaces(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("list workspaces: %w", err)
	}

	available, probes, err := probeAvailableAdapters(ctx, cfg, accountClient.redactor)
	if err != nil && !shouldResolveRuntimeProfiles(cfg) {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}

	runCtx, cancelAll := context.WithCancel(ctx)
	defer cancelAll()

	locks := &DirLocks{}
	var draining, restartForUpdate atomic.Bool
	var fatalMu sync.Mutex
	var fatalErr error
	recordFatal := func(err error) {
		if err == nil {
			return
		}
		fatalMu.Lock()
		if fatalErr == nil {
			fatalErr = err
		}
		fatalMu.Unlock()
		cancelAll()
	}

	var workersMu sync.Mutex
	workers := make(map[string]*workspaceWorker)
	var wg sync.WaitGroup

	anyActiveRuns := func() bool {
		workersMu.Lock()
		list := make([]*workspaceWorker, 0, len(workers))
		for _, w := range workers {
			list = append(list, w)
		}
		workersMu.Unlock()
		for _, w := range list {
			if w.hasActiveRuns() {
				return true
			}
		}
		return false
	}

	startWorker := func(wsID string) {
		wsID = strings.TrimSpace(wsID)
		if wsID == "" {
			return
		}
		workersMu.Lock()
		if _, exists := workers[wsID]; exists || draining.Load() || runCtx.Err() != nil {
			workersMu.Unlock()
			return
		}
		wctx, wcancel := context.WithCancel(runCtx)
		worker := &workspaceWorker{
			cancel: wcancel,
			done:   make(chan struct{}),
		}
		workers[wsID] = worker
		wg.Add(1)
		workersMu.Unlock()

		go func() {
			defer wg.Done()
			defer close(worker.done)
			defer wcancel()

			wcfg := cfg
			wcfg.WorkspaceID = wsID
			wcfg.AllWorkspaces = true
			wcfg.CheckUpdate = nil

			err := runWorkspaceWithEnv(wctx, wcfg, id, available, probes, locks, skills, &draining, activity, func(ds []*daemon) {
				worker.mu.Lock()
				worker.daemons = ds
				worker.mu.Unlock()
			})

			workersMu.Lock()
			if workers[wsID] == worker {
				delete(workers, wsID)
			}
			workersMu.Unlock()

			if err != nil && wctx.Err() == nil && runCtx.Err() == nil {
				var apiErr *apiError
				if errors.As(err, &apiErr) && apiErr.status == http.StatusUnauthorized {
					recordFatal(err)
					return
				}
				fmt.Fprintln(cfg.Log, accountClient.redactor.RedactString(fmt.Sprintf("workspace %s worker stopped: %v", wsID, err)))
			}
		}()
	}

	reconcile := func(list []MeWorkspace) {
		desired := make(map[string]struct{}, len(list))
		for _, ws := range list {
			if wsID := strings.TrimSpace(ws.ID); wsID != "" {
				desired[wsID] = struct{}{}
			}
		}

		var toStop []*workspaceWorker
		workersMu.Lock()
		for wsID, worker := range workers {
			if _, ok := desired[wsID]; !ok {
				delete(workers, wsID)
				toStop = append(toStop, worker)
			}
		}
		workersMu.Unlock()

		for _, worker := range toStop {
			worker.cancel()
		}
		for wsID := range desired {
			startWorker(wsID)
		}
	}

	reconcile(initialWorkspaces)

	gcDone := startArtifactGCLoop(runCtx, ArtifactGCConfig{
		DataDir: cfg.DataDir,
		Locks:   locks,
		EnvironmentsFunc: func() []*EnvironmentManager {
			workersMu.Lock()
			ws := make([]*workspaceWorker, 0, len(workers))
			for _, w := range workers {
				ws = append(ws, w)
			}
			workersMu.Unlock()
			var mgrs []*EnvironmentManager
			for _, w := range ws {
				w.mu.Lock()
				if len(w.daemons) > 0 && w.daemons[0].rpc != nil && w.daemons[0].rpc.envs != nil {
					mgrs = append(mgrs, w.daemons[0].rpc.envs)
				}
				w.mu.Unlock()
			}
			return mgrs
		},
		Log:      cfg.Log,
		Redactor: accountClient.redactor,
	}, cfg.ArtifactGCInterval)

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
				case <-runCtx.Done():
					return
				case <-ticker.C:
				}
				nextVersion, updateErr := cfg.CheckUpdate(runCtx)
				if updateErr != nil {
					if runCtx.Err() == nil {
						fmt.Fprintln(cfg.Log, accountClient.redactor.RedactString(fmt.Sprintf("auto-update check failed: %v", updateErr)))
					}
					continue
				}
				if nextVersion == "" {
					continue
				}
				draining.Store(true)
				drainTicker := time.NewTicker(50 * time.Millisecond)
				for anyActiveRuns() {
					select {
					case <-runCtx.Done():
						drainTicker.Stop()
						return
					case <-drainTicker.C:
					}
				}
				drainTicker.Stop()
				fmt.Fprintln(cfg.Log, accountClient.redactor.RedactString(fmt.Sprintf("auto-update to %s ready; restarting idle daemon", nextVersion)))
				restartForUpdate.Store(true)
				cancelAll()
				return
			}
		}()
	} else {
		close(updateDone)
	}

	syncTicker := time.NewTicker(cfg.WorkspaceSyncInterval)
	defer syncTicker.Stop()
	for runCtx.Err() == nil {
		select {
		case <-runCtx.Done():
		case <-syncTicker.C:
			if draining.Load() {
				continue
			}
			wsList, syncErr := accountClient.ListWorkspaces(runCtx)
			if syncErr != nil {
				if runCtx.Err() != nil {
					break
				}
				var apiErr *apiError
				if errors.As(syncErr, &apiErr) && apiErr.status == http.StatusUnauthorized {
					recordFatal(syncErr)
					break
				}
				fmt.Fprintln(cfg.Log, accountClient.redactor.RedactString(fmt.Sprintf("workspace sync failed: %v", syncErr)))
				continue
			}
			reconcile(wsList)
		}
	}

	cancelAll()
	wg.Wait()
	<-gcDone
	<-updateDone

	fatalMu.Lock()
	err = fatalErr
	fatalMu.Unlock()
	if err == nil && restartForUpdate.Load() {
		return ErrRestartForUpdate
	}
	return err
}

func safeWorkspaceFileKey(workspaceID string) string {
	if id, err := uuid.Parse(workspaceID); err == nil {
		return id.String()
	}
	var b strings.Builder
	for _, r := range workspaceID {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "default"
	}
	return b.String()
}

func workspaceGenerationPath(dataDir, workspaceID string) string {
	return filepath.Join(dataDir, "generations", safeWorkspaceFileKey(workspaceID)+".json")
}

func loadWorkspaceGeneration(dataDir, workspaceID string) *int64 {
	var state struct {
		LastGeneration *int64 `json:"last_generation,omitempty"`
	}
	if err := readJSONFile(workspaceGenerationPath(dataDir, workspaceID), &state); err != nil {
		return nil
	}
	if state.LastGeneration != nil && *state.LastGeneration < 1 {
		return nil
	}
	return state.LastGeneration
}

func saveWorkspaceGeneration(dataDir, workspaceID string, generation int64) error {
	state := struct {
		LastGeneration int64 `json:"last_generation"`
	}{LastGeneration: generation}
	return writeJSONAtomic(workspaceGenerationPath(dataDir, workspaceID), state)
}
