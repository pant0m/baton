package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

func readRunActivity(t *testing.T, dataDir string) (runActivityReport, error) {
	t.Helper()
	var report runActivityReport
	data, err := os.ReadFile(filepath.Join(dataDir, runActivityFile))
	if err != nil {
		return report, err
	}
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatalf("run activity is not JSON: %q", data)
	}
	return report, nil
}

func waitForActiveRuns(t *testing.T, dataDir string, want int) runActivityReport {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for {
		report, err := readRunActivity(t, dataDir)
		if err == nil && report.ActiveRuns == want {
			return report
		}
		if time.Now().After(deadline) {
			t.Fatalf("run activity = %+v, %v; want %d active runs", report, err, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestRunActivityReportsCountAndRemovesFileOnClose(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	at := time.Date(2026, 12, 5, 8, 0, 0, 0, time.FixedZone("UTC+8", 8*3600))
	activity, err := startRunActivity(dir, 4242, func() time.Time { return at }, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	report, err := readRunActivity(t, dir)
	if err != nil || report != (runActivityReport{PID: 4242, ActiveRuns: 0, UpdatedAt: at.UTC()}) {
		t.Fatalf("initial report = %+v, %v", report, err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, runActivityFile))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("run activity mode = %v, %v; want 0600", info.Mode().Perm(), err)
		}
	}

	for _, step := range []struct{ delta, want int }{{1, 1}, {1, 2}, {-1, 1}, {-1, 0}} {
		activity.add(step.delta)
		if report, err := readRunActivity(t, dir); err != nil || report.ActiveRuns != step.want || report.PID != 4242 {
			t.Fatalf("after add(%d) report = %+v, %v; want %d", step.delta, report, err, step.want)
		}
	}

	activity.close()
	if _, err := readRunActivity(t, dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("run activity after close: %v", err)
	}
	activity.add(1)
	if _, err := readRunActivity(t, dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("an update after close recreated the file: %v", err)
	}

	var idle *runActivity
	idle.add(1)
	idle.close()
}

func TestDaemonLoopCountsClaimedRunsUntilTheyEnd(t *testing.T) {
	t.Parallel()
	runID := uuid.New()
	var claims atomic.Int32
	d := newRunTestDaemon(t, "exec /bin/sleep 30", runID, func(action string, w http.ResponseWriter, r *http.Request) {
		switch action {
		case "claim":
			if claims.Add(1) > 1 {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			respond(t, w, protocol.RunExecutionBundle{Run: protocol.RunDescriptor{ID: runID, RunMode: "json"}, RunToken: testRunToken})
		case "heartbeat":
			respond(t, w, protocol.RunHeartbeatResponse{RunID: runID, Status: "running", LeaseUntil: time.Now().Add(runLease)})
		case "ws":
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	})
	d.cfg.MaxConcurrency = 2
	d.cfg.PollInterval = time.Hour
	d.wakeup = make(chan struct{}, 1)
	d.active = make(map[uuid.UUID]*activeRun)
	activity, err := startRunActivity(d.cfg.DataDir, 4242, time.Now, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	d.activity = activity

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- d.loop(ctx) }()
	if report := waitForActiveRuns(t, d.cfg.DataDir, 1); report.PID != 4242 {
		t.Fatalf("report names pid %d", report.PID)
	}
	cancel()
	if err := receive(t, done); err != nil {
		t.Fatal(err)
	}
	if report, err := readRunActivity(t, d.cfg.DataDir); err != nil || report.ActiveRuns != 0 {
		t.Fatalf("after the loop stopped report = %+v, %v; want no active runs", report, err)
	}
}
