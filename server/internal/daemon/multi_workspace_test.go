package daemon

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

func TestRunMultiWorkspaceDiscoversAddsAndRemovesWorkspaces(t *testing.T) {
	t.Parallel()
	ws1 := uuid.NewString()
	ws2 := uuid.NewString()
	ws3 := uuid.NewString()
	firstEngine := agent.EngineKinds()[0]

	var mu sync.Mutex
	workspaces := []MeWorkspace{
		{ID: ws1, Name: "Alpha", Slug: "alpha"},
		{ID: ws2, Name: "Beta", Slug: "beta"},
	}
	registered := make(map[string]int)
	claimCounts := make(map[string]int)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/me":
			mu.Lock()
			list := append([]MeWorkspace(nil), workspaces...)
			mu.Unlock()
			respond(t, w, map[string]any{"workspaces": list})
		case r.Method == http.MethodPost && r.URL.Path == "/api/daemon/register":
			wsID := r.Header.Get("X-Workspace-ID")
			mu.Lock()
			registered[wsID]++
			mu.Unlock()
			respond(t, w, protocol.RegisterResponse{
				Runtimes: []protocol.RegisteredRuntime{{ID: uuid.New(), CLIKind: firstEngine, Generation: 1}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/daemon/runs/claim":
			wsID := r.Header.Get("X-Workspace-ID")
			mu.Lock()
			claimCounts[wsID]++
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/api/daemon/ws":
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)

	work := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	var logs bytes.Buffer
	cfg := Config{
		APIURL:                server.URL,
		PAT:                   testPAT,
		AllWorkspaces:         true,
		WorkspaceSyncInterval: 40 * time.Millisecond,
		PollInterval:          40 * time.Millisecond,
		DataDir:               t.TempDir(),
		BrowseRoot:            work,
		MachineName:           "multi-box",
		MaxConcurrency:        2,
		Binaries:              map[string]string{firstEngine: fakePi(t, "exit 0")},
		Log:                   &logs,
	}

	done := make(chan error, 1)
	go func() { done <- Run(ctx, cfg) }()

	waitFor := func(desc string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if cond() {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s (logs=%q)", desc, logs.String())
	}

	// Both initial workspaces register and start claiming.
	waitFor("ws1 and ws2 registration", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return registered[ws1] >= 1 && registered[ws2] >= 1 && claimCounts[ws1] >= 1 && claimCounts[ws2] >= 1
	})

	// Add ws3 and remove ws2 in /api/me.
	mu.Lock()
	workspaces = []MeWorkspace{
		{ID: ws1, Name: "Alpha", Slug: "alpha"},
		{ID: ws3, Name: "Gamma", Slug: "gamma"},
	}
	mu.Unlock()

	// ws3 should spin up automatically within the sync interval.
	waitFor("ws3 registration after sync", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return registered[ws3] >= 1 && claimCounts[ws3] >= 1
	})

	// Snapshot ws2 claim count and verify ws2 stops polling while ws1/ws3 continue.
	time.Sleep(80 * time.Millisecond)
	mu.Lock()
	ws2ClaimsAfterRemoval := claimCounts[ws2]
	ws3ClaimsBefore := claimCounts[ws3]
	mu.Unlock()

	waitFor("ws3 continues polling after ws2 removal", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return claimCounts[ws3] > ws3ClaimsBefore+1
	})

	mu.Lock()
	ws2ClaimsFinal := claimCounts[ws2]
	mu.Unlock()
	if ws2ClaimsFinal != ws2ClaimsAfterRemoval {
		t.Fatalf("removed workspace ws2 continued claiming: before=%d after=%d", ws2ClaimsAfterRemoval, ws2ClaimsFinal)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("RunMultiWorkspace returned error on cancel: %v", err)
	}
}

func TestRunMultiWorkspacePropagatesRestartForUpdate(t *testing.T) {
	t.Parallel()
	ws1 := uuid.NewString()
	firstEngine := agent.EngineKinds()[0]
	var registered atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/me":
			respond(t, w, map[string]any{"workspaces": []MeWorkspace{{ID: ws1, Name: "Alpha", Slug: "alpha"}}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/daemon/register":
			registered.Add(1)
			respond(t, w, protocol.RegisterResponse{
				Runtimes: []protocol.RegisteredRuntime{{ID: uuid.New(), CLIKind: firstEngine, Generation: 1}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/daemon/runs/claim":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/api/daemon/ws":
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)

	var checks atomic.Int32
	cfg := Config{
		APIURL:                server.URL,
		PAT:                   testPAT,
		AllWorkspaces:         true,
		WorkspaceSyncInterval: 50 * time.Millisecond,
		PollInterval:          50 * time.Millisecond,
		UpdateInterval:        30 * time.Millisecond,
		CheckUpdate: func(context.Context) (string, error) {
			if registered.Load() >= 1 && checks.Add(1) >= 1 {
				return "v9.9.9", nil
			}
			return "", nil
		},
		DataDir:        t.TempDir(),
		BrowseRoot:     t.TempDir(),
		MachineName:    "update-box",
		MaxConcurrency: 1,
		Binaries:       map[string]string{firstEngine: fakePi(t, "exit 0")},
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	err := Run(ctx, cfg)
	if !errors.Is(err, ErrRestartForUpdate) {
		t.Fatalf("expected ErrRestartForUpdate, got %v", err)
	}
}
