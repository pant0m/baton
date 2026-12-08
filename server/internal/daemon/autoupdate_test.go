package daemon

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

func TestDaemonAutoUpdateDrainsActiveRunBeforeRestart(t *testing.T) {
	t.Parallel()
	runID, runtimeID, agentID, workspaceID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	work, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	releaseFile := filepath.Join(work, "release-run")
	startedFile := filepath.Join(work, "run-started")

	script := `
/bin/cat > /dev/null
printf 'started' > "` + startedFile + `"
while [ ! -f "` + releaseFile + `" ]; do
  /bin/sleep 0.05
done
printf '%s\n' '{"type":"session","id":"s1"}' '{"type":"message_end","message":{"role":"assistant","provider":"test","model":"test","stopReason":"stop","content":[{"type":"text","text":"done"}],"usage":{"input":1,"output":1,"totalTokens":2}}}' '{"type":"agent_settled"}'
`
	firstEngine := agent.EngineKinds()[0]
	finished := make(chan protocol.FinishRunRequest, 1)
	var claimCalls atomic.Int32
	var ackedSeq atomic.Int64
	var machineID atomic.Value

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/daemon/register":
			in := readRequest[protocol.RegisterRequest](t, r)
			machineID.Store(in.MachineID)
			respond(t, w, protocol.RegisterResponse{
				Runtimes: []protocol.RegisteredRuntime{{ID: runtimeID, CLIKind: firstEngine, Generation: 1}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/daemon/runs/claim":
			if claimCalls.Add(1) == 1 {
				respond(t, w, protocol.RunExecutionBundle{
					Run:      protocol.RunDescriptor{ID: runID, AgentID: agentID, WorkspaceID: workspaceID, RunMode: "json"},
					RunToken: testRunToken,
					Issue:    protocol.IssueSnapshot{Identifier: "BAT-1", Title: "Drain test", StatusKey: "in_progress", Priority: "medium"},
					Project: &protocol.ProjectSnapshot{Name: "Project", Resources: []protocol.ProjectResourceSnapshot{
						{Kind: "local_directory", Path: work, MachineID: machineID.Load().(string)},
					}},
				})
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == runRoute(runID, "start"):
			respond(t, w, protocol.StartRunResponse{RunID: runID, Status: "running"})
		case r.Method == http.MethodPost && r.URL.Path == runRoute(runID, "heartbeat"):
			respond(t, w, protocol.RunHeartbeatResponse{RunID: runID, Status: "running", LeaseUntil: time.Now().Add(time.Minute)})
		case r.Method == http.MethodPost && r.URL.Path == runRoute(runID, "events"):
			in := readRequest[protocol.EventsBatchRequest](t, r)
			if len(in.Events) > 0 {
				ackedSeq.Store(in.Events[len(in.Events)-1].Seq)
			}
			respond(t, w, protocol.EventsBatchResponse{AckedSeq: ackedSeq.Load()})
		case r.Method == http.MethodPut && r.URL.Path == runRoute(runID, "session"):
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == runRoute(runID, "usage"):
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == runRoute(runID, "finish"):
			in := readRequest[protocol.FinishRunRequest](t, r)
			finished <- in
			respond(t, w, protocol.FinishRunResponse{RunID: runID, Status: in.Outcome})
		case r.Method == http.MethodGet && r.URL.Path == "/api/daemon/ws":
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)

	updateTriggered := make(chan struct{})
	var updateChecks atomic.Int32
	var logs bytes.Buffer
	cfg := Config{
		APIURL:               server.URL,
		PAT:                  testPAT,
		WorkspaceID:          workspaceID.String(),
		DataDir:              t.TempDir(),
		BrowseRoot:           work,
		MachineName:          "drain-box",
		MaxConcurrency:       2,
		SkillScanDirs:        []string{},
		LocalUserConfigDir:   t.TempDir(),
		PollInterval:         40 * time.Millisecond,
		WSHeartbeatInterval:  time.Second,
		RunHeartbeatInterval: 50 * time.Millisecond,
		UpdateInterval:       30 * time.Millisecond,
		Log:                  &logs,
		Binaries:             map[string]string{firstEngine: fakePi(t, script)},
		CheckUpdate: func(context.Context) (string, error) {
			if _, err := os.Stat(startedFile); err != nil {
				return "", nil
			}
			if updateChecks.Add(1) == 1 {
				close(updateTriggered)
				return "0.2.0", nil
			}
			return "", nil
		},
	}

	done := make(chan error, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	go func() {
		done <- Run(ctx, cfg)
	}()

	select {
	case <-updateTriggered:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for auto-update trigger while run is active")
	}

	// Ensure the daemon does NOT exit early while the active run is still executing,
	// and does not claim additional work while draining.
	claimsAtDrain := claimCalls.Load()
	select {
	case err := <-done:
		t.Fatalf("daemon exited before active run finished: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	if got := claimCalls.Load(); got > claimsAtDrain+1 {
		t.Fatalf("daemon kept polling for claims while draining: before=%d after=%d", claimsAtDrain, got)
	}

	// Let the active run finish; the daemon should report completion and then return ErrRestartForUpdate.
	if err := os.WriteFile(releaseFile, []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	fin := receive(t, finished)
	if fin.Outcome == "" || fin.Outcome == "failed" {
		t.Fatalf("active run outcome = %q, want completed/succeeded", fin.Outcome)
	}
	select {
	case err := <-done:
		if !errors.Is(err, ErrRestartForUpdate) {
			t.Fatalf("Run error = %v, want ErrRestartForUpdate", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for daemon to exit with ErrRestartForUpdate")
	}
}
