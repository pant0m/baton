package service_test

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/internal/storage"
	db "baton/server/pkg/db/generated"
)

type squadRoutingFixture struct {
	runFixture
	issue        service.Issue
	squad        service.SquadResponse
	squads       *service.SquadService
	leader, peer uuid.UUID
	source       db.Run
	principal    service.RunPrincipal
	token        string
}

func newSquadRoutingFixture(t *testing.T, mode string) squadRoutingFixture {
	t.Helper()
	f := newRunFixture(t)
	ctx := t.Context()
	leader := createSquadAgent(t, f.agents, f.ws, f.owner, "Offline leader")
	peer := createSquadAgent(t, f.agents, f.ws, f.owner, "Offline peer")
	squads := service.NewSquadService(f.pool, f.q, statusClock)
	squad, err := squads.Create(ctx, f.ws, f.owner, service.SquadInput{Name: new("Routing squad"), Mode: &mode, LeaderAgentID: &leader.ID,
		Members: &[]service.SquadMemberInput{{MemberType: "agent", MemberID: f.agent}, {MemberType: "agent", MemberID: peer.ID}, {MemberType: "member", MemberID: f.owner}}})
	if err != nil {
		t.Fatal(err)
	}
	issue := f.createRunIssue(t, "in_progress")
	assignIssueToSquad(t, f, issue.ID, squad.ID)
	id := f.seedRun(t, issue.ID)
	if _, err := f.pool.Exec(ctx, "UPDATE runs SET squad_id=$3 WHERE workspace_id=$1 AND id=$2", f.ws, id, squad.ID); err != nil {
		t.Fatal(err)
	}
	bundle := f.mustClaim(t, id)
	principal, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken)
	if err != nil || bundle.Squad == nil || bundle.Squad.Role != "member" {
		t.Fatalf("member claim = %+v, %v", bundle, err)
	}
	run, err := f.runs.Get(ctx, f.ws, id)
	if err != nil {
		t.Fatal(err)
	}
	return squadRoutingFixture{runFixture: f, issue: issue, squad: squad, squads: squads, leader: leader.ID, peer: peer.ID, source: run, principal: principal, token: bundle.RunToken}
}

func (f squadRoutingFixture) postSquadComment(ctx context.Context, comments *service.CommentService, body string, root *uuid.UUID, attachments ...uuid.UUID) (service.CreateCommentResult, error) {
	ctx = service.WithRunPrincipal(ctx, f.principal, f.token)
	return comments.CreateWithRouting(ctx, f.ws, f.issue.Identifier, service.Actor{Type: "agent", ID: f.agent},
		service.CreateCommentInput{Body: body, ReplyToID: root, AttachmentIDs: attachments})
}

func (f squadRoutingFixture) seedDirectLeg(t *testing.T, from, to uuid.UUID, at time.Time) {
	t.Helper()
	if _, err := f.q.InsertSquadHandoff(t.Context(), db.InsertSquadHandoffParams{WorkspaceID: f.ws, IssueID: f.issue.ID, SquadID: f.squad.ID,
		FromAgentID: from, ToType: "agent", ToID: to, Outcome: "direct", CreatedAt: at}); err != nil {
		t.Fatal(err)
	}
}

func TestSquadHandoffWindowSerializesAcrossThreadRoots(t *testing.T) {
	t.Parallel()
	f := newSquadRoutingFixture(t, "direct_handoff")
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	roots := [2]uuid.UUID{}
	for i := range roots {
		root, err := comments.Create(ctx, f.ws, f.issue.Identifier, f.actor, service.CreateCommentInput{Body: "/note discussion"})
		if err != nil {
			t.Fatal(err)
		}
		roots[i] = root.ID
	}
	for range 19 {
		f.seedDirectLeg(t, uuid.New(), uuid.New(), statusClock().Add(-time.Hour))
	}
	f.seedDirectLeg(t, uuid.New(), uuid.New(), statusClock().Add(-24*time.Hour))
	tx, pid := f.lockRunTestRow(t, ctx, "SELECT pg_backend_pid() FROM issues WHERE workspace_id=$1 AND id=$2 FOR UPDATE", f.issue.ID)
	type result struct {
		out service.CreateCommentResult
		err error
	}
	done := make(chan result, 2)
	for _, root := range roots {
		go func() {
			out, err := f.postSquadComment(ctx, comments, mentionRunTarget("agent", f.peer), &root)
			done <- result{out, err}
		}()
	}
	f.waitRunLock(t, ctx, pid, 2)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	got := map[uuid.UUID]int{}
	for range 2 {
		result := <-done
		if result.err != nil || len(result.out.RunInputs) != 1 || len(result.out.TriggeredRuns) != 1 {
			t.Fatalf("route = %+v", result)
		}
		got[result.out.TriggeredRuns[0].AgentID]++
	}
	if got[f.peer] != 1 || got[f.leader] != 1 {
		t.Fatalf("routes = %v", got)
	}
	rows, err := f.q.ListSquadHandoffs(ctx, db.ListSquadHandoffsParams{WorkspaceID: f.ws, IssueID: f.issue.ID, PageSize: 40})
	if err != nil {
		t.Fatal(err)
	}
	outcomes := map[string]int{}
	for _, row := range rows {
		outcomes[row.Outcome]++
	}
	if outcomes["direct"] != 21 || outcomes["escalated_window_limit"] != 1 || outcomes["leader_intervention"] != 0 {
		t.Fatalf("handoffs = %v", outcomes)
	}
}

func TestSquadPairHandoffCapsAndDurableLeaderReset(t *testing.T) {
	t.Parallel()
	for _, alternate := range []bool{false, true} {
		t.Run(map[bool]string{false: "six same direction legs", true: "three rounds"}[alternate], func(t *testing.T) {
			f := newSquadRoutingFixture(t, "direct_handoff")
			ctx := t.Context()
			clock := statusClock()
			comments := service.NewCommentService(f.pool, f.q, func() time.Time { return clock }, service.CommentHooks{})
			memberBody := mentionRunTarget("agent", f.peer)
			for i := range 5 {
				from, to := f.agent, f.peer
				if alternate && i%2 == 0 {
					from, to = to, from
				}
				f.seedDirectLeg(t, from, to, clock.Add(time.Duration(i-10)*time.Minute))
			}
			sixth, err := f.postSquadComment(ctx, comments, memberBody, nil)
			if err != nil || sixth.TriggeredRuns[0].AgentID != f.peer {
				t.Fatalf("sixth leg = %+v, %v", sixth, err)
			}
			for range 2 {
				clock = clock.Add(time.Second)
				overflow, err := f.postSquadComment(ctx, comments, memberBody, nil)
				if err != nil || overflow.TriggeredRuns[0].AgentID != f.leader {
					t.Fatalf("overflow = %+v, %v", overflow, err)
				}
			}
			clock = clock.Add(time.Second)
			leader, err := comments.CreateWithRouting(ctx, f.ws, f.issue.Identifier, service.Actor{Type: "agent", ID: f.leader}, service.CreateCommentInput{Body: "Intervention"})
			if err != nil || len(leader.TriggeredRuns) != 0 {
				t.Fatalf("leader = %+v, %v", leader, err)
			}
			if err := comments.Delete(ctx, f.ws, leader.Comment.ID, service.Actor{Type: "agent", ID: f.leader}, ""); err != nil {
				t.Fatal(err)
			}
			clock = clock.Add(time.Second)
			reset, err := f.postSquadComment(ctx, comments, memberBody, nil)
			if err != nil || reset.TriggeredRuns[0].AgentID != f.peer {
				t.Fatalf("reset route = %+v, %v", reset, err)
			}
		})
	}
}

func TestSquadMemberCommentReturnsOrWaitsWithAttachment(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"leader_dispatch", "direct_handoff"} {
		t.Run(mode, func(t *testing.T) {
			f := newSquadRoutingFixture(t, mode)
			ctx := t.Context()
			files, err := storage.NewLocal(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			svc := service.NewAttachmentService(f.pool, f.q, files, statusClock, slog.Default())
			actor := service.Actor{Type: "agent", ID: f.agent}
			upload, err := svc.Upload(ctx, f.ws, actor, "evidence.txt", strings.NewReader("result"), 1024)
			if err != nil {
				t.Fatal(err)
			}
			comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{BindAttachments: svc.BindCommentAttachments})
			out, err := f.postSquadComment(ctx, comments, mentionRunTarget("member", f.owner), nil, upload.ID)
			if err != nil || len(out.Comment.Attachments) != 1 || out.Comment.Attachments[0].ID != upload.ID {
				t.Fatalf("member comment = %+v, %v", out, err)
			}
			if mode == "direct_handoff" && len(out.TriggeredRuns) != 0 {
				t.Fatal(out)
			}
			if mode == "leader_dispatch" && (len(out.TriggeredRuns) != 1 || out.TriggeredRuns[0].AgentID != f.leader) {
				t.Fatal(out)
			}
			if mode == "direct_handoff" {
				next, err := f.postSquadComment(ctx, comments, "No next recipient", nil)
				if err != nil || len(next.TriggeredRuns) != 1 || next.TriggeredRuns[0].AgentID != f.leader {
					t.Fatalf("no next = %+v, %v", next, err)
				}
			}
			rows, err := f.q.ListSquadHandoffs(ctx, db.ListSquadHandoffsParams{WorkspaceID: f.ws, IssueID: f.issue.ID, PageSize: 10})
			want := map[string]string{"direct_handoff": "escalated_no_next", "leader_dispatch": "leader_return"}[mode]
			if err != nil || len(rows) != 1 || rows[0].Outcome != want {
				t.Fatalf("handoff = %v, %v", rows, err)
			}
		})
	}
}

func TestSquadMemberFailureEscalatesOnceAndSerializesWithLeaderArchive(t *testing.T) {
	t.Parallel()
	for _, archive := range []bool{false, true} {
		t.Run(map[bool]string{false: "active leader", true: "leader archives first"}[archive], func(t *testing.T) {
			f := newSquadRoutingFixture(t, "leader_dispatch")
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			agent := service.WithMemberActor(ctx, f.owner)
			finish := func() error {
				_, err := f.runs.FinishRun(ctx, f.ws, f.owner, f.source.ID, f.finishRequest("failed", "permanent"))
				return err
			}
			if archive {
				tx, pid := f.lockRunTestRow(t, ctx, "SELECT pg_backend_pid() FROM agents WHERE workspace_id=$1 AND id=$2 FOR UPDATE", f.leader)
				archived := make(chan error, 1)
				go func() { _, err := f.agents.Archive(agent, f.ws, f.leader); archived <- err }()
				f.waitRunLock(t, ctx, pid, 1)
				finished := make(chan error, 1)
				go func() { finished <- finish() }()
				f.waitRunLock(t, ctx, pid, 2)
				if err := tx.Commit(ctx); err != nil {
					t.Fatal(err)
				}
				if err := <-archived; err != nil {
					t.Fatal(err)
				}
				if err := <-finished; err != nil {
					t.Fatal(err)
				}
			} else if err := finish(); err != nil {
				t.Fatal(err)
			}
			if err := finish(); err != nil {
				t.Fatal(err)
			}
			matches := 0
			for _, run := range f.listIssueRuns(t, f.issue.ID) {
				if run.TriggerKind == "squad_escalation" {
					matches++
				}
			}
			issue, err := f.issues.Get(ctx, f.ws, f.issue.Identifier)
			if err != nil {
				t.Fatal(err)
			}
			if archive && (matches != 0 || issue.StatusKey != "todo") || !archive && (matches != 1 || issue.StatusKey != "in_progress") {
				t.Fatalf("got %d escalations, issue status %s", matches, issue.StatusKey)
			}
		})
	}
}

func TestSquadArchiveAndIssueAssignmentFollowWorkspaceLock(t *testing.T) {
	t.Parallel()
	for _, archiveFirst := range []bool{false, true} {
		t.Run(map[bool]string{false: "assignment first", true: "archive first"}[archiveFirst], func(t *testing.T) {
			f := newRunFixture(t)
			squads := service.NewSquadService(f.pool, f.q, statusClock)
			squad := createTestSquad(t, squads, f.ws, f.owner, f.agent, "Archive race", nil)
			issue := f.createRunIssue(t, "todo")
			ctx, cancel := context.WithTimeout(service.WithMemberActor(t.Context(), f.owner), 5*time.Second)
			defer cancel()
			tx, err := f.pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(context.Background())
			var pid int
			if err := tx.QueryRow(ctx, "SELECT pg_backend_pid() FROM workspaces WHERE id=$1 FOR UPDATE", f.ws).Scan(&pid); err != nil {
				t.Fatal(err)
			}
			archived := make(chan error, 1)
			assigned := make(chan error, 1)
			a := func() { _, err := squads.Archive(ctx, f.ws, squad.ID); archived <- err }
			b := func() {
				_, err := f.issues.Update(ctx, f.ws, issue.Identifier, service.IssueInput{Assignee: &service.Actor{Type: "squad", ID: squad.ID}})
				assigned <- err
			}
			if archiveFirst {
				a, b = b, a
			}
			go b()
			f.waitRunLock(t, ctx, pid, 1)
			go a()
			f.waitRunLock(t, ctx, pid, 2)
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			if err := <-archived; err != nil {
				t.Fatal(err)
			}
			err = <-assigned
			if archiveFirst {
				var validation service.ErrValidation
				if !errors.As(err, &validation) {
					t.Fatalf("archive first assignment = %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			saved, err := f.issues.Get(ctx, f.ws, issue.Identifier)
			if err != nil || saved.AssigneeType.String == "squad" || !archiveFirst && saved.AssigneeID.Bytes != f.agent {
				t.Fatalf("assignment = %+v, %v", saved, err)
			}
		})
	}
}
