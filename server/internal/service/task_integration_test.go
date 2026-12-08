package service_test

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"baton/server/internal/daemon"
	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

// Exercise the boundary between an authenticated status change, the wakeup
// claim, and the local task lock still held by the child's finishing run.
func TestJoinedParentIntegratesFinishingChild(t *testing.T) {
	t.Parallel()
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
	followup, err := f.q.EnqueueRun(ctx, db.EnqueueRunParams{WorkspaceID: f.ws, IssueID: pgconv.UUID(child.ID), AgentID: worker.ID, RuntimeID: pgconv.UUID(f.runtime.ID), TriggerKind: "mention", TriggerContext: []byte("{}"), TriggeredByType: "agent", TriggeredByID: leader.ID, Attempt: 1, CreatedAt: statusClock(), RunMode: "rpc"})
	if err != nil {
		t.Fatal(err)
	}
	if early, err := f.runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: f.runtime.ID, Generation: f.runtime.Generation}); early != nil || err != nil {
		t.Fatalf("joined parent claimed while child still running: %v %v", early != nil, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "delivery"), []byte("final edit"), 0600); err != nil {
		t.Fatal(err)
	}
	git(dir, "add", "delivery")
	git(dir, "commit", "-m", "finish child")
	tip := git(dir, "rev-parse", "HEAD")
	childBranch := git(dir, "rev-parse", "--abbrev-ref", "HEAD")
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, b.Run.ID, protocol.FinishRunRequest{Outcome: "completed", RuntimeID: f.runtime.ID, Generation: f.runtime.Generation, BranchName: childBranch}); err != nil {
		t.Fatal(err)
	}
	release()
	f.claimByRunID(t, followup.ID)
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, followup.ID, protocol.FinishRunRequest{Outcome: "completed", RuntimeID: f.runtime.ID, Generation: f.runtime.Generation, BranchName: childBranch}); err != nil {
		t.Fatal(err)
	}
	wake := f.claimByRunID(t, uuid.Nil)
	if wake.Run.TriggerKind != "children_completed" || wake.Run.IssueID != parent.ID || len(wake.TaskRelationships.FinishedChildren) != 1 {
		t.Fatalf("wakeup: %+v, %+v", wake.Run, wake.TaskRelationships)
	}
	p, closeParent, err := daemon.PrepareWorkspace(ctx, cfg, &locks, wake)
	if err != nil {
		t.Fatal(err)
	}
	defer closeParent()
	if git(p, "rev-parse", "HEAD^2") != tip || git(p, "show", "HEAD:delivery") != "final edit" {
		t.Fatal("parent missed the finishing commit")
	}
}

func TestLocalDeliveryAcceptancePreservesUserDirectoryAndRefs(t *testing.T) {
	t.Parallel()
	f := newMultiAgentSquadFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	repo := t.TempDir()
	git := func(args ...string) string {
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", repo, "-c", "core.hooksPath=/dev/null", "-c", "user.name=Test", "-c", "user.email=test@example.test"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(args, string(out), err)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "track"), []byte("base"), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", "track")
	git("commit", "-m", "base")
	base := git("rev-parse", "HEAD")
	git("switch", "-c", "baton/task")
	if err := os.WriteFile(filepath.Join(repo, "track"), []byte("task"), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", "track")
	git("commit", "-m", "delivery")
	tip := git("rev-parse", "HEAD")
	git("switch", "main")
	if err := os.WriteFile(filepath.Join(repo, "track"), []byte("staged"), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", "track")
	if err := os.WriteFile(filepath.Join(repo, "track"), []byte("unstaged"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "untracked"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	snapshot := func() map[string]string {
		out := map[string]string{}
		err := filepath.WalkDir(repo, func(path string, e os.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return err
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			out[path] = string(raw)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	reg := runtimeInput()
	reg.ExpectedGeneration = new(f.runtime.Generation)
	reg.Runtimes[0].Capabilities = protocol.RuntimeCapabilities{LocalWorktree: true}
	rt, err := f.runtimes.Register(ctx, f.ws, f.owner, reg)
	if err != nil {
		t.Fatal(err)
	}
	f.runtime = rt.Runtimes[0]
	ps := service.NewProjectService(f.pool, f.q, statusClock, nil)
	project, err := ps.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Local delivery")})
	if err != nil {
		t.Fatal(err)
	}
	_, err = ps.AddResource(ctx, f.ws, project.ID, f.owner, service.AddProjectResourceInput{Kind: "local_directory", Ref: service.ResourceRefInput{MachineID: &reg.MachineID, Path: &repo, Mode: new("worktree")}})
	if err != nil {
		t.Fatal(err)
	}
	agent := service.Actor{Type: "agent", ID: f.createBoundAgent(t, "Delivery worker").ID}
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Local acceptance"), ProjectID: new(pgconv.UUID(project.ID)), SetAssignee: true, Assignee: &agent})
	if err != nil {
		t.Fatal(err)
	}
	b := f.claimByRunID(t, uuid.Nil)
	principal, err := f.runs.AuthenticateRunToken(ctx, b.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	runCtx := service.WithRunPrincipal(ctx, principal, b.RunToken)
	before := snapshot()
	cs := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	if _, err = cs.Create(runCtx, f.ws, issue.Identifier, agent, service.CreateCommentInput{Body: "Local task branch"}); err != nil {
		t.Fatal(err)
	}
	if _, err = f.issues.Move(runCtx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "in_review"}); err != nil {
		t.Fatal(err)
	}
	_, err = f.runs.UploadDiff(ctx, f.ws, f.owner, b.Run.ID, protocol.UploadRunDiffRequest{RuntimeID: f.runtime.ID, Generation: f.runtime.Generation, Cumulative: true, Directory: repo, MachineID: reg.MachineID, TargetBranch: "main", BranchName: "baton/task", HeadSHA: tip, BaseSHA: base, PatchText: git("diff", base, tip)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.runs.FinishRun(ctx, f.ws, f.owner, b.Run.ID, protocol.FinishRunRequest{Outcome: "completed", RuntimeID: f.runtime.ID, Generation: f.runtime.Generation, BranchName: "baton/task"}); err != nil {
		t.Fatal(err)
	}
	rounds, err := f.issues.Reviews(ctx, f.ws, issue.Identifier)
	if err != nil || len(rounds) != 1 {
		t.Fatal(rounds, err)
	}
	res, err := f.issues.DecideReview(ctx, f.ws, issue.Identifier, service.ReviewDecision{ID: rounds[0].ID, State: "approved"})
	if err != nil || res.Issue.StatusKey != "done" {
		t.Fatal(res, err)
	}
	evidence, err := f.issues.GetReviewDiff(ctx, f.ws, issue.Identifier, rounds[0].ID)
	if err != nil || evidence.Diff == nil || evidence.Diff.Directory != repo || evidence.Diff.TargetBranch != "main" || evidence.Diff.BranchName != "baton/task" {
		t.Fatal(evidence, err)
	}
	if !maps.Equal(before, snapshot()) {
		t.Fatal("acceptance changed the user's checkout, index or refs")
	}
}

func TestTerminalChildFailureAlertsRootCreatorAndLeader(t *testing.T) {
	t.Parallel()
	f := newMultiAgentSquadFixture(t)
	ctx := t.Context()
	leader := f.createBoundAgent(t, "Leader")
	qa := f.createBoundAgent(t, "QA")
	sq, err := f.squads.Create(ctx, f.ws, f.owner, service.SquadInput{Name: new("Team"), LeaderAgentID: &leader.ID, Members: &[]service.SquadMemberInput{{MemberType: "agent", MemberID: leader.ID}, {MemberType: "agent", MemberID: qa.ID}}})
	if err != nil {
		t.Fatal(err)
	}
	root, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Root"), StatusKey: new("backlog"), SetAssignee: true, Assignee: &service.Actor{Type: "squad", ID: sq.ID}})
	if err != nil {
		t.Fatal(err)
	}
	child, err := f.issues.Create(ctx, f.ws, service.Actor{Type: "agent", ID: leader.ID}, service.IssueInput{Title: new("QA check"), StatusKey: new("in_progress"), ParentID: new(pgconv.UUID(root.ID)), SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: qa.ID}})
	if err != nil {
		t.Fatal(err)
	}
	run, err := f.q.EnqueueRun(ctx, db.EnqueueRunParams{WorkspaceID: f.ws, IssueID: pgconv.UUID(child.ID), SquadID: pgconv.UUID(sq.ID), IsGuest: true, AgentID: qa.ID, RuntimeID: pgconv.UUID(f.runtime.ID), TriggerKind: "assign", TriggerContext: []byte("{}"), TriggeredByType: "agent", TriggeredByID: leader.ID, Attempt: 1, RunMode: "rpc", CreatedAt: statusClock()})
	if err != nil {
		t.Fatal(err)
	}
	f.claimByRunID(t, run.ID)
	f.runs.Inbox = service.NewInboxService(f.pool, f.q, statusClock)
	req := protocol.FinishRunRequest{RuntimeID: f.runtime.ID, Generation: f.runtime.Generation, Outcome: "failed", FailureKind: "permanent", FailureCode: "auth_failed"}
	for range 2 {
		if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, run.ID, req); err != nil {
			t.Fatal(err)
		}
	}
	inbox, err := f.runs.Inbox.List(ctx, f.ws, f.owner, "inbox", 20)
	if err != nil || len(inbox.Items) != 1 || inbox.Items[0].Kind != "run_failed" || inbox.Items[0].Body != "CLI 登录失效或已过期。" {
		t.Errorf("root creator inbox = %+v, %v", inbox, err)
	}
	var count int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM runs WHERE workspace_id=$1 AND agent_id=$2 AND trigger_kind='squad_escalation'", f.ws, leader.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("leader received %d takeovers: %v", count, err)
	}
	replacement := f.createBoundAgent(t, "Replacement")
	if _, err := f.squads.Update(ctx, f.ws, sq.ID, service.SquadInput{LeaderAgentID: &replacement.ID, Members: &[]service.SquadMemberInput{{MemberType: "agent", MemberID: replacement.ID}, {MemberType: "agent", MemberID: leader.ID}, {MemberType: "agent", MemberID: qa.ID}}}); err != nil {
		t.Fatal(err)
	}
	wake := f.claimByRunID(t, uuid.Nil)
	if wake.Run.AgentID != replacement.ID || wake.Run.IssueID != root.ID || wake.Run.TriggerKind != "squad_escalation" || wake.ChildFailure == nil || wake.ChildFailure.RunID != run.ID || wake.ChildFailure.Identifier != child.Identifier {
		t.Fatalf("wrong escalation: %+v", wake.Run)
	}
	redispatch, err := f.q.EnqueueRun(ctx, db.EnqueueRunParams{WorkspaceID: f.ws, IssueID: pgconv.UUID(child.ID), SquadID: pgconv.UUID(sq.ID), IsGuest: true, AgentID: qa.ID, RuntimeID: pgconv.UUID(f.runtime.ID), TriggerKind: "assign", TriggerContext: []byte("{}"), TriggeredByType: "agent", TriggeredByID: leader.ID, Attempt: 1, RunMode: "rpc", CreatedAt: statusClock()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.runs.FinishRun(ctx, f.ws, f.owner, wake.Run.ID, protocol.FinishRunRequest{RuntimeID: f.runtime.ID, Generation: f.runtime.Generation, Outcome: "completed"}); err != nil {
		t.Fatal(err)
	}
	f.claimByRunID(t, redispatch.ID)
	if _, err = f.runs.FinishRun(ctx, f.ws, f.owner, redispatch.ID, req); err != nil {
		t.Fatal(err)
	}
	if next, err := f.runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: f.runtime.ID, Generation: f.runtime.Generation}); err != nil || next != nil {
		t.Fatal("re-dispatch failure woke leader again", err)
	}
	row, err := f.q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: f.ws, ID: child.ID})
	if err != nil || row.StatusKey != "todo" {
		t.Fatalf("child without a takeover: %s, %v", row.StatusKey, err)
	}

}

func TestJoinedParentWithUnboundQueuedChild(t *testing.T) {
	t.Parallel()
	f := newMultiAgentSquadFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	leader := f.createBoundAgent(t, "leader")
	worker := f.createBoundAgent(t, "worker")
	parent, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Parent"), StatusKey: new("backlog"), SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: leader.ID}})
	if err != nil {
		t.Fatal(err)
	}
	child, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Child"), ParentID: new(pgconv.UUID(parent.ID)), StatusKey: new("backlog")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Update(ctx, f.ws, child.Identifier, service.IssueInput{StatusKey: new("done")}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, "UPDATE agents SET runtime_id=NULL WHERE workspace_id=$1 AND id=$2", f.ws, worker.ID); err != nil {
		t.Fatal(err)
	}
	pending, err := f.q.EnqueueRun(ctx, db.EnqueueRunParams{WorkspaceID: f.ws, IssueID: pgconv.UUID(child.ID), AgentID: worker.ID, TriggerKind: "mention", TriggeredByType: "agent", TriggeredByID: leader.ID, Attempt: 1, CreatedAt: statusClock(), RunMode: "rpc", TriggerContext: []byte("{}")})
	if err != nil {
		t.Fatal(err)
	}
	req := protocol.ClaimRequest{RuntimeID: f.runtime.ID, Generation: f.runtime.Generation}
	if early, err := f.runs.Claim(ctx, f.ws, f.owner, req); early != nil || err != nil {
		t.Fatal("expected grace period", err)
	}
	if _, err := f.pool.Exec(ctx, "UPDATE runs SET created_at=created_at-interval '3 minutes' WHERE workspace_id=$1 AND issue_id=$2", f.ws, parent.ID); err != nil {
		t.Fatal(err)
	}
	b, err := f.runs.Claim(ctx, f.ws, f.owner, req)
	if err != nil || b == nil {
		t.Fatalf("parent blocked after grace period: %v", err)
	}
	finish := protocol.FinishRunRequest{RuntimeID: f.runtime.ID, Generation: f.runtime.Generation, Outcome: "completed"}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, b.Run.ID, finish); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, "UPDATE agents SET runtime_id=$3 WHERE workspace_id=$1 AND id=$2", f.ws, worker.ID, f.runtime.ID); err != nil {
		t.Fatal(err)
	}
	f.claimByRunID(t, pending.ID)
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, pending.ID, finish); err != nil {
		t.Fatal(err)
	}
	next := f.claimByRunID(t, uuid.Nil)
	if next.Run.IssueID != parent.ID || len(next.JoinedChildren) != 1 {
		t.Fatal("late delivery did not cause final synthesis")
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, next.Run.ID, finish); err != nil {
		t.Fatal(err)
	}
	if extra, err := f.runs.Claim(ctx, f.ws, f.owner, req); err != nil || extra != nil {
		t.Fatalf("consumed delivery was synthesized again: %+v err=%v", extra, err)
	}
}

func TestSynthesisFinalAfterGraceAndOnChildCancelOrFail(t *testing.T) {
	t.Parallel()
	t.Run("provisional_synthesis_removed", func(t *testing.T) {
		f := newMultiAgentSquadFixture(t)
		ctx := service.WithMemberActor(t.Context(), f.owner)
		leader := f.createBoundAgent(t, "leader")
		worker := f.createBoundAgent(t, "worker")
		parent, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Parent"), StatusKey: new("backlog"), SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: leader.ID}})
		if err != nil {
			t.Fatal(err)
		}
		child, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Child"), ParentID: new(pgconv.UUID(parent.ID)), StatusKey: new("done")})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(ctx, "UPDATE agents SET runtime_id=NULL WHERE workspace_id=$1 AND id=$2", f.ws, worker.ID); err != nil {
			t.Fatal(err)
		}
		stuck, err := f.q.EnqueueRun(ctx, db.EnqueueRunParams{WorkspaceID: f.ws, IssueID: pgconv.UUID(child.ID), AgentID: worker.ID, TriggerKind: "mention", TriggeredByType: "agent", TriggeredByID: leader.ID, Attempt: 1, CreatedAt: statusClock(), RunMode: "rpc", TriggerContext: []byte("{}")})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(ctx, "UPDATE runs SET created_at=created_at-interval '3 minutes' WHERE workspace_id=$1 AND issue_id=$2", f.ws, parent.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(ctx, `UPDATE runtimes SET capabilities=capabilities || '{"provisional_synthesis":true}' WHERE workspace_id=$1 AND id=$2`, f.ws, f.runtime.ID); err != nil {
			t.Fatal(err)
		}
		req := protocol.ClaimRequest{RuntimeID: f.runtime.ID, Generation: f.runtime.Generation}
		b, err := f.runs.Claim(ctx, f.ws, f.owner, req)
		if err != nil || b == nil {
			t.Fatalf("expected synthesis after grace period, got bundle=%v err=%v", b, err)
		}
		encoded, err := json.Marshal(b.JoinedChildren)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(encoded), "outstanding_runs") {
			// On unfixed code, synthesis is provisional (agent keeps parent open), and cancelling stuck never triggers a final synthesis.
			finish := protocol.FinishRunRequest{RuntimeID: f.runtime.ID, Generation: f.runtime.Generation, Outcome: "completed"}
			if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, b.Run.ID, finish); err != nil {
				t.Fatal(err)
			}
			if _, err := f.runs.CancelRun(ctx, f.ws, stuck.ID); err != nil {
				t.Fatal(err)
			}
			afterCancel, err := f.runs.Claim(ctx, f.ws, f.owner, req)
			t.Fatalf("provisional synthesis emitted (%s), and after cancelling stuck child run final synthesis=%v err=%v (parent left open forever)", encoded, afterCancel, err)
		}
	})

	t.Run("grace_expiry_needs_no_provisional_capability", func(t *testing.T) {
		f := newMultiAgentSquadFixture(t)
		ctx := service.WithMemberActor(t.Context(), f.owner)
		leader := f.createBoundAgent(t, "leader")
		worker := f.createBoundAgent(t, "worker")
		parent, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Parent"), StatusKey: new("backlog"), SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: leader.ID}})
		if err != nil {
			t.Fatal(err)
		}
		child, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Child"), ParentID: new(pgconv.UUID(parent.ID)), StatusKey: new("done")})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(ctx, "UPDATE agents SET runtime_id=NULL WHERE workspace_id=$1 AND id=$2", f.ws, worker.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := f.q.EnqueueRun(ctx, db.EnqueueRunParams{WorkspaceID: f.ws, IssueID: pgconv.UUID(child.ID), AgentID: worker.ID, TriggerKind: "mention", TriggeredByType: "agent", TriggeredByID: leader.ID, Attempt: 1, CreatedAt: statusClock(), RunMode: "rpc", TriggerContext: []byte("{}")}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(ctx, "UPDATE runs SET created_at=created_at-interval '3 minutes' WHERE workspace_id=$1 AND issue_id=$2", f.ws, parent.ID); err != nil {
			t.Fatal(err)
		}
		b, err := f.runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: f.runtime.ID, Generation: f.runtime.Generation})
		if err != nil || b == nil {
			t.Fatalf("expected ordinary final synthesis after grace period without provisional capability, got bundle=%v err=%v", b, err)
		}
	})

	for _, terminal := range []string{"cancelled", "failed"} {
		t.Run("child_run_"+terminal+"_reconciles_parent", func(t *testing.T) {
			f := newMultiAgentSquadFixture(t)
			ctx := service.WithMemberActor(t.Context(), f.owner)
			leader := f.createBoundAgent(t, "leader")
			worker := f.createBoundAgent(t, "worker")
			parent, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Parent"), StatusKey: new("backlog"), SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: leader.ID}})
			if err != nil {
				t.Fatal(err)
			}
			child, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Child"), ParentID: new(pgconv.UUID(parent.ID)), StatusKey: new("done")})
			if err != nil {
				t.Fatal(err)
			}
			childRun, err := f.q.EnqueueRun(ctx, db.EnqueueRunParams{WorkspaceID: f.ws, IssueID: pgconv.UUID(child.ID), AgentID: worker.ID, RuntimeID: pgconv.UUID(f.runtime.ID), TriggerKind: "mention", TriggeredByType: "agent", TriggeredByID: leader.ID, Attempt: 1, CreatedAt: statusClock(), RunMode: "rpc", TriggerContext: []byte("{}")})
			if err != nil {
				t.Fatal(err)
			}
			// Simulate parent having no queued synthesis yet while childRun is holding it
			// (e.g., an earlier queued synthesis was cancelled or missed before childRun finished).
			if _, err := f.pool.Exec(ctx, "DELETE FROM runs WHERE workspace_id=$1 AND issue_id=$2", f.ws, parent.ID); err != nil {
				t.Fatal(err)
			}
			var notified int
			f.runs.OnRunQueued = func(wsID, runtimeID uuid.UUID) {
				if wsID == f.ws && runtimeID == f.runtime.ID {
					notified++
				}
			}
			if terminal == "cancelled" {
				if _, err := f.runs.CancelRun(ctx, f.ws, childRun.ID); err != nil {
					t.Fatal(err)
				}
			} else {
				f.claimByRunID(t, childRun.ID)
				if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, childRun.ID, protocol.FinishRunRequest{
					RuntimeID: f.runtime.ID, Generation: f.runtime.Generation, Outcome: "failed", FailureKind: "permanent", FailureMessage: "boom",
				}); err != nil {
					t.Fatal(err)
				}
			}
			b, err := f.runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: f.runtime.ID, Generation: f.runtime.Generation})
			if err != nil || b == nil || b.Run.IssueID != parent.ID || notified == 0 {
				t.Fatalf("after child run %s: parent synthesis bundle=%v notified=%d err=%v", terminal, b, notified, err)
			}
		})
	}
}

func TestCancelledChildrenYieldSynthesisTokens(t *testing.T) {
	t.Parallel()
	t.Run("all_children_cancelled_including_created_terminal", func(t *testing.T) {
		f := newMultiAgentSquadFixture(t)
		ctx := service.WithMemberActor(t.Context(), f.owner)
		leader := f.createBoundAgent(t, "leader")
		parent, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Parent"), StatusKey: new("backlog"), SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: leader.ID}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Created cancelled"), ParentID: new(pgconv.UUID(parent.ID)), StatusKey: new("cancelled")}); err != nil {
			t.Fatal(err)
		}
		child2, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Moved cancelled"), ParentID: new(pgconv.UUID(parent.ID)), StatusKey: new("backlog")})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.issues.Move(ctx, f.ws, child2.Identifier, service.IssueMoveInput{StatusKey: "cancelled"}); err != nil {
			t.Fatal(err)
		}
		req := protocol.ClaimRequest{RuntimeID: f.runtime.ID, Generation: f.runtime.Generation}
		b, err := f.runs.Claim(ctx, f.ws, f.owner, req)
		if err != nil || b == nil || b.Run.IssueID != parent.ID || len(b.JoinedChildren) != 2 {
			t.Fatalf("expected synthesis when all children cancelled, got bundle=%v err=%v", b, err)
		}
		if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, b.Run.ID, protocol.FinishRunRequest{RuntimeID: f.runtime.ID, Generation: f.runtime.Generation, Outcome: "completed"}); err != nil {
			t.Fatal(err)
		}
		if extra, err := f.runs.Claim(ctx, f.ws, f.owner, req); err != nil || extra != nil {
			t.Fatalf("consumed cancelled tokens synthesized again: %v %v", extra, err)
		}
	})

	t.Run("last_remaining_child_cancelled_after_earlier_synthesis", func(t *testing.T) {
		f := newMultiAgentSquadFixture(t)
		ctx := service.WithMemberActor(t.Context(), f.owner)
		leader := f.createBoundAgent(t, "leader")
		parent, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Parent"), StatusKey: new("backlog"), SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: leader.ID}})
		if err != nil {
			t.Fatal(err)
		}
		child1, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Child 1"), ParentID: new(pgconv.UUID(parent.ID)), StatusKey: new("done")})
		if err != nil {
			t.Fatal(err)
		}
		_ = child1
		req := protocol.ClaimRequest{RuntimeID: f.runtime.ID, Generation: f.runtime.Generation}
		first := f.claimByRunID(t, uuid.Nil)
		if first.Run.IssueID != parent.ID {
			t.Fatalf("unexpected first run: %+v", first.Run)
		}
		// Parent stays open after first synthesis and adds a second child that ends cancelled.
		child2, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Child 2"), ParentID: new(pgconv.UUID(parent.ID)), StatusKey: new("backlog")})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, first.Run.ID, protocol.FinishRunRequest{RuntimeID: f.runtime.ID, Generation: f.runtime.Generation, Outcome: "completed"}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.issues.Move(ctx, f.ws, child2.Identifier, service.IssueMoveInput{StatusKey: "cancelled"}); err != nil {
			t.Fatal(err)
		}
		second, err := f.runs.Claim(ctx, f.ws, f.owner, req)
		if err != nil || second == nil || second.Run.IssueID != parent.ID {
			t.Fatalf("expected synthesis after last remaining child cancelled, got bundle=%v err=%v", second, err)
		}
	})
}

func TestPeriodicSynthesisSweepAndMissingDirectCalls(t *testing.T) {
	t.Parallel()
	t.Run("periodic_sweep_heals_missed_call_after_first_sweep", func(t *testing.T) {
		f := newMultiAgentSquadFixture(t)
		ctx, cancel := context.WithCancel(service.WithMemberActor(t.Context(), f.owner))
		defer cancel()
		var tick atomic.Int64
		clock := func() time.Time {
			return statusClock().Add(time.Duration(tick.Add(1)) * time.Second)
		}
		runs := service.NewRunService(f.pool, f.q, clock)
		runtimes := service.NewRuntimeService(f.pool, f.q, clock)
		leader := f.createBoundAgent(t, "leader")

		// Seed a first parent before starting the sweeper so we know sweep #1 has processed f.ws.
		p1, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("P1"), StatusKey: new("backlog"), SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: leader.ID}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("C1"), ParentID: new(pgconv.UUID(p1.ID)), StatusKey: new("done")}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(ctx, "DELETE FROM runs WHERE workspace_id=$1 AND issue_id=$2", f.ws, p1.ID); err != nil {
			t.Fatal(err)
		}
		sweeper := service.NewRunSweeper(runs, runtimes, nil, 15*time.Millisecond, 3*time.Minute)
		done := sweeper.Start(ctx)
		defer func() {
			cancel()
			<-done
		}()
		waitQueued := func(issueID uuid.UUID) int {
			deadline := time.Now().Add(250 * time.Millisecond)
			for time.Now().Before(deadline) {
				var n int
				if err := f.pool.QueryRow(t.Context(), "SELECT count(*) FROM runs WHERE workspace_id=$1 AND issue_id=$2 AND trigger_kind='children_completed' AND status='queued'", f.ws, issueID).Scan(&n); err == nil && n > 0 {
					return n
				}
				time.Sleep(10 * time.Millisecond)
			}
			return 0
		}
		if waitQueued(p1.ID) == 0 {
			t.Fatal("first sweep did not heal p1")
		}

		// Now workspace f.ws is in lastSweep; simulate a missed event call on p2 and wait for periodic sweep #2+.
		p2, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("P2"), StatusKey: new("backlog"), SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: leader.ID}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("C2"), ParentID: new(pgconv.UUID(p2.ID)), StatusKey: new("done")}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(ctx, "DELETE FROM runs WHERE workspace_id=$1 AND issue_id=$2", f.ws, p2.ID); err != nil {
			t.Fatal(err)
		}
		if got := waitQueued(p2.ID); got != 1 {
			t.Fatalf("periodic sweep after first workspace visit did not heal missed synthesis: queued=%d", got)
		}
	})

	t.Run("batch_delete_child", func(t *testing.T) {
		f := newMultiAgentSquadFixture(t)
		ctx := service.WithMemberActor(t.Context(), f.owner)
		leader := f.createBoundAgent(t, "leader")
		parent, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Parent"), StatusKey: new("backlog"), SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: leader.ID}})
		if err != nil {
			t.Fatal(err)
		}
		openChild, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Open child"), ParentID: new(pgconv.UUID(parent.ID)), StatusKey: new("backlog")})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Done child"), ParentID: new(pgconv.UUID(parent.ID)), StatusKey: new("done")}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.issues.Batch(ctx, f.ws, f.actor, "owner", service.BatchIssuesInput{Action: "delete", IssueIDs: []uuid.UUID{openChild.ID}}); err != nil {
			t.Fatal(err)
		}
		b, err := f.runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: f.runtime.ID, Generation: f.runtime.Generation})
		if err != nil || b == nil || b.Run.IssueID != parent.ID || b.Run.TriggerKind != "children_completed" {
			t.Fatalf("batch delete of remaining open child did not reconcile parent: bundle=%v err=%v", b, err)
		}
	})

	t.Run("project_workflow_switch", func(t *testing.T) {
		f := newMultiAgentSquadFixture(t)
		ctx := service.WithMemberActor(t.Context(), f.owner)
		leader := f.createBoundAgent(t, "leader")
		projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
		project, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Proj")})
		if err != nil {
			t.Fatal(err)
		}
		target := f.create(t, workflowInput("Target", "backlog"))
		pid := pgconv.UUID(project.ID)
		parent, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Parent"), StatusKey: new("backlog"), ProjectID: &pid, SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: leader.ID}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Child"), ParentID: new(pgconv.UUID(parent.ID)), StatusKey: new("in_progress"), ProjectID: &pid}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.SwitchProjectWorkflow(ctx, f.ws, project.ID, "owner", &target.ID, map[string]string{"in_progress": "done"}); err != nil {
			t.Fatal(err)
		}
		b, err := f.runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: f.runtime.ID, Generation: f.runtime.Generation})
		if err != nil || b == nil || b.Run.IssueID != parent.ID || b.Run.TriggerKind != "children_completed" {
			t.Fatalf("project workflow switch remap did not reconcile parent: bundle=%v err=%v", b, err)
		}
	})

	t.Run("workflow_step_removal", func(t *testing.T) {
		f := newMultiAgentSquadFixture(t)
		ctx := service.WithMemberActor(t.Context(), f.owner)
		leader := f.createBoundAgent(t, "leader")
		projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
		project, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Proj")})
		if err != nil {
			t.Fatal(err)
		}
		wf := f.create(t, workflowInput("Custom", "backlog", "in_progress"))
		if _, err := f.SwitchProjectWorkflow(ctx, f.ws, project.ID, "owner", &wf.ID, nil); err != nil {
			t.Fatal(err)
		}
		pid := pgconv.UUID(project.ID)
		parent, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Parent"), StatusKey: new("backlog"), ProjectID: &pid, SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: leader.ID}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Child"), ParentID: new(pgconv.UUID(parent.ID)), StatusKey: new("in_progress"), ProjectID: &pid}); err != nil {
			t.Fatal(err)
		}
		in := workflowInput("Custom", "backlog")
		in.Remap = map[string]string{"in_progress": "done"}
		if _, err := f.UpdateWithRemap(ctx, f.ws, wf.ID, in); err != nil {
			t.Fatal(err)
		}
		b, err := f.runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: f.runtime.ID, Generation: f.runtime.Generation})
		if err != nil || b == nil || b.Run.IssueID != parent.ID || b.Run.TriggerKind != "children_completed" {
			t.Fatalf("workflow step removal remap did not reconcile parent: bundle=%v err=%v", b, err)
		}
	})

	t.Run("issue_type_workflow_remap", func(t *testing.T) {
		f := newMultiAgentSquadFixture(t)
		ctx := service.WithMemberActor(t.Context(), f.owner)
		leader := f.createBoundAgent(t, "leader")
		wf1 := f.create(t, workflowInput("TypeWF1", "in_progress"))
		wf2 := f.create(t, workflowInput("TypeWF2"))
		typ, err := f.issues.CreateType(ctx, f.ws, service.IssueTypeInput{Key: new("spike"), Name: new("Spike"), WorkflowID: new(pgconv.UUID(wf1.ID))})
		if err != nil {
			t.Fatal(err)
		}
		parent, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Parent"), StatusKey: new("backlog"), SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: leader.ID}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Child"), ParentID: new(pgconv.UUID(parent.ID)), IssueTypeKey: new("spike"), StatusKey: new("in_progress")}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.issues.UpdateType(ctx, f.ws, typ.ID, service.IssueTypeInput{WorkflowID: new(pgconv.UUID(wf2.ID)), Remap: map[string]string{"in_progress": "done"}}); err != nil {
			t.Fatal(err)
		}
		b, err := f.runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: f.runtime.ID, Generation: f.runtime.Generation})
		if err != nil || b == nil || b.Run.IssueID != parent.ID {
			t.Fatalf("issue type workflow remap did not reconcile parent: bundle=%v err=%v", b, err)
		}
	})

	t.Run("restore_archived_parent_agent", func(t *testing.T) {
		f := newMultiAgentSquadFixture(t)
		ctx := service.WithMemberActor(t.Context(), f.owner)
		leader := f.createBoundAgent(t, "leader")
		parent, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Parent"), StatusKey: new("backlog"), SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: leader.ID}})
		if err != nil {
			t.Fatal(err)
		}
		child, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Child"), ParentID: new(pgconv.UUID(parent.ID)), StatusKey: new("backlog")})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.agents.Archive(ctx, f.ws, leader.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := f.issues.Move(ctx, f.ws, child.Identifier, service.IssueMoveInput{StatusKey: "done"}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.agents.Restore(ctx, f.ws, leader.ID); err != nil {
			t.Fatal(err)
		}
		b, err := f.runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: f.runtime.ID, Generation: f.runtime.Generation})
		if err != nil || b == nil || b.Run.IssueID != parent.ID {
			t.Fatalf("restoring archived parent agent did not reconcile parent: bundle=%v err=%v", b, err)
		}
	})
}

// A synthesis that failed stays failed until something new arrives. The
// periodic sweep recovers a synthesis nobody queued; it does not repeat one
// the responsible agent already tried.
func TestFailedSynthesisIsNotRepeatedBySweep(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T) (multiAgentSquadFixture, context.Context, service.Issue, func() int) {
		f := newMultiAgentSquadFixture(t)
		ctx, cancel := context.WithCancel(service.WithMemberActor(t.Context(), f.owner))
		leader := f.createBoundAgent(t, "leader")
		parent, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Parent"), StatusKey: new("backlog"), SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: leader.ID}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Child 1"), ParentID: new(pgconv.UUID(parent.ID)), StatusKey: new("done")}); err != nil {
			t.Fatal(err)
		}
		var tick atomic.Int64
		clock := func() time.Time { return statusClock().Add(time.Duration(tick.Add(1)) * time.Second) }
		sweeper := service.NewRunSweeper(service.NewRunService(f.pool, f.q, clock), service.NewRuntimeService(f.pool, f.q, clock), nil, 15*time.Millisecond, 3*time.Minute)
		start := func() {
			done := sweeper.Start(ctx)
			t.Cleanup(func() {
				cancel()
				<-done
			})
		}
		// attempts lets several sweeps pass, then counts the synthesis runs of the parent.
		started := false
		attempts := func() int {
			if !started {
				started = true
				start()
			}
			time.Sleep(150 * time.Millisecond)
			var n int
			if err := f.pool.QueryRow(t.Context(), "SELECT count(*) FROM runs WHERE workspace_id=$1 AND issue_id=$2 AND (trigger_kind='children_completed' OR trigger_context ? 'joined_children')", f.ws, parent.ID).Scan(&n); err != nil {
				t.Fatal(err)
			}
			return n
		}
		return f, ctx, parent, attempts
	}

	t.Run("failed after it was claimed", func(t *testing.T) {
		f, ctx, parent, attempts := setup(t)
		b := f.claimByRunID(t, uuid.Nil)
		if b.Run.IssueID != parent.ID || len(b.JoinedChildren) != 1 {
			t.Fatalf("unexpected first run: %+v", b.Run)
		}
		if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, b.Run.ID, protocol.FinishRunRequest{RuntimeID: f.runtime.ID, Generation: f.runtime.Generation, Outcome: "failed", FailureKind: "permanent", FailureMessage: "boom"}); err != nil {
			t.Fatal(err)
		}
		if got := attempts(); got != 1 {
			t.Fatalf("sweep repeated a failed synthesis: %d runs", got)
		}
		if _, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Child 2"), ParentID: new(pgconv.UUID(parent.ID)), StatusKey: new("done")}); err != nil {
			t.Fatal(err)
		}
		if got := attempts(); got != 2 {
			t.Fatalf("a new finished child should start one new synthesis, got %d runs", got)
		}
	})

	t.Run("failed before it was claimed", func(t *testing.T) {
		f, ctx, parent, attempts := setup(t)
		if tag, err := f.pool.Exec(ctx, "UPDATE runs SET status='failed', failure_kind='permanent', failure_message='runtime offline', finished_at=created_at WHERE workspace_id=$1 AND issue_id=$2 AND status='queued'", f.ws, parent.ID); err != nil || tag.RowsAffected() != 1 {
			t.Fatal(tag, err)
		}
		if got := attempts(); got != 1 {
			t.Fatalf("sweep repeated a synthesis that failed unclaimed: %d runs", got)
		}
		child, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Child 2"), ParentID: new(pgconv.UUID(parent.ID)), StatusKey: new("done")})
		if err != nil {
			t.Fatal(err)
		}
		// The fixture clock stands still; place the new child after the failed attempt.
		if _, err := f.pool.Exec(ctx, "UPDATE issues SET created_at=created_at + interval '1 hour' WHERE workspace_id=$1 AND id=$2", f.ws, child.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(ctx, "UPDATE issue_activities SET created_at=created_at + interval '1 hour' WHERE workspace_id=$1 AND issue_id=$2", f.ws, child.ID); err != nil {
			t.Fatal(err)
		}
		if got := attempts(); got != 2 {
			t.Fatalf("a new finished child should start one new synthesis, got %d runs", got)
		}
	})

	t.Run("another agent takes the parent", func(t *testing.T) {
		f, ctx, parent, attempts := setup(t)
		b := f.claimByRunID(t, uuid.Nil)
		if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, b.Run.ID, protocol.FinishRunRequest{RuntimeID: f.runtime.ID, Generation: f.runtime.Generation, Outcome: "failed", FailureKind: "permanent", FailureMessage: "boom"}); err != nil {
			t.Fatal(err)
		}
		if got := attempts(); got != 1 {
			t.Fatalf("sweep repeated a failed synthesis: %d runs", got)
		}
		other := f.createBoundAgent(t, "other")
		if _, err := f.issues.Update(ctx, f.ws, parent.Identifier, service.IssueInput{SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: other.ID}}); err != nil {
			t.Fatal(err)
		}
		if got := attempts(); got != 2 {
			t.Fatalf("the new assignee should get one synthesis, got %d runs", got)
		}
	})
}

func TestReopenedChildDelaysSynthesisRetry(t *testing.T) {
	t.Parallel()
	f := newMultiAgentSquadFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	leader := f.createBoundAgent(t, "leader")

	parent, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Parent"), StatusKey: new("backlog"), SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: leader.ID}})
	if err != nil {
		t.Fatal(err)
	}
	child, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Child"), ParentID: new(pgconv.UUID(parent.ID)), StatusKey: new("backlog")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Update(ctx, f.ws, child.Identifier, service.IssueInput{StatusKey: new("done")}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, "UPDATE runs SET trigger_kind='retry' WHERE workspace_id=$1 AND issue_id=$2", f.ws, parent.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Update(ctx, f.ws, child.Identifier, service.IssueInput{StatusKey: new("backlog")}); err != nil {
		t.Fatal(err)
	}
	req := protocol.ClaimRequest{RuntimeID: f.runtime.ID, Generation: f.runtime.Generation}
	if b, err := f.runs.Claim(ctx, f.ws, f.owner, req); b != nil || err != nil {
		t.Fatalf("reopened child allowed synthesis retry: claimed=%v err=%v", b != nil, err)
	}
	if _, err := f.issues.Update(ctx, f.ws, child.Identifier, service.IssueInput{StatusKey: new("done"), Title: new("Updated child")}); err != nil {
		t.Fatal(err)
	}
	b := f.claimByRunID(t, uuid.Nil)
	if b.Run.TriggerKind != "retry" || len(b.JoinedChildren) != 1 || b.JoinedChildren[0].Title != "Updated child" {
		t.Fatal("stale joined snapshot", b.JoinedChildren)
	}
}

func TestQueuedSynthesisFollowsResponsibleAgent(t *testing.T) {
	t.Parallel()
	f := newMultiAgentSquadFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	old := f.createBoundAgent(t, "old")
	newAgent := f.createBoundAgent(t, "new")
	p, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Parent"), StatusKey: new("backlog"), SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: old.ID}})
	if err != nil {
		t.Fatal(err)
	}
	c, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Child"), ParentID: new(pgconv.UUID(p.ID)), StatusKey: new("backlog")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Update(ctx, f.ws, c.Identifier, service.IssueInput{StatusKey: new("done")}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Update(ctx, f.ws, p.Identifier, service.IssueInput{SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: newAgent.ID}}); err != nil {
		t.Fatal(err)
	}
	var queued, cancelled int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FILTER (WHERE status='queued' AND agent_id=$3),count(*) FILTER (WHERE status='cancelled' AND agent_id=$4) FROM runs WHERE workspace_id=$1 AND issue_id=$2 AND trigger_kind='children_completed'", f.ws, p.ID, newAgent.ID, old.ID).Scan(&queued, &cancelled); err != nil {
		t.Fatal(err)
	}
	if queued != 1 || cancelled != 1 {
		t.Fatalf("replacement queued=%d obsolete ended=%d", queued, cancelled)
	}
	// Reopen the child after the claim transaction commits and before packet assembly.
	f.runs.SetPublisher(runClaimObserver(func(event service.Event) {
		if change, ok := event.Value.(service.RunChanged); ok && change.Status == "claimed" {
			if _, err := f.issues.Update(ctx, f.ws, c.Identifier, service.IssueInput{StatusKey: new("backlog")}); err != nil {
				t.Fatal(err)
			}
		}
	}))
	if packet, err := f.runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: f.runtime.ID, Generation: f.runtime.Generation}); err != nil || packet != nil {
		t.Fatalf("reopened child received packet=%v err=%v", packet != nil, err)
	}
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM runs WHERE workspace_id=$1 AND issue_id=$2 AND agent_id=$3 AND status='queued' AND trigger_kind='children_completed'", f.ws, p.ID, newAgent.ID).Scan(&queued); err != nil || queued != 1 {
		t.Fatal("undelivered claim was not compensated", err)
	}

}

func TestReparentReconcilesBothSynthesisQueues(t *testing.T) {
	t.Parallel()
	f := newMultiAgentSquadFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	leader := f.createBoundAgent(t, "leader")
	create := func(title string, parent *pgtype.UUID) service.Issue {
		t.Helper()
		i, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: &title, StatusKey: new("backlog"), ParentID: parent, SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: leader.ID}})
		if err != nil {
			t.Fatal(err)
		}
		return i
	}
	root := create("Root", nil)
	middle := create("Middle", new(pgconv.UUID(root.ID)))
	other := create("Other", nil)
	leaf := create("Leaf", new(pgconv.UUID(middle.ID)))
	update := func(i service.Issue, in service.IssueInput) {
		t.Helper()
		if _, err := f.issues.Update(ctx, f.ws, i.Identifier, in); err != nil {
			t.Fatal(err)
		}
	}
	count := func(i service.Issue, status string) int {
		t.Helper()
		var n int
		if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM runs WHERE workspace_id=$1 AND issue_id=$2 AND trigger_kind='children_completed' AND status=$3", f.ws, i.ID, status).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	update(leaf, service.IssueInput{StatusKey: new("done")})
	update(leaf, service.IssueInput{ParentID: new(pgconv.UUID(other.ID))})
	if count(middle, "queued") != 0 || count(other, "queued") != 1 {
		t.Fatal("move did not reconcile both parents")
	}
	update(leaf, service.IssueInput{ParentID: new(pgconv.UUID(middle.ID))})
	update(middle, service.IssueInput{StatusKey: new("done")})
	if count(middle, "queued") != 0 || count(root, "queued") != 1 {
		t.Fatal("finished intermediate task stranded an upstream synthesis")
	}
	if b := f.claimByRunID(t, uuid.Nil); b.Run.IssueID != root.ID {
		t.Fatal("wrong parent received synthesis")
	}
}
func TestLostSquadEligibilityDoesNotHoldSynthesis(t *testing.T) {
	t.Parallel()
	f := newMultiAgentSquadFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	owner := f.createBoundAgent(t, "Parent owner")
	leader := f.createBoundAgent(t, "Team lead")
	member := f.createBoundAgent(t, "Team member")
	squad, err := f.squads.Create(ctx, f.ws, f.owner, service.SquadInput{Name: new("Team"), LeaderAgentID: &leader.ID, Members: &[]service.SquadMemberInput{{MemberType: "agent", MemberID: member.ID}, {MemberType: "agent", MemberID: leader.ID}}})
	if err != nil {
		t.Fatal(err)
	}
	parent, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Parent"), StatusKey: new("backlog"), SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: owner.ID}})
	if err != nil {
		t.Fatal(err)
	}
	child, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Child"), ParentID: new(pgconv.UUID(parent.ID)), StatusKey: new("done")})
	if err != nil {
		t.Fatal(err)
	}
	run, err := f.q.EnqueueRun(ctx, db.EnqueueRunParams{WorkspaceID: f.ws, IssueID: pgconv.UUID(child.ID), AgentID: member.ID, SquadID: pgconv.UUID(squad.ID), TriggerKind: "mention", TriggerContext: []byte(`{"run_id":"source"}`), TriggeredByType: "agent", TriggeredByID: owner.ID, Attempt: 1, RunMode: "rpc", CreatedAt: statusClock()})
	if err != nil {
		t.Fatal(err)
	}
	query := db.ListSynthesisChildrenParams{WorkspaceID: f.ws, ParentID: parent.ID, OnlineSince: statusClock()}
	children, err := f.q.ListSynthesisChildren(ctx, query)
	if err != nil || len(children) != 1 {
		t.Fatal(children, err)
	}
	if !children[0].GraceHold {
		t.Error("eligible member run with source run ID was omitted")
	}
	if _, err := f.pool.Exec(ctx, "UPDATE runs SET trigger_context='{}' WHERE workspace_id=$1 AND id=$2", f.ws, run.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, "UPDATE agents SET archived_at=now() WHERE workspace_id=$1 AND id=$2", f.ws, leader.ID); err != nil {
		t.Fatal(err)
	}
	children, err = f.q.ListSynthesisChildren(ctx, query)
	if err != nil || len(children) != 1 {
		t.Fatal(children, err)
	}
	if children[0].GraceHold || children[0].Hold {
		t.Error("queued run with an archived squad leader held the parent")
	}
}

func TestLegacyDeliveryWithUnreportedLaterWorktree(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()
	issue := f.createRunIssue(t, "todo")
	success := f.seedRun(t, issue.ID)
	branch := "baton/" + strings.ToLower(issue.Identifier)
	if _, err := f.pool.Exec(ctx, `UPDATE runs SET status='completed',branch_name=$3,finished_at=now(),updated_at=now() WHERE workspace_id=$1 AND id=$2`, f.ws, success, branch); err != nil {
		t.Fatal(err)
	}
	check := func(uncertain bool, head string) {
		t.Helper()
		rows, err := f.q.LatestTaskDeliveries(ctx, db.LatestTaskDeliveriesParams{WorkspaceID: f.ws, IssueIds: []uuid.UUID{issue.ID}})
		if err != nil || len(rows) != 1 || rows[0].ID != success || rows[0].Uncertain != uncertain || rows[0].HeadSha != head {
			t.Fatalf("delivery evidence = %+v, %v", rows, err)
		}
	}
	check(false, "")
	later := f.seedRun(t, issue.ID)
	check(false, "")
	if _, err := f.pool.Exec(ctx, `UPDATE runs SET status='cancelled',claimed_at=now(),finished_at=now(),updated_at=now(),context_receipt=jsonb_build_object('daemon_ack',jsonb_build_object('worktree_branch',$3::text)) WHERE workspace_id=$1 AND id=$2`, f.ws, later, branch); err != nil {
		t.Fatal(err)
	}
	check(true, "")
	head := strings.Repeat("3", 40)
	if _, err := f.pool.Exec(ctx, `INSERT INTO run_diffs(workspace_id,issue_id,run_id,head_sha) VALUES($1,$2,$3,$4)`, f.ws, issue.ID, success, head); err != nil {
		t.Fatal(err)
	}
	check(true, head)
}

func TestLegacyDeliveryWithoutBranchOrDaemonAckIsUncertain(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()
	issue := f.createRunIssue(t, "todo")
	branch := "baton/" + strings.ToLower(issue.Identifier)

	earlier := f.seedRun(t, issue.ID)
	if _, err := f.pool.Exec(ctx, `UPDATE runs SET status='failed',branch_name=$3,claimed_at=now()-interval '2 minutes',finished_at=now()-interval '2 minutes',updated_at=now()-interval '2 minutes' WHERE workspace_id=$1 AND id=$2`, f.ws, earlier, branch); err != nil {
		t.Fatal(err)
	}
	success := f.seedRun(t, issue.ID)
	if _, err := f.pool.Exec(ctx, `UPDATE runs SET status='completed',branch_name='',context_receipt='{}'::jsonb,finished_at=now(),updated_at=now() WHERE workspace_id=$1 AND id=$2`, f.ws, success); err != nil {
		t.Fatal(err)
	}

	rows, err := f.q.LatestTaskDeliveries(ctx, db.LatestTaskDeliveriesParams{WorkspaceID: f.ws, IssueIds: []uuid.UUID{issue.ID}})
	if err != nil || len(rows) != 1 || rows[0].ID != success {
		t.Fatalf("LatestTaskDeliveries = %+v, %v", rows, err)
	}
	if rows[0].EmptyDelivery || !rows[0].Uncertain {
		t.Fatalf("pre-upgrade completed run with empty head_sha, empty branch_name and no daemon_ack: EmptyDelivery=%v Uncertain=%v, want EmptyDelivery=false Uncertain=true", rows[0].EmptyDelivery, rows[0].Uncertain)
	}
}
