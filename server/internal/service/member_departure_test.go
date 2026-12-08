package service_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	"baton/server/pkg/db/pgconv"
)

func TestMemberDepartureSettlesWorkspaceResources(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	user := createWorkspaceUser(t, f.q, "departing@example.com")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, user, "member")
	laterOwner := createWorkspaceUser(t, f.q, "other-owner@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, laterOwner, "owner")
	squads := service.NewSquadService(f.pool, f.q, statusClock)
	squad := createTestSquad(t, squads, f.ws, f.owner, f.agent, "Reviewers", []service.SquadMemberInput{{MemberType: "member", MemberID: user}})
	issue := f.createRunIssue(t, "todo")
	reviewIssue := f.createRunIssue(t, "in_progress")
	flow := f.defaultWorkflow(t)
	machine := testutil.InsertRuntime(t, f.pool, f.ws, user, statusClock())
	private := testutil.InsertAgent(t, f.pool, f.ws, user, machine, "Personal", false)
	unbound := testutil.InsertAgent(t, f.pool, f.ws, f.owner, machine, "Team", false)
	archived := testutil.InsertAgent(t, f.pool, f.ws, f.owner, machine, "Archived team agent", false)
	chat := testutil.InsertChat(t, f.pool, f.ws, user, private)
	privateRun := testutil.InsertRun(t, f.pool, testutil.SeedRun{WorkspaceID: f.ws, ChatID: chat, AgentID: private, RuntimeID: machine, Status: "running", CreatedAt: statusClock()})
	seedSquadInput(t, f, privateRun, "steer_comment")
	queued := testutil.InsertRun(t, f.pool, testutil.SeedRun{WorkspaceID: f.ws, IssueID: issue.ID, AgentID: unbound, Status: "queued", CreatedAt: statusClock()})
	survives := testutil.InsertRun(t, f.pool, testutil.SeedRun{WorkspaceID: f.ws, IssueID: issue.ID, AgentID: unbound, RuntimeID: f.claim.RuntimeID, Status: "queued", CreatedAt: statusClock()})
	departedFallback := testutil.InsertRun(t, f.pool, testutil.SeedRun{
		WorkspaceID: f.ws, IssueID: issue.ID, AgentID: f.agent, RuntimeID: machine, Status: "queued", CreatedAt: statusClock(),
	})
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	exec("UPDATE agents SET archived_at=now() WHERE workspace_id=$1 AND id=$2", f.ws, archived)
	exec("UPDATE agents SET visibility='private' WHERE workspace_id=$1 AND id=$2", f.ws, private)
	exec(`UPDATE agents SET fallback_routes=jsonb_build_array(jsonb_build_object('runtime_id',$3::uuid),jsonb_build_object('runtime_id',$4::uuid))
		WHERE workspace_id=$1 AND id=$2`, f.ws, unbound, machine, f.claim.RuntimeID)
	exec("UPDATE runs SET route_index=2 WHERE workspace_id=$1 AND id=$2", f.ws, survives)
	exec("UPDATE runs SET route_index=1 WHERE workspace_id=$1 AND id=$2", f.ws, departedFallback)
	exec("UPDATE agents SET fallback_routes=jsonb_build_array(jsonb_build_object('runtime_id',$3::uuid)) WHERE workspace_id=$1 AND id=$2", f.ws, f.agent, machine)
	exec("UPDATE members SET created_at=(SELECT created_at FROM members WHERE workspace_id=$1 AND user_id=$2) + interval '1 day' WHERE workspace_id=$1 AND user_id=$3", f.ws, f.owner, laterOwner)
	exec("INSERT INTO runtime_shared_members(workspace_id,runtime_id,user_id) VALUES($1,$2,$3)", f.ws, machine, f.owner)
	exec("INSERT INTO chat_pinned_agents(workspace_id,user_id,agent_id,position) VALUES($1,$2,$3,0)", f.ws, f.owner, private)
	exec("INSERT INTO issue_subscribers(workspace_id,issue_id,user_id,created_at) VALUES($1,$2,$3,now())", f.ws, issue.ID, user)
	exec(`INSERT INTO issue_views(workspace_id,owner_id,name,layout,filters,shared,created_at,updated_at)
		VALUES($1,$2,'Personal','list','{}',false,now(),now()),($1,$2,'Team','list','{}',true,now(),now())`, f.ws, user)
	exec(`INSERT INTO quick_actions(workspace_id,created_by,name,prompt,visibility)
		VALUES($1,$2,'Personal','Review','private'),($1,$2,'Team','Review','workspace')`, f.ws, user)
	exec(`INSERT INTO mcp_personal_connections(workspace_id,mcp_server_id,user_id,access_token_enc,secret_key_version) VALUES($1,$2,$3,'sealed',1)`, f.ws, uuid.New(), user)
	exec(`INSERT INTO autopilots(workspace_id,created_by,name,trigger_kind,cron_expression,next_run_at)
		VALUES($1,$2,'Nightly','schedule','0 0 * * *',now())`, f.ws, user)
	exec(`UPDATE workflow_steps SET handler_type='member', handler_id=$3, requires_review=(status_key='in_review')
		WHERE workspace_id=$1 AND workflow_id=$2 AND status_key IN ('in_review','in_progress')`, f.ws, flow.ID, user)
	submitter := service.WithMemberActor(t.Context(), laterOwner)
	if _, err := f.issues.Move(submitter, f.ws, reviewIssue.Identifier, service.IssueMoveInput{
		StatusKey: "in_review", Delivery: service.ReviewDelivery{Summary: "Ready for review"},
	}); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO wakeups(workspace_id,issue_id,agent_id,created_by_type,created_by_id,prompt,fire_at,created_at,updated_at)
		VALUES($1,$2,$3,'member',$4,'Check',now(),now(),now()),($1,$2,$5,'member',$6,'Check',now(),now(),now())`, f.ws, issue.ID, private, f.owner, f.agent, user)
	ws := service.NewWorkspaceService(f.pool, f.q, statusClock)
	ws.Runs = f.runs
	impact, err := ws.DepartureImpact(ctx, f.ws, user, service.Viewer{UserID: user, Role: "member"})
	if err != nil || impact.Autopilots != 1 || impact.Workflows != 1 || impact.PendingReviews != 1 || impact.Squads != 1 ||
		impact.PrivateAgents != 1 || impact.Runtimes != 1 || impact.WorkspaceAgents != 2 ||
		impact.CancelledRuns != 3 || impact.PrivateViews != 1 || impact.SharedViews != 1 || impact.PrivateQuickActions != 1 || impact.AppConnections != 1 {
		t.Fatalf("departure impact = %+v, %v", impact, err)
	}
	ownerImpact, err := ws.DepartureImpact(ctx, f.ws, user, service.Viewer{UserID: f.owner, Role: service.RoleOwner})
	if err != nil || ownerImpact.CancelledRuns != 2 {
		t.Fatalf("owner's visible cancellations = %d, %v", ownerImpact.CancelledRuns, err)
	}
	var events []string
	ws.SetPublisher(testEventPublisher(func(e service.Event) { events = append(events, e.Type) }))
	if err := ws.RemoveMember(ctx, f.ws, f.owner, user); err != nil {
		t.Fatal(err)
	}
	check := func(label, sql string, args ...any) {
		t.Helper()
		var ok bool
		if err := f.pool.QueryRow(ctx, sql, args...).Scan(&ok); err != nil || !ok {
			t.Errorf("%s = %v, %v", label, ok, err)
		}
	}
	check("workflow handover", "SELECT count(*)=2 FROM workflow_steps WHERE workspace_id=$1 AND workflow_id=$2 AND handler_id=$3", f.ws, flow.ID, f.owner)
	rounds, err := f.issues.Reviews(ctx, f.ws, reviewIssue.Identifier)
	if err != nil || len(rounds) != 1 || rounds[0].Automatic || rounds[0].ReviewerID != f.owner {
		t.Fatalf("manual review after departure = %+v, %v", rounds, err)
	}
	if _, err := f.issues.DecideReview(ctx, f.ws, reviewIssue.Identifier, service.ReviewDecision{ID: rounds[0].ID, State: "approved"}); err != nil {
		t.Errorf("owner approving the transferred review: %v", err)
	}
	next, err := f.issues.Create(submitter, f.ws, service.Actor{Type: "member", ID: laterOwner},
		service.IssueInput{Title: new("Next delivery"), StatusKey: new("in_progress")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Move(submitter, f.ws, next.Identifier, service.IssueMoveInput{
		StatusKey: "in_review", Delivery: service.ReviewDelivery{Summary: "Next delivery ready"},
	}); err != nil {
		t.Errorf("new issue entering the transferred review step: %v", err)
	}
	check("subscriptions", "SELECT count(*)=0 FROM issue_subscribers WHERE workspace_id=$1 AND user_id=$2", f.ws, user)
	check("shared view survives", "SELECT count(*)=1 AND bool_and(shared) FROM issue_views WHERE workspace_id=$1 AND owner_id=$2", f.ws, user)
	check("shared action survives", "SELECT count(*)=1 AND bool_and(visibility='workspace') FROM quick_actions WHERE workspace_id=$1 AND created_by=$2", f.ws, user)
	check("paused schedule", "SELECT NOT enabled AND next_run_at IS NULL FROM autopilots WHERE workspace_id=$1 AND created_by=$2", f.ws, user)
	check("private agent", "SELECT archived_at IS NOT NULL FROM agents WHERE workspace_id=$1 AND id=$2", f.ws, private)
	check("unbound agent", "SELECT runtime_id IS NULL AND jsonb_array_length(fallback_routes)=1 AND fallback_routes->0->>'runtime_id'=$3 FROM agents WHERE workspace_id=$1 AND id=$2", f.ws, unbound, f.claim.RuntimeID.String())
	check("runtime shares", "SELECT count(*)=0 FROM runtime_shared_members WHERE workspace_id=$1 AND runtime_id=$2", f.ws, machine)
	check("pins", "SELECT count(*)=0 FROM chat_pinned_agents WHERE workspace_id=$1 AND agent_id=$2", f.ws, private)
	check("wakeups", "SELECT count(*)=2 AND bool_and(status='cancelled') FROM wakeups WHERE workspace_id=$1 AND issue_id=$2", f.ws, issue.ID)
	check("private run", "SELECT status='cancelled' FROM runs WHERE workspace_id=$1 AND id=$2", f.ws, privateRun)
	check("unclaimable run", "SELECT status='cancelled' AND failure_message='runtime_owner_removed' FROM runs WHERE workspace_id=$1 AND id=$2", f.ws, queued)
	check("departed fallback route", "SELECT status='cancelled' AND failure_message='runtime_owner_removed' FROM runs WHERE workspace_id=$1 AND id=$2", f.ws, departedFallback)
	check("retained primary", "SELECT runtime_id=$3 AND jsonb_array_length(fallback_routes)=0 FROM agents WHERE workspace_id=$1 AND id=$2", f.ws, f.agent, f.claim.RuntimeID)
	check("routed run", "SELECT status='queued' FROM runs WHERE workspace_id=$1 AND id=$2", f.ws, survives)
	for _, kind := range []string{service.EventAutopilotChanged, service.EventWorkflowChanged, service.EventSquadChanged, service.EventRuntimeChanged, service.EventAgentChanged} {
		if !slices.Contains(events, kind) {
			t.Errorf("missing event %s", kind)
		}
	}
	if _, err := squads.Update(ctx, f.ws, squad.ID, service.SquadInput{Description: new("Updated")}); err != nil {
		t.Errorf("edit after departure: %v", err)
	}
	runtimes := service.NewRuntimeService(f.pool, f.q, statusClock)
	if online, err := runtimes.IsOnline(ctx, f.ws, &machine); err != nil || online {
		t.Errorf("departed runtime online = %v, %v", online, err)
	}
	if err := runtimes.TouchHeartbeat(ctx, f.ws, user, machine, 1); !errors.Is(err, service.ErrStaleGeneration) {
		t.Errorf("old heartbeat = %v", err)
	}
	registration := runtimeInput()
	registration.MachineID = "late-registration"
	if _, err := runtimes.Register(ctx, f.ws, user, registration); !errors.Is(err, service.ErrRuntimeForbidden) {
		t.Errorf("late registration = %v", err)
	}
	if _, err := f.agents.Update(ctx, f.ws, unbound, service.AgentInput{RuntimeID: new(pgconv.UUID(machine))}); !errors.Is(err, service.ErrRuntimeNotShared) {
		t.Errorf("stale binding to departed runtime = %v", err)
	}
	departed := service.WithMemberActor(t.Context(), user)
	if _, err := f.agents.Restore(departed, f.ws, private); !errors.Is(err, service.ErrNotMember) {
		t.Errorf("late private agent restore = %v", err)
	}
	var autopilotID uuid.UUID
	if err := f.pool.QueryRow(ctx, "SELECT id FROM autopilots WHERE workspace_id=$1 AND created_by=$2", f.ws, user).Scan(&autopilotID); err != nil {
		t.Fatal(err)
	}
	fired, err := service.NewAutopilotService(f.pool, f.q, f.issues, statusClock, nil).TriggerManual(ctx, f.ws, autopilotID, nil)
	if err != nil || fired.Status != "failed" {
		t.Errorf("late autopilot trigger = %s, %v", fired.Status, err)
	}
	check("private run inputs", "SELECT count(*)=1 AND bool_and(status='failed' AND failure_reason='agent_archived') FROM run_inputs WHERE workspace_id=$1 AND run_id=$2", f.ws, privateRun)
}

func TestMemberDepartureDetachesNamedAgentForRemainingViewers(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	departing := createWorkspaceUser(t, f.q, "machine-owner@example.test")
	listed := createWorkspaceUser(t, f.q, "agent-reader@example.test")
	for _, id := range []uuid.UUID{departing, listed} {
		testutil.AddWorkspaceMember(t, f.pool, f.ws, id, service.RoleMember)
	}
	machine := testutil.InsertRuntime(t, f.pool, f.ws, departing, statusClock())
	private := testutil.InsertAgent(t, f.pool, f.ws, f.owner, machine, "Personal reviewer", false)
	if _, err := f.pool.Exec(ctx, `UPDATE agents SET visibility='private',
		fallback_routes=jsonb_build_array(jsonb_build_object('runtime_id',$3::uuid),jsonb_build_object('runtime_id',$4::uuid))
		WHERE workspace_id=$1 AND id=$2`, f.ws, private, machine, f.claim.RuntimeID); err != nil {
		t.Fatal(err)
	}
	issue := f.createRunIssue(t, "todo")
	queued := testutil.InsertRun(t, f.pool, testutil.SeedRun{WorkspaceID: f.ws, IssueID: issue.ID, AgentID: private, Status: "queued", CreatedAt: statusClock()})
	agent := testutil.InsertAgent(t, f.pool, f.ws, departing, machine, "Named reviewer", false)
	if _, err := f.pool.Exec(ctx, "UPDATE agents SET visibility='members' WHERE workspace_id=$1 AND id=$2", f.ws, agent); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, "INSERT INTO agent_shared_members(workspace_id,agent_id,user_id) VALUES($1,$2,$3)", f.ws, agent, listed); err != nil {
		t.Fatal(err)
	}
	ws := service.NewWorkspaceService(f.pool, f.q, statusClock)
	ws.Runs = f.runs
	impact, err := ws.DepartureImpact(ctx, f.ws, departing, service.Viewer{UserID: f.owner, Role: service.RoleOwner})
	if err != nil || impact.WorkspaceAgents != 2 || impact.PrivateAgents != 0 {
		t.Errorf("departure impact = %+v, %v", impact, err)
	}
	var notified []uuid.UUID
	var privateViewers []uuid.UUID
	ws.SetPublisher(testEventPublisher(func(e service.Event) {
		if e.Type == service.EventAgentChanged && e.Value == private {
			if e.UserID == nil {
				t.Error("private agent update reached the whole workspace")
			} else {
				privateViewers = append(privateViewers, *e.UserID)
			}
		}
		if e.Type == service.EventAgentChanged && e.Value == agent {
			if e.UserID == nil {
				t.Error("named agent update reached the whole workspace")
				return
			}
			notified = append(notified, *e.UserID)
		}
	}))
	if err := ws.RemoveMember(ctx, f.ws, f.owner, departing); err != nil {
		t.Fatal(err)
	}
	view, err := f.agents.Get(service.WithMemberActor(t.Context(), listed), f.ws, agent)
	if err != nil || view.RuntimeID != nil || view.ArchivedAt != nil {
		t.Errorf("listed member's agent after departure = %+v, %v", view, err)
	}
	personal, err := f.agents.Get(ctx, f.ws, private)
	if err != nil || personal.RuntimeID != nil || personal.ArchivedAt != nil ||
		len(personal.FallbackRoutes) != 1 || personal.FallbackRoutes[0].RuntimeID != f.claim.RuntimeID {
		t.Errorf("remaining owner's private agent = %+v, %v", personal, err)
	}
	if !slices.Equal(privateViewers, []uuid.UUID{f.owner}) {
		t.Errorf("private agent viewers = %v", privateViewers)
	}
	var reason string
	if err := f.pool.QueryRow(ctx, "SELECT failure_message FROM runs WHERE workspace_id=$1 AND id=$2 AND status='cancelled'", f.ws, queued).Scan(&reason); err != nil || reason != "runtime_owner_removed" {
		t.Errorf("queued private agent run = %q, %v", reason, err)
	}
	if len(notified) != 2 || !slices.Contains(notified, f.owner) || !slices.Contains(notified, listed) {
		t.Errorf("named agent viewers notified = %v, want owner and listed member", notified)
	}
}

func TestAccountDepartureHandsReviewsToEachWorkspaceOwner(t *testing.T) {
	t.Parallel()
	f := newAccountDeletionFixture(t)
	ctx := t.Context()
	statuses := service.NewStatusService(f.pool, f.q, f.clock.Now, service.StatusUsage{})
	issues := service.NewIssueService(f.pool, f.q, f.clock.Now, statuses, nil)
	type handover struct {
		workspace, owner, review, workflow uuid.UUID
	}
	var rounds []handover
	for i, slug := range []string{"first-workspace", "second-workspace"} {
		owner := createWorkspaceUser(t, f.q, slug+"@example.test")
		wsID := f.workspace(t, owner, slug, map[uuid.UUID]string{f.alice.ID: service.RoleMember})
		flow, err := f.q.GetDefaultWorkflowID(ctx, wsID)
		if err != nil {
			t.Fatal(err)
		}
		created, err := issues.Create(ctx, wsID, service.Actor{Type: "member", ID: owner}, service.IssueInput{Title: new("Review")})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(ctx, `UPDATE workflow_steps SET handler_type='member', handler_id=$3
			WHERE workspace_id=$1 AND workflow_id=$2 AND status_key='in_review'`, wsID, flow, f.alice.ID); err != nil {
			t.Fatal(err)
		}
		var review uuid.UUID
		if err := f.pool.QueryRow(ctx, `INSERT INTO issue_reviews (workspace_id,issue_id,workflow_id,status_key,round_no,reviewer_id,
			submitted_by_type,submitted_by_id,return_to_type,return_to_id,step_criteria,issue_criteria,delivery,next_status_key,submitted_at,automatic)
			VALUES ($1,$2,$3,'in_review',1,$4,'member',$5,'member',$5,'','','Review','done',now(),$6) RETURNING id`,
			wsID, created.ID, flow, f.alice.ID, owner, i == 0).Scan(&review); err != nil {
			t.Fatal(err)
		}
		rounds = append(rounds, handover{wsID, owner, review, flow})
	}
	if err := f.deleteAccount(f.sendCode(t)); err != nil {
		t.Fatal(err)
	}
	for _, round := range rounds {
		var reviewer, handler uuid.UUID
		err := f.pool.QueryRow(ctx, `SELECT r.reviewer_id, s.handler_id FROM issue_reviews r JOIN workflow_steps s
			ON s.workspace_id=r.workspace_id AND s.workflow_id=r.workflow_id AND s.status_key=r.status_key
			WHERE r.workspace_id=$1 AND r.id=$2 AND s.workflow_id=$3`, round.workspace, round.review, round.workflow).Scan(&reviewer, &handler)
		if err != nil || handler != round.owner || reviewer != round.owner {
			t.Errorf("workspace %s handler = %s, reviewer = %s, want %s: %v", round.workspace, handler, reviewer, round.owner, err)
		}
	}
}
