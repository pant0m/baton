package daemon

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// runActivityFile is the data-directory file in which a daemon process reports
// how many runs it is executing. Baton Desktop reads it before quitting so it
// can warn that stopping the built-in daemon interrupts those runs.
const runActivityFile = "run-activity.json"

type runActivityReport struct {
	PID        int       `json:"pid"`
	ActiveRuns int       `json:"active_runs"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// runActivity counts the claimed runs of every runtime worker in one daemon
// process and rewrites runActivityFile whenever the count changes.
type runActivity struct {
	path string
	pid  int
	now  func() time.Time
	log  io.Writer

	mu     sync.Mutex
	active int
	closed bool
}

// startRunActivity publishes zero active runs for pid. The caller must hold
// the data-directory lock so only one process writes the file.
func startRunActivity(dataDir string, pid int, now func() time.Time, log io.Writer) (*runActivity, error) {
	a := &runActivity{path: filepath.Join(dataDir, runActivityFile), pid: pid, now: now, log: log}
	if err := a.write(); err != nil {
		return nil, fmt.Errorf("write run activity: %w", err)
	}
	return a, nil
}

// add changes the active run count by delta. A nil tracker ignores updates.
func (a *runActivity) add(delta int) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return
	}
	a.active += delta
	// The count only informs a quit prompt, so a failed write must not stop the run.
	if err := a.write(); err != nil && a.log != nil {
		fmt.Fprintf(a.log, "write run activity: %v\n", err)
	}
}

// close removes the file after every run has ended on a clean daemon exit. A
// file left behind names an exited process, which readers treat as idle.
func (a *runActivity) close() {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closed = true
	if err := os.Remove(a.path); err != nil && !errors.Is(err, os.ErrNotExist) && a.log != nil {
		fmt.Fprintf(a.log, "remove run activity: %v\n", err)
	}
}

func (a *runActivity) write() error {
	return writeJSONAtomic(a.path, runActivityReport{PID: a.pid, ActiveRuns: a.active, UpdatedAt: a.now().UTC()})
}
