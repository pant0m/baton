package daemon

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

func TestDaemonLockAndIdentity(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "daemon")
	lock, err := lockDaemon(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if duplicate, err := lockDaemon(dir); err == nil {
		duplicate.Close()
		t.Fatal("second daemon acquired the lock")
	}
	id, err := loadIdentity(dir)
	if err != nil || len(id.DaemonSecret) != 64 {
		t.Fatalf("load identity: %v", err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := lockDaemon(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	saved, err := loadIdentity(dir)
	if err != nil || saved != id {
		t.Fatalf("identity was not reused: %v", err)
	}
	for _, name := range []string{"daemon.lock", "identity.json"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("%s is not private: %v", name, err)
		}
	}
}

func TestDirLocksCanonicalFIFOAndCancellation(t *testing.T) {
	dir := t.TempDir()
	alias := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
	var locks DirLocks
	release, err := locks.Acquire(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	key, err := directoryKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	wait := func(count int) {
		t.Helper()
		until := time.Now().Add(time.Second)
		for time.Now().Before(until) {
			locks.mu.Lock()
			queue := locks.queues[key]
			ready := queue != nil && queue.Len() == count
			locks.mu.Unlock()
			if ready {
				return
			}
			runtime.Gosched()
		}
		t.Fatalf("did not observe %d queued acquisitions", count)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cancelled := make(chan error, 1)
	go func() {
		release, err := locks.Acquire(ctx, alias)
		if release != nil {
			release()
		}
		cancelled <- err
	}()
	wait(2)
	first := make(chan func(), 1)
	second := make(chan func(), 1)
	for i, result := range []chan func(){first, second} {
		go func() {
			done, _ := locks.Acquire(t.Context(), alias)
			result <- done
		}()
		wait(i + 3)
	}
	cancel()
	select {
	case err := <-cancelled:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("lock waiter did not cancel")
	}
	release()
	select {
	case done := <-first:
		done()
	case <-second:
		t.Fatal("lock queue was not FIFO")
	case <-time.After(time.Second):
		t.Fatal("lock waiter did not wake")
	}
	select {
	case done := <-second:
		done()
	case <-time.After(time.Second):
		t.Fatal("second waiter did not wake")
	}
	if len(locks.queues) != 0 {
		t.Fatal("idle lock retained")
	}
}

func TestPrepareWorkspace(t *testing.T) {
	var locks DirLocks
	dir, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := WorkspaceConfig{DataDir: data, BrowseRoot: dir, MachineID: "here"}
	bundle := protocol.RunExecutionBundle{Run: protocol.RunDescriptor{IssueID: uuid.New()}}
	path, release, err := PrepareWorkspace(t.Context(), cfg, &locks, &bundle)
	if err != nil || path != filepath.Join(cfg.DataDir, "scratch", bundle.Run.IssueID.String()) {
		t.Fatalf("scratch: %s %v", path, err)
	}
	release()
	local := protocol.ProjectResourceSnapshot{Kind: "local_directory", Path: dir, MachineID: "there"}
	bundle.Project = &protocol.ProjectSnapshot{Resources: []protocol.ProjectResourceSnapshot{local}}
	_, _, err = PrepareWorkspace(t.Context(), cfg, &locks, &bundle)
	var failure *PreparationError
	if !errors.As(err, &failure) || failure.FailureKind != "machine_mismatch" {
		t.Fatalf("machine mismatch: %v", err)
	}
	resource := &bundle.Project.Resources[0]
	resource.MachineID = cfg.MachineID
	resource.Path = filepath.Join(dir, "escape")
	if err := os.Symlink(t.TempDir(), resource.Path); err != nil {
		t.Fatal(err)
	}
	if _, _, err := PrepareWorkspace(t.Context(), cfg, &locks, &bundle); !errors.As(err, &failure) || failure.FailureKind != "invalid_path" {
		t.Fatalf("workspace escaped browse root: %v", err)
	}
	resource.Path = dir
	bundle.Project.Resources = append([]protocol.ProjectResourceSnapshot{local}, bundle.Project.Resources...)
	path, release, err = PrepareWorkspace(t.Context(), cfg, &locks, &bundle)
	if err != nil || path != dir {
		t.Fatalf("local directory: %s %v", path, err)
	}
	release()
}

func TestRepositoryWorkspaceReusesDirtyWorktree(t *testing.T) {
	repo, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := WorkspaceConfig{DataDir: data, AllowFileGitURLs: true}
	for _, args := range [][]string{{"init", "-b", "main"}, {"-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "--allow-empty", "-m", "first"}} {
		if _, err := git(t.Context(), cfg, append([]string{"-C", repo}, args...)...); err != nil {
			t.Fatal(err)
		}
	}
	repoURL := (&url.URL{Scheme: "file", Path: repo}).String()
	bundle := protocol.RunExecutionBundle{
		Run: protocol.RunDescriptor{IssueID: uuid.New()},
		Project: &protocol.ProjectSnapshot{ID: uuid.New(), Resources: []protocol.ProjectResourceSnapshot{
			{Kind: "repository", Position: 2, URL: "ext::blocked"},
			{Kind: "repository", Position: 1, URL: repoURL, GitRef: "main"},
		}},
	}
	var locks DirLocks
	dir, done, err := PrepareWorkspace(t.Context(), cfg, &locks, &bundle)
	if err != nil {
		t.Fatal(err)
	}
	dirty := filepath.Join(dir, "unsaved")
	if err := os.WriteFile(dirty, []byte("working"), 0600); err != nil {
		t.Fatal(err)
	}
	done()
	got, done, err := PrepareWorkspace(t.Context(), cfg, &locks, &bundle)
	if err != nil || got != dir {
		t.Fatalf("reuse: %s %v", got, err)
	}
	done()
	if contents, err := os.ReadFile(dirty); err != nil || string(contents) != "working" {
		t.Fatalf("dirty work was lost: %q %v", contents, err)
	}
	bundle.Project.Resources[1].GitRef = "different-ref"
	var failure *PreparationError
	if _, _, err := PrepareWorkspace(t.Context(), cfg, &locks, &bundle); !errors.As(err, &failure) ||
		failure.FailureKind != "incompatible_worktree" {
		t.Fatalf("accepted a worktree for a different ref: %v", err)
	}
	bundle.Project.Resources[1].GitRef = "main"
	bundle.Run.IssueID = uuid.New()
	if _, done, err := PrepareWorkspace(t.Context(), cfg, &locks, &bundle); err != nil {
		t.Fatal(err)
	} else {
		done()
	}
	for _, invalid := range []string{repoURL, "-flag", "ext::command", "https://host/with space", "ssh://-option/path"} {
		if validGitURL(invalid, false) {
			t.Errorf("accepted invalid URL %q", invalid)
		}
	}
	for _, invalid := range strings.Fields("-main main..next main^ main:main main? refs/* refs/[x]") {
		if validGitRef(invalid) {
			t.Errorf("accepted invalid ref %q", invalid)
		}
	}
}

func TestLocalWorkspaceRejectsSwapWhileWaiting(t *testing.T) {
	browse, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(browse, "checkout")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	var locks DirLocks
	cfg := WorkspaceConfig{BrowseRoot: browse, MachineID: "here"}
	bundle := protocol.RunExecutionBundle{Project: &protocol.ProjectSnapshot{Resources: []protocol.ProjectResourceSnapshot{
		{Kind: "local_directory", MachineID: "here", Path: target},
	}}}
	_, release, err := PrepareWorkspace(t.Context(), cfg, &locks, &bundle)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	key, err := directoryKey(target)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, release, err := PrepareWorkspace(t.Context(), cfg, &locks, &bundle)
		if release != nil {
			release()
		}
		done <- err
	}()
	for deadline := time.Now().Add(time.Second); ; runtime.Gosched() {
		locks.mu.Lock()
		queue := locks.queues[key]
		waiting := queue != nil && queue.Len() == 2
		locks.mu.Unlock()
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("run did not wait on the directory lock")
		}
	}
	if err := os.Rename(target, target+"-moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), target); err != nil {
		t.Fatal(err)
	}
	release()
	var failure *PreparationError
	if err := receive(t, done); !errors.As(err, &failure) || failure.FailureKind != "invalid_path" {
		t.Fatalf("workspace accepted the swapped path: %v", err)
	}
}

func TestLocalWorkspacesSerializeCaseAliases(t *testing.T) {
	browse, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	checkout, alias := filepath.Join(browse, "Checkout"), filepath.Join(browse, "checkout")
	if err := os.Mkdir(checkout, 0700); err != nil {
		t.Fatal(err)
	}
	original, err := os.Stat(checkout)
	if err != nil {
		t.Fatal(err)
	}
	aliased, err := os.Stat(alias)
	if os.IsNotExist(err) {
		t.Skip("case-sensitive filesystem")
	}
	if err != nil || !os.SameFile(original, aliased) {
		t.Fatalf("expected case aliases for the same checkout: %v", err)
	}

	cfg := WorkspaceConfig{DataDir: filepath.Join(browse, "data"), BrowseRoot: browse, MachineID: "here"}
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "--allow-empty", "-m", "first"},
	} {
		if _, err := git(t.Context(), cfg, append([]string{"-C", checkout}, args...)...); err != nil {
			t.Fatal(err)
		}
	}
	destination := filepath.Join(cfg.DataDir, "worktrees", "test")
	var locks DirLocks
	resource := protocol.ProjectResourceSnapshot{Path: checkout, Mode: "in_place"}
	_, release, err := prepareLocalWorkspace(t.Context(), cfg, &locks, resource, destination)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	for _, mode := range []string{"in_place", "worktree"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
			defer cancel()
			_, unlock, err := prepareLocalWorkspace(ctx, cfg, &locks,
				protocol.ProjectResourceSnapshot{Path: alias, Mode: mode}, destination)
			if unlock != nil {
				unlock()
			}
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("aliased checkout bypassed the held lock: %v", err)
			}
		})
	}
	release()
	for _, mode := range []string{"in_place", "worktree"} {
		resource.Path, resource.Mode = alias, mode
		_, unlock, err := prepareLocalWorkspace(t.Context(), cfg, &locks, resource, destination)
		if err != nil {
			t.Fatalf("prepare aliased checkout in %s mode after release: %v", mode, err)
		}
		unlock()
	}
}

func TestGitValidationMatchesResourceAPI(t *testing.T) {
	for _, raw := range []string{"alice@example.test:team/repo.git", "ssh://alice@[::1]:22/team/repo.git", "https://example.test"} {
		if !validGitURL(raw, false) {
			t.Errorf("rejected %q", raw)
		}
	}
	for _, raw := range []string{"https://alice@example.test/repo", "https://example.test/repo?foo=bar", "ssh://alice@example.test/-option", "alice@example.test:../repo", "ssh://host:65536/repo"} {
		if validGitURL(raw, false) {
			t.Errorf("accepted %q", raw)
		}
	}
	for _, ref := range []string{"", "HEAD", "refs/heads/topic", "foo/part.lock/branch"} {
		if !validGitRef(ref) {
			t.Errorf("rejected ref %q", ref)
		}
	}
	for _, ref := range []string{"refs//main", "main/", "main.lock", ".hidden", "refs/.hidden", "refs/ends./main", strings.Repeat("a", 201)} {
		if validGitRef(ref) {
			t.Errorf("accepted ref %q", ref)
		}
	}
}

func TestGitWorktreeDisablesHooksAndScrubsCredentials(t *testing.T) {
	base, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(base, "source")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	cfg := WorkspaceConfig{DataDir: filepath.Join(base, "data"), BrowseRoot: base, MachineID: "here"}
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "--allow-empty", "-m", "first"},
	} {
		if _, err := git(t.Context(), cfg, append([]string{"-C", source}, args...)...); err != nil {
			t.Fatal(err)
		}
	}
	marker := filepath.Join(base, "hook-ran")
	hook := filepath.Join(source, ".git", "hooks", "post-checkout")
	writeTestFile(t, hook, "#!/bin/sh\nprintf '%s' \"${BATON_TOKEN-unset}\" > "+strconv.Quote(marker)+"\n")
	if err := os.Chmod(hook, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := git(t.Context(), cfg, "-C", source, "config", "core.hooksPath", filepath.Dir(hook)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BATON_TOKEN", testPAT)
	t.Setenv("PI_CODING_AGENT_DIR", "private-config")
	for _, item := range gitEnv() {
		if strings.HasPrefix(item, "BATON_") || strings.HasPrefix(item, "PI_") {
			t.Fatalf("Git inherited protected environment variable %s", strings.SplitN(item, "=", 2)[0])
		}
	}
	bundle := protocol.RunExecutionBundle{
		Run: protocol.RunDescriptor{IssueID: uuid.New()},
		Project: &protocol.ProjectSnapshot{ID: uuid.New(), Resources: []protocol.ProjectResourceSnapshot{
			{Kind: "local_directory", MachineID: cfg.MachineID, Mode: "worktree", Path: source},
		}},
	}
	var locks DirLocks
	_, release, err := PrepareWorkspace(t.Context(), cfg, &locks, &bundle)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("daemon allowed the post-checkout hook to run: %v", err)
	}
}

func TestCrossReferencedWorktreesRejectBeforeLocking(t *testing.T) {
	base, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := WorkspaceConfig{DataDir: filepath.Join(base, "data"), BrowseRoot: base, MachineID: "here"}
	project, issueA, issueB := uuid.New(), uuid.New(), uuid.New()
	a := filepath.Join(cfg.DataDir, "worktrees", project.String(), issueA.String())
	b := filepath.Join(cfg.DataDir, "worktrees", project.String(), issueB.String())
	for _, dir := range []string{a, b} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	var locks DirLocks
	release, err := locks.AcquireMany(t.Context(), b, a, b)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	results := make(chan error, 2)
	start := make(chan struct{})
	for issue, source := range map[uuid.UUID]string{issueA: b, issueB: a} {
		go func() {
			<-start
			bundle := protocol.RunExecutionBundle{
				Run: protocol.RunDescriptor{IssueID: issue},
				Project: &protocol.ProjectSnapshot{ID: project, Resources: []protocol.ProjectResourceSnapshot{
					{Kind: "local_directory", MachineID: cfg.MachineID, Mode: "worktree", Path: source},
				}},
			}
			_, release, err := PrepareWorkspace(ctx, cfg, &locks, &bundle)
			if release != nil {
				release()
			}
			results <- err
		}()
	}
	close(start)
	for range 2 {
		var failure *PreparationError
		if err := receive(t, results); !errors.As(err, &failure) || failure.FailureKind != "invalid_path" {
			t.Fatalf("managed worktree was not rejected before locking: %v", err)
		}
	}
}

func TestAcquireManyCancelsAndReleasesEarlierKeys(t *testing.T) {
	base, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a, b := filepath.Join(base, "a"), filepath.Join(base, "b")
	var locks DirLocks
	release, err := locks.Acquire(t.Context(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		unlock, err := locks.AcquireMany(ctx, b, a, a)
		if unlock != nil {
			unlock()
		}
		result <- err
	}()
	for deadline := time.Now().Add(time.Second); ; runtime.Gosched() {
		locks.mu.Lock()
		waiting := locks.queues[a] != nil && locks.queues[b].Len() == 2
		locks.mu.Unlock()
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("did not acquire the first key before waiting for the second")
		}
	}
	cancel()
	if err := receive(t, result); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation while waiting, got %v", err)
	}
	locks.mu.Lock()
	defer locks.mu.Unlock()
	if locks.queues[a] != nil {
		t.Fatal("cancellation leaked the first lock")
	}
}
