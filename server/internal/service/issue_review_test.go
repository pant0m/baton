package service_test

import (
	"baton/server/pkg/protocol"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	schema "baton/server/migrations"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

func TestProjectlessIssueUsesDefaultWorkflowReviewWithoutHandoff(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	reviewer := createWorkspaceUser(t, f.q, "reviewer@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, reviewer, service.RoleMember)

	const reviewStatus = "in_review"
	workflow := f.defaultWorkflow(t)
	for i := range workflow.Steps {
		if step := &workflow.Steps[i]; step.StatusKey == reviewStatus {
			step.RequiresReview = true
			step.Handler = service.StepHandler{Type: service.ActorMember, ID: &reviewer}
		}
	}
	if _, err := f.WorkflowService.Update(ctx, f.ws, workflow.ID, service.WorkflowInput{
		Name: workflow.Name, Steps: workflow.Steps,
	}); err != nil {
		t.Fatal(err)
	}

	typ, err := f.issues.CreateType(ctx, f.ws, service.IssueTypeInput{Name: new("Unbound task")})
	if err != nil {
		t.Fatal(err)
	}
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title: new("Projectless delivery"), StatusKey: new("in_progress"), IssueTypeKey: &typ.Key,
		Assignee: &f.actor, SetAssignee: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	moved, err := f.issues.Move(ctx, f.ws, issue.Identifier, service.IssueMoveInput{
		StatusKey: reviewStatus, Delivery: service.ReviewDelivery{Summary: "Ready for review"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if moved.Issue.StatusKey != reviewStatus {
		t.Errorf("moved status = %q, want %q", moved.Issue.StatusKey, reviewStatus)
	}
	rounds, err := f.issues.Reviews(ctx, f.ws, issue.Identifier)
	if err != nil || len(rounds) != 1 || rounds[0].State != "pending" || rounds[0].WorkflowID != workflow.ID || rounds[0].ReviewerID != reviewer {
		t.Fatalf("want one pending round in default workflow %s for reviewer %s, got %+v, %v", workflow.ID, reviewer, rounds, err)
	}
	if moved.Issue.AssigneeType != issue.AssigneeType || moved.Issue.AssigneeID != issue.AssigneeID {
		t.Errorf("assignee changed from %s/%v to %s/%v", issue.AssigneeType.String, issue.AssigneeID, moved.Issue.AssigneeType.String, moved.Issue.AssigneeID)
	}
	if runs := f.listIssueRuns(t, issue.ID); len(runs) != 0 {
		t.Errorf("want no runs after moving to review, got %d", len(runs))
	}
	move := func(summary string) error {
		_, err := f.issues.Move(ctx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: reviewStatus, Delivery: service.ReviewDelivery{Summary: summary}})
		return err
	}
	if err := move(""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Move(service.WithMemberActor(t.Context(), reviewer), f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: reviewStatus, Delivery: service.ReviewDelivery{Summary: "Replacement"}}); !errors.Is(err, service.ErrReviewForbidden) {
		t.Errorf("other member resubmission: %v", err)
	}
	for _, summary := range []string{"Ready for review", "Revised delivery", "Revised delivery"} {
		if err := move(summary); err != nil {
			t.Fatal(err)
		}
	}
	revised, err := f.issues.Reviews(ctx, f.ws, issue.Identifier)
	if err != nil || len(revised) != 2 || revised[1].ID != rounds[0].ID || revised[1].State != "cancelled" ||
		revised[0].State != "pending" || revised[0].Automatic || revised[0].Delivery != "Revised delivery" || revised[0].ReviewerID != reviewer {
		t.Fatalf("resubmitted rounds: %+v, %v", revised, err)
	}
	for _, waiting := range []bool{false, true} {
		block := db.SetReviewProcessingParams{WorkspaceID: f.ws, IssueID: issue.ID, ID: revised[0].ID, WaitingForMerge: waiting}
		if !waiting {
			block.ProcessingID = pgconv.UUID(uuid.New())
			block.ProcessingUntil = pgconv.Timestamptz(statusClock().Add(time.Minute))
		}
		if err := f.q.SetReviewProcessing(ctx, block); err != nil {
			t.Fatal(err)
		}
		if err := move("Another delivery"); !errors.Is(err, service.ErrReviewConflict) {
			t.Errorf("resubmit during review processing (waiting for merge=%t): %v", waiting, err)
		}
	}
}

func TestReviewRoundsFreezeDeliveryEnforceAllMovesAndSerializeDecisions(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	reviewer := createWorkspaceUser(t, f.q, "reviewer@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, reviewer, "member")
	signer := service.WithMemberActor(t.Context(), reviewer)
	flow := workflowInput("Delivery workflow", "in_progress", "in_review", "blocked")
	for i := range flow.Steps {
		if flow.Steps[i].StatusKey == "in_review" {
			s := &flow.Steps[i]
			s.RequiresReview = true
			s.Handler = service.StepHandler{Type: "member", ID: &reviewer}
			s.Instructions = "Check the severe error threshold"
			s.BackStatusKey = new("in_progress")
		}
	}
	wf := f.create(t, flow)
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	project, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Release")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.SwitchProjectWorkflow(ctx, f.ws, project.ID, "owner", &wf.ID, nil); err != nil {
		t.Fatal(err)
	}
	pgID := pgconv.UUID(project.ID)
	in := service.IssueInput{Title: new("Regional release"), ProjectID: &pgID, AcceptanceCriteria: new("0.8%"), StatusKey: new("done")}
	if _, err := f.issues.Create(ctx, f.ws, f.actor, in); !errors.Is(err, service.ErrReviewRequired) {
		t.Fatalf("create past gate: %v", err)
	}
	in.StatusKey = new("in_progress")
	issue, err := f.issues.Create(ctx, f.ws, f.actor, in)
	if err != nil {
		t.Fatal(err)
	}
	ref := issue.Identifier
	move := func(status string, summary string) error {
		_, err := f.issues.Move(ctx, f.ws, ref, service.IssueMoveInput{StatusKey: status, Delivery: service.ReviewDelivery{Summary: summary}})
		return err
	}
	if err := move("done", ""); !errors.Is(err, service.ErrReviewRequired) {
		t.Fatalf("board bypass: %v", err)
	}
	if _, err := f.issues.Update(ctx, f.ws, ref, service.IssueInput{StatusKey: new("done")}); !errors.Is(err, service.ErrReviewRequired) {
		t.Fatalf("patch bypass: %v", err)
	}
	if err := move("in_review", "Rate 1.0%. Hold."); err != nil {
		t.Fatal(err)
	}
	if err := move("blocked", ""); !errors.Is(err, service.ErrReviewRequired) {
		t.Fatalf("move a pending review to blocked: %v, want ErrReviewRequired", err)
	}
	history, err := f.issues.Reviews(ctx, f.ws, ref)
	if err != nil || len(history) != 1 || history[0].IssueCriteria != "0.8%" || history[0].Delivery != "Rate 1.0%. Hold." {
		t.Fatalf("round one: %+v %v", history, err)
	}
	first := history[0].ID
	for _, request := range []struct{ actor, role string }{{"reviewer", "member"}, {"owner", "owner"}} {
		caller := signer
		if request.actor == "owner" {
			caller = ctx
		}
		var validation service.ErrValidation
		err := f.issues.ReassignReview(caller, f.ws, ref, first, f.owner, request.role)
		if !errors.As(err, &validation) || validation.Field != "reviewer_id" {
			t.Fatalf("%s reassigned a pending review to its submitter: %v", request.actor, err)
		}
	}
	if lenMust(f.issues.MyReviews(ctx, f.ws, reviewer)) != 1 || lenMust(f.issues.MyReviews(ctx, f.ws, f.owner)) != 0 || lenMust(f.issues.MyReviews(ctx, uuid.New(), reviewer)) != 0 {
		t.Fatal("review queue visible to wrong actor or workspace")
	}
	if _, err := f.issues.Update(ctx, f.ws, ref, service.IssueInput{AcceptanceCriteria: new("1.2%")}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.SwitchProjectWorkflow(ctx, f.ws, project.ID, "owner", nil, nil); err == nil {
		t.Fatal("pending review survived an unguarded workflow switch")
	}
	if _, err := f.issues.Update(ctx, f.ws, ref, service.IssueInput{ProjectID: &pgtype.UUID{}}); !errors.Is(err, service.ErrReviewRequired) {
		t.Fatalf("remove project bypass: %v", err)
	}
	if _, err := f.issues.DecideReview(ctx, f.ws, ref, service.ReviewDecision{ID: first, State: "approved"}); !errors.Is(err, service.ErrReviewForbidden) {
		t.Fatalf("wrong signer: %v", err)
	}
	if _, err := f.issues.DecideReview(signer, f.ws, ref, service.ReviewDecision{ID: first, State: "returned"}); err == nil {
		t.Fatal("missing return reason")
	}
	ret, err := f.issues.DecideReview(signer, f.ws, ref, service.ReviewDecision{ID: first, State: "returned", Reason: "Remove unsupported causal claim"})
	if err != nil || ret.Issue.StatusKey != "in_progress" || ret.Issue.AssigneeID.Bytes != f.owner {
		t.Fatalf("return: %+v %v", ret, err)
	}
	if err := move("done", ""); !errors.Is(err, service.ErrReviewRequired) {
		t.Fatalf("jump past returned delivery: %v", err)
	}
	if err := move("in_review", "Revision 2; cause unknown."); err != nil {
		t.Fatal(err)
	}
	history, err = f.issues.Reviews(ctx, f.ws, ref)
	if err != nil || len(history) != 2 || history[1].IssueCriteria != "0.8%" || history[0].IssueCriteria != "1.2%" {
		t.Fatalf("frozen criteria: %+v %v", history, err)
	}
	if _, err := f.issues.DecideReview(signer, f.ws, ref, service.ReviewDecision{ID: first, State: "approved"}); !errors.Is(err, service.ErrReviewConflict) {
		t.Fatalf("old round signed: %v", err)
	}
	results := make(chan error, 2)
	for _, state := range []string{"approved", "returned"} {
		go func() {
			_, err := f.issues.DecideReview(signer, f.ws, ref, service.ReviewDecision{ID: history[0].ID, State: state, Reason: "Reviewed v2"})
			results <- err
		}()
	}
	a, b := <-results, <-results
	if !((a == nil && errors.Is(b, service.ErrReviewConflict)) || (b == nil && errors.Is(a, service.ErrReviewConflict))) {
		t.Fatalf("race: %v / %v", a, b)
	}
	history, err = f.issues.Reviews(ctx, f.ws, ref)
	if err != nil || len(history) != 2 || history[0].State == "pending" || lenMust(f.issues.MyReviews(ctx, f.ws, reviewer)) != 0 {
		t.Fatalf("final state: %+v %v", history, err)
	}
}

func TestReviewGateWithBlockedIssues(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	flow := workflowInput("Release review", "in_progress", "in_review", "blocked")
	for i := range flow.Steps {
		if step := &flow.Steps[i]; step.StatusKey == "in_review" {
			step.RequiresReview = true
			step.Handler = service.StepHandler{Type: service.ActorMember, ID: &f.owner}
			step.BackStatusKey = new("in_progress")
		}
	}
	wf := f.create(t, flow)
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	project, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Releases")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.SwitchProjectWorkflow(ctx, f.ws, project.ID, "owner", &wf.ID, nil); err != nil {
		t.Fatal(err)
	}
	projectID := pgconv.UUID(project.ID)
	newBlockedIssue := func(t *testing.T) service.Issue {
		t.Helper()
		issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
			Title: new("Paused before review"), ProjectID: &projectID, StatusKey: new("in_progress"),
		})
		if err != nil {
			t.Fatal(err)
		}
		// Seed a paused issue so these cases can run independently of the run-token move.
		if _, err := f.q.MoveIssue(ctx, db.MoveIssueParams{
			WorkspaceID: f.ws, ID: issue.ID, StatusKey: "blocked", Position: issue.Position, UpdatedAt: statusClock(),
		}); err != nil {
			t.Fatal(err)
		}
		return issue
	}

	t.Run("run_token_notifies_owner", func(t *testing.T) {
		inbox := service.NewInboxService(f.pool, f.q, statusClock)
		f.issues.Inbox = inbox
		agent := service.Actor{Type: service.ActorAgent, ID: f.agent}
		issue, err := f.issues.Create(ctx, f.ws, agent, service.IssueInput{
			Title: new("Needs an owner decision"), ProjectID: &projectID, StatusKey: new("in_progress"), OwnerID: new(pgconv.UUID(f.owner)),
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.issues.Update(ctx, f.ws, issue.Identifier, service.IssueInput{SetAssignee: true, Assignee: &agent}); err != nil {
			t.Fatal(err)
		}
		bundle := f.claimCollaborationRun(t)
		f.startSteerable(t, bundle.Run.ID)
		principal, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken)
		if err != nil {
			t.Fatal(err)
		}
		runCtx := service.WithRunPrincipal(ctx, principal, bundle.RunToken)
		moved, err := f.issues.Move(runCtx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "blocked"})
		if err != nil || moved.Issue.StatusKey != "blocked" {
			t.Fatalf("move from in_progress to blocked: status = %q, err = %v", moved.Issue.StatusKey, err)
		}
		list, err := inbox.List(ctx, f.ws, f.owner, "inbox", 50)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(list.Items, func(item service.InboxItemView) bool {
			return item.Kind == "issue_blocked" && item.IssueID != nil && *item.IssueID == issue.ID
		}) {
			t.Fatalf("owner inbox = %+v, want issue_blocked for %s", list.Items, issue.Identifier)
		}
	})

	t.Run("completion_still_requires_review", func(t *testing.T) {
		issue := newBlockedIssue(t)
		if _, err := f.issues.Move(ctx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "done"}); !errors.Is(err, service.ErrReviewRequired) {
			t.Fatalf("move from blocked to done: %v, want ErrReviewRequired", err)
		}
	})

	t.Run("transfer_to_project_without_gate", func(t *testing.T) {
		issue := newBlockedIssue(t)
		destination, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Preparation")})
		if err != nil {
			t.Fatal(err)
		}
		destID := pgconv.UUID(destination.ID)
		moved, err := f.issues.Update(ctx, f.ws, issue.Identifier, service.IssueInput{ProjectID: &destID})
		if err != nil || moved.ProjectID != destID || moved.StatusKey != "blocked" {
			t.Fatalf("transfer blocked issue: project = %v, status = %q, err = %v", moved.ProjectID, moved.StatusKey, err)
		}
	})
}

func TestRunReviewRequiresThisRunsSignedDeliveryAndLateFailurePreservesGate(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	flow := workflowInput("Review in progress", "in_progress")
	for i := range flow.Steps {
		if step := &flow.Steps[i]; step.StatusKey == "in_progress" {
			step.RequiresReview = true
			step.Handler = service.StepHandler{Type: "member", ID: &f.owner}
			step.NextStatusKey = new("done")
			step.BackStatusKey = new("todo")
		}
	}
	wf := f.create(t, flow)
	ps := service.NewProjectService(f.pool, f.q, statusClock, nil)
	project, err := ps.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Identity")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.SwitchProjectWorkflow(ctx, f.ws, project.ID, "owner", &wf.ID, nil); err != nil {
		t.Fatal(err)
	}
	agent := service.Actor{Type: "agent", ID: f.agent}
	projectID := pgconv.UUID(project.ID)
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Signed delivery"), ProjectID: &projectID, SetAssignee: true, Assignee: &agent})
	if err != nil {
		t.Fatal(err)
	}
	bundle := f.claimCollaborationRun(t)
	if !bundle.Issue.DirectAssignee {
		t.Fatal("execution bundle lost the direct assignment")
	}
	f.startSteerable(t, bundle.Run.ID)
	principal, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	runCtx := service.WithRunPrincipal(ctx, principal, bundle.RunToken)
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	old, err := comments.Create(ctx, f.ws, issue.Identifier, agent, service.CreateCommentInput{Body: "Older signed work"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.pool.Exec(ctx, "UPDATE comments SET source_run_id=$3 WHERE workspace_id=$1 AND id=$2", f.ws, old.ID, uuid.New()); err != nil {
		t.Fatal(err)
	}
	for _, delivery := range []service.ReviewDelivery{{}, {CommentID: &old.ID}, {Summary: "No comment from this run"}} {
		if _, err := f.issues.Move(runCtx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "in_progress", Delivery: delivery}); err == nil {
			t.Fatal("accepted someone else's delivery")
		}
	}
	delivered, err := comments.Create(runCtx, f.ws, issue.Identifier, agent, service.CreateCommentInput{Body: "Actual delivery"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := f.runs.Get(ctx, f.ws, bundle.Run.ID)
	if err != nil || !run.FirstDeliveryAt.Valid || !run.DeliveryTrackingEnabled {
		t.Fatalf("no signed delivery on run: %v", err)
	}
	if _, err := f.issues.Move(runCtx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "in_progress"}); err != nil {
		t.Fatal(err)
	}
	rounds, err := f.issues.Reviews(ctx, f.ws, issue.Identifier)
	if err != nil || len(rounds) != 1 || rounds[0].SourceCommentID.Bytes != delivered.ID || rounds[0].SourceRunID.Bytes != bundle.Run.ID {
		t.Fatalf("round source: %+v, %v", rounds, err)
	}
	if _, err := f.issues.DecideReview(runCtx, f.ws, issue.Identifier, service.ReviewDecision{ID: rounds[0].ID, State: "approved"}); !errors.Is(err, service.ErrReviewForbidden) {
		t.Fatalf("run signed review: %v", err)
	}
	if _, err = f.runs.FinishRun(ctx, f.ws, f.owner, bundle.Run.ID, f.finishRequest("failed", "permanent")); err != nil {
		t.Fatal(err)
	}
	stored, err := f.issues.Get(ctx, f.ws, issue.Identifier)
	if err != nil || stored.StatusKey != "in_progress" || stored.AssigneeID.Bytes != f.owner {
		t.Fatalf("late failure moved pending delivery: %+v, %v", stored, err)
	}
}

func TestReviewApprovalExpiresAfterWorkflowSwitchAndRejectedVersionCannotBeResubmitted(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	flow := workflowInput("Quality gate", "in_progress", "in_review")
	for i := range flow.Steps {
		if gate := &flow.Steps[i]; gate.StatusKey == "in_progress" {
			gate.RequiresReview = true
			gate.Handler = service.StepHandler{Type: "member", ID: &f.owner}
			gate.NextStatusKey = new("in_review")
			gate.BackStatusKey = new("todo")
		}
	}
	wf := f.create(t, flow)
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	proj, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Versioned release")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.SwitchProjectWorkflow(ctx, f.ws, proj.ID, "owner", &wf.ID, nil); err != nil {
		t.Fatal(err)
	}
	projectID := pgconv.UUID(proj.ID)
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Delivery"), ProjectID: &projectID})
	if err != nil {
		t.Fatal(err)
	}
	move := func(status, summary string) error {
		_, err := f.issues.Move(ctx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: status, Delivery: service.ReviewDelivery{Summary: summary}})
		return err
	}
	latest := func() uuid.UUID {
		t.Helper()
		rounds, err := f.issues.Reviews(ctx, f.ws, issue.Identifier)
		if err != nil || len(rounds) == 0 {
			t.Fatalf("missing round: %v", err)
		}
		return rounds[0].ID
	}
	if err := move("in_progress", "First candidate"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.DecideReview(ctx, f.ws, issue.Identifier, service.ReviewDecision{ID: latest(), State: "returned", Reason: "Fix rounding"}); err != nil {
		t.Fatal(err)
	}
	if err := move("in_progress", "First candidate"); err == nil {
		t.Fatal("resubmitted the same returned version")
	}
	if _, err := f.SwitchProjectWorkflow(ctx, f.ws, proj.ID, "owner", nil, nil); err == nil {
		t.Fatal("removed a gate awaiting a revised delivery")
	}
	if err := move("in_progress", "Rounded candidate"); err != nil {
		t.Fatal(err)
	}
	approval := service.ReviewDecision{ID: latest(), State: "approved"}
	if _, err := f.issues.DecideReview(ctx, f.ws, issue.Identifier, approval); err != nil {
		t.Fatal(err)
	}
	if _, err := f.SwitchProjectWorkflow(ctx, f.ws, proj.ID, "owner", nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.DecideReview(ctx, f.ws, issue.Identifier, approval); !errors.Is(err, service.ErrReviewConflict) {
		t.Fatalf("replayed a signed round from a former workflow: %v", err)
	}
	if _, err := f.PreviewProjectWorkflow(ctx, f.ws, proj.ID, &wf.ID); err == nil {
		t.Fatal("preview accepted an expired signature")
	}
	if _, err := f.SwitchProjectWorkflow(ctx, f.ws, proj.ID, "owner", &wf.ID, nil); err == nil {
		t.Fatal("switching back reused an expired signature")
	}
	if err := move("todo", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.SwitchProjectWorkflow(ctx, f.ws, proj.ID, "owner", &wf.ID, nil); err != nil {
		t.Fatal(err)
	}
	if err := move("in_review", ""); !errors.Is(err, service.ErrReviewRequired) {
		t.Fatalf("skipped a reinstated gate: %v", err)
	}
}

func TestReviewAllowsEarlyProjectChangesAndFreezesExplicitMemberDelivery(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	reviewer := createWorkspaceUser(t, f.q, "checker@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, reviewer, "member")
	signer := service.WithMemberActor(t.Context(), reviewer)
	flow := workflowInput("Release control", "in_progress", "in_review")
	for i := range flow.Steps {
		if gate := &flow.Steps[i]; gate.StatusKey == "in_progress" {
			gate.RequiresReview = true
			gate.Handler = service.StepHandler{Type: "member", ID: &reviewer}
			gate.NextStatusKey = new("in_review")
		}
	}
	wf := f.create(t, flow)
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	project := func(name string) pgtype.UUID {
		t.Helper()
		row, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: &name})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.SwitchProjectWorkflow(ctx, f.ws, row.ID, "owner", &wf.ID, nil); err != nil {
			t.Fatal(err)
		}
		return pgconv.UUID(row.ID)
	}
	a, b := project("Preparation"), project("Publication")
	historical, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Previously finished"), StatusKey: new("done")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Update(ctx, f.ws, historical.Identifier, service.IssueInput{ProjectID: &a}); !errors.Is(err, service.ErrReviewRequired) {
		t.Fatalf("destination accepted a completed transfer without its approval: %v", err)
	}
	if stored, err := f.issues.Get(ctx, f.ws, historical.Identifier); err != nil || stored.ProjectID.Valid || stored.StatusKey != "done" {
		t.Fatalf("declined transfer changed historical placement: %v, %v", stored.ProjectID, err)
	}
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Release sample"), ProjectID: &a})
	if err != nil {
		t.Fatal(err)
	}
	ref := issue.Identifier
	transfer := func(dest pgtype.UUID, status *string) (service.Issue, error) {
		return f.issues.Update(ctx, f.ws, ref, service.IssueInput{ProjectID: &dest, StatusKey: status})
	}
	if moved, err := transfer(b, nil); err != nil || moved.ProjectID != b || moved.StatusKey != "todo" {
		t.Fatalf("transfer before the gate: %v, %v", moved.ProjectID, err)
	}
	if _, err := transfer(pgtype.UUID{}, new("done")); !errors.Is(err, service.ErrReviewRequired) {
		t.Fatalf("detached and completed with an unsigned gate: %v", err)
	}
	if _, err := f.PreviewProjectWorkflow(ctx, f.ws, b.Bytes, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := f.SwitchProjectWorkflow(ctx, f.ws, b.Bytes, "owner", nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := f.SwitchProjectWorkflow(ctx, f.ws, b.Bytes, "owner", &wf.ID, nil); err != nil {
		t.Fatal(err)
	}
	if err := projects.Delete(ctx, f.ws, b.Bytes, f.owner, "owner", nil); err != nil {
		t.Fatal(err)
	}
	if detached, err := f.issues.Get(ctx, f.ws, ref); err != nil || detached.ProjectID.Valid || detached.StatusKey != "todo" {
		t.Fatalf("delete a project with pre-gate work: %v, %v", detached.ProjectID, err)
	}
	if _, err := transfer(a, nil); err != nil {
		t.Fatal(err)
	}
	withoutGate := workflowInput("Release control", "in_progress", "in_review")
	if _, err := f.WorkflowService.Update(ctx, f.ws, wf.ID, withoutGate); err != nil {
		t.Fatal(err)
	}
	if _, err := f.WorkflowService.Update(ctx, f.ws, wf.ID, flow); err != nil {
		t.Fatal(err)
	}
	b = project("Publication review")
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	delivery, err := comments.Create(ctx, f.ws, ref, f.actor, service.CreateCommentInput{Body: "Regional totals, version one"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := comments.Create(signer, f.ws, ref, service.Actor{Type: "member", ID: reviewer}, service.CreateCommentInput{Body: "What about EU?"}); err != nil {
		t.Fatal(err)
	}
	_, moveErr := f.issues.Move(ctx, f.ws, ref, service.IssueMoveInput{StatusKey: "in_progress"})
	_, patchErr := f.issues.Update(ctx, f.ws, ref, service.IssueInput{StatusKey: new("in_progress")})
	for _, err := range []error{moveErr, patchErr} {
		var validation service.ErrValidation
		if !errors.As(err, &validation) || validation.Field != "review_delivery" {
			t.Fatalf("implicit delivery: %v", err)
		}
	}
	if _, err := f.issues.Update(ctx, f.ws, ref, service.IssueInput{
		StatusKey: new("in_progress"), ReviewDelivery: service.ReviewDelivery{CommentID: &delivery.ID},
	}); err != nil {
		t.Fatal(err)
	}
	rounds, err := f.issues.Reviews(ctx, f.ws, ref)
	if err != nil || len(rounds) != 1 || rounds[0].Delivery != delivery.Body || rounds[0].SourceCommentID.Bytes != delivery.ID || rounds[0].CommentRevision.Int32 != delivery.Revision {
		t.Fatalf("wrong frozen version: %+v, %v", rounds, err)
	}
	if _, err := transfer(b, nil); !errors.Is(err, service.ErrReviewRequired) {
		t.Fatalf("pending project transfer: %v", err)
	}
	alternate := createWorkspaceUser(t, f.q, "independent@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, alternate, "member")
	if err := f.issues.ReassignReview(signer, f.ws, ref, rounds[0].ID, alternate, "member"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.DecideReview(service.WithMemberActor(ctx, alternate), f.ws, ref, service.ReviewDecision{ID: rounds[0].ID, State: "approved"}); err != nil {
		t.Fatal(err)
	}
	if approved, err := transfer(b, nil); err != nil || approved.StatusKey != "in_review" {
		t.Fatalf("same workflow after approval: %v", err)
	}
	if _, err := f.issues.Move(ctx, f.ws, ref, service.IssueMoveInput{StatusKey: "done"}); err != nil {
		t.Fatalf("lost review on same-workflow transfer: %v", err)
	}
	if moved, err := transfer(a, nil); err != nil || moved.StatusKey != "done" || moved.ProjectID != a {
		t.Fatalf("destination did not recognize its valid signature: %v, %v", moved.ProjectID, err)
	}
	rounds, err = f.issues.Reviews(ctx, f.ws, ref)
	if err != nil || len(rounds) != 1 || rounds[0].State != "approved" || rounds[0].InvalidatedAt.Valid {
		t.Fatalf("signed transfer altered its approval: %+v, %v", rounds, err)
	}
}

func TestReviewEnablingAWorkflowPreservesAlreadyCompletedProjectHistory(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	project, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Historical releases")})
	if err != nil {
		t.Fatal(err)
	}
	projectID := pgconv.UUID(project.ID)
	old, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Previous release"), ProjectID: &projectID, StatusKey: new("done")})
	if err != nil {
		t.Fatal(err)
	}
	flow := workflowInput("New release policy", "in_review")
	for i := range flow.Steps {
		if step := &flow.Steps[i]; step.StatusKey == "in_review" {
			step.RequiresReview = true
			step.Handler = service.StepHandler{Type: "member", ID: &f.owner}
		}
	}
	wf := f.create(t, flow)
	if _, err := f.SwitchProjectWorkflow(ctx, f.ws, project.ID, "owner", &wf.ID, nil); err != nil {
		t.Fatal(err)
	}
	retained, err := f.issues.Get(ctx, f.ws, old.Identifier)
	if err != nil || retained.ProjectID != projectID || retained.StatusKey != "done" {
		t.Fatalf("existing completion changed: %v, %v", retained.ProjectID, err)
	}
	if rounds, err := f.issues.Reviews(ctx, f.ws, old.Identifier); err != nil || len(rounds) != 0 {
		t.Fatalf("historical work acquired a retroactive signature: %+v, %v", rounds, err)
	}
	archived, err := f.issues.Update(ctx, f.ws, old.Identifier, service.IssueInput{ProjectID: &pgtype.UUID{}})
	if err != nil || archived.ProjectID.Valid || archived.StatusKey != "done" {
		t.Fatalf("cannot archive an already finished issue outside the reviewed workflow: %v, %v", archived.ProjectID, err)
	}
}

func TestRunReviewTrackingMigrationLeavesHistoricalDeliveryUnknown(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()
	agent := service.Actor{Type: "agent", ID: f.agent}
	_, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Historical run"), SetAssignee: true, Assignee: &agent})
	if err != nil {
		t.Fatal(err)
	}
	id := f.claimCollaborationRun(t).Run.ID
	current, err := f.runs.Get(ctx, f.ws, id)
	if err != nil || !current.DeliveryTrackingEnabled || current.FirstDeliveryAt.Valid {
		t.Fatalf("new run missing delivery tracking: %+v, %v", current.ID, err)
	}
	for _, migration := range []string{"032_run_delivery_tracking.down.sql", "032_run_delivery_tracking.up.sql"} {
		sql, err := schema.FS.ReadFile(migration)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(ctx, string(sql)); err != nil {
			t.Fatal(err)
		}
	}
	old, err := f.runs.Get(ctx, f.ws, id)
	if err != nil || old.DeliveryTrackingEnabled || old.FirstDeliveryAt.Valid {
		t.Fatalf("migration reported a history it could not track: %+v, %v", old.ID, err)
	}
}

func lenMust[T any](rows []T, err error) int {
	if err != nil {
		return -1
	}
	return len(rows)
}

func TestReviewRejectsWorkCompletedOutsideTheProjectAndReturnedUnsigned(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	reviewer := createWorkspaceUser(t, f.q, "gatekeeper@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, reviewer, "member")
	flow := workflowInput("Signed releases", "in_review")
	for i := range flow.Steps {
		if gate := &flow.Steps[i]; gate.StatusKey == "in_review" {
			gate.RequiresReview = true
			gate.Handler = service.StepHandler{Type: "member", ID: &reviewer}
		}
	}
	wf := f.create(t, flow)
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	row, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Releases")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.SwitchProjectWorkflow(ctx, f.ws, row.ID, "owner", &wf.ID, nil); err != nil {
		t.Fatal(err)
	}
	project := pgconv.UUID(row.ID)
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Unsigned release"), ProjectID: &project})
	if err != nil {
		t.Fatal(err)
	}
	patch := func(in service.IssueInput) (service.Issue, error) {
		return f.issues.Update(ctx, f.ws, issue.Identifier, in)
	}

	// Leaving the project before the gate and finishing elsewhere are each allowed on their own.
	if _, err := patch(service.IssueInput{ProjectID: &pgtype.UUID{}}); err != nil {
		t.Fatalf("detach before the gate: %v", err)
	}
	if finished, err := patch(service.IssueInput{StatusKey: new("done")}); err != nil || finished.StatusKey != "done" {
		t.Fatalf("finish outside the reviewed project: %v", err)
	}
	if _, err := patch(service.IssueInput{ProjectID: &project}); !errors.Is(err, service.ErrReviewRequired) {
		t.Fatalf("unsigned completion entered the reviewed project: %v", err)
	}
	stored, err := f.issues.Get(ctx, f.ws, issue.Identifier)
	if err != nil || stored.ProjectID.Valid || stored.StatusKey != "done" {
		t.Fatalf("declined return changed the issue: %v, %v, %v", stored.ProjectID, stored.StatusKey, err)
	}
	if rounds, err := f.issues.Reviews(ctx, f.ws, issue.Identifier); err != nil || len(rounds) != 0 {
		t.Fatalf("declined return recorded a review: %+v, %v", rounds, err)
	}

	// Reopened work may come back, and the gate then applies as usual.
	if _, err := patch(service.IssueInput{StatusKey: new("todo")}); err != nil {
		t.Fatal(err)
	}
	if returned, err := patch(service.IssueInput{ProjectID: &project}); err != nil || returned.ProjectID != project || returned.StatusKey != "todo" {
		t.Fatalf("reopened work could not return: %v, %v", returned.ProjectID, err)
	}
	if _, err := f.issues.Move(ctx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "done"}); !errors.Is(err, service.ErrReviewRequired) {
		t.Fatalf("returned work skipped the gate: %v", err)
	}
}

func TestTwoReturnsBeforeClaim(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	reviewer := createWorkspaceUser(t, f.q, "reviewer@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, reviewer, "member")
	signer := service.WithMemberActor(t.Context(), reviewer)
	flow := workflowInput("Delivery workflow", "in_progress", "in_review")
	for i := range flow.Steps {
		if flow.Steps[i].StatusKey == "in_progress" {
			flow.Steps[i].Handler = service.StepHandler{Type: "agent", ID: &f.agent}
		}
		if flow.Steps[i].StatusKey == "in_review" {
			s := &flow.Steps[i]
			s.RequiresReview = true
			s.Handler = service.StepHandler{Type: "member", ID: &reviewer}
			s.Instructions = "Check the severe error threshold"
			s.BackStatusKey = new("in_progress")
		}
	}
	wf := f.create(t, flow)
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	project, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Release")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.SwitchProjectWorkflow(ctx, f.ws, project.ID, "owner", &wf.ID, nil); err != nil {
		t.Fatal(err)
	}
	pgID := pgconv.UUID(project.ID)
	in := service.IssueInput{Title: new("Regional release"), ProjectID: &pgID, AcceptanceCriteria: new("0.8%"), StatusKey: new("done")}
	if _, err := f.issues.Create(ctx, f.ws, f.actor, in); !errors.Is(err, service.ErrReviewRequired) {
		t.Fatalf("create past gate: %v", err)
	}
	in.StatusKey = new("in_progress")
	in.Assignee = &service.Actor{Type: service.ActorAgent, ID: f.agent}
	in.SetAssignee = true
	issue, err := f.issues.Create(ctx, f.ws, f.actor, in)
	if err != nil {
		t.Fatal(err)
	}

	returnRound := func(summary, feedback string) {
		t.Helper()
		if _, err := f.issues.Move(ctx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "in_review", Delivery: service.ReviewDelivery{Summary: summary}}); err != nil {
			t.Fatal(err)
		}
		history, err := f.issues.Reviews(ctx, f.ws, issue.Identifier)
		if err != nil || len(history) == 0 {
			t.Fatal(err)
		}
		ret, err := f.issues.DecideReview(signer, f.ws, issue.Identifier, service.ReviewDecision{ID: history[0].ID, State: "returned", Reason: feedback})
		if err != nil {
			t.Fatal(err)
		}
		if ret.Issue.AssigneeID.Bytes != f.agent {
			t.Fatalf("expected assignment back to agent, got %v", ret.Issue.AssigneeID)
		}
	}
	returnRound("First human delivery", "Fix the validation")
	returnRound("Second human delivery", "Also fix the log")
	got := f.claimCollaborationRun(t)
	if len(got.Issue.ReviewRoundIDs) != 2 || strings.Index(got.Issue.ReviewFeedback, "Fix the validation") < 0 || strings.Index(got.Issue.ReviewFeedback, "Also fix the log") <= strings.Index(got.Issue.ReviewFeedback, "Fix the validation") {
		t.Errorf("only some feedback arrived: %q", got.Issue.ReviewFeedback)
	}

	row, err := f.runs.Get(ctx, f.ws, got.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	var receipt protocol.RunContextReceipt
	if err := json.Unmarshal(row.ContextReceipt, &receipt); err != nil || receipt.Issue == nil || !slices.Equal(receipt.Issue.ReviewRoundIDs, got.Issue.ReviewRoundIDs) {
		t.Fatalf("receipt: %+v, %v", receipt.Issue, err)
	}
	f.startSteerable(t, got.Run.ID)
	finish := f.finishRequest("completed", "")
	finish.SessionID = "review-session"
	if _, err = f.runs.FinishRun(ctx, f.ws, f.owner, got.Run.ID, finish); err != nil {
		t.Fatal(err)
	}
	returnRound("Third delivery", "Correct the final typo")
	next := f.claimCollaborationRun(t)
	if !strings.Contains(next.Issue.ReviewFeedbackDelta, "Correct the final typo") || strings.Contains(next.Issue.ReviewFeedbackDelta, "Fix the validation") || strings.Contains(next.Issue.ReviewFeedbackDelta, "Also fix the log") {
		t.Fatalf("unexpected delta: %q", next.Issue.ReviewFeedbackDelta)
	}
}
