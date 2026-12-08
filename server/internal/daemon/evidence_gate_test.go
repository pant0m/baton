package daemon

import (
	"context"
	"encoding/json"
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

const evidenceGateHooks = `{"hooks":{"PreComplete":[{"matcher":"*","hooks":[{"type":"check","name":"tests","description":"Require a passing test command","when":"on_code_change"}]}]}}`

type evidenceRun struct {
	fin      protocol.FinishRunRequest
	starts   int32
	prompts  []string
	events   []protocol.RunEventItem
	cloneDir string
}

// runEvidenceFixture executes one issue run in a local worktree. Each agent
// turn calls turn with its zero-based index and the working directory.
func runEvidenceFixture(t *testing.T, plugins []protocol.PluginBundle, policy *protocol.VerificationPolicy, turn func(i int, dir string)) evidenceRun {
	return runEvidenceBundleFixture(t, plugins, policy, nil, turn)
}

func runEvidenceBundleFixture(t *testing.T, plugins []protocol.PluginBundle, policy *protocol.VerificationPolicy, customize func(*protocol.RunExecutionBundle), turn func(i int, dir string)) evidenceRun {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX sh verification fixture")
	}
	_, cloneDir := initBareAndCloneRepo(t, "acme", "evidence-"+strings.ToLower(strings.ReplaceAll(t.Name(), "/", "-")))
	dataDir, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	wsID, runtimeID, runID, issueID, agentID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	mockSrv := newHarnessMockServer(t, runID)
	cfg := Config{
		APIURL: mockSrv.server.URL, PAT: testPAT, WorkspaceID: wsID.String(),
		DataDir: dataDir, BrowseRoot: filepath.Dir(cloneDir), MaxConcurrency: 1,
		RunHeartbeatInterval: time.Second, AllowFileGitURLs: true,
	}
	client, err := newClient(cfg, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	var starts atomic.Int32
	var mu sync.Mutex
	var prompts []string
	d := &daemon{
		cfg: cfg, client: client,
		runtime: protocol.RegisteredRuntime{ID: runtimeID, WorkspaceID: wsID, MachineID: "m1", Generation: 1},
		skills:  SkillManager{DataDir: dataDir}, locks: &DirLocks{}, active: make(map[uuid.UUID]*activeRun),
		adapter: staticSessionAdapter{
			kind: engineKindMatching(t, func(c agent.EngineCapabilities) bool { return !c.NativeHooks && !c.PrivateSessionStore }),
			start: func(_ context.Context, opts agent.RunOptions) (agent.Session, error) {
				i := int(starts.Add(1)) - 1
				mu.Lock()
				prompts = append(prompts, opts.Prompt)
				mu.Unlock()
				if turn != nil {
					turn(i, opts.WorkDir)
				}
				return newCompletedSession("sess-evidence", "done"), nil
			},
		},
	}
	bundle := &protocol.RunExecutionBundle{
		Run: protocol.RunDescriptor{
			ID: runID, WorkspaceID: wsID, Scope: "issue", IssueID: issueID,
			AgentID: agentID, RuntimeID: runtimeID, Generation: 1, RunMode: "json", TriggerKind: "assign",
		},
		RunToken: testRunToken,
		Issue:    protocol.IssueSnapshot{ID: issueID, Identifier: "BAT-301", Title: "Evidence"},
		Project: &protocol.ProjectSnapshot{ID: uuid.New(), Name: "EvidenceRepo", Resources: []protocol.ProjectResourceSnapshot{{
			ID: uuid.New(), Kind: "local_directory", MachineID: "m1", Path: cloneDir, Mode: "worktree",
		}}},
		Agent:        protocol.AgentExecutionConfig{ID: agentID, Name: "Builder"},
		Plugins:      plugins,
		Verification: policy,
	}
	if customize != nil {
		customize(bundle)
	}
	d.execute(t.Context(), t.Context(), bundle, time.Now().Add(time.Minute), func(err error) {
		t.Errorf("unexpected fatal error: %v", err)
	})
	fin := receive(t, mockSrv.finishedCh)
	mu.Lock()
	defer mu.Unlock()
	return evidenceRun{fin: fin, starts: starts.Load(), prompts: slicesClone(prompts), events: mockSrv.recordedEvents(), cloneDir: cloneDir}
}

func slicesClone(in []string) []string { return append([]string(nil), in...) }

func gatePlugin() []protocol.PluginBundle {
	return []protocol.PluginBundle{{ID: uuid.New(), Name: "tdd-verification-gate", Version: "1.0.0", HooksJSON: json.RawMessage(evidenceGateHooks)}}
}

func writeFile(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRequiredEvidenceGate(t *testing.T) {
	t.Parallel()
	t.Run("code change without a command check fails", func(t *testing.T) {
		t.Parallel()
		got := runEvidenceFixture(t, gatePlugin(), nil, func(_ int, dir string) { writeFile(t, dir, "feature.go", "package x\n") })
		if got.fin.Outcome != "failed" || got.fin.FailureKind != agent.FailurePermanent || got.fin.FailureCode != FailureCodeVerificationMissing {
			t.Fatalf("finish = %+v, want permanent %s", got.fin, FailureCodeVerificationMissing)
		}
		if len(got.fin.Verification) != 1 || got.fin.Verification[0].Name != "plugin:tdd-verification-gate:tests" ||
			got.fin.Verification[0].Passed || !strings.Contains(strings.ToLower(got.fin.Verification[0].OutputSnippet), "no command") {
			t.Fatalf("verification = %+v, want the missing check named", got.fin.Verification)
		}
		if got.starts != 1 {
			t.Fatalf("agent turns = %d, want no repair turn for a missing command", got.starts)
		}
	})

	t.Run("run without code changes completes", func(t *testing.T) {
		t.Parallel()
		got := runEvidenceFixture(t, gatePlugin(), nil, nil)
		if got.fin.Outcome != "completed" {
			t.Fatalf("finish = %+v, want completed", got.fin)
		}
	})

	t.Run("passing project command check completes", func(t *testing.T) {
		t.Parallel()
		policy := &protocol.VerificationPolicy{BlockOnFailure: true, Checks: []protocol.VerificationCheck{{Name: "unit", Command: "true", TimeoutSeconds: 10}}}
		got := runEvidenceFixture(t, gatePlugin(), policy, func(_ int, dir string) { writeFile(t, dir, "feature.go", "package x\n") })
		if got.fin.Outcome != "completed" {
			t.Fatalf("finish = %+v, want completed", got.fin)
		}
	})

	t.Run("advisory failure is not evidence", func(t *testing.T) {
		t.Parallel()
		policy := &protocol.VerificationPolicy{Checks: []protocol.VerificationCheck{{Name: "unit", Command: "exit 1", TimeoutSeconds: 10}}}
		got := runEvidenceFixture(t, gatePlugin(), policy, func(_ int, dir string) { writeFile(t, dir, "feature.go", "package x\n") })
		if got.fin.Outcome != "failed" || got.fin.FailureCode != FailureCodeVerificationMissing {
			t.Fatalf("finish = %+v, want %s", got.fin, FailureCodeVerificationMissing)
		}
	})

	t.Run("done check that already passed at baseline does not satisfy gate", func(t *testing.T) {
		t.Parallel()
		got := runEvidenceBundleFixture(t, gatePlugin(), nil, func(b *protocol.RunExecutionBundle) {
			b.DoneCheckBaseline = true
			b.DoneChecks = []protocol.VerificationCheck{{Name: "readme", Command: "test -f README.md", TimeoutSeconds: 10, When: "always"}}
		}, func(_ int, dir string) { writeFile(t, dir, "feature.go", "package x\n") })
		if got.fin.Outcome != "failed" || got.fin.FailureCode != FailureCodeVerificationMissing {
			t.Fatalf("first run finish = %+v, want %s", got.fin, FailureCodeVerificationMissing)
		}

		later := runEvidenceBundleFixture(t, gatePlugin(), nil, func(b *protocol.RunExecutionBundle) {
			b.DoneCheckBaseline = false
			b.DoneChecks = []protocol.VerificationCheck{{Name: "readme", Command: "test -f README.md", TimeoutSeconds: 10, When: "always", PassedAtBaseline: true}}
		}, func(_ int, dir string) { writeFile(t, dir, "feature.go", "package x\n") })
		if later.fin.Outcome != "failed" || later.fin.FailureCode != FailureCodeVerificationMissing {
			t.Fatalf("later run finish = %+v, want %s", later.fin, FailureCodeVerificationMissing)
		}
	})

	t.Run("done check that failed at baseline and passes after work satisfies gate", func(t *testing.T) {
		t.Parallel()
		got := runEvidenceBundleFixture(t, gatePlugin(), nil, func(b *protocol.RunExecutionBundle) {
			b.DoneCheckBaseline = true
			b.DoneChecks = []protocol.VerificationCheck{{Name: "feature", Command: "test -f feature.go", TimeoutSeconds: 10, When: "always"}}
		}, func(_ int, dir string) { writeFile(t, dir, "feature.go", "package x\n") })
		if got.fin.Outcome != "completed" {
			t.Fatalf("finish = %+v, want completed", got.fin)
		}
	})
}

func TestVerificationRepairStopsOnRepeatedFailure(t *testing.T) {
	t.Parallel()
	policy := func(command string) *protocol.VerificationPolicy {
		return &protocol.VerificationPolicy{MaxRepairAttempts: 2, BlockOnFailure: true, Checks: []protocol.VerificationCheck{
			{Name: "unit", Command: command, TimeoutSeconds: 10},
		}}
	}

	t.Run("same failure twice stops repairing", func(t *testing.T) {
		t.Parallel()
		// The timestamp differs on every attempt; the fingerprint ignores it.
		got := runEvidenceFixture(t, nil, policy(`echo "[$(cat stamp.txt)] want 3, got 2"; exit 1`), func(i int, dir string) {
			writeFile(t, dir, "stamp.txt", []string{"10:15:30.120", "10:16:02.981", "10:17:44.003"}[i]+"\n")
		})
		if got.fin.Outcome != "failed" || got.fin.FailureCode != FailureCodeVerificationRepeated || got.fin.FailureKind != agent.FailurePermanent {
			t.Fatalf("finish = %+v, want permanent %s", got.fin, FailureCodeVerificationRepeated)
		}
		if got.starts != 2 {
			t.Fatalf("agent turns = %d, want the main turn and one repair", got.starts)
		}
		if len(got.fin.ChangedFiles) != 1 || got.fin.ChangedFiles[0] != "stamp.txt" {
			t.Fatalf("changed files = %v, want stamp.txt", got.fin.ChangedFiles)
		}
	})

	t.Run("different failures continue to the cap", func(t *testing.T) {
		t.Parallel()
		got := runEvidenceFixture(t, nil, policy(`echo "failing case $(cat attempt.txt)"; exit 1`), func(i int, dir string) {
			writeFile(t, dir, "attempt.txt", strings.Repeat("x", i+1)+"\n")
		})
		if got.fin.Outcome != "failed" || got.fin.FailureCode != FailureCodeVerificationFailed {
			t.Fatalf("finish = %+v, want %s", got.fin, FailureCodeVerificationFailed)
		}
		if got.starts != 3 {
			t.Fatalf("agent turns = %d, want the main turn and two repairs", got.starts)
		}
		if len(got.fin.ChangedFiles) != 1 || got.fin.ChangedFiles[0] != "attempt.txt" {
			t.Fatalf("changed files = %v", got.fin.ChangedFiles)
		}
	})
}

func TestIssuePromptCarriesThePreviousCheckFailure(t *testing.T) {
	t.Parallel()
	bundle := &protocol.RunExecutionBundle{
		Run:   protocol.RunDescriptor{Scope: "issue", TriggerKind: "retry"},
		Issue: protocol.IssueSnapshot{Identifier: "BAT-7", Title: "Fix parsing"},
		PreviousFailure: &protocol.PreviousRunFailure{
			RunID:        uuid.MustParse("00000000-0000-4000-8000-000000000007"),
			Repeated:     true,
			Checks:       []protocol.VerificationCheckResult{{Name: "unit", ExitCode: 2, OutputSnippet: "want 3, got 2"}},
			ChangedFiles: []string{"parse.go", "parse_test.go"},
		},
	}
	for _, resumed := range []bool{false, true} {
		prompt := buildRunPrompt(bundle, resumed)
		for _, want := range []string{"## Previous Run Failed a Check", "same way twice", "### Failing check: unit", "Exit code: 2", "want 3, got 2", "parse.go, parse_test.go"} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("resumed=%v prompt lacks %q:\n%s", resumed, want, prompt)
			}
		}
	}
	bundle.PreviousFailure = nil
	if strings.Contains(buildRunPrompt(bundle, false), "Previous Run Failed") {
		t.Fatal("prompt mentions a previous failure that did not happen")
	}
}
