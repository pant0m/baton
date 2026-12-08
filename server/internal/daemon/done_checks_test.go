package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

func TestWithIssueDoneChecks(t *testing.T) {
	t.Parallel()
	done := []protocol.VerificationCheck{{Name: "unit", Command: "make test", TimeoutSeconds: 30, When: "always"}}
	if got := withIssueDoneChecks(nil, nil); got != nil {
		t.Fatalf("no checks = %+v", got)
	}
	got := withIssueDoneChecks(nil, done)
	if got == nil || len(got.Checks) != 1 || got.MaxRepairAttempts != 1 {
		t.Fatalf("issue only = %+v", got)
	}
	if c := got.Checks[0]; c.Source != protocol.VerificationSourceIssue || !c.BlockOnFailure || !c.TriggerRepair || c.Check.Command != "make test" {
		t.Fatalf("issue check = %+v", c)
	}
	project := mergeVerificationPolicy(&protocol.VerificationPolicy{MaxRepairAttempts: 2, Checks: []protocol.VerificationCheck{{Name: "unit", Command: "go test"}}}, extractedPluginHooks{})
	got = withIssueDoneChecks(project, done)
	if len(got.Checks) != 2 || got.Checks[0].Source != "" || got.Checks[1].Source != protocol.VerificationSourceIssue || got.MaxRepairAttempts != 2 {
		t.Fatalf("merged = %+v", got)
	}
}

func TestWithBaselineResultsKeepsBaselineWithinLimit(t *testing.T) {
	t.Parallel()
	baseline := []protocol.VerificationCheckResult{{Name: "unit", Baseline: true, Source: protocol.VerificationSourceIssue}}
	var results []protocol.VerificationCheckResult
	for i := range maxVerificationResults {
		results = append(results, protocol.VerificationCheckResult{Name: fmt.Sprintf("c%d", i)})
	}
	got := withBaselineResults(baseline, results)
	if len(got) != maxVerificationResults || !got[0].Baseline || got[1].Name != "c1" || got[len(got)-1].Name != fmt.Sprintf("c%d", maxVerificationResults-1) {
		t.Fatalf("results = %d, first %+v, second %+v", len(got), got[0], got[1])
	}
}

func TestIssueDoneChecksRunBaselineThenBlockAndRepair(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX sh verification command fixture")
	}
	_, cloneDir := initBareAndCloneRepo(t, "acme", "done-checks")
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
	var starts atomic.Int32
	var eventsAtStart atomic.Int32
	var mock = mockSrv
	d := &daemon{
		cfg: cfg, client: client,
		runtime: protocol.RegisteredRuntime{ID: runtimeID, WorkspaceID: wsID, MachineID: "m1", Generation: 1},
		skills:  SkillManager{DataDir: dataDir}, locks: &DirLocks{}, active: make(map[uuid.UUID]*activeRun),
		adapter: staticSessionAdapter{
			kind: agent.EngineKinds()[0],
			start: func(_ context.Context, opts agent.RunOptions) (agent.Session, error) {
				if starts.Add(1) == 1 {
					eventsAtStart.Store(int32(len(mock.recordedEvents())))
					_ = os.WriteFile(filepath.Join(opts.WorkDir, "change.txt"), []byte("work\n"), 0o600)
				} else {
					_ = os.WriteFile(filepath.Join(opts.WorkDir, "done.txt"), []byte("done\n"), 0o600)
				}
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
		Issue:    protocol.IssueSnapshot{ID: issueID, Identifier: "BAT-7", Title: "Done checks"},
		Project: &protocol.ProjectSnapshot{ID: projID, Name: "Repo", Resources: []protocol.ProjectResourceSnapshot{{
			ID: uuid.New(), Kind: "local_directory", MachineID: "m1", Path: cloneDir, Mode: "worktree", BaseBranch: "main",
		}}},
		Agent: protocol.AgentExecutionConfig{ID: agentID, Name: "Builder"},
		Verification: &protocol.VerificationPolicy{Checks: []protocol.VerificationCheck{
			{Name: "unit", Command: "true", TimeoutSeconds: 10, When: "always"},
		}},
		DoneChecks: []protocol.VerificationCheck{
			{Name: "unit", Command: `test -z "$BATON_RUN_TOKEN" && test -f done.txt`, TimeoutSeconds: 10, When: "always"},
		},
		DoneCheckBaseline: true,
	}

	d.execute(t.Context(), t.Context(), bundle, time.Now().Add(time.Minute), func(err error) {
		t.Errorf("unexpected fatal error: %v", err)
	})

	fin := receive(t, mockSrv.finishedCh)
	if fin.Outcome != "completed" {
		t.Fatalf("finish = %+v", fin)
	}
	if starts.Load() != 2 {
		t.Fatalf("agent turns = %d, want main turn and one repair", starts.Load())
	}
	type result struct {
		source           string
		attempt          int
		passed, baseline bool
	}
	var got []result
	for _, r := range fin.Verification {
		got = append(got, result{r.Source, r.Attempt, r.Passed, r.Baseline})
	}
	issue := protocol.VerificationSourceIssue
	want := []result{
		{issue, 0, false, true},
		{"", 1, true, false}, {issue, 1, false, false},
		{"", 2, true, false}, {issue, 2, true, false},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("verification = %+v, want %+v", got, want)
	}
	if eventsAtStart.Load() != 2 {
		t.Fatalf("events before the agent started = %d, want the baseline start and end", eventsAtStart.Load())
	}
	first := mockSrv.recordedEvents()[0]
	var payload protocol.ToolEventPayload
	if err := json.Unmarshal(first.Payload, &payload); err != nil || first.Seq != 1 || first.Kind != protocol.EventKindToolStart || payload.Name != "baton_verify:unit" {
		t.Fatalf("first event = %+v (%v)", first, err)
	}
}

func TestRunPromptListsDoneChecks(t *testing.T) {
	t.Parallel()
	bundle := &protocol.RunExecutionBundle{
		Run:        protocol.RunDescriptor{ID: uuid.New(), Scope: "issue"},
		Issue:      protocol.IssueSnapshot{ID: uuid.New(), Identifier: "BAT-7", Title: "Fix login", Description: "Fix it."},
		DoneChecks: []protocol.VerificationCheck{{Name: "unit", Command: "make test", TimeoutSeconds: 120, When: "always"}},
	}
	want := "\nDone checks: Baton runs these commands in the working directory before the run completes, and the run fails if one fails.\n- unit: `make test`\n"
	if got := buildRunPrompt(bundle, false); !strings.Contains(got, want) {
		t.Fatalf("prompt missing done checks:\n%s", got)
	}
	bundle.DoneChecks = nil
	if got := buildRunPrompt(bundle, false); strings.Contains(got, "Done checks:") {
		t.Fatalf("prompt without done checks mentions them:\n%s", got)
	}
}
