package daemon

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

func newRelated(key string) protocol.RelatedIssue {
	return protocol.RelatedIssue{ID: uuid.New(), Identifier: key}
}
func (f *taskRepoFixture) source(t *testing.T, key, path, content string) protocol.RelatedIssue {
	t.Helper()
	i := newRelated(key)
	f.selectIssue(i, &protocol.TaskRelationships{})
	w, release := f.prepare(t)
	defer release()
	writeTestFile(t, filepath.Join(w.workDir, path), content)
	if _, err := w.finalize(t.Context()); err != nil {
		t.Fatal(err)
	}
	return i
}
func mergePrompt(w *localWorktreeSession) string {
	var b strings.Builder
	writeWorktreeSections(&b, w)
	return b.String()
}

func TestFinishedSourceWaitsForDelivery(t *testing.T) {
	t.Parallel()
	for _, timeout := range []bool{false, true} {
		t.Run(map[bool]string{true: "timeout", false: "released"}[timeout], func(t *testing.T) {
			f := newTaskRepo(t)
			child := newRelated("BAT-8")
			f.selectIssue(child, nil)
			w, release := f.prepare(t)
			defer release()
			parent := newRelated("BAT-7")
			f.selectIssue(parent, &protocol.TaskRelationships{FinishedChildren: []protocol.RelatedIssue{child}})
			f.b.Run.ID = uuid.New()
			if timeout {
				f.cfg.sourceWaitTimeout = 80 * time.Millisecond
			}
			waiting := make(chan struct{}, 1)
			ctx := withDirectoryWait(t.Context(), f.b.Run.ID, func(active bool, _ uuid.UUID) {
				if active {
					select {
					case waiting <- struct{}{}:
					default:
					}
				}
			})
			type result struct {
				w       *workspace
				release func()
				err     error
			}
			done := make(chan result, 1)
			go func() { p, r, e := prepareWorkspace(ctx, f.cfg, &f.locks, f.b); done <- result{p, r, e} }()
			select {
			case <-waiting:
			case <-done:
				t.Fatal("parent started before child delivery")
			case <-time.After(3 * time.Second):
				t.Fatal("no source wait")
			}
			if !timeout {
				writeTestFile(t, filepath.Join(w.workDir, "last"), "late")
				if _, err := w.finalize(context.Background()); err != nil {
					t.Fatal(err)
				}
				release()
			}
			p := <-done
			if p.err != nil {
				t.Fatal(p.err)
			}
			defer p.release()
			if timeout {
				if got := mergePrompt(p.w.localWorktree); !strings.Contains(got, "BAT-8") || !strings.Contains(got, "still finishing") {
					t.Fatalf("prompt: %s", got)
				}
			} else if got := f.git(t, p.w.Name(), "show", "HEAD:last"); got != "late" {
				t.Fatal(got)
			}
		})
	}
}

func TestTaskMergeConflictSequenceAndFallback(t *testing.T) {
	t.Parallel()
	for _, resolve := range []bool{false, true} {
		t.Run(map[bool]string{true: "edited", false: "markers"}[resolve], func(t *testing.T) {
			f := newTaskRepo(t)
			first := f.source(t, "BAT-1", "first", "first")
			second := f.source(t, "BAT-2", "initial", "second\n")
			third := f.source(t, "BAT-3", "third", "third")
			parent := f.source(t, "BAT-7", "initial", "parent\n")
			f.selectIssue(parent, &protocol.TaskRelationships{FinishedChildren: []protocol.RelatedIssue{first, second, third}})
			f.b.Project.Resources[0].Mode = "docker_worktree"
			w, release := f.prepare(t)
			defer release()
			if f.git(t, w.workDir, "rev-parse", "HEAD^2") != f.git(t, f.repo, "rev-parse", "baton/bat-1") || f.git(t, w.workDir, "rev-parse", "MERGE_HEAD") != f.git(t, f.repo, "rev-parse", "baton/bat-2") {
				t.Fatal("unexpected merge order")
			}
			prompt := mergePrompt(w)
			for _, word := range []string{"BAT-1", "BAT-2", "initial", "BAT-3", "Do not run Git"} {
				if !strings.Contains(prompt, word) {
					t.Fatal(prompt)
				}
			}
			if strings.Contains(prompt, "git merge") {
				t.Fatal(prompt)
			}
			data, err := os.ReadFile(filepath.Join(w.workDir, "initial"))
			if err != nil || !strings.Contains(string(data), "<<<<<<<") {
				t.Fatalf("conflict: %s %v", data, err)
			}
			if resolve {
				writeTestFile(t, filepath.Join(w.workDir, "initial"), "resolved\n")
				writeTestFile(t, filepath.Join(w.workDir, "extra"), "agent work")
			}
			out, err := w.finalize(t.Context())
			if resolve {
				if err != nil || !slices.Equal(out.UnmergedSources, []string{"BAT-3"}) {
					t.Fatalf("outcome: %+v, %v", out, err)
				}
				f.git(t, f.repo, "merge-base", "--is-ancestor", "baton/bat-2", w.branch)
				f.git(t, f.repo, "show", w.branch+":extra")
			} else if err == nil || out.FailureCode != "worktree_unresolved_conflict" || out.PreservedPath != w.worktreePath {
				t.Fatalf("outcome: %+v, %v", out, err)
			}
		})
	}
}

func TestTaskMergeSquadPrerequisitesAndIdempotence(t *testing.T) {
	t.Parallel()
	f := newTaskRepo(t)
	child := f.source(t, "BAT-1", "child", "child")
	prereq := f.source(t, "BAT-2", "prereq", "prereq")
	parent := newRelated("BAT-7")
	r := &protocol.TaskRelationships{SquadAssigned: true, FinishedChildren: []protocol.RelatedIssue{child}, FinishedPrerequisites: []protocol.RelatedIssue{prereq}}
	f.selectIssue(parent, r)
	w, release := f.prepare(t)
	if _, err := os.Stat(filepath.Join(w.workDir, "child")); !os.IsNotExist(err) {
		t.Fatalf("nonleader got child: %v", err)
	}
	f.git(t, w.workDir, "show", "HEAD:prereq")
	writeTestFile(t, filepath.Join(w.workDir, "member"), "member")
	if _, err := w.finalize(t.Context()); err != nil {
		t.Fatal(err)
	}
	release()
	r.Responsible = true
	w, release = f.prepare(t)
	f.git(t, w.workDir, "show", "HEAD:child")
	f.git(t, w.workDir, "show", "HEAD:member")
	tip := f.git(t, w.workDir, "rev-parse", "HEAD")
	if tip == w.baseCommit {
		t.Fatal("diff starts after merge")
	}
	if _, err := w.finalize(t.Context()); err != nil {
		t.Fatal(err)
	}
	release()
	w, release = f.prepare(t)
	defer release()
	if got := f.git(t, w.workDir, "rev-parse", "HEAD"); got != tip {
		t.Fatalf("repeated merge: %s", got)
	}
}

func TestTaskMergeMissingSource(t *testing.T) {
	t.Parallel()
	f := newTaskRepo(t)
	f.b.TaskRelationships = &protocol.TaskRelationships{FinishedChildren: []protocol.RelatedIssue{newRelated("BAT-99")}}
	w, release := f.prepare(t)
	defer release()
	if got := mergePrompt(w); !strings.Contains(got, "BAT-99") || !strings.Contains(got, "missing") {
		t.Fatal(got)
	}
	out, err := w.finalize(t.Context())
	if err != nil || !slices.Equal(out.UnmergedSources, []string{"BAT-99"}) {
		t.Fatalf("%+v %v", out, err)
	}
}
func TestIntegrationDisabledWithoutRelationshipsOnInheritedBranch(t *testing.T) {
	t.Parallel()
	f := newTaskRepo(t)
	parent := protocol.RelatedIssue{ID: f.b.Issue.ID, Identifier: f.b.Issue.Identifier}
	f.deliver(t)
	f.selectIssue(newRelated("BAT-8"), &protocol.TaskRelationships{Parent: &parent})
	child, closeChild := f.prepare(t)
	writeTestFile(t, filepath.Join(child.workDir, "child"), "child")
	if _, err := child.finalize(t.Context()); err != nil {
		t.Fatal(err)
	}
	closeChild()
	f.b.TaskRelationships = nil
	writeTestFile(t, filepath.Join(f.repo, "older-server"), "dirty")
	w, release := f.prepare(t)
	defer release()
	if got := f.git(t, w.workDir, "show", "HEAD:older-server"); got != "dirty" {
		t.Fatal(got)
	}
}

func TestFallbackCommitsEditedConflictAfterPrematureStaging(t *testing.T) {
	t.Parallel()
	f := newTaskRepo(t)
	child := f.source(t, "BAT-2", "initial", "child\n")
	parent := f.source(t, "BAT-7", "initial", "parent\n")
	f.selectIssue(parent, &protocol.TaskRelationships{FinishedChildren: []protocol.RelatedIssue{child}})
	w, release := f.prepare(t)
	defer release()
	f.git(t, w.workDir, "add", "initial")
	writeTestFile(t, filepath.Join(w.workDir, "initial"), "resolved\n")
	out, err := w.finalize(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got := f.git(t, f.repo, "show", out.Branch+"^1:initial"); got != "parent" {
		t.Fatalf("resolution required an extra commit; first parent: %q", got)
	}
	if got := f.git(t, f.repo, "show", out.Branch+":initial"); got != "resolved" {
		t.Fatal(got)
	}
}
func TestQueuedReceiverSnapshotsSourceAfterItsOwnTurnBegins(t *testing.T) {
	t.Parallel()
	f := newTaskRepo(t)
	child := f.source(t, "BAT-8", "first", "first")
	parent := newRelated("BAT-7")
	f.selectIssue(parent, nil)
	_, releaseParent := f.prepare(t)
	defer releaseParent()
	f.selectIssue(parent, &protocol.TaskRelationships{FinishedChildren: []protocol.RelatedIssue{child}})
	queued := *f.b
	queued.Run.ID = uuid.New()
	waiting := make(chan struct{}, 1)
	ctx := withDirectoryWait(t.Context(), queued.Run.ID, func(active bool, _ uuid.UUID) {
		if active {
			select {
			case waiting <- struct{}{}:
			default:
			}
		}
	})
	type result struct {
		w       *workspace
		release func()
		err     error
	}
	ready := make(chan result, 1)
	go func() { w, r, e := prepareWorkspace(ctx, f.cfg, &f.locks, &queued); ready <- result{w, r, e} }()
	select {
	case <-waiting:
	case <-time.After(3 * time.Second):
		t.Fatal("receiver did not queue")
	}
	f.selectIssue(child, nil)
	w, release := f.prepare(t)
	writeTestFile(t, filepath.Join(w.workDir, "last"), "late")
	if _, err := w.finalize(t.Context()); err != nil {
		t.Fatal(err)
	}
	release()
	releaseParent()
	next := <-ready
	if next.err != nil {
		t.Fatal(next.err)
	}
	defer next.release()
	if got := f.git(t, next.w.Name(), "show", "HEAD:last"); got != "late" {
		t.Fatal(got)
	}
}
func TestSourceWaitCycleSkipsWithoutBlocking(t *testing.T) {
	t.Parallel()
	var locks DirLocks
	a, err := locks.acquire(t.Context(), "a")
	if err != nil {
		t.Fatal(err)
	}
	defer a()
	b, err := locks.acquire(t.Context(), "b")
	if err != nil {
		t.Fatal(err)
	}
	defer b()
	blocked := make(chan struct{})
	ctx := withDirectoryWait(t.Context(), uuid.New(), func(waiting bool, _ uuid.UUID) {
		if waiting {
			close(blocked)
		}
	})
	acquired := make(chan error, 1)
	go func() {
		release, err := locks.acquireSource(ctx, "a", "b")
		if release != nil {
			release()
		}
		acquired <- err
	}()
	<-blocked
	timeout, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if release, err := locks.acquireSource(timeout, "b", "a"); release != nil || err != nil {
		t.Fatalf("cyclic source wait: acquired=%t err=%v", release != nil, err)
	}
	b()
	if err := <-acquired; err != nil {
		t.Fatal(err)
	}
}

func TestReplayConflictDefersSourceAndAllowsPinnedHostMerge(t *testing.T) {
	t.Parallel()
	f := newTaskRepo(t)
	child := f.source(t, "BAT-2", "child", "child")
	parent := f.source(t, "BAT-7", "initial", "parent\n")
	writeTestFile(t, filepath.Join(f.repo, "initial"), "user\n")
	f.selectIssue(parent, &protocol.TaskRelationships{FinishedChildren: []protocol.RelatedIssue{child}})
	w, release := f.prepare(t)
	defer release()
	if len(w.replayConflicts) != 1 || len(w.mergeConflicts) != 0 {
		t.Fatalf("replay=%v source=%v", w.replayConflicts, w.mergeConflicts)
	}
	tip := f.git(t, f.repo, "rev-parse", "baton/bat-2")
	if !strings.Contains(mergePrompt(w), "git merge --no-ff "+tip) {
		t.Fatal(mergePrompt(w))
	}
	f.b.Squad = &protocol.SquadBriefingSnapshot{Role: "leader"}
	if !strings.Contains(buildRunPromptWithWorktree(f.b, false, w), "Baton merges finished sub-issues for you") {
		t.Fatal("leader was not told about automatic integration")
	}
	writeTestFile(t, filepath.Join(w.workDir, "initial"), "resolved\n")
	f.git(t, w.workDir, "add", "initial")
	f.git(t, w.workDir, "-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "-m", "resolve replay")
	f.git(t, w.workDir, "-c", "user.name=Test", "-c", "user.email=test@example.test", "merge", "--no-ff", "--no-edit", tip)
	out, err := w.finalize(t.Context())
	if err != nil || len(out.UnmergedSources) != 0 {
		t.Fatalf("%+v %v", out, err)
	}
}
func TestSourceOwnershipVerifiesThePinnedRevision(t *testing.T) {
	t.Parallel()
	f := newTaskRepo(t)
	branch := f.deliver(t)
	owner := worktreeOwner{WorkspaceID: f.b.Run.WorkspaceID.String(), IssueID: f.b.Issue.ID.String(), taskModel: true}
	original := f.git(t, f.repo, "rev-parse", branch)
	unrelated := f.git(t, f.repo, "rev-parse", "HEAD")
	// Model a checkout moving the branch ref between resolution and verification.
	f.git(t, f.repo, "update-ref", "refs/heads/"+branch, unrelated, original)
	if _, ok := readVerifiedBranchRecord(t.Context(), f.cfg, f.repo, branch, original, owner); !ok {
		t.Fatal("lost verified snapshot")
	}
	if _, ok := readVerifiedBranchRecord(t.Context(), f.cfg, f.repo, branch, unrelated, owner); ok {
		t.Fatal("accepted unrelated snapshot")
	}
}

func TestFinishedChildWithoutEditsHasNothingToMerge(t *testing.T) {
	t.Parallel()
	f := newTaskRepo(t)
	child := newRelated("BAT-8")
	f.selectIssue(child, &protocol.TaskRelationships{})
	w, release := f.prepare(t)
	if _, err := w.finalize(t.Context()); err != nil {
		t.Fatal(err)
	}
	release()
	if got := f.git(t, f.repo, "ls-tree", deliveredTaskRef(f.b.Run.WorkspaceID.String(), child.ID.String())); got != "" {
		t.Fatalf("empty task marker retained %s bytes", got)
	}
	f.selectIssue(newRelated("BAT-7"), &protocol.TaskRelationships{FinishedChildren: []protocol.RelatedIssue{child}})
	w, release = f.prepare(t)
	defer release()
	out, err := w.finalize(t.Context())
	if err != nil || len(out.UnmergedSources) != 0 {
		t.Fatalf("empty child reported missing: %+v, %v", out, err)
	}
}

func TestFailedFollowupPreservesEmptyDelivery(t *testing.T) {
	t.Parallel()
	f := newTaskRepo(t)
	child := newRelated("BAT-8")
	f.selectIssue(child, &protocol.TaskRelationships{})
	w, release := f.prepare(t)
	if _, err := w.finalize(t.Context()); err != nil {
		t.Fatal(err)
	}
	release()
	marker := deliveredTaskRef(f.b.Run.WorkspaceID.String(), child.ID.String())
	w, release = f.prepare(t)
	w.discard(t.Context())
	release()
	if _, err := localGit(f.cfg).Output(t.Context(), f.repo, "rev-parse", "--verify", marker); err != nil {
		t.Fatalf("failed follow-up erased prior delivery: %v", err)
	}
	// Even a fenced run that finalizes its Git files cannot supersede the last delivery.
	w, release = f.prepare(t)
	writeTestFile(t, filepath.Join(w.workDir, "partial"), "work before failure")
	if _, err := w.finalizeGit(t.Context()); err != nil {
		t.Fatal(err)
	}
	release()
	if _, err := localGit(f.cfg).Output(t.Context(), f.repo, "rev-parse", "--verify", marker); err != nil {
		t.Fatal("failed run replaced the last completed delivery")
	}
	f.selectIssue(newRelated("BAT-7"), &protocol.TaskRelationships{FinishedChildren: []protocol.RelatedIssue{child}})
	parent, releaseParent := f.prepare(t)
	if _, err := os.Stat(filepath.Join(parent.workDir, "partial")); !os.IsNotExist(err) {
		t.Fatal("parent merged the failed follow-up checkpoint")
	}
	parent.discard(t.Context())
	releaseParent()
	f.selectIssue(child, &protocol.TaskRelationships{})
	f.deliver(t)
	if got := f.git(t, f.repo, "cat-file", "-t", marker); got != "commit" {
		t.Fatal("new delivery did not supersede empty result", got)
	}
}

func TestLegacyDeliveryResolution(t *testing.T) {
	t.Parallel()
	f := newTaskRepo(t)
	child := f.source(t, "BAT-2", "first", "accepted")
	child.DeliveryRunID = uuid.New()
	child.DeliveredBranch = "baton/bat-2"
	ref := deliveredTaskRef(f.b.Run.WorkspaceID.String(), child.ID.String())
	accepted := f.git(t, f.repo, "rev-parse", ref)
	f.git(t, f.repo, "update-ref", "-d", ref)
	resolve := func() (taskSource, error) {
		s := taskSource{issue: child}
		err := s.resolveDelivery(t.Context(), f.cfg, f.repo, f.b.Run.WorkspaceID.String())
		return s, err
	}
	s, err := resolve()
	if err != nil || s.tip != accepted {
		t.Fatalf("latest successful branch: %+v %v", s, err)
	}
	f.git(t, f.repo, "update-ref", "-d", ref)
	child.Uncertain = true
	s, err = resolve()
	if err != nil || s.tip != "" || s.status != uncertainDelivery {
		t.Fatalf("unreported checkpoint: %+v %v", s, err)
	}
	child.HeadSHA = accepted
	s, err = resolve()
	if err != nil || s.tip != accepted {
		t.Fatalf("immutable head: %+v %v", s, err)
	}
	f.git(t, f.repo, "update-ref", "-d", ref)
	child.HeadSHA = ""
	child.DeliveredBranch = ""
	legacy := "refs/baton/empty-tasks/" + f.b.Run.WorkspaceID.String() + "/" + child.ID.String()
	empty, err := localGit(f.cfg).Output(t.Context(), f.repo, "hash-object", "-w", "--stdin")
	if err != nil {
		t.Fatal(err)
	}
	f.git(t, f.repo, "update-ref", legacy, empty)
	s, err = resolve()
	if err != nil || s.tip != "" || s.status != "no changes" || f.git(t, f.repo, "ls-tree", ref) != "" {
		t.Fatalf("legacy empty: %+v %v", s, err)
	}
	if _, err := localGit(f.cfg).Output(t.Context(), f.repo, "rev-parse", "--verify", legacy); err == nil {
		t.Fatal("obsolete empty marker remains")
	}
}

func TestLegacyDeliveryWithoutBranchOrDaemonAckSkipsStaleLocalBranch(t *testing.T) {
	t.Parallel()
	f := newTaskRepo(t)
	child := f.source(t, "BAT-2", "stale_file", "stale from earlier run")
	ref := deliveredTaskRef(f.b.Run.WorkspaceID.String(), child.ID.String())
	stale := f.git(t, f.repo, "rev-parse", ref)
	// Simulate pre-upgrade state: earlier run left local branch baton/bat-2, no delivered ref,
	// and later pre-upgrade completed run had empty head_sha, empty branch_name, and no daemon_ack.
	f.git(t, f.repo, "update-ref", "-d", ref)
	child.DeliveryRunID = uuid.New()
	child.HeadSHA = ""
	child.DeliveredBranch = ""
	child.EmptyDelivery = false
	child.Uncertain = false

	s := taskSource{issue: child}
	if err := s.resolveDelivery(t.Context(), f.cfg, f.repo, f.b.Run.WorkspaceID.String()); err != nil {
		t.Fatal(err)
	}
	if s.tip != "" || s.status != uncertainDelivery {
		t.Fatalf("expected uncertainDelivery skip instead of merging stale branch (%s), got tip=%q status=%q", stale, s.tip, s.status)
	}
}

func TestNewDeliveryWinsOverWaitingParentClaim(t *testing.T) {
	t.Parallel()
	f := newTaskRepo(t)
	child := f.source(t, "BAT-2", "child", "accepted")
	ref := deliveredTaskRef(f.b.Run.WorkspaceID.String(), child.ID.String())
	latest := f.git(t, f.repo, "rev-parse", ref)
	child.DeliveryRunID = uuid.New()
	child.DeliveredAt = time.Now().Add(-time.Minute)
	child.HeadSHA = f.git(t, f.repo, "rev-parse", "HEAD")
	source := taskSource{issue: child}
	if err := source.resolveDelivery(t.Context(), f.cfg, f.repo, f.b.Run.WorkspaceID.String()); err != nil {
		t.Fatal(err)
	}
	if source.tip != latest || f.git(t, f.repo, "rev-parse", ref) != latest {
		t.Fatal("older claim replaced newer delivery")
	}
}
