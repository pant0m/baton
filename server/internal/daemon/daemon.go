package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/pi"
	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

type Config struct {
	APIURL, PAT, WorkspaceID                                string
	DataDir, MachineName, BrowseRoot, PiBinary              string
	MaxConcurrency                                          int
	AllowFileGitURLs                                        bool
	SkillScanDirs                                           []string
	LocalUserConfigDir                                      string
	WSHeartbeatInterval, RunHeartbeatInterval, PollInterval time.Duration
	Log                                                     io.Writer
}

type daemon struct {
	cfg        Config
	client     *Client
	runtime    protocol.RegisteredRuntime
	adapter    agent.Adapter
	rpc        *rpcHandler
	rpcSlots   chan struct{}
	rpcWorkers sync.WaitGroup
	locks      DirLocks
	skills     SkillManager
	wakeup     chan struct{}
	mu         sync.Mutex
	active     map[uuid.UUID]context.CancelFunc
	logMu      sync.Mutex
}

func Run(ctx context.Context, cfg Config) error {
	if cfg.MaxConcurrency < 1 || cfg.MaxConcurrency > 16 {
		return errors.New("daemon max concurrency must be between 1 and 16")
	}
	if !strings.HasPrefix(cfg.PAT, "bat_") || strings.HasPrefix(cfg.PAT, "bat_run_") || strings.TrimSpace(cfg.WorkspaceID) == "" {
		return errors.New("daemon requires a personal access token and workspace ID")
	}
	var err error
	cfg.DataDir, err = canonicalPath(cfg.DataDir)
	if err != nil {
		return err
	}
	cfg.BrowseRoot, err = canonicalPath(cfg.BrowseRoot)
	if err != nil {
		return err
	}
	browse, err := os.OpenRoot(cfg.BrowseRoot)
	if err != nil {
		return fmt.Errorf("open daemon browse root: %w", err)
	}
	browse.Close()
	if cfg.SkillScanDirs == nil {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		cfg.SkillScanDirs = []string{filepath.Join(home, ".pi", "agent", "skills"), filepath.Join(home, ".agents", "skills")}
	}
	if cfg.Log == nil {
		cfg.Log = io.Discard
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
	lock, err := lockDaemon(cfg.DataDir)
	if err != nil {
		return err
	}
	defer lock.Close()
	skills := SkillManager{DataDir: cfg.DataDir}
	if err := skills.sweepStagedSkills(); err != nil {
		return fmt.Errorf("recover staged daemon skills: %w", err)
	}
	id, err := loadIdentity(cfg.DataDir)
	if err != nil {
		return fmt.Errorf("load daemon identity: %w", err)
	}
	client, err := newClient(cfg, id.DaemonSecret)
	if err != nil {
		return err
	}
	if cfg.PiBinary != "" && strings.ContainsRune(cfg.PiBinary, os.PathSeparator) {
		cfg.PiBinary, err = filepath.Abs(cfg.PiBinary)
		if err != nil {
			return err
		}
	}
	adapter := pi.Adapter{BinaryPath: cfg.PiBinary, LocalUserConfigDir: cfg.LocalUserConfigDir}
	probe, err := adapter.Probe(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	runtime, err := register(ctx, client, cfg, id, probe)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	d := daemon{cfg: cfg, client: client, runtime: runtime, adapter: adapter, skills: skills,
		wakeup: make(chan struct{}, 1), rpcSlots: make(chan struct{}, 4), active: make(map[uuid.UUID]context.CancelFunc),
		rpc: &rpcHandler{cfg: cfg, adapter: adapter}}
	return d.loop(ctx)
}

func register(ctx context.Context, client *Client, cfg Config, id identity, probe agent.ProbeInfo) (protocol.RegisteredRuntime, error) {
	var empty protocol.RegisteredRuntime
	req := protocol.RegisterRequest{MachineID: id.MachineID, MachineName: cfg.MachineName, BootID: uuid.New(),
		DaemonSecret: id.DaemonSecret, ExpectedGeneration: id.LastGeneration,
		Runtimes: []protocol.RegisterRuntimeSpec{{CLIKind: probe.CLIKind, CLIVersion: probe.Version, MaxConcurrency: cfg.MaxConcurrency}}}
	out, err := client.Register(ctx, req)
	var stale *apiError
	if errors.As(err, &stale) && stale.code == "stale_generation" {
		expected := stale.expectedGeneration
		if expected == nil {
			generation, lookupErr := client.currentGeneration(ctx, id.MachineID, "")
			if lookupErr != nil {
				return empty, fmt.Errorf("recover daemon registration generation: %w", lookupErr)
			}
			expected = &generation
		}
		req.ExpectedGeneration = expected
		out, err = client.Register(ctx, req)
	}
	if err != nil {
		return empty, fmt.Errorf("register daemon: %w", err)
	}
	if len(out.Runtimes) != 1 || out.Runtimes[0].ID == uuid.Nil || out.Runtimes[0].Generation < 1 {
		return empty, errors.New("server returned an invalid daemon runtime")
	}
	runtime := out.Runtimes[0]
	runtime.MachineID, runtime.CLIKind = id.MachineID, probe.CLIKind
	id.LastGeneration = &runtime.Generation
	if err := writeJSONAtomic(filepath.Join(cfg.DataDir, "identity.json"), id); err != nil {
		return empty, fmt.Errorf("save daemon generation: %w", err)
	}
	return runtime, nil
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
	cancel := d.active[id]
	d.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (d *daemon) log(err error) {
	if err != nil {
		d.logMu.Lock()
		defer d.logMu.Unlock()
		fmt.Fprintln(d.cfg.Log, d.client.redactor.RedactString(err.Error()))
	}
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
		for ctx.Err() == nil && len(d.activeIDs()) < d.cfg.MaxConcurrency {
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
			d.active[runID] = runCancel
			d.mu.Unlock()
			workers.Go(func() {
				defer func() {
					runCancel()
					d.mu.Lock()
					delete(d.active, runID)
					d.mu.Unlock()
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
	heartbeatCtx, stopHeartbeat := context.WithCancel(ctx)
	heartbeatsDone := make(chan struct{})
	go func() {
		defer close(heartbeatsDone)
		d.renewLease(heartbeatCtx, runID, leaseDeadline, stopRun, fail)
	}()
	result := d.runSession(parent, ctx, bundle, fail)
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
	in := protocol.FinishRunRequest{RuntimeID: d.runtime.ID, Generation: d.runtime.Generation,
		Outcome: result.Outcome, FailureKind: result.FailureKind, FailureMessage: result.FailureMessage, SessionID: result.SessionID}
	d.log(retryDelivery(finishCtx, func() error {
		_, err := d.client.FinishRun(finishCtx, runID, in)
		if terminalRuntimeError(err) {
			fail(err)
		}
		return err
	}))
}

func (d *daemon) runSession(parent, ctx context.Context, bundle *protocol.RunExecutionBundle, fail func(error)) agent.Result {
	runID := bundle.Run.ID
	failed := func(err error, kind string) agent.Result {
		if ctx.Err() != nil {
			return agent.Result{Outcome: "cancelled"}
		}
		message := d.client.redactor.RedactString(err.Error())
		message = agent.NewRedactor(bundle.RunToken).RedactString(message)
		return agent.Result{Outcome: "failed", FailureKind: kind, FailureMessage: strings.ReplaceAll(message, "\x00", "")}
	}
	work, release, err := prepareWorkspace(ctx, WorkspaceConfig{
		DataDir: d.cfg.DataDir, BrowseRoot: d.cfg.BrowseRoot, MachineID: d.runtime.MachineID, AllowFileGitURLs: d.cfg.AllowFileGitURLs,
	}, &d.locks, bundle)
	if err != nil {
		var preparation *PreparationError
		kind := agent.FailureTransient
		if errors.As(err, &preparation) {
			kind = agent.FailurePermanent
		}
		return failed(err, kind)
	}
	defer release()
	skills, err := d.skills.inject(ctx, runID, work.Root, bundle.Skills)
	if err != nil {
		return failed(err, agent.FailurePermanent)
	}
	defer func() { d.log(d.skills.Cleanup(runID)) }()
	dir := filepath.Join(d.cfg.DataDir, "sessions", bundle.Run.AgentID.String())
	if err := os.MkdirAll(dir, 0700); err != nil {
		return failed(err, agent.FailureTransient)
	}
	ack, err := d.client.StartRun(ctx, runID, d.runtime.ID, d.runtime.Generation)
	if err != nil {
		if terminalRuntimeError(err) {
			fail(err)
			return agent.Result{}
		}
		if serverRunEnded(err) {
			return agent.Result{}
		}
		var api *apiError
		if errors.As(err, &api) && api.code == "run_not_startable" {
			return agent.Result{Outcome: "cancelled"}
		}
		return failed(err, agent.FailureTransient)
	}
	if ack.RunID != runID || ack.Status != "running" {
		return failed(errors.New("invalid run start acknowledgement"), agent.FailureTransient)
	}
	options := agent.RunOptions{
		WorkDir: work.Name(), SessionDir: dir, SessionID: bundle.Run.SessionID,
		Prompt: runPrompt(bundle), SystemPrompt: bundle.Agent.Instructions, Model: bundle.Agent.Model, ThinkingLevel: bundle.Agent.ThinkingLevel,
		WorkspaceMCP: bundle.WorkspaceMCPServers, AgentPrivateMCP: bundle.AgentPrivateMCPServers,
		EnvVars: bundle.Agent.EnvVars, CustomArgs: bundle.Agent.CustomArgs, SkillPaths: skills, LocalUserConfigDir: d.cfg.LocalUserConfigDir,
		BatonEnv: agent.BatonRunEnv{APIURL: d.cfg.APIURL, RunToken: bundle.RunToken, RunID: runID.String(),
			AgentID: bundle.Run.AgentID.String(), WorkspaceID: d.cfg.WorkspaceID},
	}
	if ctx.Err() != nil {
		return agent.Result{Outcome: "cancelled"}
	}
	if err := work.verify(); err != nil {
		return failed(err, agent.FailurePermanent)
	}
	session, err := d.adapter.Start(ctx, options)
	if err != nil {
		return failed(err, agent.ClassifyFailure(err.Error()))
	}

	delivery, stopDelivery := context.WithCancel(parent)
	defer stopDelivery()
	settled := make(chan struct{})
	go func() {
		select {
		case <-settled:
		case <-ctx.Done():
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
	events := make(chan error, 1)
	usage := make(chan error, 1)
	type sessionUpdate struct {
		id  string
		err error
	}
	updated := make(chan sessionUpdate, 1)
	go func() {
		source := session.Events()
		err := d.sendEvents(delivery, runID, source)
		if err != nil {
			stopOnFence(err)
			session.Cancel()
			for range source {
			}
		}
		events <- err
	}()
	go func() {
		var err error
		for snapshot := range session.Usage() {
			if err != nil {
				continue
			}
			snapshot.Provider = d.client.redactor.RedactString(snapshot.Provider)
			snapshot.Model = d.client.redactor.RedactString(snapshot.Model)
			err = retryRunDelivery(delivery, func(ctx context.Context) error {
				return d.client.PostUsage(ctx, runID, protocol.UsageReportRequest{
					RuntimeID: d.runtime.ID, Generation: d.runtime.Generation, Usage: []protocol.UsageSnapshot{snapshot},
				})
			})
			stopOnFence(err)
		}
		usage <- err
	}()
	go func() {
		var update sessionUpdate
		for id := range session.SessionID() {
			if update.err != nil || !validSessionID(id) || d.client.redactor.RedactString(id) != id {
				continue
			}
			update.err = retryRunDelivery(delivery, func(ctx context.Context) error {
				return d.client.PutSession(ctx, runID, protocol.SessionUpdateRequest{
					RuntimeID: d.runtime.ID, Generation: d.runtime.Generation, SessionID: id,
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
	eventsErr, usageErr, update := <-events, <-usage, <-updated
	var deliveryErr error
	for _, err := range []error{eventsErr, usageErr, update.err} {
		if terminalRuntimeError(err) || serverRunEnded(err) {
			return agent.Result{}
		}
		deliveryErr = errors.Join(deliveryErr, err)
	}
	switch {
	case ctx.Err() != nil:
		result = agent.Result{Outcome: "cancelled"}
	case deliveryErr != nil:
		result = failed(fmt.Errorf("deliver run output: %w", deliveryErr), agent.FailureTransient)
	case waitErr != nil:
		result = failed(waitErr, agent.FailureTransient)
	}
	result.SessionID = ""
	if validSessionID(update.id) {
		result.SessionID = update.id
	}
	result.FailureMessage = strings.ReplaceAll(d.client.redactor.RedactString(result.FailureMessage), "\x00", "")
	return result
}

func validSessionID(id string) bool {
	return id != "" && len(id) <= 256 && utf8.ValidString(id) && !strings.ContainsFunc(id, unicode.IsControl)
}

func runPrompt(bundle *protocol.RunExecutionBundle) string {
	issue := bundle.Issue
	var prompt strings.Builder
	fmt.Fprintf(&prompt, "Baton issue %s: %s\nPriority: %s\nStatus: %s\n", issue.Identifier, issue.Title, issue.Priority, issue.StatusKey)
	if bundle.Project != nil {
		fmt.Fprintf(&prompt, "Project: %s\n", bundle.Project.Name)
	}
	fmt.Fprintf(&prompt, "\nUse the baton_* tools or the baton CLI to read the issue, post progress comments, or update its status.\n\nDescription:\n%s\n", issue.Description)
	return prompt.String()
}

func (d *daemon) sendEvents(ctx context.Context, runID uuid.UUID, source <-chan agent.Event) error {
	const maxBatch = 950 << 10
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	var seq int64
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
			seq++
			item := protocol.RunEventItem{Seq: seq, Kind: event.Kind, CreatedAt: event.CreatedAt,
				Payload: json.RawMessage(d.client.redactor.RedactString(string(event.Payload)))}
			raw, err := json.Marshal(item)
			if err != nil || len(raw)+257 >= maxBatch {
				code := "event_too_large"
				if err != nil {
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
