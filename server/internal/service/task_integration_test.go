package service_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"baton/server/internal/daemon"
	"baton/server/internal/service"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

// Exercise the boundary between an authenticated status change, the wakeup
// claim, and the local task lock still held by the child's finishing run.
func TestJoinedParentIntegratesFinishingChild(t *testing.T) {
	f := newMultiAgentSquadFixture(t)
	ctx := t.Context()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(base, "repo")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir, "-c", "core.hooksPath=/dev/null", "-c", "user.name=Test", "-c", "user.email=test@example.test"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s %v", args, out, err)
		}
		return strings.TrimSpace(string(out))
	}
	git(repo, "init", "-b", "main")
	git(repo, "commit", "--allow-empty", "-m", "initial")
	in := runtimeInput()
	in.ExpectedGeneration = new(f.runtime.Generation)
	in.Runtimes[0].Capabilities = protocol.RuntimeCapabilities{LocalWorktree: true}
	reg, err := f.runtimes.Register(ctx, f.ws, f.owner, in)
	if err != nil {
		t.Fatal(err)
	}
	f.runtime = reg.Runtimes[0]
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	project, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Integration")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := projects.AddResource(ctx, f.ws, project.ID, f.owner, service.AddProjectResourceInput{Kind: "local_directory", Ref: service.ResourceRefInput{MachineID: &in.MachineID, Path: &repo, Mode: new("worktree")}}); err != nil {
		t.Fatal(err)
	}
	leader := f.createBoundAgent(t, "Leader")
	worker := f.createBoundAgent(t, "Worker")
	parent, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Parent"), StatusKey: new("backlog"), ProjectID: new(pgconv.UUID(project.ID)), SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: leader.ID}})
	if err != nil {
		t.Fatal(err)
	}
	child, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Child"), StatusKey: new("todo"), ProjectID: new(pgconv.UUID(project.ID)), ParentID: new(pgconv.UUID(parent.ID)), SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: worker.ID}})
	if err != nil {
		t.Fatal(err)
	}
	b := f.claimByRunID(t, uuid.Nil)
	if b.TaskRelationships.Parent == nil || b.TaskRelationships.Parent.ID != parent.ID {
		t.Fatalf("eligible parent: %+v", b.TaskRelationships)
	}
	cfg := daemon.WorkspaceConfig{BrowseRoot: base, DataDir: filepath.Join(base, "data"), MachineID: in.MachineID}
	var locks daemon.DirLocks
	dir, release, err := daemon.PrepareWorkspace(ctx, cfg, &locks, b)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, err := f.runs.StartRun(ctx, f.ws, f.owner, b.Run.ID, protocol.StartRunRequest{RuntimeID: f.runtime.ID, Generation: f.runtime.Generation}); err != nil {
		t.Fatal(err)
	}
	principal, err := f.runs.AuthenticateRunToken(ctx, b.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Move(service.WithRunPrincipal(ctx, principal, b.RunToken), f.ws, child.Identifier, service.IssueMoveInput{StatusKey: "done"}); err != nil {
		t.Fatal(err)
	}
	wake := f.claimByRunID(t, uuid.Nil)
	if wake.Run.TriggerKind != "children_completed" || wake.Run.IssueID != parent.ID || len(wake.TaskRelationships.FinishedChildren) != 1 {
		t.Fatalf("wakeup: %+v, %+v", wake.Run, wake.TaskRelationships)
	}
	type prepared struct {
		dir     string
		release func()
		err     error
	}
	ready := make(chan prepared, 1)
	go func() { p, r, e := daemon.PrepareWorkspace(ctx, cfg, &locks, wake); ready <- prepared{p, r, e} }()
	select {
	case p := <-ready:
		t.Fatalf("parent started before upstream finish: %+v", p)
	case <-time.After(100 * time.Millisecond):
	}
	if err := os.WriteFile(filepath.Join(dir, "delivery"), []byte("final edit"), 0600); err != nil {
		t.Fatal(err)
	}
	git(dir, "add", "delivery")
	git(dir, "commit", "-m", "finish child")
	tip := git(dir, "rev-parse", "HEAD")
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, b.Run.ID, protocol.FinishRunRequest{Outcome: "completed", RuntimeID: f.runtime.ID, Generation: f.runtime.Generation}); err != nil {
		t.Fatal(err)
	}
	release()
	p := <-ready
	if p.err != nil {
		t.Fatal(p.err)
	}
	defer p.release()
	if git(p.dir, "rev-parse", "HEAD^2") != tip || git(p.dir, "show", "HEAD:delivery") != "final edit" {
		t.Fatal("parent missed the finishing commit")
	}
}
