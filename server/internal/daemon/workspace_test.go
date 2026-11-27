package daemon

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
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
	key, err := canonicalPath(dir)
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
	cfg := WorkspaceConfig{DataDir: t.TempDir(), BrowseRoot: dir, MachineID: "here"}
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
