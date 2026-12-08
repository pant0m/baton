package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

func initTestLocalGitRepo(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		writeTestFile(t, filepath.Join(dir, filepath.FromSlash(rel)), content)
	}
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"add", "-A"},
		{"-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "-m", "initial"},
	} {
		if _, err := workspaceGit(WorkspaceConfig{}).Output(t.Context(), "", append([]string{"-C", dir}, args...)...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
}

func makeWorktreeBundle(wsID, agentID, issueID, projectID uuid.UUID, agentName, identifier, machineID, localPath string) *protocol.RunExecutionBundle {
	return &protocol.RunExecutionBundle{
		Run: protocol.RunDescriptor{
			ID:          uuid.New(),
			WorkspaceID: wsID,
			IssueID:     issueID,
			AgentID:     agentID,
			RunMode:     "json",
		},
		Issue: protocol.IssueSnapshot{ID: issueID, Identifier: identifier},
		Agent: protocol.AgentExecutionConfig{ID: agentID, Name: agentName},
		Project: &protocol.ProjectSnapshot{
			ID: projectID,
			Resources: []protocol.ProjectResourceSnapshot{
				{Kind: "local_directory", Mode: "worktree", Path: localPath, MachineID: machineID},
			},
		},
	}
}

func TestLocalWorktreeReplaysDirtyAndUntrackedAutoCommitsAndDropsReadOnly(t *testing.T) {
	t.Parallel()
	base, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(base, "repo")
	initTestLocalGitRepo(t, repo, map[string]string{"app.txt": "v1\n"})
	writeTestFile(t, filepath.Join(repo, "app.txt"), "v1-dirty\n")
	writeTestFile(t, filepath.Join(repo, "draft.txt"), "untracked-draft\n")

	cfg := WorkspaceConfig{DataDir: filepath.Join(base, "data"), BrowseRoot: base, MachineID: "mac-1"}
	var locks DirLocks
	wsID, agentID, issueID, projectID := uuid.New(), uuid.New(), uuid.New(), uuid.New()

	// 1. Read-only run creates a branch with baseline, makes no edits -> branch is dropped on finalize.
	bRead := makeWorktreeBundle(wsID, agentID, issueID, projectID, "Reviewer", "BAT-10", cfg.MachineID, repo)
	work, release, err := prepareWorkspace(t.Context(), cfg, &locks, bRead)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(work.Name(), "app.txt")); err != nil || string(got) != "v1-dirty\n" {
		t.Fatalf("worktree app.txt = %q, %v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(work.Name(), "draft.txt")); err != nil || string(got) != "untracked-draft\n" {
		t.Fatalf("worktree draft.txt = %q, %v", got, err)
	}
	out, err := work.localWorktree.finalize(t.Context())
	release()
	if err != nil {
		t.Fatalf("finalize read-only: %v", err)
	}
	if out.Branch != "" {
		t.Fatalf("read-only run should drop empty branch, got %q", out.Branch)
	}
	if _, err := workspaceGit(cfg).Output(t.Context(), "", "-C", repo, "show-ref", "--verify", "refs/heads/baton/reviewer/bat-10"); err == nil {
		t.Fatal("empty read-only branch still exists in repo")
	}

	// 2. Run makes edits without committing -> auto-committed onto branch, original repo untouched.
	bWrite := makeWorktreeBundle(wsID, agentID, issueID, projectID, "Reviewer", "BAT-10", cfg.MachineID, repo)
	work, release, err = prepareWorkspace(t.Context(), cfg, &locks, bWrite)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(work.Name(), "agent-output.txt"), "done\n")
	out, err = work.localWorktree.finalize(t.Context())
	release()
	if err != nil {
		t.Fatalf("finalize auto-commit: %v", err)
	}
	if out.Branch != "baton/reviewer/bat-10" || !out.AutoCommitted || out.LeftoverRef != "" {
		t.Fatalf("unexpected outcome: %+v", out)
	}
	if _, err := os.Stat(filepath.Join(repo, "agent-output.txt")); !os.IsNotExist(err) {
		t.Fatal("agent file leaked into user working copy")
	}
	delivered, err := workspaceGit(cfg).Output(t.Context(), "", "-C", repo, "show", out.Branch+":agent-output.txt")
	if err != nil || delivered != "done" {
		t.Fatalf("delivered file = %q, err=%v", delivered, err)
	}
}

func TestLocalWorktreeSavesLeftoversOffBranchWhenAgentCommits(t *testing.T) {
	t.Parallel()
	base, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(base, "repo")
	initTestLocalGitRepo(t, repo, map[string]string{"main.go": "package main\n"})

	cfg := WorkspaceConfig{DataDir: filepath.Join(base, "data"), BrowseRoot: base, MachineID: "mac-1"}
	var locks DirLocks
	bundle := makeWorktreeBundle(uuid.New(), uuid.New(), uuid.New(), uuid.New(), "Coder", "BAT-11", cfg.MachineID, repo)
	work, release, err := prepareWorkspace(t.Context(), cfg, &locks, bundle)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(work.Name(), "feature.go"), "package main\n// feature\n")
	if _, err := workspaceGit(cfg).Output(t.Context(), "", "-C", work.Name(), "add", "feature.go"); err != nil {
		t.Fatal(err)
	}
	if _, err := workspaceGit(cfg).Output(t.Context(), "", "-C", work.Name(), "-c", "user.name=Agent", "-c", "user.email=a@b.c", "commit", "-m", "add feature"); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(work.Name(), "scratch.tmp"), "uncommitted-scratch\n")

	out, err := work.localWorktree.finalize(t.Context())
	release()
	if err != nil {
		t.Fatalf("finalize with leftovers: %v", err)
	}
	if out.Branch != "baton/coder/bat-11" || out.AutoCommitted {
		t.Fatalf("unexpected outcome: %+v", out)
	}
	if !strings.HasPrefix(out.LeftoverRef, "refs/baton/leftovers/baton/coder/bat-11/") {
		t.Fatalf("leftover_ref = %q", out.LeftoverRef)
	}
	// scratch.tmp must NOT be on the delivered branch, but MUST be in LeftoverRef.
	if _, err := workspaceGit(cfg).Output(t.Context(), "", "-C", repo, "show", out.Branch+":scratch.tmp"); err == nil {
		t.Fatal("scratch.tmp should stay off the delivered branch")
	}
	saved, err := workspaceGit(cfg).Output(t.Context(), "", "-C", repo, "show", out.LeftoverRef+":scratch.tmp")
	if err != nil || saved != "uncommitted-scratch" {
		t.Fatalf("leftover scratch.tmp = %q, err=%v", saved, err)
	}
}

func TestLocalWorktreeContinuesReplaysIncrementalNormalizedHeadAndHandlesConflicts(t *testing.T) {
	t.Parallel()
	base, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(base, "repo")
	initTestLocalGitRepo(t, repo, map[string]string{
		"shared.txt": "line1\n",
		"other.txt":  "orig\n",
	})
	cfg := WorkspaceConfig{DataDir: filepath.Join(base, "data"), BrowseRoot: base, MachineID: "mac-1"}
	var locks DirLocks
	wsID, agentID, issueID, projectID := uuid.New(), uuid.New(), uuid.New(), uuid.New()

	// Turn 1: agent updates shared.txt -> "agent-v1\n".
	b1 := makeWorktreeBundle(wsID, agentID, issueID, projectID, "Dev", "BAT-12", cfg.MachineID, repo)
	w1, rel1, err := prepareWorkspace(t.Context(), cfg, &locks, b1)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(w1.Name(), "shared.txt"), "agent-v1\n")
	out1, err := w1.localWorktree.finalize(t.Context())
	rel1()
	if err != nil || out1.Branch != "baton/dev/bat-12" {
		t.Fatalf("turn 1 finalize = %+v, %v", out1, err)
	}

	// Between turns, user makes a new committed change to other.txt (HEAD advances) AND an uncommitted edit to note.txt.
	writeTestFile(t, filepath.Join(repo, "other.txt"), "committed-on-main\n")
	if _, err := workspaceGit(cfg).Output(t.Context(), "", "-C", repo, "add", "other.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := workspaceGit(cfg).Output(t.Context(), "", "-C", repo, "-c", "user.name=U", "-c", "user.email=u@e.t", "commit", "-m", "advance main"); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(repo, "note.txt"), "fresh-user-note\n")

	// Turn 2: continues branch, keeps agent-v1, replays fresh-user-note, does NOT pull committed other.txt onto task branch.
	b2 := makeWorktreeBundle(wsID, agentID, issueID, projectID, "Dev", "BAT-12", cfg.MachineID, repo)
	w2, rel2, err := prepareWorkspace(t.Context(), cfg, &locks, b2)
	if err != nil {
		t.Fatal(err)
	}
	if !w2.localWorktree.continued || len(w2.localWorktree.replayConflicts) != 0 {
		t.Fatalf("turn 2 expected clean continuation, got continued=%t conflicts=%v", w2.localWorktree.continued, w2.localWorktree.replayConflicts)
	}
	if got, _ := os.ReadFile(filepath.Join(w2.Name(), "shared.txt")); string(got) != "agent-v1\n" {
		t.Fatalf("turn 2 shared.txt = %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(w2.Name(), "note.txt")); string(got) != "fresh-user-note\n" {
		t.Fatalf("turn 2 note.txt = %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(w2.Name(), "other.txt")); string(got) != "orig\n" {
		t.Fatalf("committed HEAD change leaked into task branch: other.txt = %q", got)
	}
	if _, err := w2.localWorktree.finalize(t.Context()); err != nil {
		t.Fatalf("turn 2 finalize: %v", err)
	}
	rel2()

	// Now user edits shared.txt in their working copy -> conflicts with agent-v1 on Turn 3!
	writeTestFile(t, filepath.Join(repo, "shared.txt"), "user-conflict-edit\n")
	b3 := makeWorktreeBundle(wsID, agentID, issueID, projectID, "Dev", "BAT-12", cfg.MachineID, repo)
	w3, rel3, err := prepareWorkspace(t.Context(), cfg, &locks, b3)
	if err != nil {
		t.Fatal(err)
	}
	if len(w3.localWorktree.replayConflicts) != 1 || w3.localWorktree.replayConflicts[0] != "shared.txt" {
		t.Fatalf("expected conflict on shared.txt, got %v", w3.localWorktree.replayConflicts)
	}
	// If left unresolved, finalize refuses delivery and preserves worktree.
	out3, err := w3.localWorktree.finalize(t.Context())
	if err == nil || out3.FailureCode != "worktree_unresolved_conflict" || out3.PreservedPath == "" {
		t.Fatalf("unresolved conflict should fail and preserve worktree: out=%+v err=%v", out3, err)
	}
	if _, statErr := os.Stat(out3.PreservedPath); statErr != nil {
		t.Fatalf("preserved worktree missing: %v", statErr)
	}
	// Resolve conflict and finalize again -> succeeds!
	writeTestFile(t, filepath.Join(w3.Name(), "shared.txt"), "merged-both\n")
	if _, err := workspaceGit(cfg).Output(t.Context(), "", "-C", w3.Name(), "add", "shared.txt"); err != nil {
		t.Fatal(err)
	}
	out3Resolved, err := w3.localWorktree.finalize(t.Context())
	rel3()
	if err != nil || out3Resolved.Branch != "baton/dev/bat-12" {
		t.Fatalf("resolved turn 3 finalize = %+v, %v", out3Resolved, err)
	}
}

func TestLocalWorktreeOwnershipGuardSubdirAndCheckDeliveryRepair(t *testing.T) {
	t.Parallel()
	base, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(base, "repo")
	sub := filepath.Join(repo, "services", "api")
	initTestLocalGitRepo(t, repo, map[string]string{"services/api/handler.go": "package api\n"})

	cfg := WorkspaceConfig{DataDir: filepath.Join(base, "data"), BrowseRoot: base, MachineID: "mac-1"}
	var locks DirLocks
	wsID, agentID, issueID, projectID := uuid.New(), uuid.New(), uuid.New(), uuid.New()

	// Create a user-owned branch with the exact preferred name: Baton must NOT adopt it.
	if _, err := workspaceGit(cfg).Output(t.Context(), "", "-C", repo, "branch", "baton/dev/bat-99"); err != nil {
		t.Fatal(err)
	}
	bundle := makeWorktreeBundle(wsID, agentID, issueID, projectID, "Dev", "BAT-99", cfg.MachineID, sub)
	work, release, err := prepareWorkspace(t.Context(), cfg, &locks, bundle)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(work.Name()) != "api" {
		t.Fatalf("expected subdirectory cwd ending in api, got %q", work.Name())
	}
	if work.localWorktree.branch == "baton/dev/bat-99" || !strings.HasPrefix(work.localWorktree.branch, "baton/dev/bat-99-") {
		t.Fatalf("adopted user branch instead of fingerprinted fallback: %q", work.localWorktree.branch)
	}

	// Simulate agent detaching HEAD and writing a file -> checkDelivery proposes repair steps!
	if _, err := workspaceGit(cfg).Output(t.Context(), "", "-C", work.localWorktree.worktreePath, "checkout", "--detach", "HEAD"); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(work.Name(), "new.go"), "package api\n")
	plan := work.localWorktree.checkDelivery(t.Context())
	if plan == nil || len(plan.Steps()) == 0 {
		t.Fatalf("expected repair plan for detached HEAD with changes, got %+v", plan)
	}
	for _, step := range plan.Steps() {
		if _, err := workspaceGit(cfg).Output(t.Context(), "", append([]string{"-C", work.localWorktree.worktreePath, "-c", "user.name=A", "-c", "user.email=a@b.c"}, step...)...); err != nil {
			t.Fatalf("repair step %v failed: %v", step, err)
		}
	}
	if after := work.localWorktree.checkDelivery(t.Context()); after != nil {
		t.Fatalf("delivery still broken after repair steps: %+v", after)
	}
	out, err := work.localWorktree.finalize(t.Context())
	release()
	if err != nil || out.Branch == "" {
		t.Fatalf("finalize after repair = %+v, %v", out, err)
	}
}

func TestLocalWorktreeFailClosedErrors(t *testing.T) {
	t.Parallel()
	base, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := WorkspaceConfig{DataDir: filepath.Join(base, "data"), BrowseRoot: base, MachineID: "mac-1"}
	var locks DirLocks

	// Non-git directory -> worktree_not_git_repo
	nonGit := filepath.Join(base, "plain")
	if err := os.MkdirAll(nonGit, 0700); err != nil {
		t.Fatal(err)
	}
	b1 := makeWorktreeBundle(uuid.New(), uuid.New(), uuid.New(), uuid.New(), "Dev", "BAT-1", cfg.MachineID, nonGit)
	_, _, err = prepareWorkspace(t.Context(), cfg, &locks, b1)
	var prepErr *PreparationError
	if err == nil || !strings.Contains(err.Error(), "worktree_not_git_repo") {
		t.Fatalf("non-git error = %v (prep=%v)", err, prepErr)
	}

	// Empty git repo with no commits -> worktree_no_commits
	emptyRepo := filepath.Join(base, "empty-git")
	if err := os.MkdirAll(emptyRepo, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := workspaceGit(cfg).Output(t.Context(), "", "-C", emptyRepo, "init", "-b", "main"); err != nil {
		t.Fatal(err)
	}
	b2 := makeWorktreeBundle(uuid.New(), uuid.New(), uuid.New(), uuid.New(), "Dev", "BAT-2", cfg.MachineID, emptyRepo)
	_, _, err = prepareWorkspace(t.Context(), cfg, &locks, b2)
	if err == nil || !strings.Contains(err.Error(), "worktree_no_commits") {
		t.Fatalf("empty-repo error = %v", err)
	}
}

func TestLocalWorktreeDisambiguatesNonASCIIAgentNames(t *testing.T) {
	t.Parallel()
	base, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(base, "repo")
	initTestLocalGitRepo(t, repo, map[string]string{"readme.md": "hello\n"})
	cfg := WorkspaceConfig{DataDir: filepath.Join(base, "data"), BrowseRoot: base, MachineID: "mac-1"}
	var locks DirLocks

	wsID, issueID, projectID := uuid.New(), uuid.New(), uuid.New()
	agentA := uuid.MustParse("aaaa1111-2222-3333-4444-555566667777")
	agentB := uuid.MustParse("bbbb8888-2222-3333-4444-555566667777")

	b1 := makeWorktreeBundle(wsID, agentA, issueID, projectID, "架构师甲", "BAT-42", cfg.MachineID, repo)
	w1, rel1, err := prepareWorkspace(t.Context(), cfg, &locks, b1)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(w1.Name(), "a.txt"), "from agent A\n")
	out1, err := w1.localWorktree.finalize(t.Context())
	rel1()
	if err != nil || out1.Branch != "baton/agent-aaaa1111/bat-42" {
		t.Fatalf("agent A finalize = %+v, %v, want branch baton/agent-aaaa1111/bat-42", out1, err)
	}

	b2 := makeWorktreeBundle(wsID, agentB, issueID, projectID, "审查员乙", "BAT-42", cfg.MachineID, repo)
	w2, rel2, err := prepareWorkspace(t.Context(), cfg, &locks, b2)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(w2.Name(), "b.txt"), "from agent B\n")
	out2, err := w2.localWorktree.finalize(t.Context())
	rel2()
	if err != nil || out2.Branch != "baton/agent-bbbb8888/bat-42" {
		t.Fatalf("agent B finalize = %+v, %v, want branch baton/agent-bbbb8888/bat-42", out2, err)
	}

	// Mixed-ASCII and pure ASCII names remain unchanged.
	headSHA, err := workspaceGit(cfg).Output(t.Context(), "", "-C", repo, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	asciiPlan := resolveLocalBranchPlan(t.Context(), cfg, repo, makeWorktreeBundle(wsID, agentA, issueID, projectID, "Builder", "BAT-43", cfg.MachineID, repo), headSHA)
	if asciiPlan.name != "baton/builder/bat-43" {
		t.Fatalf("ASCII plan = %q, want baton/builder/bat-43", asciiPlan.name)
	}
	mixedPlan := resolveLocalBranchPlan(t.Context(), cfg, repo, makeWorktreeBundle(wsID, agentA, issueID, projectID, "架构师-architect", "BAT-43", cfg.MachineID, repo), headSHA)
	if mixedPlan.name != "baton/architect/bat-43" {
		t.Fatalf("mixed plan = %q, want baton/architect/bat-43", mixedPlan.name)
	}
	nilOwnerPlan := resolveLocalBranchPlan(t.Context(), cfg, repo, nil, headSHA)
	if !strings.HasPrefix(nilOwnerPlan.name, "baton/agent/") {
		t.Fatalf("nil owner plan = %q, want baton/agent/...", nilOwnerPlan.name)
	}
}

type taskRepoFixture struct {
	repo  string
	cfg   WorkspaceConfig
	locks DirLocks
	b     *protocol.RunExecutionBundle
}

func newTaskRepo(t *testing.T) *taskRepoFixture {
	t.Helper()
	base, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &taskRepoFixture{repo: filepath.Join(base, "repo"), cfg: WorkspaceConfig{DataDir: filepath.Join(base, "data"), BrowseRoot: base, MachineID: "test"}}
	initTestLocalGitRepo(t, f.repo, map[string]string{"initial": "initial"})
	f.b = makeWorktreeBundle(uuid.New(), uuid.New(), uuid.New(), uuid.New(), "Maker", "BAT-7", "test", f.repo)
	f.b.BranchModel = protocol.BranchModelTask
	return f
}

func (f *taskRepoFixture) prepare(t *testing.T) (*localWorktreeSession, func()) {
	t.Helper()
	f.b.Run.ID = uuid.New()
	w, release, err := prepareWorkspace(t.Context(), f.cfg, &f.locks, f.b)
	if err != nil {
		t.Fatal(err)
	}
	return w.localWorktree, release
}

func (f *taskRepoFixture) git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := localGit(f.cfg).Output(t.Context(), dir, args...)
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return out
}

func (f *taskRepoFixture) deliver(t *testing.T) string {
	t.Helper()
	w, release := f.prepare(t)
	defer release()
	writeTestFile(t, filepath.Join(w.workDir, "a.txt"), "maker")
	out, err := w.finalize(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return out.Branch
}

func TestTaskBranchSharedAcrossAgents(t *testing.T) {
	t.Parallel()
	f := newTaskRepo(t)
	f.deliver(t)
	f.b.Agent.Name = "Checker"
	f.b.Run.AgentID = uuid.New()
	w, release := f.prepare(t)
	defer release()
	data, err := os.ReadFile(filepath.Join(w.workDir, "a.txt"))
	if w.branch != "baton/bat-7" || !w.continued || string(data) != "maker" || err != nil {
		t.Fatalf("branch=%q continued=%v file=%q err=%v", w.branch, w.continued, data, err)
	}
}

func TestTaskBranchNameIgnoresAgentName(t *testing.T) {
	t.Parallel()
	f := newTaskRepo(t)
	for _, name := range []string{"Maker", "Checker"} {
		f.b.Agent.Name = name
		if p := resolveLocalBranchPlan(t.Context(), f.cfg, f.repo, f.b, "HEAD"); p.name != "baton/bat-7" {
			t.Fatalf("%s: %s", name, p.name)
		}
	}
}

func TestLegacyBranchWhenModelUnset(t *testing.T) {
	t.Parallel()
	f := newTaskRepo(t)
	f.b.BranchModel = ""
	if got := f.deliver(t); got != "baton/maker/bat-7" {
		t.Fatal(got)
	}
}

func TestTaskBranchFastForwardsAfterUserMerge(t *testing.T) {
	t.Parallel()
	f := newTaskRepo(t)
	if got := f.deliver(t); got != "baton/bat-7" {
		t.Fatal(got)
	}
	f.git(t, f.repo, "merge", "--ff-only", "baton/bat-7")
	f.git(t, f.repo, "-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "--allow-empty", "-m", "user")
	tip := f.git(t, f.repo, "rev-parse", "HEAD")
	w, release := f.prepare(t)
	defer release()
	f.git(t, w.workDir, "merge-base", "--is-ancestor", tip, "HEAD")
	if w.branch != "baton/bat-7" || w.continued {
		t.Fatalf("branch=%q continued=%v", w.branch, w.continued)
	}
}

func TestTaskBranchDoesNotAdoptLegacyOrForeignBranch(t *testing.T) {
	t.Parallel()
	f := newTaskRepo(t)
	f.git(t, f.repo, "branch", "baton/bat-7")
	before := f.git(t, f.repo, "rev-parse", "baton/bat-7")
	w, release := f.prepare(t)
	defer release()
	if w.branch != "baton/bat-7-"+w.owner.fingerprint() || f.git(t, f.repo, "rev-parse", "baton/bat-7") != before {
		t.Fatal(w.branch)
	}
}

func TestTaskRunsOnSameIssueQueue(t *testing.T) {
	t.Parallel()
	f := newTaskRepo(t)
	w, release := f.prepare(t)
	defer release()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	blocked := make(chan struct{}, 1)
	done := make(chan error, 1)
	b := *f.b
	b.Run.ID = uuid.New()
	b.Run.TriggerKind = "peer_ask"
	b.Run.AgentID = uuid.New()

	go func() {
		work, unlock, err := prepareWorkspace(withDirectoryWait(ctx, b.Run.ID, func(wait bool, _ uuid.UUID) {
			if wait {
				blocked <- struct{}{}
			}
		}), f.cfg, &f.locks, &b)
		if err == nil {
			defer unlock()
			_, err = os.Stat(filepath.Join(work.Name(), "a.txt"))
		}
		done <- err
	}()
	select {
	case <-blocked:
	case err := <-done:
		t.Fatalf("did not wait: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	writeTestFile(t, filepath.Join(w.workDir, "a.txt"), "first")
	if _, err := w.finalize(ctx); err != nil {
		t.Fatal(err)
	}
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestTaskRunsOnDifferentIssuesDoNotQueue(t *testing.T) {
	t.Parallel()
	f := newTaskRepo(t)
	_, release := f.prepare(t)
	defer release()
	f.b.Run.IssueID = uuid.New()
	f.b.Issue.Identifier = "BAT-8"
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	f.b.Run.ID = uuid.New()
	w, unlock, err := prepareWorkspace(ctx, f.cfg, &f.locks, f.b)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if w.localWorktree.branch != "baton/bat-8" {
		t.Fatal(w.localWorktree.branch)
	}
}

func TestTaskLockReleasedWhenPreparationFails(t *testing.T) {
	t.Parallel()
	f := newTaskRepo(t)
	f.deliver(t)
	f.git(t, f.repo, "checkout", "baton/bat-7")
	f.b.Run.ID = uuid.New()
	if _, unlock, err := prepareWorkspace(t.Context(), f.cfg, &f.locks, f.b); err == nil {
		unlock()
		t.Fatal("expected preparation failure")
	}
	f.git(t, f.repo, "checkout", "main")
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	_, unlock, err := prepareWorkspace(ctx, f.cfg, &f.locks, f.b)
	if err != nil {
		t.Fatal(err)
	}
	unlock()
}

func TestParallelReviewRunIsReadOnly(t *testing.T) {
	t.Parallel()
	f := newTaskRepo(t)
	w, release := f.prepare(t)
	defer release()
	tip := f.git(t, f.repo, "rev-parse", w.branch)
	f.b.Run.TriggerKind = "squad_parallel"
	f.b.Run.ID = uuid.New()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	work, unlock, err := prepareWorkspace(ctx, f.cfg, &f.locks, f.b)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	r := work.localWorktree
	if _, err := localGit(f.cfg).Output(ctx, r.workDir, "symbolic-ref", "HEAD"); err == nil || f.git(t, r.workDir, "rev-parse", "HEAD") != tip {
		t.Fatal("expected detached snapshot at task tip")
	}
	writeTestFile(t, filepath.Join(r.workDir, "review"), "notes")
	out, err := r.finalize(ctx)
	if err != nil || out.Branch != w.branch || f.git(t, f.repo, "rev-parse", w.branch) != tip || f.git(t, f.repo, "show", out.LeftoverRef+":review") != "notes" {
		t.Fatalf("%+v %v", out, err)
	}
}

func TestParallelReviewRunWithoutTaskBranch(t *testing.T) {
	t.Parallel()
	f := newTaskRepo(t)
	f.b.Run.TriggerKind = "squad_parallel"
	w, release := f.prepare(t)
	writeTestFile(t, filepath.Join(w.workDir, "review"), "notes")
	out, err := w.finalize(t.Context())
	release()
	if err != nil || out.Branch != "" || out.LeftoverRef == "" {
		t.Fatalf("%+v %v", out, err)
	}
	f.b.Run.TriggerKind = ""
	f.b.Run.IssueID = uuid.New()
	f.b.Issue.Identifier = "BAT-8"
	_, release = f.prepare(t)
	defer release()
	if _, err := localGit(f.cfg).Output(t.Context(), f.repo, "rev-parse", "--verify", "refs/heads/baton/bat-7"); err == nil {
		t.Fatal("created task branch")
	}
	if got := f.git(t, f.repo, "show", out.LeftoverRef+":review"); got != "notes" {
		t.Fatal(got)
	}
}

func TestTaskBranchCheckedOutByUserFails(t *testing.T) {
	t.Parallel()
	f := newTaskRepo(t)
	holder, release := f.prepare(t)
	defer release()
	writeTestFile(t, filepath.Join(holder.workDir, "maker"), "first")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	waiting := make(chan struct{}, 1)
	done := make(chan error, 1)
	f.b.Run.ID = uuid.New()
	go func() {
		_, unlock, err := prepareWorkspace(withDirectoryWait(ctx, f.b.Run.ID, func(wait bool, _ uuid.UUID) {
			if wait {
				waiting <- struct{}{}
			}
		}), f.cfg, &f.locks, f.b)
		if unlock != nil {
			unlock()
		}
		done <- err
	}()
	select {
	case <-waiting:
	case err := <-done:
		t.Fatalf("did not queue: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := holder.finalize(ctx); err != nil {
		t.Fatal(err)
	}
	f.git(t, f.repo, "checkout", "baton/bat-7")
	before := f.git(t, f.repo, "rev-parse", "HEAD")
	release()
	err := <-done
	var pe *PreparationError
	if !errors.As(err, &pe) || pe.FailureKind != "worktree_branch_checked_out" || f.git(t, f.repo, "rev-parse", "HEAD") != before {
		t.Fatalf("%v", err)
	}
}

func TestTaskBranchHeldByPreservedRunWorktree(t *testing.T) {
	t.Parallel()
	f := newTaskRepo(t)
	w, release := f.prepare(t)
	writeTestFile(t, filepath.Join(w.workDir, "initial"), "maker")
	if _, err := w.finalize(t.Context()); err != nil {
		t.Fatal(err)
	}
	release()
	writeTestFile(t, filepath.Join(f.repo, "initial"), "user")
	old, release := f.prepare(t)
	out, err := old.finalize(t.Context())
	release()
	if err == nil || out.FailureCode != "worktree_unresolved_conflict" {
		t.Fatalf("%+v %v", out, err)
	}
	before := f.git(t, old.workDir, "ls-files", "-u")
	data, err := os.ReadFile(filepath.Join(old.workDir, "initial"))
	if err != nil {
		t.Fatal(err)
	}
	next, release := f.prepare(t)
	defer release()
	after, err := os.ReadFile(filepath.Join(old.workDir, "initial"))
	if err != nil || string(after) != string(data) || before != f.git(t, old.workDir, "ls-files", "-u") || next.branch != "baton/bat-7" {
		t.Fatal("preserved worktree changed or wrong branch")
	}
}

func TestSafePreparationFailureCodeAllowsBranchCheckedOut(t *testing.T) {
	t.Parallel()
	if got := safePreparationFailureCode("worktree_branch_checked_out"); got != "worktree_branch_checked_out" {
		t.Fatal(got)
	}
}
func (f *taskRepoFixture) selectIssue(issue protocol.RelatedIssue, r *protocol.TaskRelationships) {
	f.b.Run.IssueID = issue.ID
	f.b.Issue.ID = issue.ID
	f.b.Issue.Identifier = issue.Identifier
	f.b.TaskRelationships = r
}

func TestParentStartPreservesHistoryAndSkipsShip(t *testing.T) {
	t.Parallel()
	f := newTaskRepo(t)
	parent := protocol.RelatedIssue{ID: f.b.Issue.ID, Identifier: f.b.Issue.Identifier}
	parentBranch := f.deliver(t)
	writeTestFile(t, filepath.Join(f.repo, "draft"), "user draft")
	child := protocol.RelatedIssue{ID: uuid.New(), Identifier: "BAT-8"}
	f.selectIssue(child, &protocol.TaskRelationships{Parent: &parent})
	w, release := f.prepare(t)
	if got := f.git(t, w.workDir, "show", "HEAD:a.txt"); got != "maker" {
		t.Fatalf("lost parent file: %s", got)
	}
	f.git(t, w.workDir, "merge-base", "--is-ancestor", parentBranch, "HEAD")
	if _, err := os.Stat(filepath.Join(w.workDir, "draft")); !os.IsNotExist(err) {
		t.Fatalf("replayed local draft: %v", err)
	}
	writeTestFile(t, filepath.Join(w.workDir, "child"), "child")
	if _, err := w.finalize(t.Context()); err != nil {
		t.Fatal(err)
	}
	release()
	f.b.TaskRelationships.Parent = nil
	w, release = f.prepare(t)
	defer release()
	if !w.parentStarted {
		t.Fatal("lost parent origin on continuation")
	}
	if _, err := w.finalize(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.cfg.AllowFileGitURLs = true
	remote := filepath.Join(t.TempDir(), "remote.git")
	f.git(t, f.repo, "init", "--bare", remote)
	f.git(t, f.repo, "remote", "add", "origin", remote)
	f.git(t, f.repo, "push", "origin", "main")
	res := &f.b.Project.Resources[0]
	res.BaseBranch = "main"
	res.AutoPR = true
	result := runExecutionOutcome{BranchName: w.branch}
	result.Outcome = "completed"
	shipCompletedRun(t.Context(), &f.locks, &workspace{localWorktree: w, resource: res}, f.b, &result, ShipOptions{AllowFileGitURLs: true})
	if got := f.git(t, f.repo, "ls-remote", "origin", "refs/heads/"+w.branch); got != "" {
		t.Fatalf("child branch pushed: %s", got)
	}
	if data, err := os.ReadFile(filepath.Join(f.repo, "draft")); err != nil || string(data) != "user draft" {
		t.Fatalf("source draft %q, %v", data, err)
	}
}

func TestCleanTaskStartsAtExistingCommit(t *testing.T) {
	t.Parallel()
	f := newTaskRepo(t)
	start := f.git(t, f.repo, "rev-parse", "HEAD")
	w, release := f.prepare(t)
	defer release()
	if w.baseCommit != start || f.git(t, w.workDir, "rev-parse", "HEAD") != start {
		t.Fatalf("clean task created a baseline commit: %s, expected %s", w.baseCommit, start)
	}
}

func (w *localWorktreeSession) finalize(ctx context.Context) (localWorktreeOutcome, error) {
	out, err := w.finalizeGit(ctx)
	if err == nil && out.deliveredObject != "" {
		err = w.publishDelivery(ctx, out.deliveredObject, protocol.FinishRunResponse{RunID: uuid.New(), FinishedAt: time.Now()})
	}
	return out, err
}
