package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"baton/server/pkg/agent"
)

const (
	DefaultWorktreeArtifactIdleThreshold = 12 * time.Hour
	defaultArtifactGCSweepInterval       = 30 * time.Minute
	worktreeActivityMarkerName           = ".baton-activity"
)

var heavyBuildArtifactDirs = map[string]bool{
	"node_modules":  true,
	".next":         true,
	".turbo":        true,
	"dist":          true,
	"build":         true,
	"target":        true,
	".venv":         true,
	".pytest_cache": true,
}

type ArtifactGCConfig struct {
	DataDir          string
	Locks            *DirLocks
	Environments     *EnvironmentManager
	EnvironmentsFunc func() []*EnvironmentManager
	IdleThreshold    time.Duration
	Now              func() time.Time
	Log              io.Writer
	Redactor         *agent.Redactor
}

func (c ArtifactGCConfig) servesFromAny(dir string) bool {
	if c.Environments != nil && c.Environments.ServesFrom(dir) {
		return true
	}
	if c.EnvironmentsFunc != nil {
		for _, m := range c.EnvironmentsFunc() {
			if m != nil && m.ServesFrom(dir) {
				return true
			}
		}
	}
	return false
}

type ArtifactGCSweepStats struct {
	ScannedWorktrees int
	SweptWorktrees   int
	RemovedDirs      int
	ReclaimedBytes   int64
}

func startArtifactGCLoop(ctx context.Context, cfg ArtifactGCConfig, interval time.Duration) <-chan struct{} {
	done := make(chan struct{})
	if interval <= 0 {
		interval = defaultArtifactGCSweepInterval
	}
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_, _ = SweepIdleWorktreeArtifacts(ctx, cfg)
			}
		}
	}()
	return done
}

// touchManagedWorktreeActivity records last-run activity for a Baton-managed worktree
// under <DataDir>/worktrees using a sidecar marker outside the git working tree.
// Paths outside <DataDir>/worktrees are ignored.
func touchManagedWorktreeActivity(dataDir, worktreePath string, now time.Time) {
	if strings.TrimSpace(dataDir) == "" || strings.TrimSpace(worktreePath) == "" {
		return
	}
	wtRoot, ok := resolveManagedWorktreesRoot(dataDir)
	if !ok {
		return
	}
	realWT, err := filepath.EvalSymlinks(worktreePath)
	if err != nil {
		return
	}
	realWT = filepath.Clean(realWT)
	if realWT == wtRoot {
		return
	}
	if _, inside := within(wtRoot, realWT); !inside {
		return
	}
	markerPath := sidecarActivityMarkerPath(realWT)
	payload := []byte(strconv.FormatInt(now.UTC().UnixNano(), 10) + "\n")
	if err := os.WriteFile(markerPath, payload, 0600); err == nil {
		_ = os.Chtimes(markerPath, now, now)
	}
}

func sidecarActivityMarkerPath(wtDir string) string {
	return wtDir + worktreeActivityMarkerName
}

func resolveManagedWorktreesRoot(dataDir string) (string, bool) {
	if strings.TrimSpace(dataDir) == "" {
		return "", false
	}
	realDataDir, err := filepath.EvalSymlinks(dataDir)
	if err != nil {
		return "", false
	}
	wtCandidate := filepath.Join(realDataDir, "worktrees")
	info, err := os.Lstat(wtCandidate)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return "", false
	}
	realWT, err := filepath.EvalSymlinks(wtCandidate)
	if err != nil {
		return "", false
	}
	return filepath.Clean(realWT), true
}

func lastManagedWorktreeActivity(wtDir string) (time.Time, bool) {
	var latest time.Time
	consider := func(t time.Time) {
		if !t.IsZero() && t.After(latest) {
			latest = t
		}
	}
	for _, marker := range []string{
		sidecarActivityMarkerPath(wtDir),
		filepath.Join(wtDir, worktreeActivityMarkerName),
	} {
		info, err := os.Lstat(marker)
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			continue
		}
		consider(info.ModTime())
		if raw, rErr := os.ReadFile(marker); rErr == nil {
			text := strings.TrimSpace(string(raw))
			if ns, pErr := strconv.ParseInt(text, 10, 64); pErr == nil && ns > 0 {
				if ns > 1e15 {
					consider(time.Unix(0, ns).UTC())
				} else {
					consider(time.Unix(ns, 0).UTC())
				}
			}
		}
	}
	if !latest.IsZero() {
		return latest, true
	}
	info, err := os.Lstat(wtDir)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return time.Time{}, false
	}
	return info.ModTime(), true
}

// SweepIdleWorktreeArtifacts scans Baton-managed worktrees under <DataDir>/worktrees
// and removes git-ignored heavy build artifact directories when a worktree has been
// idle for longer than IdleThreshold (default 12h), is not locked by an active run,
// and is not serving any starting/running local environment.
func SweepIdleWorktreeArtifacts(ctx context.Context, cfg ArtifactGCConfig) (ArtifactGCSweepStats, error) {
	var stats ArtifactGCSweepStats
	wtRoot, ok := resolveManagedWorktreesRoot(cfg.DataDir)
	if !ok {
		return stats, nil
	}
	threshold := cfg.IdleThreshold
	if threshold <= 0 {
		threshold = DefaultWorktreeArtifactIdleThreshold
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	worktrees := discoverManagedGitWorktrees(wtRoot)
	stats.ScannedWorktrees = len(worktrees)

	for _, wtDir := range worktrees {
		if err := ctx.Err(); err != nil {
			return stats, err
		}
		now := nowFn()
		lastActive, ok := lastManagedWorktreeActivity(wtDir)
		if !ok || now.Sub(lastActive) <= threshold {
			continue
		}
		if cfg.servesFromAny(wtDir) {
			continue
		}

		var unlock func()
		if cfg.Locks != nil {
			var acquired bool
			unlock, acquired = cfg.Locks.TryAcquireWorktree(wtDir)
			if !acquired {
				continue
			}
		}

		wtDirs, wtBytes := sweepSingleWorktreeLocked(ctx, wtRoot, wtDir, threshold, nowFn(), cfg.servesFromAny)
		if wtDirs == 0 && wtBytes == 0 && reapIdleReusableSlotLocked(ctx, wtRoot, wtDir) {
			wtDirs = 1
		}
		if unlock != nil {
			unlock()
		}

		if wtDirs > 0 || wtBytes > 0 {
			stats.SweptWorktrees++
			stats.RemovedDirs += wtDirs
			stats.ReclaimedBytes += wtBytes
			if cfg.Log != nil {
				msg := fmt.Sprintf("artifact GC reclaimed %d bytes (%d dirs) from idle worktree %s", wtBytes, wtDirs, filepath.Base(wtDir))
				if cfg.Redactor != nil {
					msg = cfg.Redactor.RedactString(msg)
				}
				fmt.Fprintln(cfg.Log, msg)
			}
		}
	}
	return stats, nil
}

func sweepSingleWorktreeLocked(
	ctx context.Context,
	wtRoot, wtDir string,
	threshold time.Duration,
	now time.Time,
	servesFrom func(string) bool,
) (removedDirs int, reclaimedBytes int64) {
	if _, inside := within(wtRoot, wtDir); !inside || wtDir == wtRoot {
		return 0, 0
	}
	if servesFrom != nil && servesFrom(wtDir) {
		return 0, 0
	}
	lastActive, ok := lastManagedWorktreeActivity(wtDir)
	if !ok || now.Sub(lastActive) <= threshold {
		return 0, 0
	}
	info, err := os.Lstat(wtDir)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return 0, 0
	}
	gitEntry, err := os.Lstat(filepath.Join(wtDir, ".git"))
	if err != nil || gitEntry.Mode()&os.ModeSymlink != 0 {
		return 0, 0
	}

	pinnedRoot, err := os.OpenRoot(wtDir)
	if err != nil {
		return 0, 0
	}
	defer pinnedRoot.Close()

	var walk func(relDir string, depth int)
	walk = func(relDir string, depth int) {
		if ctx.Err() != nil || depth > 8 {
			return
		}
		absDir := wtDir
		if relDir != "." {
			absDir = filepath.Join(wtDir, relDir)
		}
		entries, readErr := os.ReadDir(absDir)
		if readErr != nil {
			return
		}
		for _, entry := range entries {
			if ctx.Err() != nil {
				return
			}
			name := entry.Name()
			if name == ".git" || name == ".baton" {
				continue
			}
			childRel := name
			if relDir != "." {
				childRel = filepath.Join(relDir, name)
			}
			childAbs := filepath.Join(wtDir, childRel)
			lstatInfo, statErr := os.Lstat(childAbs)
			if statErr != nil || lstatInfo.Mode()&os.ModeSymlink != 0 || !lstatInfo.IsDir() {
				continue
			}
			if _, inside := within(wtDir, childAbs); !inside {
				continue
			}

			if heavyBuildArtifactDirs[name] {
				if isGitIgnoredDir(ctx, wtDir, filepath.ToSlash(childRel)) {
					size := dirRegularBytesNoFollow(childAbs)
					if rmErr := pinnedRoot.RemoveAll(childRel); rmErr == nil {
						removedDirs++
						reclaimedBytes += size
						continue
					}
				}
			}
			walk(childRel, depth+1)
		}
	}

	walk(".", 0)
	return removedDirs, reclaimedBytes
}

func discoverManagedGitWorktrees(wtRoot string) []string {
	var found []string
	var scan func(dir string, depth int)
	scan = func(dir string, depth int) {
		if depth > 3 {
			return
		}
		info, err := os.Lstat(dir)
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return
		}
		if dir != wtRoot {
			if gitInfo, gErr := os.Lstat(filepath.Join(dir, ".git")); gErr == nil && gitInfo.Mode()&os.ModeSymlink == 0 {
				if _, inside := within(wtRoot, dir); inside {
					found = append(found, dir)
				}
				return
			}
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, entry := range entries {
			child := filepath.Join(dir, entry.Name())
			childInfo, cErr := os.Lstat(child)
			if cErr != nil || childInfo.Mode()&os.ModeSymlink != 0 || !childInfo.IsDir() {
				continue
			}
			scan(child, depth+1)
		}
	}
	scan(wtRoot, 0)
	return found
}

func isGitIgnoredDir(parentCtx context.Context, wtDir, gitRelPath string) bool {
	if gitRelPath == "" || gitRelPath == "." || strings.HasPrefix(gitRelPath, "-") {
		return false
	}
	ctx, cancel := context.WithTimeout(parentCtx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", wtDir, "check-ignore", "-q", "--", gitRelPath)
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"GIT_TERMINAL_PROMPT=0",
		"LC_ALL=C",
	}
	err := cmd.Run()
	if err == nil {
		return true
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return false
	}
	return false
}

func dirRegularBytesNoFollow(root string) int64 {
	var total int64
	var sum func(dir string)
	sum = func(dir string) {
		info, err := os.Lstat(dir)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return
		}
		if info.Mode().IsRegular() {
			total += info.Size()
			return
		}
		if !info.IsDir() {
			return
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			child := filepath.Join(dir, e.Name())
			cInfo, cErr := os.Lstat(child)
			if cErr != nil || cInfo.Mode()&os.ModeSymlink != 0 {
				continue
			}
			if cInfo.Mode().IsRegular() {
				total += cInfo.Size()
			} else if cInfo.IsDir() {
				sum(child)
			}
		}
	}
	sum(root)
	return total
}

// reapIdleReusableSlotLocked removes an idle detached-HEAD reusable local worktree
// slot after its idle threshold expires so disk usage stays bounded.
func reapIdleReusableSlotLocked(ctx context.Context, wtRoot, wtDir string) bool {
	if filepath.Base(wtDir) != localWorktreeDirName {
		return false
	}
	slotDir := filepath.Dir(wtDir)
	if !strings.HasPrefix(filepath.Base(slotDir), "slot-") {
		return false
	}
	if _, inside := within(wtRoot, slotDir); !inside || slotDir == wtRoot {
		return false
	}
	markerPath := filepath.Join(slotDir, localWorktreeReusableMarker)
	raw, err := os.ReadFile(markerPath)
	if err != nil {
		return false
	}
	gitRoot := strings.TrimSpace(string(raw))
	if gitRoot != "" {
		_, _ = localGit(WorkspaceConfig{}).Combined(ctx, gitRoot, "worktree", "remove", "--force", "--", wtDir)
	}
	_ = os.RemoveAll(slotDir)
	return true
}
