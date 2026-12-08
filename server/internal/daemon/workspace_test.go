package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
		if _, err := workspaceGit(cfg).Output(t.Context(), "", append([]string{"-C", repo}, args...)...); err != nil {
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
	t.Parallel()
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
	t.Parallel()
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
		if _, err := workspaceGit(cfg).Output(t.Context(), "", append([]string{"-C", checkout}, args...)...); err != nil {
			t.Fatal(err)
		}
	}
	bundle := &protocol.RunExecutionBundle{
		Run:     protocol.RunDescriptor{ID: uuid.New(), IssueID: uuid.New()},
		Project: &protocol.ProjectSnapshot{ID: uuid.New()},
	}
	var locks DirLocks
	resource := protocol.ProjectResourceSnapshot{Path: checkout, Mode: "in_place"}
	_, release, err := prepareLocalWorkspace(t.Context(), cfg, &locks, resource, bundle)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	for _, mode := range []string{"in_place", "worktree"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
			defer cancel()
			_, unlock, err := prepareLocalWorkspace(ctx, cfg, &locks,
				protocol.ProjectResourceSnapshot{Path: alias, Mode: mode}, bundle)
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
		work, unlock, err := prepareLocalWorkspace(t.Context(), cfg, &locks, resource, bundle)
		if err != nil {
			t.Fatalf("prepare aliased checkout in %s mode after release: %v", mode, err)
		}
		if work.localWorktree != nil {
			work.localWorktree.discard(t.Context())
		}
		unlock()
	}
}

func TestGitValidationMatchesResourceAPI(t *testing.T) {
	t.Parallel()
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
		if _, err := workspaceGit(cfg).Output(t.Context(), "", append([]string{"-C", source}, args...)...); err != nil {
			t.Fatal(err)
		}
	}
	marker := filepath.Join(base, "hook-ran")
	hook := filepath.Join(source, ".git", "hooks", "post-checkout")
	writeTestFile(t, hook, "#!/bin/sh\nprintf '%s' \"${BATON_TOKEN-unset}\" > "+strconv.Quote(marker)+"\n")
	if err := os.Chmod(hook, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := workspaceGit(cfg).Output(t.Context(), "", "-C", source, "config", "core.hooksPath", filepath.Dir(hook)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BATON_TOKEN", testPAT)
	t.Setenv("PI_CODING_AGENT_DIR", "private-config")
	for _, item := range scrubGitEnv() {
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
	t.Parallel()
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
	t.Parallel()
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

func TestPrepareChatWorkspaceAndLockSerialization(t *testing.T) {
	t.Parallel()
	data, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	browse, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := WorkspaceConfig{DataDir: data, BrowseRoot: browse, MachineID: "here"}
	var locks DirLocks

	// Missing chat ID fails cleanly with PreparationError.
	badBundle := protocol.RunExecutionBundle{Run: protocol.RunDescriptor{Scope: "chat"}}
	var prepErr *PreparationError
	if _, _, err := PrepareWorkspace(t.Context(), cfg, &locks, &badBundle); !errors.As(err, &prepErr) || prepErr.FailureKind != "invalid_chat" {
		t.Fatalf("expected invalid_chat PreparationError, got %v", err)
	}

	chatA := uuid.New()
	chatB := uuid.New()
	bundleA := protocol.RunExecutionBundle{
		Run:  protocol.RunDescriptor{Scope: "chat", ChatID: &chatA},
		Chat: &protocol.ChatExecutionSnapshot{ID: chatA},
	}
	bundleB := protocol.RunExecutionBundle{
		Run:  protocol.RunDescriptor{Scope: "chat", ChatID: &chatB},
		Chat: &protocol.ChatExecutionSnapshot{ID: chatB},
	}

	dirA, releaseA, err := PrepareWorkspace(t.Context(), cfg, &locks, &bundleA)
	if err != nil {
		t.Fatal(err)
	}
	wantA := filepath.Join(data, "chats", chatA.String())
	if dirA != wantA {
		t.Fatalf("chat workspace = %q, want %q", dirA, wantA)
	}

	// Different chat ID runs concurrently without blocking.
	dirB, releaseB, err := PrepareWorkspace(t.Context(), cfg, &locks, &bundleB)
	if err != nil || dirB != filepath.Join(data, "chats", chatB.String()) {
		t.Fatalf("second chat workspace = %q, %v", dirB, err)
	}
	releaseB()

	// Same chat ID blocks on DirLocks until releaseA() is called.
	waitCtx, cancelWait := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancelWait()
	if _, _, err := PrepareWorkspace(waitCtx, cfg, &locks, &bundleA); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("same chat ID bypassed DirLocks: %v", err)
	}

	// Local directory resource cannot point inside <DataDir>/chats.
	cfgSameRoot := WorkspaceConfig{DataDir: data, BrowseRoot: data, MachineID: "here"}
	escapeBundle := protocol.RunExecutionBundle{
		Run: protocol.RunDescriptor{Scope: "issue", IssueID: uuid.New()},
		Project: &protocol.ProjectSnapshot{Resources: []protocol.ProjectResourceSnapshot{
			{Kind: "local_directory", MachineID: "here", Path: dirA},
		}},
	}
	if _, _, err := PrepareWorkspace(t.Context(), cfgSameRoot, &locks, &escapeBundle); !errors.As(err, &prepErr) || prepErr.FailureKind != "invalid_path" {
		t.Fatalf("allowed local directory inside managed chats dir: %v", err)
	}

	releaseA()
	dirA2, releaseA2, err := PrepareWorkspace(t.Context(), cfg, &locks, &bundleA)
	if err != nil || dirA2 != wantA {
		t.Fatalf("re-acquire chat workspace after release: %q, %v", dirA2, err)
	}
	releaseA2()
}

func TestPrepareChatWorkspaceRejectsSymlinksAndSwaps(t *testing.T) {
	t.Parallel()
	data, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	outside, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := WorkspaceConfig{DataDir: data, BrowseRoot: data, MachineID: "here"}
	var locks DirLocks
	var prepErr *PreparationError

	// Symlinked <DataDir>/chats root must be rejected.
	if err := os.Symlink(outside, filepath.Join(data, "chats")); err != nil {
		t.Fatal(err)
	}
	chatA := uuid.New()
	bundleA := protocol.RunExecutionBundle{
		Run:  protocol.RunDescriptor{Scope: "chat", ChatID: &chatA},
		Chat: &protocol.ChatExecutionSnapshot{ID: chatA},
	}
	if _, _, err := PrepareWorkspace(t.Context(), cfg, &locks, &bundleA); !errors.As(err, &prepErr) || prepErr.FailureKind != "invalid_path" {
		t.Fatalf("expected invalid_path for symlinked chats root, got %v", err)
	}
	if err := os.Remove(filepath.Join(data, "chats")); err != nil {
		t.Fatal(err)
	}

	// Prepare real chatB, then point chatA symlink at chatB: chatA must be rejected
	// and must not collide with or touch chatB's lock or mtime.
	chatB := uuid.New()
	bundleB := protocol.RunExecutionBundle{
		Run:  protocol.RunDescriptor{Scope: "chat", ChatID: &chatB},
		Chat: &protocol.ChatExecutionSnapshot{ID: chatB},
	}
	dirB, releaseB, err := PrepareWorkspace(t.Context(), cfg, &locks, &bundleB)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseB()

	oldTime := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(dirB, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dirB, filepath.Join(data, "chats", chatA.String())); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if _, _, err := PrepareWorkspace(ctx, cfg, &locks, &bundleA); !errors.As(err, &prepErr) || prepErr.FailureKind != "invalid_path" {
		t.Fatalf("expected invalid_path for symlinked chat dir, got %v", err)
	}
	infoB, err := os.Stat(dirB)
	if err != nil || !infoB.ModTime().Equal(oldTime) {
		t.Fatalf("symlinked chatA modified chatB mtime: %v %v", infoB.ModTime(), err)
	}
	if err := os.Remove(filepath.Join(data, "chats", chatA.String())); err != nil {
		t.Fatal(err)
	}

	// Prepare real chatA, then swap chatA with a symlink to outside: verify() must reject it.
	workA, releaseA, err := prepareWorkspace(t.Context(), cfg, &locks, &bundleA)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseA()
	if err := workA.verify(); err != nil {
		t.Fatalf("verify on untouched chat workspace failed: %v", err)
	}
	chatAPath := filepath.Join(data, "chats", chatA.String())
	if err := os.Rename(chatAPath, chatAPath+"-moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, chatAPath); err != nil {
		t.Fatal(err)
	}
	if err := workA.verify(); !errors.As(err, &prepErr) || prepErr.FailureKind != "invalid_path" {
		t.Fatalf("verify accepted swapped chat workspace: %v", err)
	}
}

func TestSweepStaleChatWorkdirs(t *testing.T) {
	t.Parallel()
	data := t.TempDir()
	chatsDir := filepath.Join(data, "chats")
	if err := os.MkdirAll(chatsDir, 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)

	staleDir := filepath.Join(chatsDir, uuid.NewString())
	freshDir := filepath.Join(chatsDir, uuid.NewString())
	nonUUIDDir := filepath.Join(chatsDir, "not-a-uuid-dir")
	upperUUIDDir := filepath.Join(chatsDir, strings.ToUpper(uuid.NewString()))
	outsideDir := filepath.Join(t.TempDir(), "outside-target")
	for _, d := range []string{staleDir, freshDir, nonUUIDDir, upperUUIDDir, outsideDir} {
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, filepath.Join(d, "note.txt"), "data")
	}
	// Regular file with a canonical UUID name must also be preserved.
	uuidFile := filepath.Join(chatsDir, uuid.NewString())
	writeTestFile(t, uuidFile, "keep-file")

	// Symlinks inside chats (both non-UUID and canonical-UUID named) pointing outside
	// must NEVER be followed or remove outsideDir.
	symlinkEntry := filepath.Join(chatsDir, "escape-link")
	if err := os.Symlink(outsideDir, symlinkEntry); err != nil {
		t.Fatal(err)
	}
	uuidSymlinkEntry := filepath.Join(chatsDir, uuid.NewString())
	if err := os.Symlink(outsideDir, uuidSymlinkEntry); err != nil {
		t.Fatal(err)
	}

	oldTime := now.Add(-8 * 24 * time.Hour)
	recentTime := now.Add(-6 * 24 * time.Hour)
	for _, p := range []string{staleDir, nonUUIDDir, upperUUIDDir, uuidFile, outsideDir} {
		if err := os.Chtimes(p, oldTime, oldTime); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(freshDir, recentTime, recentTime); err != nil {
		t.Fatal(err)
	}

	sweepStaleChatWorkdirs(data, now)

	if _, err := os.Stat(staleDir); !os.IsNotExist(err) {
		t.Fatalf("stale chat workdir was not removed: %v", err)
	}
	if _, err := os.Stat(freshDir); err != nil {
		t.Fatalf("fresh chat workdir was erroneously removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(nonUUIDDir, "note.txt")); err != nil {
		t.Fatalf("non-UUID dir was erroneously removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(upperUUIDDir, "note.txt")); err != nil {
		t.Fatalf("non-canonical uppercase UUID dir was erroneously removed: %v", err)
	}
	if _, err := os.Stat(uuidFile); err != nil {
		t.Fatalf("regular file with UUID name was erroneously removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outsideDir, "note.txt")); err != nil {
		t.Fatalf("sweep escaped outside chats dir: %v", err)
	}

	// If <DataDir>/chats itself is a symlink to another dir, sweep must do nothing.
	symData := t.TempDir()
	if err := os.Symlink(outsideDir, filepath.Join(symData, "chats")); err != nil {
		t.Fatal(err)
	}
	sweepStaleChatWorkdirs(symData, now)
	if _, err := os.Stat(filepath.Join(outsideDir, "note.txt")); err != nil {
		t.Fatalf("sweep followed symlinked chats root: %v", err)
	}

	// Parent containment across directory replacement:
	// Pin <DataDir>/chats, then swap the path to a symlink pointing at an external dir
	// containing a stale canonical UUID dir. Sweeping the pinned handle must delete only
	// from the original pinned directory and never touch the replacement target.
	swapData := t.TempDir()
	origChats := filepath.Join(swapData, "chats")
	origStaleID := uuid.NewString()
	origStale := filepath.Join(origChats, origStaleID)
	if err := os.MkdirAll(origStale, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(origStale, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	extChats := filepath.Join(t.TempDir(), "external-chats")
	extStale := filepath.Join(extChats, origStaleID)
	if err := os.MkdirAll(extStale, 0700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(extStale, "precious.txt"), "do-not-delete")
	if err := os.Chtimes(extStale, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	dataRoot, err := os.OpenRoot(swapData)
	if err != nil {
		t.Fatal(err)
	}
	defer dataRoot.Close()
	pinnedChats, err := openDirectoryTree(dataRoot, "chats")
	if err != nil {
		t.Fatal(err)
	}
	defer pinnedChats.Close()

	movedChats := filepath.Join(swapData, "chats-moved")
	if err := os.Rename(origChats, movedChats); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(extChats, origChats); err != nil {
		t.Fatal(err)
	}

	sweepChatsRoot(pinnedChats, now)

	if _, err := os.Stat(filepath.Join(movedChats, origStaleID)); !os.IsNotExist(err) {
		t.Fatalf("pinned sweep did not remove stale dir from original pinned directory: %v", err)
	}
	if _, err := os.Stat(filepath.Join(extStale, "precious.txt")); err != nil {
		t.Fatalf("pinned sweep followed replaced parent symlink and deleted outside data: %v", err)
	}
}

func TestPrivateRepositoryCloneAndFetch(t *testing.T) { privateRepository(t, false) }

func TestPrivateLFSCheckout(t *testing.T) {
	if _, err := exec.LookPath("git-lfs"); err != nil {
		t.Skip("git-lfs required for real smudge filter")
	}
	privateRepository(t, true)
}

func privateRepository(t *testing.T, lfs bool) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	const object = "materialized fixture\n"
	oid := fmt.Sprintf("%x", sha256.Sum256([]byte(object)))
	cfg := WorkspaceConfig{DataDir: t.TempDir(), AllowFileGitURLs: true}
	root := t.TempDir()
	repo := filepath.Join(root, "team", "repo.git")
	if err := os.MkdirAll(repo, 0700); err != nil {
		t.Fatal(err)
	}
	git := workspaceGit(cfg)
	run := func(args ...string) {
		_, err := git.Output(t.Context(), repo, args...)
		if err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-b", "main")
	run("-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "--allow-empty", "-m", "first")
	if lfs {
		writeTestFile(t, filepath.Join(repo, ".gitattributes"), "payload filter=lfs diff=lfs merge=lfs -text\n")
		writeTestFile(t, filepath.Join(repo, "payload"), fmt.Sprintf("version https://git-lfs.github.com/spec/v1\noid sha256:%s\nsize %d\n", oid, len(object)))
		run("add", ".gitattributes", "payload")
		run("-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "-m", "LFS pointer")
	}
	bare := t.TempDir()
	if _, err := git.Output(t.Context(), "", "clone", "--bare", repo, filepath.Join(bare, "team", "repo.git")); err != nil {
		t.Fatal(err)
	}
	if _, err := git.Output(t.Context(), filepath.Join(bare, "team", "repo.git"), "update-server-info"); err != nil {
		t.Fatal(err)
	}
	const token = "fixture-agent-token"
	files := http.FileServer(http.Dir(bare))
	host := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != "x-access-token" || (p != token && p != "machine-fixture") {
			w.Header().Set("WWW-Authenticate", `Basic realm="repo"`)
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		if lfs && r.URL.Path == "/team/repo.git/info/lfs/objects/batch" {
			w.Header().Set("Content-Type", "application/vnd.git-lfs+json")
			fmt.Fprintf(w, `{"transfer":"basic","objects":[{"oid":%q,"size":%d,"actions":{"download":{"href":%q}}}]}`, oid, len(object), "https://"+r.Host+"/team/repo.git/info/lfs/object")
			return
		}
		if lfs && r.URL.Path == "/team/repo.git/info/lfs/object" {
			fmt.Fprint(w, object)
			return
		}
		files.ServeHTTP(w, r)
	}))
	defer host.Close()
	// Do not invoke a real host credential helper in the unauthenticated case.
	if err := os.WriteFile(filepath.Join(os.Getenv("HOME"), ".gitconfig"), []byte("[credential]\nhelper =\n"), 0600); err != nil {
		t.Fatal(err)
	}
	certFile := filepath.Join(os.Getenv("HOME"), "fixture-ca.pem")
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: host.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := git.Output(t.Context(), "", "config", "--global", "http.sslCAInfo", certFile); err != nil {
		t.Fatal(err)
	}
	if lfs {
		if _, err := git.Output(t.Context(), repo, "lfs", "install", "--skip-repo", "--force"); err != nil {
			t.Fatal(err)
		}
	}
	for _, key := range []string{"GITHUB_TOKEN", "GH_TOKEN", "GITLAB_TOKEN", "GITLAB_API_URL"} {
		t.Setenv(key, "")
	}
	remote := host.URL + "/team/repo.git"
	bundle := protocol.RunExecutionBundle{Project: &protocol.ProjectSnapshot{ID: uuid.New(), Resources: []protocol.ProjectResourceSnapshot{{Kind: "repository", URL: remote}}}}
	bundle.Agent.EnvVars = map[string]string{"GITHUB_API_URL": host.URL}
	var locks DirLocks
	bundle.Run.IssueID = uuid.New()
	_, _, err := PrepareWorkspace(t.Context(), cfg, &locks, &bundle)
	var failure *PreparationError
	if !errors.As(err, &failure) || failure.FailureKind != "repository_auth_required" {
		t.Errorf("missing credential guidance: %v", err)
	}
	bundle.Agent.EnvVars["GH_TOKEN"] = token
	for pass := 0; pass < 3; pass++ {
		if pass == 2 {
			delete(bundle.Agent.EnvVars, "GH_TOKEN")
			// The machine helper supplies a different credential from the agent.
			helper := filepath.Join(os.Getenv("HOME"), "credential-fixture")
			if err := os.WriteFile(helper, []byte("#!/bin/sh\n[ \"$1\" = get ] && printf 'username=x-access-token\npassword=%s\n' machine-fixture\n"), 0700); err != nil {
				t.Fatal(err)
			}
			if _, err := git.Output(t.Context(), "", "config", "--global", "--add", "credential.helper", helper); err != nil {
				t.Fatal(err)
			}
		}
		bundle.Run.IssueID = uuid.New()
		path, release, err := PrepareWorkspace(t.Context(), cfg, &locks, &bundle)
		if err != nil {
			t.Fatal(err)
		}
		if lfs {
			got, err := os.ReadFile(filepath.Join(path, "payload"))
			if err != nil || string(got) != object {
				release()
				t.Fatalf("LFS payload=%q, err=%v", got, err)
			}
		}
		release()
		config, err := git.Output(t.Context(), path, "config", "--local", "--list")
		if err != nil || strings.Contains(config, token) || strings.Contains(config, base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token))) || !strings.Contains(config, "remote.origin.url="+remote) {
			t.Fatal("unexpected persisted repository configuration", err)
		}
	}
	if lfs {
		var contacted atomic.Bool
		foreign := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			contacted.Store(true)
			if r.Header.Get("Authorization") != "" {
				t.Error("foreign LFS endpoint received repository authentication")
			}
			http.Error(w, "LFS access denied", http.StatusForbidden)
		}))
		defer foreign.Close()
		// Remove the machine fixture so only the agent's repository credential is in scope.
		if _, err := git.Output(t.Context(), "", "config", "--global", "--unset-all", "credential.helper"); err != nil {
			t.Fatal(err)
		}
		if _, err := git.Output(t.Context(), "", "config", "--global", "credential.helper", ""); err != nil {
			t.Fatal(err)
		}
		if _, err := git.Output(t.Context(), "", "config", "--global", "lfs.url", foreign.URL+"/lfs"); err != nil {
			t.Fatal(err)
		}
		cfg.DataDir = t.TempDir()
		bundle.Run.IssueID = uuid.New()
		bundle.Agent.EnvVars["GH_TOKEN"] = token
		_, release, err := PrepareWorkspace(t.Context(), cfg, &locks, &bundle)
		if release != nil {
			release()
		}
		if !contacted.Load() || err == nil || !strings.Contains(err.Error(), "LFS checkout failed") {
			t.Fatalf("expected LFS guidance, got %v", err)
		}
	}

}

func TestAuthenticatedGitRequiresFinalURL(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	host := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/final/") {
			t.Error("Git followed a repository redirect")
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, "/final/repo.git/info/refs", http.StatusMovedPermanently)
	}))
	defer host.Close()
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: host.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	runner := gitRunner{}
	if _, err := runner.Output(t.Context(), "", "config", "--global", "http.sslCAInfo", ca); err != nil {
		t.Fatal(err)
	}
	url := host.URL + "/repo.git"
	if _, err := runner.withRemoteAuth(url, remoteRepoInfo{Token: "fixture"}).Output(t.Context(), "", "ls-remote", url); err == nil || !strings.Contains(err.Error(), "final HTTPS repository URL") {
		t.Fatalf("redirect diagnostic: %v", err)
	}
}
