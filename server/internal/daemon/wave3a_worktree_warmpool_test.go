package daemon

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/pkg/protocol"
)

func initWave3AGitRepo(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatalf("mkdir repo: %v", err)
	}
	g := localGit(WorkspaceConfig{})
	if out, err := g.Combined(t.Context(), dir, "init", "-b", "main"); err != nil {
		t.Fatalf("git init: %s: %v", out, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# seed\n"), 0644); err != nil {
		t.Fatalf("write seed: %v", err)
	}
	if out, err := g.Combined(t.Context(), dir, "add", "."); err != nil {
		t.Fatalf("git add: %s: %v", out, err)
	}
	if out, err := g.Combined(t.Context(), dir, "-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "-m", "initial"); err != nil {
		t.Fatalf("git commit: %s: %v", out, err)
	}
}

func TestWave3AReusableWorktreeSlotDetachesHeadAndReusesSamePathAcrossTurns(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	browseRoot := t.TempDir()
	dataDir := t.TempDir()
	repo := filepath.Join(browseRoot, "repo")
	initWave3AGitRepo(t, repo)

	cfg := WorkspaceConfig{DataDir: dataDir, BrowseRoot: browseRoot, MachineID: "mac-wave3a"}
	locks := &DirLocks{}
	projectID := uuid.New()
	issueID := uuid.New()
	wsID := uuid.New()
	agentID := uuid.New()

	makeBundle := func(runID uuid.UUID) *protocol.RunExecutionBundle {
		b := makeWorktreeBundle(wsID, agentID, issueID, projectID, "Coder", "BAT-301", cfg.MachineID, repo)
		b.BranchModel = protocol.BranchModelTask
		b.Run.ID = runID
		return b
	}

	// Turn 1: prepare, commit work, and finalize.
	run1 := uuid.New()
	work1, release1, err := prepareWorkspace(ctx, cfg, locks, makeBundle(run1))
	if err != nil {
		t.Fatalf("turn 1 prepareWorkspace: %v", err)
	}
	if work1.localWorktree == nil || !work1.localWorktree.reusable {
		t.Fatalf("turn 1 expected reusable localWorktree, got %+v", work1.localWorktree)
	}
	dir1 := work1.Name()
	branch1 := work1.localWorktree.branch
	if err := os.WriteFile(filepath.Join(dir1, "turn1.txt"), []byte("hello from turn 1\n"), 0644); err != nil {
		t.Fatalf("write turn1.txt: %v", err)
	}
	out1, err := work1.localWorktree.finalizeGit(ctx)
	release1()
	if err != nil {
		t.Fatalf("turn 1 finalizeGit: %v", err)
	}
	if out1.Branch != branch1 {
		t.Fatalf("turn 1 branch = %q, want %q", out1.Branch, branch1)
	}

	// Slot directory stays alive on disk for WarmPool, with HEAD detached so the
	// user's main repo can freely inspect or check out the task branch.
	if _, err := os.Stat(dir1); err != nil {
		t.Fatalf("expected reusable slot dir %s to remain on disk: %v", dir1, err)
	}
	if sym, err := localGit(cfg).Output(ctx, dir1, "symbolic-ref", "--quiet", "--short", "HEAD"); err == nil && sym != "" {
		t.Fatalf("expected detached HEAD in reusable slot after finalize, got branch %q", sym)
	}
	if _, err := localGit(cfg).Output(ctx, repo, "rev-parse", "--verify", "refs/heads/"+branch1); err != nil {
		t.Fatalf("task branch %s missing after finalize: %v", branch1, err)
	}

	// Turn 2: reuses the exact same directory path so WarmPool sessions hit.
	run2 := uuid.New()
	work2, release2, err := prepareWorkspace(ctx, cfg, locks, makeBundle(run2))
	if err != nil {
		t.Fatalf("turn 2 prepareWorkspace: %v", err)
	}
	if work2.Name() != dir1 {
		release2()
		t.Fatalf("turn 2 workDir = %q, want same reusable slot %q", work2.Name(), dir1)
	}
	if work2.localWorktree.branch != branch1 {
		release2()
		t.Fatalf("turn 2 branch = %q, want continued %q", work2.localWorktree.branch, branch1)
	}
	if _, err := os.Stat(filepath.Join(work2.Name(), "turn1.txt")); err != nil {
		release2()
		t.Fatalf("turn 1 file missing in reused worktree: %v", err)
	}
	if err := os.WriteFile(filepath.Join(work2.Name(), "turn2.txt"), []byte("hello from turn 2\n"), 0644); err != nil {
		release2()
		t.Fatalf("write turn2.txt: %v", err)
	}
	out2, err := work2.localWorktree.finalizeGit(ctx)
	release2()
	if err != nil {
		t.Fatalf("turn 2 finalizeGit: %v", err)
	}
	if out2.Branch != branch1 {
		t.Fatalf("turn 2 branch = %q, want %q", out2.Branch, branch1)
	}

	// Idle GC reaps the detached reusable slot after IdleThreshold.
	stats, err := SweepIdleWorktreeArtifacts(ctx, ArtifactGCConfig{
		DataDir:       dataDir,
		Locks:         locks,
		IdleThreshold: time.Hour,
		Now:           func() time.Time { return time.Now().Add(2 * time.Hour) },
	})
	if err != nil {
		t.Fatalf("SweepIdleWorktreeArtifacts: %v", err)
	}
	if stats.SweptWorktrees < 1 {
		t.Fatalf("expected idle reusable slot to be reaped, stats=%+v", stats)
	}
	if _, err := os.Stat(dir1); !os.IsNotExist(err) {
		t.Fatalf("expected reaped slot %s to be removed, err=%v", dir1, err)
	}
}

func TestWave3ACleanTreeSnapshotFastPathAndBatchRefPrune(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo := t.TempDir()
	initWave3AGitRepo(t, repo)
	cfg := WorkspaceConfig{}

	headSHA, err := localGit(cfg).Output(ctx, repo, "rev-parse", "--verify", "HEAD")
	if err != nil {
		t.Fatalf("rev-parse HEAD: %v", err)
	}

	// Clean-tree snapshot creates a commit with parent=HEAD and identical tree.
	runEnvDir := t.TempDir()
	snap, err := captureUserWorkingSnapshot(ctx, cfg, repo, runEnvDir, headSHA)
	if err != nil {
		t.Fatalf("captureUserWorkingSnapshot clean: %v", err)
	}
	parent, err := localGit(cfg).Output(ctx, repo, "rev-parse", "--verify", snap+"^1")
	if err != nil || parent != headSHA {
		t.Fatalf("clean snapshot parent = %q (err=%v), want %q", parent, err, headSHA)
	}
	if _, err := localGit(cfg).Combined(ctx, repo, "diff", "--quiet", headSHA, snap); err != nil {
		t.Fatalf("clean snapshot tree differs from HEAD: %v", err)
	}

	// Batch prune deletes orphaned state and leftover refs while keeping live ones.
	liveBranch := "baton/live-branch"
	if _, err := localGit(cfg).Combined(ctx, repo, "branch", liveBranch, headSHA); err != nil {
		t.Fatalf("create live branch: %v", err)
	}
	if _, err := localGit(cfg).Combined(ctx, repo, "update-ref", localStateRefPrefix+liveBranch, headSHA); err != nil {
		t.Fatalf("seed live state ref: %v", err)
	}
	var seed strings.Builder
	for i := range 25 {
		orphan := fmt.Sprintf("baton/orphan-%02d", i)
		fmt.Fprintf(&seed, "update %s%s %s\n", localStateRefPrefix, orphan, headSHA)
		fmt.Fprintf(&seed, "update %s%s/run1 %s\n", leftoverRefPrefix, orphan, headSHA)
	}
	if out, err := localGit(cfg).CombinedInput(ctx, repo, seed.String(), "update-ref", "--stdin"); err != nil {
		t.Fatalf("seed orphan refs: %s: %v", out, err)
	}

	pruneOrphanedLocalRefs(ctx, cfg, repo)

	if _, err := localGit(cfg).Combined(ctx, repo, "show-ref", "--verify", "--quiet", localStateRefPrefix+liveBranch); err != nil {
		t.Fatalf("live state ref was incorrectly pruned: %v", err)
	}
	remaining, err := localGit(cfg).Output(ctx, repo, "for-each-ref", "--format=%(refname)", localStateRefPrefix, leftoverRefPrefix)
	if err != nil {
		t.Fatalf("list remaining refs: %v", err)
	}
	if strings.TrimSpace(remaining) != localStateRefPrefix+liveBranch {
		t.Fatalf("remaining refs = %q, want only %q", remaining, localStateRefPrefix+liveBranch)
	}
}

func TestWave3AConcurrentAdapterProbingPreservesOrder(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	barrierDir := filepath.Join(dir, "barrier")
	if err := os.MkdirAll(barrierDir, 0755); err != nil {
		t.Fatalf("mkdir barrier: %v", err)
	}
	fakeBin := filepath.Join(dir, "barrier-cli.sh")
	// Each --version probe records itself and waits until all 4 probes are running
	// concurrently. Serial probing would deadlock this barrier and fail cleanly.
	script := fmt.Sprintf(`#!/bin/sh
if [ "$1" = "--version" ]; then
  touch %q/"$$"
  i=0
  while [ "$(ls -1 %q | wc -l | tr -d ' ')" -lt 4 ] && [ "$i" -lt 100 ]; do
    sleep 0.02
    i=$((i + 1))
  done
  if [ "$(ls -1 %q | wc -l | tr -d ' ')" -lt 4 ]; then
    echo "probes did not overlap concurrently" >&2
    exit 1
  fi
fi
echo '1.0.0'
`, barrierDir, barrierDir, barrierDir)
	if err := os.WriteFile(fakeBin, []byte(script), 0755); err != nil {
		t.Fatalf("write fake cli: %v", err)
	}
	cfg := Config{
		CLIs: []string{"pi", "claude", "codex", "grok"},
		Binaries: map[string]string{
			"pi":     fakeBin,
			"claude": fakeBin,
			"codex":  fakeBin,
			"grok":   fakeBin,
		},
		LocalUserConfigDir: t.TempDir(),
		Log:                &bytes.Buffer{},
	}
	gotAdapters, gotProbes, err := probeAvailableAdapters(t.Context(), cfg, nil)
	if err != nil {
		t.Fatalf("probeAvailableAdapters: %v", err)
	}
	if len(gotAdapters) != 4 || len(gotProbes) != 4 {
		t.Fatalf("got %d adapters / %d probes, want 4", len(gotAdapters), len(gotProbes))
	}
	wantOrder := []string{"pi", "claude", "codex", "grok"}
	for i, want := range wantOrder {
		if gotProbes[i].CLIKind != want {
			t.Fatalf("probe[%d].CLIKind = %q, want %q", i, gotProbes[i].CLIKind, want)
		}
	}
}
