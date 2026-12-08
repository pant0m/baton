package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

func TestV100EnvironmentTOMLParserAndCwdSecurity(t *testing.T) {
	t.Parallel()
	tomlDoc := []byte(`
# Project local preview environments
[environments.web]
label = "Web Frontend" # inline comment
command = "pnpm --filter web dev"
cwd = "apps/web"
port = 3_000
url = "http://localhost:{port}"

[environments."api-server"]
label = 'Backend API'
kind = "service"
command = """
go run ./cmd/api
"""
port = 0
`)
	specs, err := ParseEnvironmentSpecs(tomlDoc)
	if err != nil {
		t.Fatalf("ParseEnvironmentSpecs: %v", err)
	}
	if len(specs) != 2 {
		t.Fatalf("expected 2 specs, got %+v", specs)
	}
	if specs[0].Name != "web" || specs[0].Label != "Web Frontend" || specs[0].Kind != "web" ||
		specs[0].Cwd != "apps/web" || specs[0].Port != 3000 || specs[0].URL != "http://localhost:{port}" {
		t.Fatalf("unexpected web spec: %+v", specs[0])
	}
	if specs[1].Name != "api-server" || specs[1].Label != "Backend API" || specs[1].Kind != "service" ||
		specs[1].Command != "go run ./cmd/api" || specs[1].Port != 0 {
		t.Fatalf("unexpected api-server spec: %+v", specs[1])
	}

	// Security: validate cwd rejects "..", outside absolute paths, and symlinks escaping workdir.
	rootDir := t.TempDir()
	outsideDir := t.TempDir()
	subDir := filepath.Join(rootDir, "apps", "web")
	if err := os.MkdirAll(subDir, 0700); err != nil {
		t.Fatal(err)
	}
	escapeLink := filepath.Join(rootDir, "escape-link")
	if err := os.Symlink(outsideDir, escapeLink); err != nil {
		t.Fatal(err)
	}

	if got, err := resolveSafeEnvironmentCwd(rootDir, "apps/web"); err != nil || !strings.HasSuffix(got, filepath.Join("apps", "web")) {
		t.Fatalf("valid relative cwd = %q, %v", got, err)
	}
	for _, bad := range []string{"../outside", "apps/../../outside", outsideDir, "escape-link"} {
		if _, err := resolveSafeEnvironmentCwd(rootDir, bad); err == nil {
			t.Fatalf("expected cwd %q to be rejected", bad)
		}
	}
}

func TestV100EnvironmentLifecycleDynamicPortGroupKillAndRingBuffer(t *testing.T) {
	browseRoot, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dataDir, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	workDir := filepath.Join(browseRoot, "project-one")
	if err := os.MkdirAll(filepath.Join(workDir, ".baton"), 0700); err != nil {
		t.Fatal(err)
	}

	childPidFile := filepath.Join(t.TempDir(), "bg-child.pid")
	envDumpFile := filepath.Join(t.TempDir(), "env-dump.txt")
	secretValue := "bat_secret_should_be_redacted_12345"
	t.Setenv("BATON_TOKEN", secretValue)
	t.Setenv("BATON_RUN_TOKEN", "bat_run_should_be_stripped")

	// Use python3 (standard on macOS/Linux) to bind 127.0.0.1:$PORT, spawn a child sleep process,
	// dump >64KiB of output containing a secret, and stay alive until killed.
	pyPath, lookErr := exec.LookPath("python3")
	if lookErr != nil {
		t.Skip("python3 not installed")
	}
	scriptPath := filepath.Join(t.TempDir(), "serve.py")
	pyScript := fmt.Sprintf(`import os, socket, subprocess, sys, time
with open(%q, "w") as f:
    for k in sorted(os.environ):
        if k.startswith("BATON_") or k in ("HOST", "PORT"):
            f.write(f"{k}={os.environ[k]}\n")
child = subprocess.Popen(["/bin/sleep", "60"])
with open(%q, "w") as f:
    f.write(str(child.pid))
sys.stdout.write("SECRET=" + %q + "\n")
sys.stdout.write("X" * 70000 + "\nTAIL_MARKER\n")
sys.stdout.flush()
s = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
s.bind(("127.0.0.1", int(os.environ["PORT"])))
s.listen(5)
while True:
    try:
        conn, _ = s.accept()
        conn.close()
    except Exception:
        time.sleep(0.1)
`, envDumpFile, childPidFile, secretValue)
	if err := os.WriteFile(scriptPath, []byte(pyScript), 0700); err != nil {
		t.Fatal(err)
	}

	tomlBody := fmt.Sprintf(`
[environments.dev]
label = "Dev Server"
command = "%s %s"
port = 0
url = "http://127.0.0.1:{port}/app"

[environments.crasher]
label = "Crasher"
command = "echo boom >&2; exit 7"
port = 0
`, pyPath, scriptPath)
	if err := os.WriteFile(filepath.Join(workDir, ".baton", "environments.toml"), []byte(tomlBody), 0600); err != nil {
		t.Fatal(err)
	}

	var reportMu sync.Mutex
	var reports []protocol.IssueEnvironmentSnapshot
	reportNotify := make(chan protocol.IssueEnvironmentSnapshot, 8)
	redactor := agent.NewRedactor(secretValue)
	mgr := NewEnvironmentManager(redactor, func(_ context.Context, _ uuid.UUID, _ int64, snap protocol.IssueEnvironmentSnapshot) {
		reportMu.Lock()
		reports = append(reports, snap)
		reportMu.Unlock()
		select {
		case reportNotify <- snap:
		default:
		}
	})
	defer mgr.Close()

	cfg := Config{DataDir: dataDir, BrowseRoot: browseRoot}
	rtID := uuid.New()
	issueID := uuid.New()
	rpc := &rpcHandler{
		cfg:     cfg,
		runtime: protocol.RegisteredRuntime{ID: rtID, Generation: 1},
		envs:    mgr,
	}

	// 1. RPC list_specs
	listPayload, _ := json.Marshal(protocol.EnvironmentListSpecsRequest{IssueID: issueID, WorkDir: workDir})
	listResp := rpc.handle(t.Context(), protocol.RPCRequestPayload{Method: protocol.RPCEnvironmentListSpecs, Params: listPayload})
	if !listResp.OK {
		t.Fatalf("list_specs RPC failed: %+v", listResp.Error)
	}
	var specOut protocol.EnvironmentListSpecsResponse
	if err := json.Unmarshal(listResp.Result, &specOut); err != nil || len(specOut.Specs) != 2 {
		t.Fatalf("unexpected specs: %+v (%v)", specOut, err)
	}

	// 2. RPC control start -> dynamic port allocated, transitions to running, ServesFrom == true.
	ctrlPayload, _ := json.Marshal(protocol.EnvironmentControlRequest{
		IssueID: issueID, WorkDir: workDir, Action: "start", Name: "dev",
	})
	ctrlResp := rpc.handle(t.Context(), protocol.RPCRequestPayload{Method: protocol.RPCEnvironmentControl, Params: ctrlPayload})
	if !ctrlResp.OK {
		t.Fatalf("control start RPC failed: %+v", ctrlResp.Error)
	}
	var started protocol.EnvironmentControlResponse
	if err := json.Unmarshal(ctrlResp.Result, &started); err != nil {
		t.Fatal(err)
	}
	if started.Environment.Port <= 0 || started.Environment.URL != fmt.Sprintf("http://127.0.0.1:%d/app", started.Environment.Port) {
		t.Fatalf("unexpected port/URL: %+v", started.Environment)
	}
	if !mgr.ServesFrom(workDir) {
		t.Fatal("expected ServesFrom(workDir) == true while environment is active")
	}

	if started.Environment.State != "running" {
		deadline := time.After(5 * time.Second)
		for {
			select {
			case snap := <-reportNotify:
				if snap.LocalKey == "dev" && snap.State == "running" {
					goto ready
				}
			case <-deadline:
				t.Fatal("timed out waiting for environment to report running state")
			}
		}
	}
ready:

	// Verify BATON_* env vars were stripped and HOST/PORT were injected.
	envDump, err := os.ReadFile(envDumpFile)
	if err != nil {
		t.Fatalf("read env dump: %v", err)
	}
	if strings.Contains(string(envDump), "BATON_") {
		t.Fatalf("environment process leaked BATON_* variables: %s", envDump)
	}
	if !strings.Contains(string(envDump), "HOST=127.0.0.1") || !strings.Contains(string(envDump), fmt.Sprintf("PORT=%d", started.Environment.Port)) {
		t.Fatalf("missing HOST/PORT in child env: %s", envDump)
	}

	// 3. RPC logs -> capped at 64 KiB, truncated == true, secret redacted!
	logsPayload, _ := json.Marshal(protocol.EnvironmentLogsRequest{IssueID: issueID, LocalKey: "dev"})
	logsResp := rpc.handle(t.Context(), protocol.RPCRequestPayload{Method: protocol.RPCEnvironmentLogs, Params: logsPayload})
	if !logsResp.OK {
		t.Fatalf("logs RPC failed: %+v", logsResp.Error)
	}
	var logsOut protocol.EnvironmentLogsResponse
	if err := json.Unmarshal(logsResp.Result, &logsOut); err != nil {
		t.Fatal(err)
	}
	if !logsOut.Truncated || len(logsOut.Logs) > maxEnvironmentLogBytes || !strings.Contains(logsOut.Logs, "TAIL_MARKER") {
		t.Fatalf("unexpected ring buffer logs: len=%d truncated=%v", len(logsOut.Logs), logsOut.Truncated)
	}
	if strings.Contains(logsOut.Logs, secretValue) {
		t.Fatal("environment logs leaked unredacted secret")
	}

	// Read spawned child PID before stopping process group.
	rawPid, err := os.ReadFile(childPidFile)
	if err != nil {
		t.Fatalf("read child pid: %v", err)
	}
	childPID, err := strconv.Atoi(strings.TrimSpace(string(rawPid)))
	if err != nil || childPID <= 0 {
		t.Fatalf("invalid child pid %q: %v", rawPid, err)
	}

	// 4. RPC control stop -> kills entire process group (including child sleep) & ServesFrom == false!
	stopPayload, _ := json.Marshal(protocol.EnvironmentControlRequest{
		IssueID: issueID, WorkDir: workDir, Action: "stop", Name: "dev",
	})
	stopResp := rpc.handle(t.Context(), protocol.RPCRequestPayload{Method: protocol.RPCEnvironmentControl, Params: stopPayload})
	if !stopResp.OK {
		t.Fatalf("control stop RPC failed: %+v", stopResp.Error)
	}
	if mgr.ServesFrom(workDir) {
		t.Fatal("expected ServesFrom(workDir) == false after stop")
	}
	// Verify child process in process group is dead.
	dead := false
	for range 20 {
		if err := exec.Command("kill", "-0", strconv.Itoa(childPID)).Run(); err != nil {
			dead = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !dead {
		t.Fatalf("expected child process %d in process group to be terminated", childPID)
	}

	// 5. Early-exiting command transitions to "exited".
	crashPayload, _ := json.Marshal(protocol.EnvironmentControlRequest{
		IssueID: issueID, WorkDir: workDir, Action: "start", Name: "crasher",
	})
	crashResp := rpc.handle(t.Context(), protocol.RPCRequestPayload{Method: protocol.RPCEnvironmentControl, Params: crashPayload})
	if !crashResp.OK {
		t.Fatalf("crasher start RPC failed: %+v", crashResp.Error)
	}
	var crashOut protocol.EnvironmentControlResponse
	_ = json.Unmarshal(crashResp.Result, &crashOut)
	if crashOut.Environment.State != "exited" {
		deadline := time.After(5 * time.Second)
		for {
			select {
			case snap := <-reportNotify:
				if snap.LocalKey == "crasher" && snap.State == "exited" {
					goto crashed
				}
			case <-deadline:
				t.Fatalf("expected crasher to transition to exited, got %s", crashOut.Environment.State)
			}
		}
	}
crashed:
	_ = reports
}

type recordingBaseAdapter struct {
	kind     string
	lastOpts agent.RunOptions
}

func (r *recordingBaseAdapter) Kind() string { return r.kind }
func (r *recordingBaseAdapter) Probe(context.Context) (agent.ProbeInfo, error) {
	return agent.ProbeInfo{Available: true, Version: "2.0.0"}, nil
}
func (r *recordingBaseAdapter) Start(_ context.Context, opts agent.RunOptions) (agent.Session, error) {
	r.lastOpts = opts
	return nil, fmt.Errorf("captured")
}
func (r *recordingBaseAdapter) GenerateDraft(context.Context, agent.GenerateOptions) (protocol.GenerateAgentResponse, error) {
	return protocol.GenerateAgentResponse{}, nil
}
func (r *recordingBaseAdapter) ListModels(context.Context, agent.ListModelsOptions) (protocol.ListModelsResponse, error) {
	return protocol.ListModelsResponse{}, nil
}
func (r *recordingBaseAdapter) ProviderStatus(context.Context, agent.ProviderStatusOptions) (protocol.ProviderStatusResponse, error) {
	return protocol.ProviderStatusResponse{}, nil
}

func TestV100ProfileAdapterWrappingAndDaemonDiscovery(t *testing.T) {
	t.Parallel()
	family := agent.EngineKinds()[0]
	base := &recordingBaseAdapter{kind: family}
	wrapped := newProfileAdapter(base, protocol.DaemonRuntimeProfile{
		ID:             uuid.New(),
		Name:           "Custom Gateway",
		Slug:           "custom_gw",
		RuntimeKey:     "prof_custom_gw",
		ProtocolFamily: family,
		CommandPath:    "/usr/local/bin/custom-gw",
		FixedArgs:      []string{"--gateway", "corp"},
		EnvOverrides: map[string]string{
			"CUSTOM_API_KEY":  "sk-profile-secret",
			"BATON_RUN_TOKEN": "attempted-override-must-be-ignored",
			"PATH":            "/evil/path",
		},
	})

	if wrapped.Kind() != "prof_custom_gw" || adapterEngineKind(wrapped) != family {
		t.Fatalf("unexpected kind/family: kind=%s family=%s", wrapped.Kind(), adapterEngineKind(wrapped))
	}
	probe, err := wrapped.Probe(t.Context())
	if err != nil || probe.CLIKind != "prof_custom_gw" {
		t.Fatalf("probe = %+v, %v", probe, err)
	}
	_, _ = wrapped.Start(t.Context(), agent.RunOptions{
		CustomArgs: []string{"--agent-arg"},
		EnvVars:    map[string]string{"AGENT_VAR": "1", "BATON_RUN_TOKEN": "real-run-token"},
	})
	if !slices.Equal(base.lastOpts.CustomArgs, []string{"--gateway", "corp", "--agent-arg"}) {
		t.Fatalf("CustomArgs = %v, want fixed_args prepended", base.lastOpts.CustomArgs)
	}
	if base.lastOpts.EnvVars["CUSTOM_API_KEY"] != "sk-profile-secret" || base.lastOpts.EnvVars["AGENT_VAR"] != "1" {
		t.Fatalf("EnvVars = %+v", base.lastOpts.EnvVars)
	}
	if base.lastOpts.EnvVars["BATON_RUN_TOKEN"] != "real-run-token" {
		t.Fatalf("BATON_RUN_TOKEN was overridden: %+v", base.lastOpts.EnvVars)
	}
	if _, hasPath := base.lastOpts.EnvVars["PATH"]; hasPath {
		t.Fatalf("PATH override should have been rejected: %+v", base.lastOpts.EnvVars)
	}

	// Verify probeRuntimeProfiles against mock HTTP server with fake binary.
	fakeBin := filepath.Join(t.TempDir(), "fake-profile-cli")
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\nif [ \"${1-}\" = --version ]; then echo '3.2.1'; exit 0; fi\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	id, err := loadIdentity(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/daemon/runtime-profiles" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var req protocol.ResolveDaemonRuntimeProfilesRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.MachineID != id.MachineID || req.DaemonSecret != id.DaemonSecret {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_ = json.NewEncoder(w).Encode(protocol.ResolveDaemonRuntimeProfilesResponse{
			Profiles: []protocol.DaemonRuntimeProfile{{
				ID:             uuid.New(),
				Name:           "Probed Profile",
				Slug:           "probed",
				RuntimeKey:     "prof_probed",
				ProtocolFamily: family,
				CommandPath:    fakeBin,
				FixedArgs:      []string{"--fast"},
				EnvOverrides:   map[string]string{"PROFILE_KEY": "secret-val"},
			}},
		})
	}))
	defer srv.Close()

	enable := true
	cfg := Config{
		APIURL:                srv.URL,
		PAT:                   "bat_0123456789abcdef0123456789abcdef01234567",
		WorkspaceID:           uuid.NewString(),
		DataDir:               dataDir,
		LocalUserConfigDir:    t.TempDir(),
		EnableRuntimeProfiles: &enable,
	}
	client, err := newClient(cfg, id.DaemonSecret)
	if err != nil {
		t.Fatal(err)
	}
	adapters, probes, err := probeRuntimeProfiles(t.Context(), cfg, client, id, nil)
	if err != nil || len(adapters) != 1 || len(probes) != 1 || probes[0].CLIKind != "prof_probed" {
		t.Fatalf("probeRuntimeProfiles = %v, %+v, %v", adapters, probes, err)
	}
}

func initTestGitRepoForGC(t *testing.T, dir string, gitignore string, trackedFiles map[string]string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s (%v)", args, out, err)
		}
	}
	runGit("init")
	if gitignore != "" {
		if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(gitignore), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for rel, content := range trackedFiles {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	runGit("add", "-A")
	runGit("commit", "-m", "init")
}

func TestV100IdleWorktreeArtifactGCSafetyAndReclamation(t *testing.T) {
	t.Parallel()
	dataDir, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	externalUserRepo, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	oldTime := now.Add(-13 * time.Hour)
	recentTime := now.Add(-2 * time.Hour)

	projID := uuid.NewString()
	idleWT := filepath.Join(dataDir, "worktrees", projID, uuid.NewString())
	recentWT := filepath.Join(dataDir, "worktrees", projID, uuid.NewString())
	lockedWT := filepath.Join(dataDir, "worktrees", projID, uuid.NewString())
	servingWT := filepath.Join(dataDir, "worktrees", projID, uuid.NewString())

	gitignore := "node_modules/\n.next/\ndist/\n.venv/\n"
	for _, wt := range []string{idleWT, recentWT, lockedWT, servingWT} {
		initTestGitRepoForGC(t, wt, gitignore, map[string]string{
			"src/index.ts":        "export const x = 1;\n",
			"target/important.rs": "pub fn keep_me() {}\n", // tracked target/ must NEVER be deleted!
			"build/unignored.txt": "not in gitignore!\n",   // unignored build/ must NEVER be deleted!
		})
		for _, ignoredDir := range []string{"node_modules", ".next", filepath.Join("packages", "app", "dist")} {
			p := filepath.Join(wt, ignoredDir)
			if err := os.MkdirAll(p, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(p, "heavy.bin"), bytes.Repeat([]byte("A"), 4096), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}

	// External user repository outside <DataDir>/worktrees must NEVER be touched.
	initTestGitRepoForGC(t, externalUserRepo, "node_modules/\n", map[string]string{"README.md": "hi"})
	extNM := filepath.Join(externalUserRepo, "node_modules")
	if err := os.MkdirAll(extNM, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extNM, "pkg.js"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(externalUserRepo, oldTime, oldTime)

	// Symlink named ".venv" inside idleWT pointing to an outside directory must be skipped via os.Lstat!
	outsideTarget := t.TempDir()
	outsideFile := filepath.Join(outsideTarget, "must_survive.txt")
	if err := os.WriteFile(outsideFile, []byte("survive"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideTarget, filepath.Join(idleWT, ".venv")); err != nil {
		t.Fatal(err)
	}

	// Stamp activity markers.
	touchManagedWorktreeActivity(dataDir, idleWT, oldTime)
	touchManagedWorktreeActivity(dataDir, recentWT, recentTime)
	touchManagedWorktreeActivity(dataDir, lockedWT, oldTime)
	touchManagedWorktreeActivity(dataDir, servingWT, oldTime)

	// Lock lockedWT in DirLocks to simulate an active agent run.
	locks := &DirLocks{}
	unlock, err := locks.Acquire(t.Context(), lockedWT)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()

	// Mark servingWT as serving a live local environment.
	envMgr := NewEnvironmentManager(nil, nil)
	envMgr.entries[envInstanceKey{issueID: uuid.New(), localKey: "web"}] = &managedEnvironment{
		rootDir: servingWT,
		cwd:     servingWT,
		state:   "running",
	}

	var logBuf bytes.Buffer
	stats, err := SweepIdleWorktreeArtifacts(t.Context(), ArtifactGCConfig{
		DataDir:       dataDir,
		Locks:         locks,
		Environments:  envMgr,
		IdleThreshold: 12 * time.Hour,
		Now:           func() time.Time { return now },
		Log:           &logBuf,
	})
	if err != nil {
		t.Fatalf("SweepIdleWorktreeArtifacts: %v", err)
	}
	if stats.SweptWorktrees != 1 || stats.RemovedDirs != 3 || stats.ReclaimedBytes < 3*4096 {
		t.Fatalf("unexpected GC stats: %+v (log=%q)", stats, logBuf.String())
	}
	if !strings.Contains(logBuf.String(), "reclaimed") {
		t.Fatalf("expected GC log to report reclaimed bytes, got %q", logBuf.String())
	}

	// Verify idleWT git-ignored heavy dirs were deleted:
	for _, removed := range []string{"node_modules", ".next", filepath.Join("packages", "app", "dist")} {
		if _, err := os.Lstat(filepath.Join(idleWT, removed)); !os.IsNotExist(err) {
			t.Fatalf("expected %s in idleWT to be removed, err=%v", removed, err)
		}
	}
	// Verify tracked target/, unignored build/, and symlink target survived:
	for _, kept := range []string{
		filepath.Join(idleWT, "target", "important.rs"),
		filepath.Join(idleWT, "build", "unignored.txt"),
		outsideFile,
		filepath.Join(recentWT, "node_modules", "heavy.bin"),
		filepath.Join(lockedWT, "node_modules", "heavy.bin"),
		filepath.Join(servingWT, "node_modules", "heavy.bin"),
		filepath.Join(externalUserRepo, "node_modules", "pkg.js"),
	} {
		if _, err := os.Stat(kept); err != nil {
			t.Fatalf("expected %s to survive GC, got err=%v", kept, err)
		}
	}
}
