package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

type capturedEventCollector struct {
	mu     sync.Mutex
	events []service.Event
}

func (c *capturedEventCollector) Publish(ev service.Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, ev)
}

func (c *capturedEventCollector) snapshot() []service.Event {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]service.Event, len(c.events))
	copy(out, c.events)
	return out
}

func (c *capturedEventCollector) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = nil
}

func TestStartRunAutoAdvancesTodoIssueAndRecordsActivityAndEvents(t *testing.T) {
	f := newRunFixture(t)
	ctx := t.Context()

	collector := &capturedEventCollector{}
	f.runs.SetPublisher(collector)

	existing := f.createRunIssue(t, "in_progress")
	issue := f.createRunIssue(t, "todo")
	runID := f.seedRun(t, issue.ID)
	f.mustClaim(t, runID)
	collector.reset()

	startReq := protocol.StartRunRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation}
	if _, err := f.runs.StartRun(ctx, f.ws, f.owner, runID, startReq); err != nil {
		t.Fatalf("StartRun failed: %v", err)
	}

	got, err := f.issues.Get(ctx, f.ws, issue.Identifier)
	if err != nil {
		t.Fatal(err)
	}
	if got.StatusKey != "in_progress" {
		t.Fatalf("issue status = %q, want in_progress", got.StatusKey)
	}
	if !(got.Position < existing.Position) {
		t.Fatalf("moved issue position %v should be above existing in_progress card %v", got.Position, existing.Position)
	}

	activities, _, err := f.issues.Activities(ctx, f.ws, issue.Identifier)
	if err != nil {
		t.Fatal(err)
	}
	if len(activities) != 2 {
		t.Fatalf("activities len = %d, want 2: %+v", len(activities), activities)
	}
	last := activities[1]
	if last.Action != "status_changed" || last.ActorType != service.ActorAgent || last.ActorID != f.agent {
		t.Fatalf("unexpected auto-advance activity header: %+v", last)
	}
	var details struct {
		From   string                      `json:"from"`
		To     string                      `json:"to"`
		Reason service.IssueActivityReason `json:"reason"`
	}
	if err := json.Unmarshal(last.Details, &details); err != nil {
		t.Fatal(err)
	}
	if details.From != "todo" || details.To != "in_progress" || details.Reason != service.IssueActivityReasonRunStarted {
		t.Fatalf("activity details = %+v, want todo -> in_progress reason=run_started", details)
	}

	events := collector.snapshot()
	var sawRunChanged, sawIssueUpdated, sawActivityCreated bool
	for _, ev := range events {
		switch ev.Type {
		case service.EventRunChanged:
			sawRunChanged = true
		case service.EventIssueUpdated:
			if payload, ok := ev.Value.(service.Issue); ok && payload.ID == issue.ID && payload.StatusKey == "in_progress" {
				sawIssueUpdated = true
			}
		case service.EventActivityCreated:
			if id, ok := ev.Value.(uuid.UUID); ok && id == issue.ID {
				sawActivityCreated = true
			}
		}
	}
	if !sawRunChanged || !sawIssueUpdated || !sawActivityCreated {
		t.Fatalf("missing expected events: runChanged=%t issueUpdated=%t activityCreated=%t events=%+v",
			sawRunChanged, sawIssueUpdated, sawActivityCreated, events)
	}

	// Idempotent StartRun replay (e.g. upgrading steerable on an already-running run)
	// must NOT move the issue back to in_progress if a human returned it to todo.
	memberCtx := service.WithMemberActor(ctx, f.owner)
	if _, err := f.issues.Move(memberCtx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "todo"}); err != nil {
		t.Fatal(err)
	}
	startReq.Steerable = true
	if _, err := f.runs.StartRun(ctx, f.ws, f.owner, runID, startReq); err != nil {
		t.Fatalf("second StartRun failed: %v", err)
	}
	afterReplay, err := f.issues.Get(ctx, f.ws, issue.Identifier)
	if err != nil {
		t.Fatal(err)
	}
	if afterReplay.StatusKey != "todo" {
		t.Fatalf("replay StartRun unexpectedly moved issue to %q", afterReplay.StatusKey)
	}
}

func TestStartRunAutoAdvanceRebalancesInProgressColumnWhenNeeded(t *testing.T) {
	f := newRunFixture(t)
	ctx := t.Context()

	collector := &capturedEventCollector{}
	f.runs.SetPublisher(collector)

	topCard := f.createRunIssue(t, "in_progress")
	if _, err := f.pool.Exec(ctx, "UPDATE issues SET position=-1e100 WHERE workspace_id=$1 AND id=$2", f.ws, topCard.ID); err != nil {
		t.Fatal(err)
	}
	issue := f.createRunIssue(t, "todo")
	runID := f.seedRun(t, issue.ID)
	f.mustClaim(t, runID)
	collector.reset()

	if _, err := f.runs.StartRun(ctx, f.ws, f.owner, runID, protocol.StartRunRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation}); err != nil {
		t.Fatal(err)
	}
	moved, err := f.issues.Get(ctx, f.ws, issue.Identifier)
	if err != nil || moved.StatusKey != "in_progress" || moved.Position != 0 {
		t.Fatalf("rebalanced moved issue = %+v, %v", moved, err)
	}
	reloadedTop, err := f.issues.Get(ctx, f.ws, topCard.Identifier)
	if err != nil || reloadedTop.Position != 1024 {
		t.Fatalf("rebalanced existing card = %+v, %v", reloadedTop, err)
	}
	var sawPositionsChanged bool
	for _, ev := range collector.snapshot() {
		if ev.Type == service.EventIssuePositionsChanged && ev.Value == "in_progress" {
			sawPositionsChanged = true
		}
	}
	if !sawPositionsChanged {
		t.Fatalf("expected EventIssuePositionsChanged for in_progress, got %+v", collector.snapshot())
	}
}

func TestStartRunAutoAdvanceSkipsGuestSquadRun(t *testing.T) {
	f := newRunFixture(t)
	ctx := t.Context()

	squads := service.NewSquadService(f.pool, f.q, statusClock)
	guestSquad := createTestSquad(t, squads, f.ws, f.owner, f.agent, "GuestSquad", nil)
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title:       new("Member-owned issue"),
		StatusKey:   new("todo"),
		SetAssignee: true,
		Assignee:    &f.actor,
	})
	if err != nil {
		t.Fatal(err)
	}
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	comments.Runs = f.runs
	created, err := comments.CreateWithRouting(ctx, f.ws, issue.Identifier, f.actor, service.CreateCommentInput{
		Body: mentionRunTarget("squad", guestSquad.ID) + " please advise",
	})
	if err != nil || len(created.TriggeredRuns) != 1 || !created.TriggeredRuns[0].IsGuest {
		t.Fatalf("guest comment trigger = %+v, %v", created, err)
	}

	bundle := f.mustClaim(t, created.TriggeredRuns[0].ID)
	if !bundle.Run.IsGuest {
		t.Fatalf("expected guest run, got %+v", bundle.Run)
	}
	if _, err := f.runs.StartRun(ctx, f.ws, f.owner, bundle.Run.ID, protocol.StartRunRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation}); err != nil {
		t.Fatal(err)
	}
	after, err := f.issues.Get(ctx, f.ws, issue.Identifier)
	if err != nil {
		t.Fatal(err)
	}
	if after.StatusKey != "todo" {
		t.Fatalf("guest run moved issue status to %q, want todo", after.StatusKey)
	}
}

func TestStartRunAutoAdvanceRespectsCustomWorkflowsAndGates(t *testing.T) {
	ctx := t.Context()

	t.Run("custom workflow without in_progress step", func(t *testing.T) {
		f := newRunFixture(t)
		memberCtx := service.WithMemberActor(ctx, f.owner)
		wf := f.create(t, workflowInput("Simple")) // todo -> done -> cancelled (no in_progress)
		projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
		proj, err := projects.Create(memberCtx, f.ws, f.owner, service.ProjectInput{Name: new("Simple Project")})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.SwitchProjectWorkflow(memberCtx, f.ws, proj.ID, "owner", &wf.ID, nil); err != nil {
			t.Fatal(err)
		}
		projID := pgconv.UUID(proj.ID)
		issue, err := f.issues.Create(memberCtx, f.ws, f.actor, service.IssueInput{
			Title:     new("No in_progress"),
			StatusKey: new("todo"),
			ProjectID: &projID,
		})
		if err != nil {
			t.Fatal(err)
		}
		runID := f.seedRun(t, issue.ID)
		f.mustClaim(t, runID)
		if _, err := f.runs.StartRun(ctx, f.ws, f.owner, runID, protocol.StartRunRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation}); err != nil {
			t.Fatal(err)
		}
		after, err := f.issues.Get(ctx, f.ws, issue.Identifier)
		if err != nil || after.StatusKey != "todo" {
			t.Fatalf("custom workflow issue status = %q, %v; want todo", after.StatusKey, err)
		}
	})

	t.Run("in_progress step with explicit handler is not bypassed", func(t *testing.T) {
		f := newRunFixture(t)
		memberCtx := service.WithMemberActor(ctx, f.owner)
		handlerAgent := createSquadAgent(t, f.agents, f.ws, f.owner, "StepHandler")
		in := workflowInput("Guarded Handler", "in_progress")
		for i := range in.Steps {
			if in.Steps[i].StatusKey == "in_progress" {
				in.Steps[i].Handler = service.StepHandler{Type: service.ActorAgent, ID: &handlerAgent.ID}
			}
		}
		wf := f.create(t, in)
		projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
		proj, err := projects.Create(memberCtx, f.ws, f.owner, service.ProjectInput{Name: new("Handler Project")})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.SwitchProjectWorkflow(memberCtx, f.ws, proj.ID, "owner", &wf.ID, nil); err != nil {
			t.Fatal(err)
		}
		projID := pgconv.UUID(proj.ID)
		issue, err := f.issues.Create(memberCtx, f.ws, f.actor, service.IssueInput{
			Title:     new("Handler step"),
			StatusKey: new("todo"),
			ProjectID: &projID,
		})
		if err != nil {
			t.Fatal(err)
		}
		runID := f.seedRun(t, issue.ID)
		f.mustClaim(t, runID)
		if _, err := f.runs.StartRun(ctx, f.ws, f.owner, runID, protocol.StartRunRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation}); err != nil {
			t.Fatal(err)
		}
		after, err := f.issues.Get(ctx, f.ws, issue.Identifier)
		if err != nil || after.StatusKey != "todo" {
			t.Fatalf("handled in_progress issue status = %q, %v; want todo", after.StatusKey, err)
		}
	})

	t.Run("in_progress step with requires_review is not bypassed", func(t *testing.T) {
		f := newRunFixture(t)
		memberCtx := service.WithMemberActor(ctx, f.owner)
		in := workflowInput("Reviewed InProgress", "in_progress")
		for i := range in.Steps {
			if in.Steps[i].StatusKey == "in_progress" {
				in.Steps[i].RequiresReview = true
				in.Steps[i].Handler = service.StepHandler{Type: service.ActorMember, ID: &f.owner}
			}
		}
		wf := f.create(t, in)
		projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
		proj, err := projects.Create(memberCtx, f.ws, f.owner, service.ProjectInput{Name: new("Review Project")})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.SwitchProjectWorkflow(memberCtx, f.ws, proj.ID, "owner", &wf.ID, nil); err != nil {
			t.Fatal(err)
		}
		projID := pgconv.UUID(proj.ID)
		issue, err := f.issues.Create(memberCtx, f.ws, f.actor, service.IssueInput{
			Title:     new("Reviewed step"),
			StatusKey: new("todo"),
			ProjectID: &projID,
		})
		if err != nil {
			t.Fatal(err)
		}
		runID := f.seedRun(t, issue.ID)
		f.mustClaim(t, runID)
		if _, err := f.runs.StartRun(ctx, f.ws, f.owner, runID, protocol.StartRunRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation}); err != nil {
			t.Fatal(err)
		}
		after, err := f.issues.Get(ctx, f.ws, issue.Identifier)
		if err != nil || after.StatusKey != "todo" {
			t.Fatalf("reviewed in_progress issue status = %q, %v; want todo", after.StatusKey, err)
		}
	})

	t.Run("workflow-step run does not auto-advance", func(t *testing.T) {
		f := newRunFixture(t)
		memberCtx := service.WithMemberActor(ctx, f.owner)
		in := workflowInput("Todo Bound", "in_progress")
		for i := range in.Steps {
			if in.Steps[i].StatusKey == "todo" {
				in.Steps[i].Handler = service.StepHandler{Type: service.ActorAgent, ID: &f.agent}
			}
		}
		wf := f.create(t, in)
		projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
		proj, err := projects.Create(memberCtx, f.ws, f.owner, service.ProjectInput{Name: new("Bound Project")})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.SwitchProjectWorkflow(memberCtx, f.ws, proj.ID, "owner", &wf.ID, nil); err != nil {
			t.Fatal(err)
		}
		projID := pgconv.UUID(proj.ID)
		issue, err := f.issues.Create(memberCtx, f.ws, f.actor, service.IssueInput{
			Title:     new("Todo workflow bound"),
			StatusKey: new("todo"),
			ProjectID: &projID,
		})
		if err != nil {
			t.Fatal(err)
		}
		bundle := f.claimCollaborationRun(t)
		if bundle.WorkflowStep == nil || bundle.WorkflowStep.StatusKey != "todo" {
			t.Fatalf("expected workflow_step=todo, got %+v", bundle.WorkflowStep)
		}
		if _, err := f.runs.StartRun(ctx, f.ws, f.owner, bundle.Run.ID, protocol.StartRunRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation}); err != nil {
			t.Fatal(err)
		}
		after, err := f.issues.Get(ctx, f.ws, issue.Identifier)
		if err != nil || after.StatusKey != "todo" {
			t.Fatalf("workflow-step bound issue status = %q, %v; want todo", after.StatusKey, err)
		}
	})
}

func TestStartRunAutoAdvanceDoesNotMoveNonTodoStatuses(t *testing.T) {
	for _, status := range []string{"in_review", "done", "backlog", "in_progress"} {
		t.Run(status, func(t *testing.T) {
			f := newRunFixture(t)
			ctx := t.Context()
			issue := f.createRunIssue(t, status)
			runID := f.seedRun(t, issue.ID)
			f.mustClaim(t, runID)
			if _, err := f.runs.StartRun(ctx, f.ws, f.owner, runID, protocol.StartRunRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation}); err != nil {
				t.Fatal(err)
			}
			after, err := f.issues.Get(ctx, f.ws, issue.Identifier)
			if err != nil {
				t.Fatal(err)
			}
			if after.StatusKey != status {
				t.Fatalf("issue in %q moved to %q on StartRun", status, after.StatusKey)
			}
			activities, _, err := f.issues.Activities(ctx, f.ws, issue.Identifier)
			if err != nil {
				t.Fatal(err)
			}
			for _, a := range activities {
				if strings.Contains(string(a.Details), string(service.IssueActivityReasonRunStarted)) {
					t.Fatalf("unexpected run_started activity for %q issue: %+v", status, a)
				}
			}
		})
	}
}

func TestCommentAutoAssignUnassignedIssue(t *testing.T) {
	t.Run("member @squad on unassigned todo sets squad assignee and dispatches owner leader", func(t *testing.T) {
		f := newRunFixture(t)
		ctx := t.Context()
		squads := service.NewSquadService(f.pool, f.q, statusClock)
		squad := createTestSquad(t, squads, f.ws, f.owner, f.agent, "CoreSquad", nil)
		otherAgent := createSquadAgent(t, f.agents, f.ws, f.owner, "Helper")

		comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
		comments.Runs = f.runs
		collector := &capturedEventCollector{}
		comments.SetPublisher(collector)

		issue := f.createRunIssue(t, "todo")
		// Mention both an agent (first) and a squad (second); squad must be preferred.
		body := mentionRunTarget("agent", otherAgent.ID) + " " + mentionRunTarget("squad", squad.ID) + " please own this"
		res, err := comments.CreateWithRouting(ctx, f.ws, issue.Identifier, f.actor, service.CreateCommentInput{Body: body})
		if err != nil {
			t.Fatal(err)
		}

		updated, err := f.issues.Get(ctx, f.ws, issue.Identifier)
		if err != nil {
			t.Fatal(err)
		}
		if updated.AssigneeType.String != service.ActorSquad || updated.AssigneeID.Bytes != squad.ID {
			t.Fatalf("issue assignee = (%q, %s), want (squad, %s)", updated.AssigneeType.String, updated.AssigneeID.Bytes, squad.ID)
		}

		// Squad leader run should be dispatched as owner (not guest).
		var leaderRunFound bool
		for _, r := range res.TriggeredRuns {
			if r.AgentID == f.agent && r.SquadID.Valid && r.SquadID.Bytes == squad.ID {
				leaderRunFound = true
				if r.IsGuest {
					t.Fatalf("auto-assigned squad leader run should not be guest: %+v", r)
				}
			}
		}
		if !leaderRunFound {
			t.Fatalf("expected leader run for squad %s, got %+v", squad.ID, res.TriggeredRuns)
		}

		activities, _, err := f.issues.Activities(ctx, f.ws, issue.Identifier)
		if err != nil {
			t.Fatal(err)
		}
		var sawAssigneeActivity bool
		for _, a := range activities {
			if a.Action == "assignee_changed" && a.ActorType == service.ActorMember && a.ActorID == f.owner &&
				strings.Contains(string(a.Details), squad.ID.String()) {
				sawAssigneeActivity = true
			}
		}
		if !sawAssigneeActivity {
			t.Fatalf("missing assignee_changed activity for squad %s: %+v", squad.ID, activities)
		}

		var sawIssueUpdated, sawActivityCreated bool
		for _, ev := range collector.snapshot() {
			switch ev.Type {
			case service.EventIssueUpdated:
				if payload, ok := ev.Value.(service.Issue); ok && payload.ID == issue.ID &&
					payload.AssigneeType.String == service.ActorSquad && payload.AssigneeID.Bytes == squad.ID {
					sawIssueUpdated = true
				}
			case service.EventActivityCreated:
				if id, ok := ev.Value.(uuid.UUID); ok && id == issue.ID {
					sawActivityCreated = true
				}
			}
		}
		if !sawIssueUpdated || !sawActivityCreated {
			t.Fatalf("missing realtime events: issueUpdated=%t activityCreated=%t", sawIssueUpdated, sawActivityCreated)
		}
	})

	t.Run("member @agent on unassigned todo sets agent assignee and dispatches agent", func(t *testing.T) {
		f := newRunFixture(t)
		ctx := t.Context()
		secondAgent := createSquadAgent(t, f.agents, f.ws, f.owner, "Second")
		comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
		comments.Runs = f.runs
		collector := &capturedEventCollector{}
		comments.SetPublisher(collector)

		issue := f.createRunIssue(t, "todo")
		body := mentionRunTarget("agent", f.agent) + " " + mentionRunTarget("agent", secondAgent.ID) + " take this"
		res, err := comments.CreateWithRouting(ctx, f.ws, issue.Identifier, f.actor, service.CreateCommentInput{Body: body})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.TriggeredRuns) != 2 {
			t.Fatalf("triggered runs = %+v, want 2", res.TriggeredRuns)
		}

		updated, err := f.issues.Get(ctx, f.ws, issue.Identifier)
		if err != nil {
			t.Fatal(err)
		}
		if updated.AssigneeType.String != service.ActorAgent || updated.AssigneeID.Bytes != f.agent {
			t.Fatalf("issue assignee = (%q, %s), want (agent, %s)", updated.AssigneeType.String, updated.AssigneeID.Bytes, f.agent)
		}

		activities, _, err := f.issues.Activities(ctx, f.ws, issue.Identifier)
		if err != nil {
			t.Fatal(err)
		}
		var sawAssigneeActivity bool
		for _, a := range activities {
			if a.Action == "assignee_changed" && strings.Contains(string(a.Details), f.agent.String()) {
				sawAssigneeActivity = true
			}
		}
		if !sawAssigneeActivity {
			t.Fatalf("missing assignee_changed activity for agent %s: %+v", f.agent, activities)
		}
	})

	t.Run("already-assigned issue keeps existing assignee", func(t *testing.T) {
		f := newRunFixture(t)
		ctx := t.Context()
		otherAgent := createSquadAgent(t, f.agents, f.ws, f.owner, "Other")
		squads := service.NewSquadService(f.pool, f.q, statusClock)
		squad := createTestSquad(t, squads, f.ws, f.owner, f.agent, "MentionedSquad", nil)
		comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
		comments.Runs = f.runs

		issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
			Title:       new("Assigned issue"),
			StatusKey:   new("todo"),
			SetAssignee: true,
			Assignee:    &service.Actor{Type: service.ActorAgent, ID: otherAgent.ID},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := comments.CreateWithRouting(ctx, f.ws, issue.Identifier, f.actor, service.CreateCommentInput{
			Body: mentionRunTarget("squad", squad.ID) + " " + mentionRunTarget("agent", f.agent),
		}); err != nil {
			t.Fatal(err)
		}

		after, err := f.issues.Get(ctx, f.ws, issue.Identifier)
		if err != nil {
			t.Fatal(err)
		}
		if after.AssigneeType.String != service.ActorAgent || after.AssigneeID.Bytes != otherAgent.ID {
			t.Fatalf("existing assignee overwritten: got (%q, %s), want (agent, %s)",
				after.AssigneeType.String, after.AssigneeID.Bytes, otherAgent.ID)
		}
	})

	t.Run("note comment, backlog issue, and agent comments do not auto-assign", func(t *testing.T) {
		f := newRunFixture(t)
		ctx := t.Context()
		squads := service.NewSquadService(f.pool, f.q, statusClock)
		squad := createTestSquad(t, squads, f.ws, f.owner, f.agent, "NoAssignSquad", nil)
		comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
		comments.Runs = f.runs

		todoIssue := f.createRunIssue(t, "todo")
		if _, err := comments.CreateWithRouting(ctx, f.ws, todoIssue.Identifier, f.actor, service.CreateCommentInput{
			Body: "/note " + mentionRunTarget("squad", squad.ID) + " " + mentionRunTarget("agent", f.agent),
		}); err != nil {
			t.Fatal(err)
		}
		gotTodo, err := f.issues.Get(ctx, f.ws, todoIssue.Identifier)
		if err != nil || gotTodo.AssigneeID.Valid {
			t.Fatalf("/note unexpectedly assigned issue: %+v, %v", gotTodo, err)
		}

		// Agent comment on unassigned todo issue must not auto-assign.
		if _, err := comments.CreateWithRouting(ctx, f.ws, todoIssue.Identifier, service.Actor{Type: service.ActorAgent, ID: f.agent}, service.CreateCommentInput{
			Body: mentionRunTarget("squad", squad.ID),
		}); err != nil {
			t.Fatal(err)
		}
		gotTodo, err = f.issues.Get(ctx, f.ws, todoIssue.Identifier)
		if err != nil || gotTodo.AssigneeID.Valid {
			t.Fatalf("agent comment unexpectedly assigned issue: %+v, %v", gotTodo, err)
		}

		backlogIssue := f.createRunIssue(t, "backlog")
		if _, err := comments.CreateWithRouting(ctx, f.ws, backlogIssue.Identifier, f.actor, service.CreateCommentInput{
			Body: mentionRunTarget("squad", squad.ID) + " " + mentionRunTarget("agent", f.agent),
		}); err != nil {
			t.Fatal(err)
		}
		gotBacklog, err := f.issues.Get(ctx, f.ws, backlogIssue.Identifier)
		if err != nil || gotBacklog.AssigneeID.Valid {
			t.Fatalf("backlog comment unexpectedly assigned issue: %+v, %v", gotBacklog, err)
		}
	})
}

func TestCommentSquadAutoAssignSerializesWithSquadArchive(t *testing.T) {
	for _, archiveFirst := range []bool{false, true} {
		t.Run(map[bool]string{false: "comment first", true: "archive first"}[archiveFirst], func(t *testing.T) {
			f := newRunFixture(t)
			squads := service.NewSquadService(f.pool, f.q, statusClock)
			comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
			comments.Runs = f.runs
			squad := createTestSquad(t, squads, f.ws, f.owner, f.agent, "CommentArchiveRace", nil)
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
			commented := make(chan error, 1)
			archiveOp := func() { _, err := squads.Archive(ctx, f.ws, squad.ID); archived <- err }
			commentOp := func() {
				_, err := comments.CreateWithRouting(ctx, f.ws, issue.Identifier, f.actor, service.CreateCommentInput{
					Body: mentionRunTarget("squad", squad.ID) + " please own",
				})
				commented <- err
			}
			if archiveFirst {
				archiveOp, commentOp = commentOp, archiveOp
			}
			go commentOp()
			f.waitRunLock(t, ctx, pid, 1)
			go archiveOp()
			f.waitRunLock(t, ctx, pid, 2)
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			if err := <-archived; err != nil {
				t.Fatal(err)
			}
			err = <-commented
			if archiveFirst {
				var validation service.ErrValidation
				if !errors.As(err, &validation) {
					t.Fatalf("archive-first comment err = %v, want ErrValidation", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			saved, err := f.issues.Get(ctx, f.ws, issue.Identifier)
			if err != nil {
				t.Fatal(err)
			}
			// Whether archive won or comment won, the archived squad must never remain assigned.
			if saved.AssigneeType.String == service.ActorSquad {
				t.Fatalf("issue left assigned to archived squad: %+v", saved)
			}
			if !archiveFirst && saved.AssigneeID.Bytes != f.agent {
				t.Fatalf("comment-first auto-assigned squad should have transferred to leader %s on archive, got %+v", f.agent, saved)
			}
		})
	}
}
