package service_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

type wakeupRuleFixture struct {
	runFixture
	wakeups *service.WakeupService
	issue   service.Issue
	now     time.Time
	ctx     context.Context
}

func newWakeupRuleFixture(t *testing.T) *wakeupRuleFixture {
	t.Helper()
	f := newRunFixture(t)
	w := &wakeupRuleFixture{runFixture: f, now: statusNow, ctx: service.WithMemberActor(t.Context(), f.owner)}
	w.issue = f.createRunIssue(t, "todo")
	w.wakeups = service.NewWakeupService(f.pool, f.q, f.runs, func() time.Time { return w.now }, nil)
	return w
}

func (f *wakeupRuleFixture) create(t *testing.T, in service.CreateIssueWakeupInput) service.Wakeup {
	t.Helper()
	in.AgentID = &f.agent
	in.Prompt = "Review the result"
	w, err := f.wakeups.CreateForIssue(f.ctx, f.ws, f.issue.Identifier, f.actor, in)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func (f *wakeupRuleFixture) get(t *testing.T, wanted uuid.UUID) service.Wakeup {
	t.Helper()
	rows, err := f.wakeups.ListForIssue(f.ctx, f.ws, f.issue.Identifier)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.ID == wanted {
			return row
		}
	}
	t.Fatalf("missing wakeup %s", wanted)
	return service.Wakeup{}
}

func (f *wakeupRuleFixture) finish(t *testing.T, id uuid.UUID, outcome string) {
	t.Helper()
	f.now = f.now.Add(time.Second)
	if _, err := f.pool.Exec(f.ctx, "UPDATE runs SET status=$3, finished_at=$4 WHERE workspace_id=$1 AND id=$2", f.ws, id, outcome, f.now); err != nil {
		t.Fatal(err)
	}
}

func TestWakeupRuleIssueRunRepeatIgnoresItsRuns(t *testing.T) {
	f := newWakeupRuleFixture(t)
	w := f.create(t, service.CreateIssueWakeupInput{
		Mode: "repeat", MaxFires: new(2),
		Condition: &service.WakeupConditionInput{Type: "run_finished", AgentID: new(f.agent.String()), Outcomes: []string{"failed", "completed"}},
	})
	f.finish(t, f.seedRun(t, f.issue.ID), "cancelled")
	f.wakeups.RunDueOnce(f.ctx)
	if got := f.get(t, w.ID); got.FireCount != 0 {
		t.Fatalf("non-matching outcome fired: %+v", got)
	}
	source := f.seedRun(t, f.issue.ID)
	f.finish(t, source, "failed")
	f.wakeups.RunDueOnce(f.ctx)
	first := f.get(t, w.ID)
	if first.Status != "pending" || first.FireCount != 1 || first.FiredRunID == nil ||
		!strings.Contains(first.Observed, "failed") || !strings.Contains(first.Observed, source.String()) {
		t.Fatalf("first matching run: %+v", first)
	}
	f.finish(t, *first.FiredRunID, "completed")
	f.wakeups.RunDueOnce(f.ctx)
	if got := f.get(t, w.ID); got.FireCount != 1 {
		t.Fatalf("the rule reacted to its own run: %+v", got)
	}
	f.finish(t, f.seedRun(t, f.issue.ID), "completed")
	f.wakeups.RunDueOnce(f.ctx)
	if got := f.get(t, w.ID); got.Status != "fired" || got.FireCount != 2 {
		t.Fatalf("repeat limit was not enforced: %+v", got)
	}
}

func TestWakeupRulePeriodicAndQuietDeadline(t *testing.T) {
	f := newWakeupRuleFixture(t)
	end := f.now.Add(4 * time.Hour)
	periodic := f.create(t, service.CreateIssueWakeupInput{
		FireAt: &end, Condition: &service.WakeupConditionInput{Type: "periodic", IntervalMinutes: 60},
	})
	quiet := f.create(t, service.CreateIssueWakeupInput{
		FireAt: &end, DeadlineAction: "end", Condition: &service.WakeupConditionInput{Type: "member_comment"},
	})
	f.now = f.now.Add(2*time.Hour + time.Minute)
	f.wakeups.RunDueOnce(f.ctx)
	f.wakeups.RunDueOnce(f.ctx)
	if got := f.get(t, periodic.ID); got.Mode != "repeat" || got.MaxFires != 20 || got.FireCount != 1 ||
		got.NextFireAt == nil || !got.NextFireAt.Equal(end.Add(-time.Hour)) {
		t.Fatalf("missed interval slots should collapse: %+v", got)
	}
	f.now = end
	f.wakeups.RunDueOnce(f.ctx)
	for _, id := range []uuid.UUID{periodic.ID, quiet.ID} {
		if got := f.get(t, id); got.Status != "expired" || got.FiredReason != "deadline" {
			t.Fatalf("quiet expiration: %+v", got)
		}
	}
	if got := f.get(t, quiet.ID); got.FiredRunID != nil {
		t.Fatalf("quiet expiration enqueued a run: %+v", got)
	}
}

func TestWakeupRuleEditWakeAndWithdraw(t *testing.T) {
	for _, action := range []string{"cancel", "delete"} {
		t.Run(action, func(t *testing.T) {
			f := newWakeupRuleFixture(t)
			w := f.create(t, service.CreateIssueWakeupInput{DelayMinutes: new(15)})
			if _, err := f.wakeups.Update(f.ctx, f.ws, w.ID, f.actor, service.UpdateWakeupInput{Prompt: new("Updated instruction")}); err != nil {
				t.Fatal(err)
			}
			f.now = f.now.Add(time.Second)
			fired, err := f.wakeups.Update(f.ctx, f.ws, w.ID, f.actor, service.UpdateWakeupInput{WakeNow: true})
			if err != nil || fired.FiredReason != "manual" || fired.FiredRunID == nil || fired.Prompt != "Updated instruction" {
				t.Fatalf("wake now = %+v, %v", fired, err)
			}
			if _, err := f.wakeups.Update(f.ctx, f.ws, w.ID, f.actor, service.UpdateWakeupInput{WakeNow: true}); !errors.Is(err, service.ErrWakeupNotPending) {
				t.Fatalf("second wake now: %v", err)
			}
			if action == "delete" {
				err = f.wakeups.Delete(f.ctx, f.ws, w.ID, f.actor)
			} else {
				_, err = f.wakeups.Update(f.ctx, f.ws, w.ID, f.actor, service.UpdateWakeupInput{Status: new("cancelled")})
			}
			if err != nil {
				t.Fatal(err)
			}
			run, err := f.q.GetRunInternal(f.ctx, db.GetRunInternalParams{WorkspaceID: f.ws, ID: *fired.FiredRunID})
			if err != nil || run.Status != "cancelled" {
				t.Fatalf("withdrawn run = %s, %v", run.Status, err)
			}
			activities, _, err := f.issues.Activities(f.ctx, f.ws, f.issue.Identifier)
			if err != nil {
				t.Fatal(err)
			}
			var actions []string
			for _, activity := range activities {
				if strings.HasPrefix(activity.Action, "wakeup_") {
					actions = append(actions, activity.Action)
				}
			}
			if len(actions) != 2 || actions[0] != "wakeup_added" || actions[1] != "wakeup_removed" {
				t.Fatalf("wakeup activities: %v", actions)
			}
		})
	}
}

func TestWakeupRuleMemberCommentMergesIntoRoutedRun(t *testing.T) {
	f := newWakeupRuleFixture(t)
	issue, err := f.issues.Update(f.ctx, f.ws, f.issue.Identifier, service.IssueInput{
		SetAssignee: true, Assignee: &service.Actor{Type: service.ActorAgent, ID: f.agent},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.issue = issue
	w := f.create(t, service.CreateIssueWakeupInput{Condition: &service.WakeupConditionInput{Type: "member_comment"}})
	f.now = f.now.Add(time.Second)
	comments := service.NewCommentService(f.pool, f.q, func() time.Time { return f.now }, service.CommentHooks{})
	comments.Runs = f.runs
	out, err := comments.CreateWithRouting(f.ctx, f.ws, issue.Identifier, f.actor, service.CreateCommentInput{Body: "One real reply"})
	if err != nil || len(out.TriggeredRuns) != 1 {
		t.Fatalf("comment routing: %+v, %v", out, err)
	}
	f.wakeups.RunDueOnce(f.ctx)
	if got := f.get(t, w.ID); got.FiredRunID == nil || *got.FiredRunID != out.TriggeredRuns[0].ID {
		t.Fatalf("wakeup did not merge into the comment run: %+v", got)
	}
	inputs, err := f.q.ListRunInputs(f.ctx, db.ListRunInputsParams{WorkspaceID: f.ws, RunID: out.TriggeredRuns[0].ID})
	if err != nil || len(inputs) != 2 || !strings.Contains(inputs[1].Body, w.Prompt) {
		t.Fatalf("merged input: %+v, %v", inputs, err)
	}
	if err := f.wakeups.Delete(f.ctx, f.ws, w.ID, f.actor); err != nil {
		t.Fatal(err)
	}
	run, err := f.q.GetRunInternal(f.ctx, db.GetRunInternalParams{WorkspaceID: f.ws, ID: out.TriggeredRuns[0].ID})
	if err != nil || run.Status != "queued" {
		t.Fatalf("the comment run should remain queued: %s, %v", run.Status, err)
	}
}

func TestWakeupRuleIssueFieldsAndPRChecks(t *testing.T) {
	f := newWakeupRuleFixture(t)
	clock := func() time.Time { return f.now }
	f.issues = service.NewIssueService(f.pool, f.q, clock, f.statuses, nil)
	labels := service.NewLabelService(f.pool, f.q, clock)
	label, err := labels.Create(f.ctx, f.ws, f.actor, service.CreateLabelInput{Name: "Ready", Color: "#123456"})
	if err != nil {
		t.Fatal(err)
	}
	assignee := f.create(t, service.CreateIssueWakeupInput{
		Condition: &service.WakeupConditionInput{Type: "issue_assignee", AssigneeType: "member", AssigneeID: new(f.owner.String())},
	})
	labeled := f.create(t, service.CreateIssueWakeupInput{
		Mode: "repeat", MaxFires: new(4), Condition: &service.WakeupConditionInput{Type: "issue_label", LabelID: new(label.ID.String())},
	})
	changed := f.create(t, service.CreateIssueWakeupInput{
		Mode: "repeat", Condition: &service.WakeupConditionInput{Type: "issue_status", Statuses: []string{"blocked"}},
	})
	checks := f.create(t, service.CreateIssueWakeupInput{
		Condition: &service.WakeupConditionInput{Type: "pull_request", PRStates: []string{"checks_finished"}},
	})
	f.now = f.now.Add(time.Second)
	change := func(in service.IssueInput) {
		t.Helper()
		if _, err := f.issues.Update(f.ctx, f.ws, f.issue.Identifier, in); err != nil {
			t.Fatal(err)
		}
		f.now = f.now.Add(time.Second)
	}
	change(service.IssueInput{SetAssignee: true, Assignee: &f.actor, SetLabels: true, LabelIDs: []uuid.UUID{label.ID}})
	change(service.IssueInput{SetLabels: true, LabelIDs: []uuid.UUID{}})
	_, err = f.pool.Exec(f.ctx, `INSERT INTO issue_pull_requests (workspace_id,issue_id,provider,url,ci_status)
		VALUES ($1,$2,'github','https://github.com/example/repo/pull/42','failed')`, f.ws, f.issue.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.wakeups.RunDueOnce(f.ctx)
	for _, rule := range []service.Wakeup{assignee, labeled, checks} {
		if got := f.get(t, rule.ID); got.FireCount != 1 || got.FiredReason != "condition_met" {
			t.Fatalf("condition was missed: %+v", got)
		}
	}
	if got := f.get(t, checks.ID); !strings.Contains(got.Observed, "failed") {
		t.Fatalf("PR check outcome was omitted: %+v", got)
	}

	change(service.IssueInput{StatusKey: new("blocked")})
	f.wakeups.RunDueOnce(f.ctx)
	status := f.get(t, changed.ID)
	if status.FireCount != 1 || status.FiredRunID == nil {
		t.Fatalf("status transition was missed: %+v", status)
	}
	_, err = f.pool.Exec(f.ctx, `UPDATE runs SET wakeup_id=$3 WHERE workspace_id=$1 AND id=$2`, f.ws, *status.FiredRunID, labeled.ID)
	if err != nil {
		t.Fatal(err)
	}
	// A persisted label activity from a run started by this same rule cannot re-arm it.
	changes := []byte(`[{"action":"labels_added","details":{"ids":["` + label.ID.String() + `"]}}]`)
	if err := f.q.InsertIssueActivities(f.ctx, db.InsertIssueActivitiesParams{
		WorkspaceID: f.ws, IssueIds: []uuid.UUID{f.issue.ID}, ActorType: service.ActorAgent,
		ActorID: f.agent, Changes: changes, CreatedAt: f.now, SourceRunID: pgconv.UUID(*status.FiredRunID),
	}); err != nil {
		t.Fatal(err)
	}
	f.wakeups.RunDueOnce(f.ctx)
	if got := f.get(t, labeled.ID); got.FireCount != 1 {
		t.Fatalf("label rule reacted to its own run: %+v", got)
	}
	change(service.IssueInput{SetLabels: true, LabelIDs: []uuid.UUID{label.ID}})
	f.wakeups.RunDueOnce(f.ctx)
	f.wakeups.RunDueOnce(f.ctx)
	if got := f.get(t, labeled.ID); got.FireCount != 2 {
		t.Fatalf("label addition was not consumed exactly once: %+v", got)
	}
}
