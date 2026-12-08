package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

func createSquadAgent(t *testing.T, agents *service.AgentService, ws, owner uuid.UUID, name string) service.AgentResponse {
	t.Helper()
	agent, err := agents.Create(t.Context(), ws, owner, service.AgentInput{Name: &name})
	if err != nil {
		t.Fatal(err)
	}
	return agent
}

func createTestSquad(t *testing.T, squads *service.SquadService, ws, owner, leader uuid.UUID, name string, members []service.SquadMemberInput) service.SquadResponse {
	t.Helper()
	squad, err := squads.Create(t.Context(), ws, owner, service.SquadInput{Name: &name, LeaderAgentID: &leader, Members: &members})
	if err != nil {
		t.Fatal(err)
	}
	return squad
}

func TestSquadCRUD(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	squads := service.NewSquadService(f.pool, f.q, statusClock)
	peer := createSquadAgent(t, f.agents, f.ws, f.owner, "Peer")
	squad := createTestSquad(t, squads, f.ws, f.owner, f.agent, " Dispatch ", []service.SquadMemberInput{
		{MemberType: "member", MemberID: f.owner, Role: "Reviewer"},
		{MemberType: "agent", MemberID: peer.ID, Role: "Writer"},
	})
	if squad.Name != "Dispatch" || squad.Mode != "leader_dispatch" || len(squad.Members) != 3 ||
		squad.Members[0].Role != "Reviewer" || squad.Members[1].MemberID != peer.ID ||
		squad.Members[2].MemberID != f.agent || !squad.Members[2].IsLeader || squad.Members[2].Position != 2 {
		t.Fatalf("created squad = %+v", squad)
	}
	got, err := squads.Get(ctx, f.ws, squad.ID)
	if err != nil || !slices.Equal(got.Members, squad.Members) {
		t.Fatalf("get squad = %+v, %v", got, err)
	}
	if _, err := squads.Get(ctx, uuid.New(), squad.ID); !errors.Is(err, service.ErrSquadNotFound) {
		t.Fatalf("cross-workspace get = %v", err)
	}
	duplicate := service.SquadInput{Name: new("dispatch"), LeaderAgentID: &f.agent}
	if _, err := squads.Create(ctx, f.ws, f.owner, duplicate); !errors.Is(err, service.ErrSquadNameConflict) {
		t.Fatalf("duplicate create = %v", err)
	}

	explicit := []service.SquadMemberInput{
		{MemberType: "agent", MemberID: f.agent, Role: "Coordinator"},
		{MemberType: "agent", MemberID: peer.ID, Role: "Writer"},
	}
	got, err = squads.Update(ctx, f.ws, squad.ID, service.SquadInput{Members: &explicit})
	if err != nil || !got.Members[0].IsLeader || got.Members[0].Role != "Coordinator" || got.Members[0].Position != 0 {
		t.Fatalf("explicit leader = %+v, %v", got, err)
	}
	remaining := explicit[1:]
	_, err = squads.Update(ctx, f.ws, squad.ID, service.SquadInput{LeaderAgentID: &f.agent, Members: &remaining})
	requireStatusValidation(t, err, "members")
	leader := createSquadAgent(t, f.agents, f.ws, f.owner, "Replacement")
	got, err = squads.Update(ctx, f.ws, squad.ID, service.SquadInput{LeaderAgentID: &leader.ID, Members: &remaining, Mode: new("direct_handoff")})
	if err != nil || got.Mode != "direct_handoff" || got.LeaderAgentID != leader.ID || len(got.Members) != 2 ||
		got.Members[1].MemberID != leader.ID || !got.Members[1].IsLeader || got.Members[1].Position != 1 {
		t.Fatalf("leader replacement = %+v, %v", got, err)
	}
	if _, err := squads.Archive(ctx, f.ws, squad.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := squads.Archive(ctx, f.ws, squad.ID); !errors.Is(err, service.ErrSquadAlreadyArchived) {
		t.Fatalf("repeat archive = %v", err)
	}
	if _, err := squads.Update(ctx, f.ws, squad.ID, service.SquadInput{Name: new("Inactive")}); !errors.Is(err, service.ErrSquadAlreadyArchived) {
		t.Fatalf("update archived squad = %v", err)
	}
	reused, err := squads.Create(ctx, f.ws, f.owner, duplicate)
	if err != nil || reused.ID == squad.ID {
		t.Fatalf("reuse archived name = %+v, %v", reused, err)
	}
	active, err := squads.List(ctx, f.ws, false)
	if err != nil || len(active) != 1 || active[0].ID != reused.ID || len(active[0].Members) != 1 {
		t.Fatalf("list active = %+v, %v", active, err)
	}
	all, err := squads.List(ctx, f.ws, true)
	if err != nil || len(all) != 2 || !slices.ContainsFunc(all, func(row service.SquadResponse) bool {
		return row.ID == squad.ID && row.ArchivedAt != nil && slices.Equal(row.Members, got.Members)
	}) {
		t.Fatalf("list including archive = %+v, %v", all, err)
	}
}

func TestSquadValidation(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()
	squads := service.NewSquadService(f.pool, f.q, statusClock)
	otherUser := createWorkspaceUser(t, f.q, "other-squad-owner@example.com")
	other, err := service.NewWorkspaceService(f.pool, f.q, statusClock).Create(ctx, otherUser, service.CreateWorkspaceInput{Name: "Other", Slug: "other-squad"})
	if err != nil {
		t.Fatal(err)
	}
	foreign := createSquadAgent(t, f.agents, other.ID, otherUser, "Foreign")
	archived := createSquadAgent(t, f.agents, f.ws, f.owner, "Archived")
	if _, err := f.agents.Archive(ctx, f.ws, archived.ID); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, field string
		change      func(*service.SquadInput)
	}{
		{"blank name", "name", func(in *service.SquadInput) { in.Name = new(" ") }},
		{"long name", "name", func(in *service.SquadInput) { in.Name = new(strings.Repeat("队", 65)) }},
		{"long description", "description", func(in *service.SquadInput) { in.Description = new(strings.Repeat("队", 501)) }},
		{"long instructions", "instructions", func(in *service.SquadInput) { in.Instructions = new(strings.Repeat("队", 32001)) }},
		{"invalid mode", "mode", func(in *service.SquadInput) { in.Mode = new("unknown") }},
		{"missing leader", "leader_agent_id", func(in *service.SquadInput) { in.LeaderAgentID = nil }},
		{"archived leader", "leader_agent_id", func(in *service.SquadInput) { in.LeaderAgentID = &archived.ID }},
		{"foreign leader", "leader_agent_id", func(in *service.SquadInput) { in.LeaderAgentID = &foreign.ID }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := service.SquadInput{Name: new("Invalid squad"), LeaderAgentID: &f.agent}
			tc.change(&in)
			_, err := squads.Create(ctx, f.ws, f.owner, in)
			requireStatusValidation(t, err, tc.field)
		})
	}
	squad := createTestSquad(t, squads, f.ws, f.owner, f.agent, "Valid squad", nil)
	leader := service.SquadMemberInput{MemberType: "agent", MemberID: f.agent}
	for _, tc := range []struct {
		name    string
		members []service.SquadMemberInput
	}{
		{"duplicate member", []service.SquadMemberInput{leader, leader}},
		{"foreign member", []service.SquadMemberInput{{MemberType: "member", MemberID: otherUser}, leader}},
		{"foreign agent", []service.SquadMemberInput{{MemberType: "agent", MemberID: foreign.ID}, leader}},
		{"archived agent", []service.SquadMemberInput{{MemberType: "agent", MemberID: archived.ID}, leader}},
		{"long role", []service.SquadMemberInput{{MemberType: "agent", MemberID: f.agent, Role: strings.Repeat("队", 501)}}},
		{"null in role", []service.SquadMemberInput{{MemberType: "agent", MemberID: f.agent, Role: "x\x00y"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := squads.Create(ctx, f.ws, f.owner, service.SquadInput{Name: new("Invalid squad"), LeaderAgentID: &f.agent, Members: &tc.members})
			requireStatusValidation(t, err, "members")
			_, err = squads.Update(ctx, f.ws, squad.ID, service.SquadInput{Members: &tc.members})
			requireStatusValidation(t, err, "members")
		})
	}
	_, err = squads.Update(ctx, f.ws, squad.ID, service.SquadInput{LeaderAgentID: &archived.ID, Members: new([]service.SquadMemberInput{})})
	requireStatusValidation(t, err, "leader_agent_id")
}

func seedSquadRun(t *testing.T, f runFixture, issue, squad, agent uuid.UUID, status string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := f.pool.QueryRow(t.Context(), `
		INSERT INTO runs (workspace_id, issue_id, squad_id, agent_id, runtime_id, trigger_kind, triggered_by_type, triggered_by_id, status, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, 'squad_dispatch', 'member', $6, $7, $8, $8) RETURNING id`,
		f.ws, issue, squad, agent, f.claim.RuntimeID, f.owner, status, statusClock()).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func assertSquadRun(t *testing.T, f runFixture, id uuid.UUID, status string, squad *uuid.UUID) {
	t.Helper()
	var gotStatus string
	var gotSquad *uuid.UUID
	err := f.pool.QueryRow(t.Context(), "SELECT status, squad_id FROM runs WHERE workspace_id = $1 AND id = $2", f.ws, id).Scan(&gotStatus, &gotSquad)
	if err != nil || gotStatus != status || (gotSquad == nil) != (squad == nil) || squad != nil && *gotSquad != *squad {
		t.Fatalf("run %s = (%s, %v), %v, want (%s, %v)", id, gotStatus, gotSquad, err, status, squad)
	}
}

func TestSquadUpdateFencesClaimForEvictedMember(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx, cancel := context.WithTimeout(service.WithMemberActor(t.Context(), f.owner), 5*time.Second)
	defer cancel()
	squads := service.NewSquadService(f.pool, f.q, statusClock)
	squads.Runs = f.runs
	peer := createSquadAgent(t, f.agents, f.ws, f.owner, "New leader")
	squad := createTestSquad(t, squads, f.ws, f.owner, peer.ID, "Dispatch", []service.SquadMemberInput{{MemberType: "agent", MemberID: f.agent}})
	issue := f.createRunIssue(t, "todo")
	evicted := seedSquadRun(t, f, issue.ID, squad.ID, f.agent, "queued")
	retained := seedSquadRun(t, f, issue.ID, squad.ID, peer.ID, "queued")
	seedSquadInput(t, f, evicted, "initial_comment")
	seedSquadInput(t, f, evicted, "coalesced_comment")
	var events []service.Event
	f.runs.SetPublisher(runClaimObserver(func(event service.Event) { events = append(events, event) }))
	holder, pid := f.lockRunTestRow(t, ctx, "SELECT pg_backend_pid() FROM runs WHERE workspace_id = $1 AND id = $2 FOR UPDATE", evicted)
	updated := make(chan error, 1)
	go func() {
		members := []service.SquadMemberInput{{MemberType: "agent", MemberID: peer.ID}}
		_, err := squads.Update(ctx, f.ws, squad.ID, service.SquadInput{Members: &members})
		updated <- err
	}()
	f.waitRunLock(t, ctx, pid, 1)
	claim := f.claimAsync(ctx)
	f.waitRunLock(t, ctx, pid, 2)
	if err := holder.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-updated; err != nil {
		t.Fatal(err)
	}
	if result := <-claim; result.err != nil || result.bundle != nil {
		t.Fatalf("claim after eviction = %+v, %v", result.bundle, result.err)
	}
	assertSquadRun(t, f, evicted, "cancelled", &squad.ID)
	assertSquadRun(t, f, retained, "queued", &squad.ID)
	assertSquadInputFailures(t, f, evicted, "squad_member_removed", 2)
	if len(events) != 3 || events[0].Type != service.EventRunChanged || events[0].Value.(service.RunChanged).ID != evicted {
		t.Fatalf("cancellation events = %+v", events)
	}
	for _, event := range events[1:] {
		if event.Type != service.EventRunInputChanged || event.Value.(service.RunInputChanged).FailureReason != "squad_member_removed" {
			t.Fatalf("input failure event = %+v", event)
		}
	}
}

func squadReviewInput(name string, squadID uuid.UUID) service.WorkflowInput {
	in := workflowInput(name, "in_review")
	in.Steps[3].Handler = service.StepHandler{Type: "squad", ID: &squadID}
	return in
}

func assertSquadReviewHandler(t *testing.T, workflow service.Workflow, kind string, id *uuid.UUID) {
	t.Helper()
	i := slices.IndexFunc(workflow.Steps, func(step service.Step) bool { return step.StatusKey == "in_review" })
	if i < 0 {
		t.Fatalf("missing in_review step in %+v", workflow)
	}
	handler := workflow.Steps[i].Handler
	if handler.Type != kind || (handler.ID == nil) != (id == nil) || id != nil && *handler.ID != *id {
		t.Fatalf("review handler = %+v, want %s %v", handler, kind, id)
	}
}

func assignIssueToSquad(t *testing.T, f runFixture, issue, squad uuid.UUID) {
	t.Helper()
	if _, err := f.pool.Exec(t.Context(), "UPDATE issues SET assignee_type = 'squad', assignee_id = $3 WHERE workspace_id = $1 AND id = $2", f.ws, issue, squad); err != nil {
		t.Fatal(err)
	}
}

func TestSquadArchiveTransfersReferencesAndFencesRuns(t *testing.T) {
	t.Parallel()
	for _, active := range []bool{true, false} {
		name := "active leader"
		if !active {
			name = "archived leader"
		}
		t.Run(name, func(t *testing.T) {
			f := newRunFixture(t)
			ctx := service.WithMemberActor(t.Context(), f.owner)
			squads := service.NewSquadService(f.pool, f.q, statusClock)
			squads.Runs = f.runs
			peer := createSquadAgent(t, f.agents, f.ws, f.owner, "Peer")
			squad := createTestSquad(t, squads, f.ws, f.owner, f.agent, "Dispatch", []service.SquadMemberInput{{MemberType: "agent", MemberID: peer.ID}})
			workflow := f.create(t, squadReviewInput("Review", squad.ID))
			issue := f.createRunIssue(t, "todo")
			assignIssueToSquad(t, f, issue.ID, squad.ID)
			if !active {
				if _, err := f.agents.Archive(ctx, f.ws, f.agent); err != nil {
					t.Fatal(err)
				}
			}
			leaderRun := seedSquadRun(t, f, issue.ID, squad.ID, f.agent, "queued")
			peerRun := seedSquadRun(t, f, issue.ID, squad.ID, peer.ID, "queued")
			running := seedSquadRun(t, f, issue.ID, squad.ID, peer.ID, "running")

			seedSquadInput(t, f, peerRun, "initial_comment")
			seedSquadInput(t, f, peerRun, "coalesced_comment")
			var events []string
			publisher := runClaimObserver(func(event service.Event) { events = append(events, event.Type) })
			squads.SetPublisher(publisher)
			f.runs.SetPublisher(publisher)
			result, err := squads.Archive(ctx, f.ws, squad.ID)
			if err != nil || result.Squad.ArchivedAt == nil || result.TransferredIssues != 1 || result.TransferredWorkflowSteps != 1 {
				t.Fatalf("archive = %+v, %v", result, err)
			}
			workflow, err = f.Get(ctx, f.ws, workflow.ID)
			if err != nil {
				t.Fatal(err)
			}
			issueRow, err := f.q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: f.ws, ID: issue.ID})
			if err != nil {
				t.Fatal(err)
			}
			if active {
				assertSquadReviewHandler(t, workflow, "agent", &f.agent)
				if issueRow.AssigneeType.String != "agent" || !issueRow.AssigneeID.Valid || issueRow.AssigneeID.Bytes != f.agent {
					t.Fatalf("transferred issue = %+v", issueRow)
				}
				assertSquadRun(t, f, leaderRun, "queued", nil)
			} else {
				assertSquadReviewHandler(t, workflow, "none", nil)
				if issueRow.AssigneeType.Valid || issueRow.AssigneeID.Valid {
					t.Fatalf("cleared issue = %+v", issueRow)
				}
				assertSquadRun(t, f, leaderRun, "cancelled", &squad.ID)
			}
			assertSquadRun(t, f, peerRun, "cancelled", &squad.ID)
			assertSquadInputFailures(t, f, peerRun, "squad_archived", 2)
			assertSquadRun(t, f, running, "running", &squad.ID)
			var count int
			if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM runs WHERE workspace_id = $1 AND issue_id = $2", f.ws, issue.ID).Scan(&count); err != nil || count != 3 {
				t.Fatalf("run count = %d, %v, want 3 existing runs", count, err)
			}
			activities, err := f.q.ListIssueActivities(ctx, db.ListIssueActivitiesParams{WorkspaceID: f.ws, IssueID: issue.ID, PageSize: 10})
			if err != nil {
				t.Fatal(err)
			}
			i := slices.IndexFunc(activities, func(activity db.IssueActivity) bool { return activity.Action == "assignee_changed" })
			if i < 0 {
				t.Fatalf("assignee change missing in %+v", activities)
			}
			var details struct {
				From, To *service.Actor
				Reason   service.IssueActivityReason
				FromName string `json:"from_name"`
				ToName   string `json:"to_name"`
			}
			wantFrom := service.Actor{Type: "squad", ID: squad.ID}
			wantTo := service.Actor{Type: "agent", ID: f.agent}
			activity := activities[i]
			if err := json.Unmarshal(activity.Details, &details); err != nil || details.Reason != service.IssueActivityReasonSquadArchived ||
				details.From == nil || *details.From != wantFrom || (details.To != nil) != active ||
				active && *details.To != wantTo || details.FromName != squad.Name || active && details.ToName != "Runner" ||
				!active && details.ToName != "" || activity.ActorID != f.owner || activity.ActorType != "member" {
				t.Fatalf("archival activity = %s, %v", activity.Details, err)
			}
			wantEvents := []string{service.EventSquadChanged, service.EventWorkflowChanged, service.EventIssueUpdated, service.EventActivityCreated, service.EventRunChanged, service.EventRunInputChanged, service.EventRunInputChanged, service.EventRunChanged}
			slices.Sort(events)
			slices.Sort(wantEvents)
			if !slices.Equal(events, wantEvents) {
				t.Fatalf("archive events = %v, want %v", events, wantEvents)
			}
		})
	}
}

func TestSquadArchiveSerializesWithWorkflowUpdate(t *testing.T) {
	t.Parallel()
	for _, archiveFirst := range []bool{true, false} {
		name := "workflow update wins"
		if archiveFirst {
			name = "archive wins"
		}
		t.Run(name, func(t *testing.T) {
			f := newRunFixture(t)
			ctx, cancel := context.WithTimeout(service.WithMemberActor(t.Context(), f.owner), 5*time.Second)
			defer cancel()
			squads := service.NewSquadService(f.pool, f.q, statusClock)
			squad := createTestSquad(t, squads, f.ws, f.owner, f.agent, "Dispatch", nil)
			workflow := f.create(t, workflowInput("Review", "in_review"))
			holder, pid := f.lockRunTestRow(t, ctx, "SELECT pg_backend_pid() FROM squads WHERE workspace_id = $1 AND id = $2 FOR UPDATE", squad.ID)
			archiveDone, updateDone := make(chan error, 1), make(chan error, 1)
			archive := func() {
				go func() {
					_, err := squads.Archive(ctx, f.ws, squad.ID)
					archiveDone <- err
				}()
			}
			update := func() {
				go func() {
					_, err := f.Update(ctx, f.ws, workflow.ID, squadReviewInput(workflow.Name, squad.ID))
					updateDone <- err
				}()
			}
			first, second := archive, update
			if !archiveFirst {
				first, second = update, archive
			}
			first()
			f.waitRunLock(t, ctx, pid, 1)
			second()
			f.waitRunLock(t, ctx, pid, 2)
			if err := holder.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			if err := <-archiveDone; err != nil {
				t.Fatal(err)
			}
			err := <-updateDone
			if archiveFirst {
				requireStatusValidation(t, err, "steps[3].handler_id")
			} else if err != nil {
				t.Fatal(err)
			}
			stored, err := f.Get(ctx, f.ws, workflow.ID)
			if err != nil {
				t.Fatal(err)
			}
			if archiveFirst {
				assertSquadReviewHandler(t, stored, "none", nil)
			} else {
				assertSquadReviewHandler(t, stored, "agent", &f.agent)
			}
		})
	}
}

func TestSquadArchiveWaitsForConcurrentLeaderArchive(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx, cancel := context.WithTimeout(service.WithMemberActor(t.Context(), f.owner), 5*time.Second)
	defer cancel()
	squads := service.NewSquadService(f.pool, f.q, statusClock)
	squad := createTestSquad(t, squads, f.ws, f.owner, f.agent, "Dispatch", nil)
	workflow := f.create(t, squadReviewInput("Review", squad.ID))
	holder, pid := f.lockRunTestRow(t, ctx, "SELECT pg_backend_pid() FROM agents WHERE workspace_id = $1 AND id = $2 FOR UPDATE", f.agent)
	agentDone, squadDone := make(chan error, 1), make(chan error, 1)
	go func() {
		_, err := f.agents.Archive(ctx, f.ws, f.agent)
		agentDone <- err
	}()
	f.waitRunLock(t, ctx, pid, 1)
	go func() {
		_, err := squads.Archive(ctx, f.ws, squad.ID)
		squadDone <- err
	}()
	f.waitRunLock(t, ctx, pid, 2)
	if err := holder.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-agentDone; err != nil {
		t.Fatal(err)
	}
	if err := <-squadDone; err != nil {
		t.Fatal(err)
	}
	stored, err := f.Get(ctx, f.ws, workflow.ID)
	if err != nil {
		t.Fatal(err)
	}
	assertSquadReviewHandler(t, stored, "none", nil)
}

func TestSquadOwnedIssueEditsDoNotWaitForWorkspaceLock(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx, cancel := context.WithTimeout(service.WithMemberActor(t.Context(), f.owner), 5*time.Second)
	defer cancel()
	squads := service.NewSquadService(f.pool, f.q, statusClock)
	squad := createTestSquad(t, squads, f.ws, f.owner, f.agent, "Owners", nil)
	issue := f.createRunIssue(t, "todo")
	assignIssueToSquad(t, f, issue.ID, squad.ID)
	holder, _ := f.lockRunTestRow(t, ctx, "SELECT pg_backend_pid() FROM workspaces WHERE id = $1 AND id = $2 FOR UPDATE", f.ws)
	defer holder.Rollback(ctx)
	updated, err := f.issues.Update(ctx, f.ws, issue.Identifier, service.IssueInput{Title: new("Edited")})
	if err != nil || updated.Title != "Edited" {
		t.Fatalf("title edit with workspace locked = %+v, %v", updated, err)
	}
	updated, err = f.issues.Update(ctx, f.ws, issue.Identifier, service.IssueInput{
		Description: new("Updated description"), DescriptionAttachmentIDs: []uuid.UUID{}, Revision: &updated.Revision,
		SetAssignee: true, Assignee: &service.Actor{Type: "squad", ID: squad.ID},
	})
	if err != nil || updated.Description != "Updated description" {
		t.Fatalf("description edit with echoed squad and workspace locked = %+v, %v", updated, err)
	}
}

func seedSquadInput(t *testing.T, f runFixture, run uuid.UUID, kind string) db.RunInput {
	t.Helper()
	input, err := f.q.InsertRunInput(t.Context(), db.InsertRunInputParams{
		WorkspaceID: f.ws, RunID: run, Kind: kind, SourceCommentID: pgconv.UUID(uuid.New()),
		AuthorType: "member", AuthorID: f.owner, Body: kind, Status: "pending", CreatedAt: statusClock(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return input
}

func assertSquadInputFailures(t *testing.T, f runFixture, run uuid.UUID, reason string, count int) {
	t.Helper()
	inputs, err := f.runs.ListInputs(t.Context(), f.ws, run)
	if err != nil {
		t.Fatal(err)
	}
	var failed int
	for _, input := range inputs {
		if input.Status == "failed" && input.FailureReason == reason {
			failed++
		}
	}
	if failed != count {
		t.Fatalf("failed inputs for %s = %+v, want %d with reason %s", run, inputs, count, reason)
	}
}

func TestClaimCompensationUsesCommittedSquadState(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		leader bool
		evict  bool
		reason string
	}{
		{name: "evicted member", evict: true, reason: "squad_member_removed"},
		{name: "archived member", reason: "squad_archived"},
		{name: "archived leader", leader: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRunFixture(t)
			ctx, cancel := context.WithTimeout(service.WithMemberActor(t.Context(), f.owner), 5*time.Second)
			defer cancel()
			squads := service.NewSquadService(f.pool, f.q, statusClock)
			squads.Runs = f.runs
			leader := f.agent
			if !tc.leader {
				leader = createSquadAgent(t, f.agents, f.ws, f.owner, "Leader").ID
			}
			squad := createTestSquad(t, squads, f.ws, f.owner, leader, "Dispatch", []service.SquadMemberInput{{MemberType: "agent", MemberID: f.agent}})
			issue := f.createRunIssue(t, "todo")
			run := seedSquadRun(t, f, issue.ID, squad.ID, f.agent, "queued")
			if _, err := f.pool.Exec(ctx, "UPDATE runs SET is_guest = true WHERE workspace_id = $1 AND id = $2", f.ws, run); err != nil {
				t.Fatal(err)
			}
			bundled := seedSquadInput(t, f, run, "initial_comment")
			pending := seedSquadInput(t, f, run, "steer_comment")
			committed, resume := make(chan struct{}), make(chan struct{})
			var events []service.Event
			f.runs.SetPublisher(runClaimObserver(func(event service.Event) {
				events = append(events, event)
				if change, ok := event.Value.(service.RunChanged); ok && change.ID == run && change.Status == "claimed" {
					close(committed)
					select {
					case <-resume:
					case <-ctx.Done():
					}
				}
			}))
			claimCtx, disconnect := context.WithCancel(ctx)
			defer disconnect()
			claim := f.claimAsync(claimCtx)
			select {
			case <-committed:
			case result := <-claim:
				t.Fatalf("claim ended before commit barrier: %+v", result)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}

			var err error
			if tc.evict {
				members := []service.SquadMemberInput{{MemberType: "agent", MemberID: leader}}
				_, err = squads.Update(ctx, f.ws, squad.ID, service.SquadInput{Members: &members})
			} else {
				_, err = squads.Archive(ctx, f.ws, squad.ID)
			}
			if err != nil {
				t.Fatal(err)
			}
			assertSquadRun(t, f, run, "claimed", &squad.ID)
			var wantErr error
			if tc.evict {
				// A disconnected claimant fails delivery before it can see the changed roster.
				disconnect()
				wantErr = context.Canceled
			}
			close(resume)
			if result := <-claim; !errors.Is(result.err, wantErr) || result.bundle != nil {
				t.Fatalf("claim after squad change = %+v, %v, want %v", result.bundle, result.err, wantErr)
			}
			var tokens, live int
			if err := f.pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE revoked_at IS NULL)
				FROM run_tokens WHERE workspace_id = $1 AND run_id = $2`, f.ws, run).Scan(&tokens, &live); err != nil || tokens != 1 || live != 0 {
				t.Fatalf("claim tokens = %d total, %d live, %v", tokens, live, err)
			}
			if tc.reason != "" {
				assertSquadRun(t, f, run, "cancelled", &squad.ID)
				assertSquadInputFailures(t, f, run, tc.reason, 1)
				if !slices.ContainsFunc(events, func(event service.Event) bool {
					input, ok := event.Value.(service.RunInputChanged)
					return event.Type == service.EventRunInputChanged && ok && input.ID == pending.ID &&
						input.Status == "failed" && input.FailureReason == tc.reason
				}) {
					t.Fatalf("missing compensation input event: %+v", events)
				}
				return
			}
			assertSquadRun(t, f, run, "queued", nil)
			f.runs.SetPublisher(nil)
			reclaimed := f.claimCollaborationRun(t)
			if reclaimed.Run.ID != run || reclaimed.Run.IsGuest || reclaimed.Squad != nil || len(reclaimed.Inputs) != 1 || reclaimed.Inputs[0].ID != bundled.ID {
				t.Fatalf("reclaimed leader bundle = %+v", reclaimed)
			}
		})
	}
}

func TestSquadLeaderChangePreservesMembersAndRetargetsLeaderRoleRuns(t *testing.T) {
	t.Parallel()
	seedKindRun := func(t *testing.T, f runFixture, issue, squad, agent uuid.UUID, kind string, triggerCtx string) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		err := f.pool.QueryRow(t.Context(), `
			INSERT INTO runs (workspace_id, issue_id, squad_id, is_guest, agent_id, runtime_id, trigger_kind, trigger_context, triggered_by_type, triggered_by_id, status, created_at, updated_at)
			VALUES ($1, $2, $3, false, $4, $5, $6, $7::jsonb, 'member', $8, 'queued', $9, $9) RETURNING id`,
			f.ws, issue, squad, agent, f.claim.RuntimeID, kind, triggerCtx, f.owner, statusClock()).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	checkRun := func(t *testing.T, f runFixture, label string, id uuid.UUID, wantStatus string, wantAgent uuid.UUID) {
		t.Helper()
		var gotStatus string
		var gotAgent uuid.UUID
		if err := f.pool.QueryRow(t.Context(), `SELECT status, agent_id FROM runs WHERE workspace_id = $1 AND id = $2`, f.ws, id).Scan(&gotStatus, &gotAgent); err != nil {
			t.Fatal(err)
		}
		if gotStatus != wantStatus || gotAgent != wantAgent {
			t.Errorf("%s: status=%s agent=%s, want status=%s agent=%s", label, gotStatus, gotAgent, wantStatus, wantAgent)
		}
	}

	t.Run("leader_change_retaining_old_leader", func(t *testing.T) {
		f := newRunFixture(t)
		ctx := service.WithMemberActor(t.Context(), f.owner)
		squads := service.NewSquadService(f.pool, f.q, statusClock)
		squads.Runs = f.runs

		oldLeader := f.agent
		newLeader := createSquadAgent(t, f.agents, f.ws, f.owner, "NewLeader").ID
		member := createSquadAgent(t, f.agents, f.ws, f.owner, "Member").ID
		squad := createTestSquad(t, squads, f.ws, f.owner, oldLeader, "Core", []service.SquadMemberInput{
			{MemberType: "agent", MemberID: oldLeader},
			{MemberType: "agent", MemberID: newLeader},
			{MemberType: "agent", MemberID: member},
		})
		issue := f.createRunIssue(t, "todo")
		assignIssueToSquad(t, f, issue.ID, squad.ID)

		oldLeaderOwn := seedKindRun(t, f, issue.ID, squad.ID, oldLeader, "mention", `{}`)
		seedSquadInput(t, f, oldLeaderOwn, "initial_comment")
		newLeaderOwn := seedKindRun(t, f, issue.ID, squad.ID, newLeader, "squad_dispatch", `{}`)
		seedSquadInput(t, f, newLeaderOwn, "initial_comment")
		memberOwn := seedKindRun(t, f, issue.ID, squad.ID, member, "squad_dispatch", `{}`)

		squadAssign := seedKindRun(t, f, issue.ID, squad.ID, oldLeader, "assign", `{}`)
		escalation := seedKindRun(t, f, issue.ID, squad.ID, oldLeader, "squad_escalation", `{}`)
		squadReview := seedKindRun(t, f, issue.ID, squad.ID, oldLeader, "squad_review", `{}`)
		squadSynth := seedKindRun(t, f, issue.ID, squad.ID, oldLeader, "squad_synthesis", `{}`)
		takeoverCtx := `{"identifier":"WOR-9","run_id":"` + uuid.NewString() + `","reason":"failed"}`
		takeover := seedKindRun(t, f, issue.ID, squad.ID, oldLeader, "squad_escalation", takeoverCtx)

		if _, err := squads.Update(ctx, f.ws, squad.ID, service.SquadInput{LeaderAgentID: &newLeader}); err != nil {
			t.Fatal(err)
		}

		checkRun(t, f, "retained old leader personal mention run", oldLeaderOwn, "queued", oldLeader)
		checkRun(t, f, "new leader personal dispatch run", newLeaderOwn, "queued", newLeader)
		checkRun(t, f, "retained member dispatch run", memberOwn, "queued", member)

		checkRun(t, f, "leader-role squad assign run", squadAssign, "queued", newLeader)
		checkRun(t, f, "leader-role escalation run", escalation, "queued", newLeader)
		checkRun(t, f, "leader-role squad review run", squadReview, "queued", newLeader)
		checkRun(t, f, "leader-role squad synthesis run", squadSynth, "queued", newLeader)
		checkRun(t, f, "leader-role child takeover run", takeover, "queued", newLeader)
	})

	t.Run("leader_change_removing_old_leader_and_evicting_member", func(t *testing.T) {
		f := newRunFixture(t)
		ctx := service.WithMemberActor(t.Context(), f.owner)
		squads := service.NewSquadService(f.pool, f.q, statusClock)
		squads.Runs = f.runs

		oldLeader := f.agent
		newLeader := createSquadAgent(t, f.agents, f.ws, f.owner, "NewLeader").ID
		evicted := createSquadAgent(t, f.agents, f.ws, f.owner, "Evicted").ID
		kept := createSquadAgent(t, f.agents, f.ws, f.owner, "Kept").ID
		squad := createTestSquad(t, squads, f.ws, f.owner, oldLeader, "Core", []service.SquadMemberInput{
			{MemberType: "agent", MemberID: oldLeader},
			{MemberType: "agent", MemberID: newLeader},
			{MemberType: "agent", MemberID: evicted},
			{MemberType: "agent", MemberID: kept},
		})
		issue := f.createRunIssue(t, "todo")
		assignIssueToSquad(t, f, issue.ID, squad.ID)

		squadAssign := seedKindRun(t, f, issue.ID, squad.ID, oldLeader, "assign", `{}`)
		squadReview := seedKindRun(t, f, issue.ID, squad.ID, oldLeader, "squad_review", `{}`)
		oldLeaderOwn := seedKindRun(t, f, issue.ID, squad.ID, oldLeader, "mention", `{}`)
		seedSquadInput(t, f, oldLeaderOwn, "initial_comment")
		evictedOwn := seedKindRun(t, f, issue.ID, squad.ID, evicted, "squad_dispatch", `{}`)
		seedSquadInput(t, f, evictedOwn, "initial_comment")
		newLeaderOwn := seedKindRun(t, f, issue.ID, squad.ID, newLeader, "squad_dispatch", `{}`)
		keptOwn := seedKindRun(t, f, issue.ID, squad.ID, kept, "squad_dispatch", `{}`)

		remaining := []service.SquadMemberInput{
			{MemberType: "agent", MemberID: newLeader},
			{MemberType: "agent", MemberID: kept},
		}
		if _, err := squads.Update(ctx, f.ws, squad.ID, service.SquadInput{LeaderAgentID: &newLeader, Members: &remaining}); err != nil {
			t.Fatal(err)
		}

		checkRun(t, f, "leader-role squad assign when old leader removed", squadAssign, "queued", newLeader)
		checkRun(t, f, "leader-role squad review when old leader removed", squadReview, "queued", newLeader)
		checkRun(t, f, "removed old leader personal mention run", oldLeaderOwn, "cancelled", oldLeader)
		assertSquadInputFailures(t, f, oldLeaderOwn, "squad_member_removed", 1)
		checkRun(t, f, "removed member personal dispatch run", evictedOwn, "cancelled", evicted)
		assertSquadInputFailures(t, f, evictedOwn, "squad_member_removed", 1)
		checkRun(t, f, "new leader personal dispatch run", newLeaderOwn, "queued", newLeader)
		checkRun(t, f, "kept member personal dispatch run", keptOwn, "queued", kept)
	})
}
