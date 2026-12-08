package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

type harnessMockServer struct {
	server     *httptest.Server
	mu         sync.Mutex
	events     []protocol.RunEventItem
	finishedCh chan protocol.FinishRunRequest
}

func newHarnessMockServer(t *testing.T, runID uuid.UUID) *harnessMockServer {
	t.Helper()
	m := &harnessMockServer{
		finishedCh: make(chan protocol.FinishRunRequest, 1),
	}
	m.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/start"):
			respond(t, w, protocol.StartRunResponse{RunID: runID, Status: "running", StartedAt: time.Now()})
		case strings.HasSuffix(r.URL.Path, "/heartbeat"):
			respond(t, w, protocol.RunHeartbeatResponse{RunID: runID, Status: "running", LeaseUntil: time.Now().Add(time.Minute)})
		case strings.HasSuffix(r.URL.Path, "/events"):
			in := readRequest[protocol.EventsBatchRequest](t, r)
			var last int64
			m.mu.Lock()
			for _, ev := range in.Events {
				m.events = append(m.events, ev)
				last = ev.Seq
			}
			m.mu.Unlock()
			respond(t, w, protocol.EventsBatchResponse{Inserted: len(in.Events), AckedSeq: last})
		case strings.HasSuffix(r.URL.Path, "/usage"),
			strings.HasSuffix(r.URL.Path, "/diff"),
			strings.HasSuffix(r.URL.Path, "/session"),
			strings.HasSuffix(r.URL.Path, "/directory-wait"):
			w.WriteHeader(http.StatusNoContent)
		case strings.HasSuffix(r.URL.Path, "/finish"):
			in := readRequest[protocol.FinishRunRequest](t, r)
			select {
			case m.finishedCh <- in:
			default:
			}
			respond(t, w, protocol.FinishRunResponse{RunID: runID, Status: in.Outcome})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(m.server.Close)
	return m
}

func (m *harnessMockServer) recordedEvents() []protocol.RunEventItem {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]protocol.RunEventItem, len(m.events))
	copy(out, m.events)
	return out
}

func newCompletedSession(sessionID, text string) agent.Session {
	sess := newFakeGuardrailSession(false)
	go func() {
		if sessionID != "" {
			sess.sessionID <- sessionID
		}
		if text != "" {
			raw, _ := json.Marshal(protocol.Block(text))
			sess.events <- agent.Event{Kind: protocol.EventKindMessage, Payload: raw, CreatedAt: time.Now().UTC()}
		}
		sess.finish()
	}()
	return sess
}

func TestPreCompleteVerificationRepairLoopEventsAndRedaction(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX sh verification command fixture")
	}
	_, cloneDir := initBareAndCloneRepo(t, "acme", "verify-repair")
	browseRoot := filepath.Dir(cloneDir)
	dataDir, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	wsID, runtimeID, runID, issueID, projID, agentID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	mockSrv := newHarnessMockServer(t, runID)

	cfg := Config{
		APIURL: mockSrv.server.URL, PAT: testPAT, WorkspaceID: wsID.String(),
		DataDir: dataDir, BrowseRoot: browseRoot, MaxConcurrency: 1,
		RunHeartbeatInterval: time.Second, AllowFileGitURLs: true,
	}
	client, err := newClient(cfg, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}

	var startCount atomic.Int32
	var repairPrompt string
	var repairSessionID string
	var promptMu sync.Mutex

	// Pick an engine without PrivateSessionStore so sessionID resume is asserted directly.
	var engineKind string
	for _, e := range agent.Engines() {
		if !e.Capabilities.PrivateSessionStore {
			engineKind = e.Kind
			break
		}
	}

	d := &daemon{
		cfg:     cfg,
		client:  client,
		runtime: protocol.RegisteredRuntime{ID: runtimeID, WorkspaceID: wsID, MachineID: "m1", Generation: 1},
		skills:  SkillManager{DataDir: dataDir},
		locks:   &DirLocks{},
		active:  make(map[uuid.UUID]*activeRun),
		adapter: staticSessionAdapter{
			kind: engineKind,
			start: func(_ context.Context, opts agent.RunOptions) (agent.Session, error) {
				call := startCount.Add(1)
				if call == 1 {
					// Initial turn introduces a bug file that fails verification.
					if err := os.WriteFile(filepath.Join(opts.WorkDir, "status.txt"), []byte("broken\n"), 0600); err != nil {
						return nil, err
					}
					return newCompletedSession("sess-initial-1", "initial implementation"), nil
				}
				// Repair turn records prompt & resumed sessionID and fixes the file!
				promptMu.Lock()
				repairPrompt = opts.Prompt
				repairSessionID = opts.SessionID
				promptMu.Unlock()
				if err := os.WriteFile(filepath.Join(opts.WorkDir, "status.txt"), []byte("fixed\n"), 0600); err != nil {
					return nil, err
				}
				return newCompletedSession("sess-repair-only", "fixed verification failure"), nil
			},
		},
	}

	const agentSecret = "sk-verify-secret-should-be-redacted-999"
	bundle := &protocol.RunExecutionBundle{
		Run: protocol.RunDescriptor{
			ID: runID, WorkspaceID: wsID, Scope: "issue", IssueID: issueID,
			AgentID: agentID, RuntimeID: runtimeID, Generation: 1, RunMode: "json", TriggerKind: "assign",
		},
		RunToken: testRunToken,
		Issue:    protocol.IssueSnapshot{ID: issueID, Identifier: "BAT-101", Title: "Fix check"},
		Project: &protocol.ProjectSnapshot{
			ID:   projID,
			Name: "VerifyRepo",
			Resources: []protocol.ProjectResourceSnapshot{{
				ID: uuid.New(), Kind: "local_directory", MachineID: "m1", Path: cloneDir, Mode: "worktree",
			}},
		},
		Agent: protocol.AgentExecutionConfig{
			ID:      agentID,
			Name:    "Builder",
			EnvVars: map[string]string{"VERIFY_SECRET": agentSecret},
		},
		Verification: &protocol.VerificationPolicy{
			MaxRepairAttempts: 2,
			BlockOnFailure:    true,
			Checks: []protocol.VerificationCheck{
				{
					Name:           "env_hygiene",
					Command:        `test -z "${BATON_RUN_TOKEN:-}" && echo "env-clean"`,
					TimeoutSeconds: 15,
					When:           "always",
				},
				{
					Name:           "unit_test",
					Command:        `grep -q '^fixed$' status.txt || { echo "FAIL leak ` + agentSecret + ` token=${BATON_RUN_TOKEN:-unset}"; exit 2; }`,
					TimeoutSeconds: 15,
					When:           "on_code_change",
				},
			},
		},
	}

	d.execute(t.Context(), t.Context(), bundle, time.Now().Add(time.Minute), func(err error) {
		t.Errorf("unexpected fatal error: %v", err)
	})

	fin := receive(t, mockSrv.finishedCh)
	if fin.Outcome != "completed" {
		t.Fatalf("FinishRunRequest = %+v, want completed after repair", fin)
	}
	if fin.SessionID != "sess-initial-1" {
		t.Errorf("continuation session = %q", fin.SessionID)
	}
	if startCount.Load() != 2 {
		t.Fatalf("adapter.Start calls = %d, want 2 (1 main + 1 repair)", startCount.Load())
	}

	promptMu.Lock()
	gotPrompt, gotSID := repairPrompt, repairSessionID
	promptMu.Unlock()
	if gotSID != "sess-initial-1" {
		t.Fatalf("repair turn SessionID = %q, want sess-initial-1", gotSID)
	}
	if !strings.Contains(gotPrompt, "unit_test") || !strings.Contains(gotPrompt, "Exit code: 2") {
		t.Fatalf("repair prompt missing failing check details:\n%s", gotPrompt)
	}
	if strings.Contains(gotPrompt, "env_hygiene") {
		t.Fatalf("repair prompt should include ONLY failing checks, not passing env_hygiene:\n%s", gotPrompt)
	}
	if strings.Contains(gotPrompt, agentSecret) || strings.Contains(gotPrompt, testRunToken) {
		t.Fatalf("repair prompt leaked secret:\n%s", gotPrompt)
	}

	// Attempt 1: env_hygiene pass, unit_test fail; Attempt 2: env_hygiene pass, unit_test pass.
	if len(fin.Verification) != 4 {
		t.Fatalf("Verification results = %+v, want 4 entries across 2 attempts", fin.Verification)
	}
	if fin.Verification[1].Name != "unit_test" || fin.Verification[1].Passed || fin.Verification[1].ExitCode != 2 || fin.Verification[1].Attempt != 1 {
		t.Fatalf("attempt 1 unit_test = %+v", fin.Verification[1])
	}
	if strings.Contains(fin.Verification[1].OutputSnippet, agentSecret) || !strings.Contains(fin.Verification[1].OutputSnippet, "token=unset") {
		t.Fatalf("output snippet redaction/env stripping failed: %q", fin.Verification[1].OutputSnippet)
	}
	if fin.Verification[3].Name != "unit_test" || !fin.Verification[3].Passed || fin.Verification[3].Attempt != 2 {
		t.Fatalf("attempt 2 unit_test = %+v", fin.Verification[3])
	}

	// Verify canonical tool_start / tool_end events with baton_verify:* names and strictly increasing seq!
	events := mockSrv.recordedEvents()
	var sawVerifyStart, sawVerifyEnd bool
	var prevSeq int64
	for _, ev := range events {
		if ev.Seq <= prevSeq {
			t.Fatalf("non-monotonic event seq: %d after %d", ev.Seq, prevSeq)
		}
		prevSeq = ev.Seq
		if strings.Contains(string(ev.Payload), agentSecret) {
			t.Fatalf("event leaked secret: %s", ev.Payload)
		}
		norm := protocol.NormalizeRunEvent(ev.Kind, ev.Payload)
		if norm.Tool != nil && norm.Tool.Name == "baton_verify:unit_test" {
			if ev.Kind == protocol.EventKindToolStart {
				sawVerifyStart = true
			}
			if ev.Kind == protocol.EventKindToolEnd {
				sawVerifyEnd = true
			}
		}
	}
	if !sawVerifyStart || !sawVerifyEnd {
		t.Fatalf("missing canonical baton_verify:unit_test tool events (start=%v end=%v)", sawVerifyStart, sawVerifyEnd)
	}
}

func TestPreCompleteVerificationSkipOnNoCodeChange(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX sh verification command fixture")
	}
	_, cloneDir := initBareAndCloneRepo(t, "acme", "verify-skip")
	browseRoot := filepath.Dir(cloneDir)
	dataDir, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	wsID, runtimeID, runID, issueID, projID, agentID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	mockSrv := newHarnessMockServer(t, runID)
	cfg := Config{
		APIURL: mockSrv.server.URL, PAT: testPAT, WorkspaceID: wsID.String(),
		DataDir: dataDir, BrowseRoot: browseRoot, MaxConcurrency: 1,
		RunHeartbeatInterval: time.Second, AllowFileGitURLs: true,
	}
	client, err := newClient(cfg, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}

	d := &daemon{
		cfg:     cfg,
		client:  client,
		runtime: protocol.RegisteredRuntime{ID: runtimeID, WorkspaceID: wsID, MachineID: "m1", Generation: 1},
		skills:  SkillManager{DataDir: dataDir},
		locks:   &DirLocks{},
		active:  make(map[uuid.UUID]*activeRun),
		adapter: staticSessionAdapter{
			kind: agent.EngineKinds()[0],
			start: func(_ context.Context, _ agent.RunOptions) (agent.Session, error) {
				// Agent makes NO file changes.
				return newCompletedSession("s1", "reviewed only, no edits"), nil
			},
		},
	}

	bundle := &protocol.RunExecutionBundle{
		Run: protocol.RunDescriptor{
			ID: runID, WorkspaceID: wsID, Scope: "issue", IssueID: issueID,
			AgentID: agentID, RuntimeID: runtimeID, Generation: 1, RunMode: "json", TriggerKind: "assign",
		},
		RunToken: testRunToken,
		Issue:    protocol.IssueSnapshot{ID: issueID, Identifier: "BAT-102", Title: "No code changes"},
		Project: &protocol.ProjectSnapshot{
			ID:   projID,
			Name: "SkipRepo",
			Resources: []protocol.ProjectResourceSnapshot{{
				ID: uuid.New(), Kind: "local_directory", MachineID: "m1", Path: cloneDir, Mode: "worktree",
			}},
		},
		Agent: protocol.AgentExecutionConfig{ID: agentID, Name: "Reviewer"},
		Verification: &protocol.VerificationPolicy{
			BlockOnFailure: true,
			Checks: []protocol.VerificationCheck{
				{Name: "code_only", Command: "exit 1", TimeoutSeconds: 10, When: "on_code_change"},
				{Name: "always_ok", Command: "echo ok", TimeoutSeconds: 10, When: "always"},
			},
		},
	}

	d.execute(t.Context(), t.Context(), bundle, time.Now().Add(time.Minute), func(err error) {
		t.Errorf("unexpected fatal error: %v", err)
	})

	fin := receive(t, mockSrv.finishedCh)
	if fin.Outcome != "completed" {
		t.Fatalf("FinishRunRequest = %+v, want completed with on_code_change skipped", fin)
	}
	if len(fin.Verification) != 1 || fin.Verification[0].Name != "always_ok" || !fin.Verification[0].Passed {
		t.Fatalf("Verification = %+v, want only always_ok", fin.Verification)
	}
}

func TestPreCompleteVerificationBlockOnFailureSkipsShip(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX sh verification command fixture")
	}
	bareDir, cloneDir := initBareAndCloneRepo(t, "acme", "verify-block")
	browseRoot := filepath.Dir(cloneDir)
	dataDir, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	var ghCalled atomic.Bool
	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		ghCalled.Store(true)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer ghSrv.Close()

	wsID, runtimeID, runID, issueID, projID, agentID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	mockSrv := newHarnessMockServer(t, runID)
	cfg := Config{
		APIURL: mockSrv.server.URL, PAT: testPAT, WorkspaceID: wsID.String(),
		DataDir: dataDir, BrowseRoot: browseRoot, MaxConcurrency: 1,
		RunHeartbeatInterval: time.Second, AllowFileGitURLs: true,
	}
	client, err := newClient(cfg, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}

	var startCount atomic.Int32
	d := &daemon{
		cfg:     cfg,
		client:  client,
		runtime: protocol.RegisteredRuntime{ID: runtimeID, WorkspaceID: wsID, MachineID: "m1", Generation: 1},
		skills:  SkillManager{DataDir: dataDir},
		locks:   &DirLocks{},
		active:  make(map[uuid.UUID]*activeRun),
		adapter: staticSessionAdapter{
			kind: agent.EngineKinds()[0],
			start: func(_ context.Context, opts agent.RunOptions) (agent.Session, error) {
				n := startCount.Add(1)
				// A different failure on every attempt keeps repairing up to the cap.
				_ = os.WriteFile(filepath.Join(opts.WorkDir, "change.txt"), []byte(strings.Repeat("still broken ", int(n))+"\n"), 0600)
				return newCompletedSession("s1", "done"), nil
			},
		},
	}

	bundle := &protocol.RunExecutionBundle{
		Run: protocol.RunDescriptor{
			ID: runID, WorkspaceID: wsID, Scope: "issue", IssueID: issueID,
			AgentID: agentID, RuntimeID: runtimeID, Generation: 1, RunMode: "json", TriggerKind: "assign",
		},
		RunToken: testRunToken,
		Issue:    protocol.IssueSnapshot{ID: issueID, Identifier: "BAT-103", Title: "Block ship"},
		Project: &protocol.ProjectSnapshot{
			ID:   projID,
			Name: "BlockRepo",
			Resources: []protocol.ProjectResourceSnapshot{{
				ID: uuid.New(), Kind: "local_directory", MachineID: "m1", Path: cloneDir,
				Mode: "worktree", AutoPR: true, BaseBranch: "main",
			}},
		},
		Agent: protocol.AgentExecutionConfig{
			ID:      agentID,
			Name:    "Builder",
			EnvVars: map[string]string{"GITHUB_API_URL": ghSrv.URL, "GITHUB_TOKEN": "ghp_testtoken1234567890abcdef1234567890"},
		},
		Verification: &protocol.VerificationPolicy{
			MaxRepairAttempts: 5, // must be capped at 2!
			BlockOnFailure:    true,
			Checks: []protocol.VerificationCheck{
				{Name: "lint", Command: "cat change.txt >&2; exit 1", TimeoutSeconds: 10, When: "always"},
			},
		},
	}

	d.execute(t.Context(), t.Context(), bundle, time.Now().Add(time.Minute), func(err error) {
		t.Errorf("unexpected fatal error: %v", err)
	})

	fin := receive(t, mockSrv.finishedCh)
	if fin.Outcome != "failed" || fin.FailureKind != agent.FailurePermanent || fin.FailureCode != FailureCodeVerificationFailed {
		t.Fatalf("FinishRunRequest = %+v, want failed / permanent / %q", fin, FailureCodeVerificationFailed)
	}
	if fin.PRURL != "" {
		t.Fatalf("PRURL should be empty when verification blocks ship, got %q", fin.PRURL)
	}
	if ghCalled.Load() {
		t.Fatal("GitHub API should never be called when verification fails with BlockOnFailure")
	}
	if startCount.Load() != 3 {
		t.Fatalf("adapter.Start calls = %d, want 3 (1 main + 2 capped repairs)", startCount.Load())
	}
	if len(fin.Verification) != 3 {
		t.Fatalf("Verification count = %d, want 3 attempts", len(fin.Verification))
	}
	// Verify branch was NOT pushed to bare origin!
	if fin.BranchName != "" {
		if _, err := localGit(WorkspaceConfig{AllowFileGitURLs: true}).Output(t.Context(), bareDir, "rev-parse", "--verify", "refs/heads/"+fin.BranchName); err == nil {
			t.Fatalf("branch %s was pushed to bare origin despite verification_failed", fin.BranchName)
		}
	}
}

func TestPreCompleteVerificationDockerWorktreeRunsInsideContainer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX sh fake docker fixture")
	}
	t.Setenv("BATON_RUN_TOKEN", testRunToken)
	_, cloneDir := initBareAndCloneRepo(t, "acme", "verify-docker")
	browseRoot := filepath.Dir(cloneDir)
	dataDir, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	tmp := t.TempDir()
	dockerVerifyLog := filepath.Join(tmp, "docker-verify-args.txt")
	dockerEnvDump := filepath.Join(tmp, "docker-verify-env.txt")
	fakeDocker := filepath.Join(tmp, "fake-docker")
	dockerScript := `#!/bin/sh
set -eu
printf '%s\n' "$@" > "` + dockerVerifyLog + `"
shift
envfile=""
workdir=""
while [ $# -gt 0 ]; do
  case "$1" in
    --rm|-i|--init) shift ;;
    --security-opt|--cap-drop|--network|--env-file|--cidfile|-w|-v)
      if [ "$1" = "--env-file" ]; then envfile="$2"; fi
      if [ "$1" = "-w" ]; then workdir="$2"; fi
      shift 2
      ;;
    --add-host=*) shift ;;
    *)
      image="$1"
      shift
      break
      ;;
  esac
done
if [ -n "$envfile" ]; then
  cp "$envfile" "` + dockerEnvDump + `"
  unset BATON_RUN_TOKEN || true
  while IFS= read -r line || [ -n "$line" ]; do
    case "$line" in
      *=*)
        k="${line%%=*}"
        v="${line#*=}"
        export "$k=$v" 2>/dev/null || true
        ;;
    esac
  done < "$envfile"
fi
export VERIFY_CONTAINER_IMAGE="$image"
if [ -n "$workdir" ]; then cd "$workdir"; fi
exec "$@"
`
	if err := os.WriteFile(fakeDocker, []byte(dockerScript), 0700); err != nil {
		t.Fatal(err)
	}

	wsID, runtimeID, runID, issueID, projID, agentID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	mockSrv := newHarnessMockServer(t, runID)
	cfg := Config{
		APIURL: mockSrv.server.URL, PAT: testPAT, WorkspaceID: wsID.String(),
		DataDir: dataDir, BrowseRoot: browseRoot, MaxConcurrency: 1,
		RunHeartbeatInterval: time.Second, AllowFileGitURLs: true,
		DockerBinary: fakeDocker,
	}
	client, err := newClient(cfg, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}

	d := &daemon{
		cfg:     cfg,
		client:  client,
		runtime: protocol.RegisteredRuntime{ID: runtimeID, WorkspaceID: wsID, MachineID: "m1", Generation: 1},
		skills:  SkillManager{DataDir: dataDir},
		locks:   &DirLocks{},
		active:  make(map[uuid.UUID]*activeRun),
		adapter: staticSessionAdapter{
			kind: agent.EngineKinds()[0],
			start: func(_ context.Context, opts agent.RunOptions) (agent.Session, error) {
				_ = os.WriteFile(filepath.Join(opts.WorkDir, "work.txt"), []byte("ok\n"), 0600)
				return newCompletedSession("s-docker", "done"), nil
			},
		},
	}

	bundle := &protocol.RunExecutionBundle{
		Run: protocol.RunDescriptor{
			ID: runID, WorkspaceID: wsID, Scope: "issue", IssueID: issueID,
			AgentID: agentID, RuntimeID: runtimeID, Generation: 1, RunMode: "json", TriggerKind: "assign",
		},
		RunToken: testRunToken,
		Issue:    protocol.IssueSnapshot{ID: issueID, Identifier: "BAT-104", Title: "Docker verify"},
		Project: &protocol.ProjectSnapshot{
			ID:   projID,
			Name: "DockerRepo",
			Resources: []protocol.ProjectResourceSnapshot{{
				ID: uuid.New(), Kind: "local_directory", MachineID: "m1", Path: cloneDir,
				Mode: "docker_worktree", DockerImage: "golang:1.25-bookworm",
			}},
		},
		Agent: protocol.AgentExecutionConfig{ID: agentID, Name: "Builder"},
		Verification: &protocol.VerificationPolicy{
			BlockOnFailure: true,
			Checks: []protocol.VerificationCheck{{
				Name:           "in_container",
				Command:        `test "$VERIFY_CONTAINER_IMAGE" = "golang:1.25-bookworm" && test -z "${BATON_RUN_TOKEN:-}" && echo "container-ok"`,
				TimeoutSeconds: 15,
				When:           "always",
			}},
		},
	}

	d.execute(t.Context(), t.Context(), bundle, time.Now().Add(time.Minute), func(err error) {
		t.Errorf("unexpected fatal error: %v", err)
	})

	fin := receive(t, mockSrv.finishedCh)
	if fin.Outcome != "completed" || len(fin.Verification) != 1 || !fin.Verification[0].Passed {
		t.Fatalf("docker verification finish = %+v", fin)
	}
	envBytes, err := os.ReadFile(dockerEnvDump)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(envBytes), "BATON_RUN_TOKEN") || strings.Contains(string(envBytes), testRunToken) {
		t.Fatalf("BATON_RUN_TOKEN leaked into verification container env file:\n%s", string(envBytes))
	}
	argsBytes, err := os.ReadFile(dockerVerifyLog)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(argsBytes), "golang:1.25-bookworm") {
		t.Fatalf("verification did not execute inside configured docker image:\n%s", string(argsBytes))
	}
}
