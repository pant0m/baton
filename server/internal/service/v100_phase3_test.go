package service_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

func addPhase3Member(t *testing.T, f runFixture, email, role string) uuid.UUID {
	t.Helper()
	uid := createWorkspaceUser(t, f.q, email)
	if _, err := f.pool.Exec(t.Context(),
		`INSERT INTO members (workspace_id, user_id, role, created_at) VALUES ($1, $2, $3, now())`,
		f.ws, uid, role); err != nil {
		t.Fatalf("insert member %s: %v", email, err)
	}
	return uid
}

func TestV100Phase3CommentResolveAndReactionsNoAgentRun(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	now := statusNow
	var mu sync.Mutex
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	publisher := &testutil.RecordingPublisher{}
	statuses := service.NewStatusService(f.pool, f.q, clock, service.StatusUsage{})
	issues := service.NewIssueService(f.pool, f.q, clock, statuses, &service.IssueDeleteHooks{RunService: f.runs})
	issues.SetPublisher(publisher)
	comments := service.NewCommentService(f.pool, f.q, clock, service.CommentHooks{})
	comments.Runs = f.runs
	comments.SetPublisher(publisher)

	ownerCtx := service.WithMemberActor(t.Context(), f.owner)
	peer := addPhase3Member(t, f, "peer-phase3@example.com", "member")
	peerCtx := service.WithMemberActor(t.Context(), peer)

	agentAssignee := service.Actor{Type: service.ActorAgent, ID: f.agent}
	issue, err := issues.Create(ownerCtx, f.ws, f.actor, service.IssueInput{
		Title:       new("Reaction & Resolve Issue"),
		Assignee:    &agentAssignee,
		SetAssignee: true,
	})
	if err != nil {
		t.Fatalf("create issue: %v", err)
	}

	var initialRuns int64
	if err := f.pool.QueryRow(t.Context(), `SELECT count(*) FROM runs WHERE workspace_id = $1 AND issue_id = $2`, f.ws, issue.ID).Scan(&initialRuns); err != nil {
		t.Fatal(err)
	}

	root, err := comments.Create(ownerCtx, f.ws, issue.Identifier, f.actor, service.CreateCommentInput{
		Body: "/NOTE Top-level review thread",
	})
	if err != nil {
		t.Fatalf("create root comment: %v", err)
	}
	reply, err := comments.Create(peerCtx, f.ws, issue.Identifier, service.Actor{Type: service.ActorMember, ID: peer}, service.CreateCommentInput{
		Body:      "/NOTE Reply inside thread",
		ReplyToID: &root.ID,
	})
	if err != nil {
		t.Fatalf("create reply comment: %v", err)
	}

	// Resolving a non-top-level reply is rejected with 400 validation.
	if _, err := comments.Resolve(ownerCtx, f.ws, issue.Identifier, reply.ID, f.actor, true); err == nil {
		t.Fatal("expected resolving a reply comment to fail")
	}

	// Resolve and unresolve top-level comment.
	advance(time.Minute)
	resolved, err := comments.Resolve(ownerCtx, f.ws, issue.Identifier, root.ID, f.actor, true)
	if err != nil {
		t.Fatalf("resolve root comment: %v", err)
	}
	if !resolved.ResolvedAt.Valid || !resolved.ResolvedBy.Valid || resolved.ResolvedBy.Bytes != f.owner {
		t.Fatalf("resolved comment = %+v", resolved)
	}

	advance(time.Minute)
	unresolved, err := comments.Resolve(peerCtx, f.ws, issue.Identifier, root.ID, service.Actor{Type: service.ActorMember, ID: peer}, false)
	if err != nil {
		t.Fatalf("unresolve root comment: %v", err)
	}
	if unresolved.ResolvedAt.Valid || unresolved.ResolvedBy.Valid {
		t.Fatalf("expected resolved fields cleared, got %+v", unresolved)
	}

	// Emoji validation rejects empty, control chars, and >16 runes.
	for _, bad := range []string{"", "   ", "👍\n", strings.Repeat("🔥", 17)} {
		if _, err := comments.ToggleReaction(ownerCtx, f.ws, issue.Identifier, root.ID, f.owner, bad); err == nil {
			t.Fatalf("expected invalid emoji %q to fail", bad)
		}
	}

	// Toggle reactions from owner and peer, verify per-viewer reacted_by_me and ZERO runs triggered.
	r1, err := comments.ToggleReaction(ownerCtx, f.ws, issue.Identifier, root.ID, f.owner, "👍")
	if err != nil || len(r1) != 1 || r1[0].Emoji != "👍" || r1[0].Count != 1 || !r1[0].ReactedByMe {
		t.Fatalf("owner toggle 1 = %+v, %v", r1, err)
	}
	r2, err := comments.ToggleReaction(peerCtx, f.ws, issue.Identifier, root.ID, peer, "👍")
	if err != nil || len(r2) != 1 || r2[0].Count != 2 || !r2[0].ReactedByMe {
		t.Fatalf("peer toggle 1 = %+v, %v", r2, err)
	}
	if _, err := comments.ToggleReaction(peerCtx, f.ws, issue.Identifier, root.ID, peer, "🎉"); err != nil {
		t.Fatalf("peer toggle rocket: %v", err)
	}

	// Toggle again removes owner's 👍 while keeping peer's 👍.
	r3, err := comments.ToggleReaction(ownerCtx, f.ws, issue.Identifier, root.ID, f.owner, "👍")
	if err != nil || len(r3) != 2 || r3[0].Count != 1 || r3[0].ReactedByMe {
		t.Fatalf("owner toggle off = %+v, %v", r3, err)
	}

	// Idempotent RemoveReaction.
	r4, err := comments.RemoveReaction(peerCtx, f.ws, issue.Identifier, root.ID, peer, "🎉")
	if err != nil || len(r4) != 1 || r4[0].Emoji != "👍" {
		t.Fatalf("peer remove 🎉 = %+v, %v", r4, err)
	}
	r5, err := comments.RemoveReaction(peerCtx, f.ws, issue.Identifier, root.ID, peer, "🎉")
	if err != nil || len(r5) != 1 {
		t.Fatalf("peer idempotent remove 🎉 = %+v, %v", r5, err)
	}

	// CRITICAL: Reactions MUST NEVER trigger any Agent run!
	var afterReactionRuns int64
	if err := f.pool.QueryRow(t.Context(), `SELECT count(*) FROM runs WHERE workspace_id = $1 AND issue_id = $2`, f.ws, issue.ID).Scan(&afterReactionRuns); err != nil {
		t.Fatal(err)
	}
	if afterReactionRuns != initialRuns {
		t.Fatalf("runs count changed from %d to %d after reactions!", initialRuns, afterReactionRuns)
	}

	// Deleting comment cleans up reactions.
	if err := comments.Delete(ownerCtx, f.ws, root.ID, f.actor, "owner"); err != nil {
		t.Fatalf("delete root comment: %v", err)
	}
	var remaining int64
	if err := f.pool.QueryRow(t.Context(), `SELECT count(*) FROM comment_reactions WHERE comment_id = $1`, root.ID).Scan(&remaining); err != nil {
		t.Fatal(err)
	}
	if remaining != 0 {
		t.Fatalf("expected 0 reactions after comment delete, got %d", remaining)
	}
}

func TestV100Phase3SubscribersUnreadDatesGanttAndDuplicateAutoCancel(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	now := statusNow
	var mu sync.Mutex
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	publisher := &testutil.RecordingPublisher{}
	inbox := service.NewInboxService(f.pool, f.q, clock)
	statuses := service.NewStatusService(f.pool, f.q, clock, service.StatusUsage{})
	issues := service.NewIssueService(f.pool, f.q, clock, statuses, &service.IssueDeleteHooks{RunService: f.runs})
	issues.Inbox = inbox
	issues.SetPublisher(publisher)
	comments := service.NewCommentService(f.pool, f.q, clock, service.CommentHooks{})
	comments.Inbox = inbox
	comments.Runs = f.runs
	views := service.NewIssueViewService(f.pool, f.q, clock)

	ownerCtx := service.WithMemberActor(t.Context(), f.owner)
	watcher := addPhase3Member(t, f, "watcher-phase3@example.com", "member")
	watcherCtx := service.WithMemberActor(t.Context(), watcher)
	ownerMember := addPhase3Member(t, f, "issue-owner-phase3@example.com", "member")

	// 1. Gantt saved view succeeds.
	ganttView, err := views.Create(ownerCtx, f.ws, f.owner, service.CreateIssueViewInput{
		Name:    "Q4 Roadmap Gantt",
		Layout:  "gantt",
		Filters: json.RawMessage(`{}`),
	})
	if err != nil || ganttView.Layout != "gantt" {
		t.Fatalf("create gantt view = %+v, %v", ganttView, err)
	}

	// 2. Dates validation & auto-subscribe on create.
	startBad := pgtype.Date{Time: time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC), Valid: true}
	dueBad := pgtype.Date{Time: time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC), Valid: true}
	if _, err := issues.Create(ownerCtx, f.ws, f.actor, service.IssueInput{
		Title:     new("Invalid dates"),
		StartDate: &startBad,
		DueDate:   &dueBad,
	}); err == nil {
		t.Fatal("expected due_date < start_date to fail")
	}

	ownerUUID := pgconv.UUID(ownerMember)
	created, err := issues.Create(ownerCtx, f.ws, f.actor, service.IssueInput{
		Title:     new("Unread & Subscriber Target"),
		OwnerID:   &ownerUUID,
		StartDate: &dueBad,
		DueDate:   &startBad,
	})
	if err != nil {
		t.Fatalf("create issue: %v", err)
	}
	if created.Unread {
		t.Fatal("untouched issue created by viewer must have Unread = false")
	}
	if !created.Subscribed || !slices.Contains(created.SubscriberIDs, f.owner) || !slices.Contains(created.SubscriberIDs, ownerMember) {
		t.Fatalf("expected creator and owner_id auto-subscribed, got Subscribed=%t SubscriberIDs=%v", created.Subscribed, created.SubscriberIDs)
	}

	// For watcher, the newly created issue IS unread!
	watcherView, err := issues.Get(watcherCtx, f.ws, created.Identifier)
	if err != nil || !watcherView.Unread || watcherView.Subscribed {
		t.Fatalf("watcher initial view = Unread:%t Subscribed:%t err:%v", watcherView.Unread, watcherView.Subscribed, err)
	}

	// Watcher subscribes and marks read.
	subRes, err := issues.SetSubscribed(watcherCtx, f.ws, created.Identifier, watcher, true)
	if err != nil || !subRes.Subscribed || !slices.Contains(subRes.SubscriberIDs, watcher) {
		t.Fatalf("watcher subscribe = %+v, %v", subRes, err)
	}
	advance(time.Minute)
	readRes, err := issues.MarkRead(watcherCtx, f.ws, created.Identifier, watcher)
	if err != nil || !readRes.LastReadAt.Equal(clock()) {
		t.Fatalf("watcher mark read = %+v, %v", readRes, err)
	}
	watcherAfterRead, err := issues.Get(watcherCtx, f.ws, created.Identifier)
	if err != nil || watcherAfterRead.Unread || !watcherAfterRead.Subscribed {
		t.Fatalf("watcher after read = Unread:%t Subscribed:%t err:%v", watcherAfterRead.Unread, watcherAfterRead.Subscribed, err)
	}

	// Owner updates status -> watcher becomes unread again, but a status change asks nothing of them.
	advance(time.Minute)
	moved, err := issues.Move(ownerCtx, f.ws, created.Identifier, service.IssueMoveInput{StatusKey: "in_progress"})
	if err != nil {
		t.Fatalf("move issue: %v", err)
	}
	watcherAfterMove, err := issues.Get(watcherCtx, f.ws, moved.Issue.Identifier)
	if err != nil || !watcherAfterMove.Unread {
		t.Fatalf("expected watcher Unread=true after status change, got %+v, %v", watcherAfterMove, err)
	}
	watcherInbox, err := inbox.List(watcherCtx, f.ws, watcher, "inbox", 50)
	if err != nil || len(watcherInbox.Items) != 0 {
		t.Fatalf("watcher inbox after move = %+v, %v", watcherInbox, err)
	}

	// Owner comments without mentioning the watcher -> nothing in the watcher's inbox.
	advance(time.Minute)
	if _, err := comments.Create(ownerCtx, f.ws, created.Identifier, f.actor, service.CreateCommentInput{Body: "Progress update"}); err != nil {
		t.Fatalf("comment on issue: %v", err)
	}
	watcherInbox2, err := inbox.List(watcherCtx, f.ws, watcher, "inbox", 50)
	if err != nil || len(watcherInbox2.Items) != 0 {
		t.Fatalf("watcher inbox after comment = %+v, %v", watcherInbox2, err)
	}

	// 3. Duplicate auto-cancel, queued run cancellation, self/cycle rejection, and deadlock-free race.
	agentActor := service.Actor{Type: service.ActorAgent, ID: f.agent}
	dupCandidate, err := issues.Create(ownerCtx, f.ws, f.actor, service.IssueInput{
		Title:       new("Duplicate Candidate"),
		Assignee:    &agentActor,
		SetAssignee: true,
	})
	if err != nil {
		t.Fatalf("create dup candidate: %v", err)
	}

	// Self-duplicate rejected.
	if _, err := issues.MarkDuplicate(ownerCtx, f.ws, dupCandidate.Identifier, &dupCandidate.Identifier); err == nil {
		t.Fatal("expected self-duplicate to fail")
	}

	// Mark dupCandidate as duplicate of created -> transitions to cancelled and cancels queued run!
	advance(time.Minute)
	marked, err := issues.MarkDuplicate(ownerCtx, f.ws, dupCandidate.Identifier, &created.Identifier)
	if err != nil {
		t.Fatalf("mark duplicate: %v", err)
	}
	if marked.StatusKey != "cancelled" || marked.DuplicateOfID == nil || *marked.DuplicateOfID != created.ID ||
		marked.DuplicateOfIdentifier == nil || *marked.DuplicateOfIdentifier != created.Identifier {
		t.Fatalf("marked duplicate = %+v", marked)
	}
	var queuedRuns int64
	if err := f.pool.QueryRow(t.Context(), `SELECT count(*) FROM runs WHERE workspace_id = $1 AND issue_id = $2 AND status = 'queued'`, f.ws, dupCandidate.ID).Scan(&queuedRuns); err != nil {
		t.Fatal(err)
	}
	if queuedRuns != 0 {
		t.Fatalf("expected queued runs cancelled on duplicate, got %d", queuedRuns)
	}

	// Reverse cycle (created -> dupCandidate) rejected!
	if _, err := issues.MarkDuplicate(ownerCtx, f.ws, created.Identifier, &dupCandidate.Identifier); err == nil {
		t.Fatal("expected duplicate cycle to fail")
	}

	// Concurrent opposing MarkDuplicate(X, Y) vs MarkDuplicate(Y, X) race: deterministic lock order prevents deadlock and cycle!
	raceX, err := issues.Create(ownerCtx, f.ws, f.actor, service.IssueInput{Title: new("Race X")})
	if err != nil {
		t.Fatal(err)
	}
	raceY, err := issues.Create(ownerCtx, f.ws, f.actor, service.IssueInput{Title: new("Race Y")})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var wins, cycleRejects atomic.Int32
	start := make(chan struct{})
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		if _, err := issues.MarkDuplicate(ownerCtx, f.ws, raceX.Identifier, &raceY.Identifier); err == nil {
			wins.Add(1)
		} else {
			cycleRejects.Add(1)
		}
	}()
	go func() {
		defer wg.Done()
		<-start
		if _, err := issues.MarkDuplicate(ownerCtx, f.ws, raceY.Identifier, &raceX.Identifier); err == nil {
			wins.Add(1)
		} else {
			cycleRejects.Add(1)
		}
	}()
	close(start)
	wg.Wait()
	if wins.Load() != 1 || cycleRejects.Load() != 1 {
		t.Fatalf("opposing duplicate race: wins=%d rejects=%d, want 1 and 1", wins.Load(), cycleRejects.Load())
	}
}

func TestV100Phase3BatchUpdateAndDeletePartialSkip(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	now := statusNow
	clock := func() time.Time { return now }
	statuses := service.NewStatusService(f.pool, f.q, clock, service.StatusUsage{})
	workflows := service.NewWorkflowService(f.pool, f.q, clock, statuses, service.WorkflowUsage{})
	projects := service.NewProjectService(f.pool, f.q, clock, nil)
	labels := service.NewLabelService(f.pool, f.q, clock)
	issues := service.NewIssueService(f.pool, f.q, clock, statuses, &service.IssueDeleteHooks{RunService: f.runs})

	ownerCtx := service.WithMemberActor(t.Context(), f.owner)
	reviewer := addPhase3Member(t, f, "reviewer-batch@example.com", "member")

	// Create a workflow with a human review step on in_review.
	wf, err := workflows.Create(ownerCtx, f.ws, f.owner, service.WorkflowInput{
		Name: "Review Gate Workflow",
		Steps: []service.Step{
			{StatusKey: "todo", Handler: service.StepHandler{Type: "none"}},
			{StatusKey: "in_progress", Handler: service.StepHandler{Type: "none"}},
			{StatusKey: "in_review", RequiresReview: true, Handler: service.StepHandler{Type: service.ActorMember, ID: &reviewer}},
			{StatusKey: "done", Handler: service.StepHandler{Type: "none"}},
			{StatusKey: "cancelled", Handler: service.StepHandler{Type: "none"}},
		},
	})
	if err != nil {
		t.Fatalf("create workflow: %v", err)
	}
	proj, err := projects.Create(ownerCtx, f.ws, f.owner, service.ProjectInput{
		Name:       new("Gated Project"),
		WorkflowID: &wf.ID,
	})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	lbl, err := labels.Create(ownerCtx, f.ws, f.actor, service.CreateLabelInput{Name: "triaged", Color: "#3b82f6"})
	if err != nil {
		t.Fatalf("create label: %v", err)
	}

	projUUID := pgconv.UUID(proj.ID)
	gatedIssue, err := issues.Create(ownerCtx, f.ws, f.actor, service.IssueInput{
		Title:     new("Gated Issue"),
		ProjectID: &projUUID,
	})
	if err != nil {
		t.Fatal(err)
	}
	openIssue1, err := issues.Create(ownerCtx, f.ws, f.actor, service.IssueInput{Title: new("Open 1")})
	if err != nil {
		t.Fatal(err)
	}
	openIssue2, err := issues.Create(ownerCtx, f.ws, f.actor, service.IssueInput{Title: new("Open 2")})
	if err != nil {
		t.Fatal(err)
	}

	// Batch update to "done" + priority "high" + add_label_ids: gatedIssue fails review gate and is skipped, openIssue1 & openIssue2 succeed!
	doneKey := "done"
	highPrio := "high"
	batchRes, err := issues.Batch(ownerCtx, f.ws, f.actor, "owner", service.BatchIssuesInput{
		IssueIDs:    []uuid.UUID{openIssue1.ID, gatedIssue.ID, openIssue2.ID},
		Action:      "update",
		StatusKey:   &doneKey,
		Priority:    &highPrio,
		AddLabelIDs: []uuid.UUID{lbl.ID},
	})
	if err != nil {
		t.Fatalf("batch update: %v", err)
	}
	if len(batchRes.UpdatedIDs) != 2 || len(batchRes.Skipped) != 1 || batchRes.Skipped[0].ID != gatedIssue.ID || batchRes.Skipped[0].Identifier != gatedIssue.Identifier {
		t.Fatalf("batch update result = %+v", batchRes)
	}
	afterOpen1, err := issues.Get(ownerCtx, f.ws, openIssue1.Identifier)
	if err != nil || afterOpen1.StatusKey != "done" || afterOpen1.Priority != "high" || len(afterOpen1.Labels) != 1 {
		t.Fatalf("openIssue1 after batch = %+v, %v", afterOpen1, err)
	}

	// Batch delete: start an active run on openIssue2 -> openIssue2 is skipped while openIssue1 is deleted!
	agentActor := service.Actor{Type: service.ActorAgent, ID: f.agent}
	runningIssue, err := issues.Create(ownerCtx, f.ws, f.actor, service.IssueInput{
		Title:       new("Issue With Active Run"),
		Assignee:    &agentActor,
		SetAssignee: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(t.Context(), `UPDATE runs SET status = 'running', claimed_at = now(), started_at = now() WHERE workspace_id = $1 AND issue_id = $2`, f.ws, runningIssue.ID); err != nil {
		t.Fatal(err)
	}

	delRes, err := issues.Batch(ownerCtx, f.ws, f.actor, "owner", service.BatchIssuesInput{
		IssueIDs: []uuid.UUID{openIssue1.ID, runningIssue.ID},
		Action:   "delete",
	})
	if err != nil {
		t.Fatalf("batch delete: %v", err)
	}
	if !slices.Equal(delRes.DeletedIDs, []uuid.UUID{openIssue1.ID}) || len(delRes.Skipped) != 1 || delRes.Skipped[0].ID != runningIssue.ID {
		t.Fatalf("batch delete result = %+v", delRes)
	}
	if _, err := issues.Get(ownerCtx, f.ws, openIssue1.Identifier); !errors.Is(err, service.ErrIssueNotFound) {
		t.Fatalf("expected openIssue1 deleted, got %v", err)
	}
	if _, err := issues.Get(ownerCtx, f.ws, runningIssue.Identifier); err != nil {
		t.Fatalf("expected runningIssue preserved, got %v", err)
	}
}

func TestV100Phase3WakeupLifecycleSchedulerConcurrencyAndOrphanCleanup(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	now := statusNow
	var mu sync.Mutex
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	publisher := &testutil.RecordingPublisher{}
	statuses := service.NewStatusService(f.pool, f.q, clock, service.StatusUsage{})
	issues := service.NewIssueService(f.pool, f.q, clock, statuses, &service.IssueDeleteHooks{RunService: f.runs})
	chats := service.NewChatService(f.pool, f.q, clock, f.runs)
	agents := service.NewAgentService(f.pool, f.q, clock)
	agents.Runs = f.runs
	agents.SetPublisher(publisher)
	wakeups := service.NewWakeupService(f.pool, f.q, f.runs, clock, nil)
	wakeups.SetPublisher(publisher)

	ownerCtx := service.WithMemberActor(t.Context(), f.owner)
	peer := addPhase3Member(t, f, "peer-wakeup@example.com", "member")
	peerCtx := service.WithMemberActor(t.Context(), peer)

	agentActor := service.Actor{Type: service.ActorAgent, ID: f.agent}
	issue, err := issues.Create(ownerCtx, f.ws, f.actor, service.IssueInput{
		Title:       new("Wakeup Issue"),
		Assignee:    &agentActor,
		SetAssignee: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Cap at 10 pending wakeups per issue; auto-resolves issue's assigned agent.
	delay30 := 30
	var createdWakeups []service.Wakeup
	for i := range 10 {
		w, err := wakeups.CreateForIssue(ownerCtx, f.ws, issue.Identifier, f.actor, service.CreateIssueWakeupInput{
			DelayMinutes: &delay30,
			Prompt:       fmt.Sprintf("Check CI job #%d", i+1),
		})
		if err != nil {
			t.Fatalf("create wakeup %d: %v", i, err)
		}
		if w.AgentID != f.agent || w.Status != "pending" {
			t.Fatalf("wakeup %d = %+v", i, w)
		}
		createdWakeups = append(createdWakeups, w)
	}
	if _, err := wakeups.CreateForIssue(ownerCtx, f.ws, issue.Identifier, f.actor, service.CreateIssueWakeupInput{
		DelayMinutes: &delay30,
		Prompt:       "11th wakeup over cap",
	}); err == nil {
		t.Fatal("expected 11th pending wakeup on same issue to fail cap")
	}

	// Cancel 8 wakeups and delete 1 so 1 pending remains on the issue.
	cancelledStatus := "cancelled"
	for i := 1; i < 9; i++ {
		if _, err := wakeups.Update(ownerCtx, f.ws, createdWakeups[i].ID, f.actor, service.UpdateWakeupInput{
			Status: &cancelledStatus,
		}); err != nil {
			t.Fatalf("cancel wakeup %d: %v", i, err)
		}
	}
	if err := wakeups.Delete(ownerCtx, f.ws, createdWakeups[9].ID, f.actor); err != nil {
		t.Fatalf("delete wakeup 9: %v", err)
	}

	// Reschedule & edit prompt on wakeup 0.
	delay10 := 10
	newPrompt := "Verify deployment health"
	rescheduled, err := wakeups.Update(ownerCtx, f.ws, createdWakeups[0].ID, f.actor, service.UpdateWakeupInput{
		DelayMinutes: &delay10,
		Prompt:       &newPrompt,
	})
	if err != nil || rescheduled.Prompt != newPrompt {
		t.Fatalf("reschedule wakeup = %+v, %v", rescheduled, err)
	}

	// 2. Chat wakeup visibility & firing.
	privChat, err := chats.Create(ownerCtx, f.ws, f.owner, service.CreateChatInput{
		AgentID:    f.agent,
		Title:      "Private Wakeup Chat",
		Visibility: service.ChatVisibilityPrivate,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Peer cannot list or create wakeups on owner's private chat!
	if _, err := wakeups.ListForChat(peerCtx, f.ws, privChat.ID); !errors.Is(err, service.ErrChatNotFound) {
		t.Fatalf("expected peer ListForChat ErrChatNotFound, got %v", err)
	}
	chatWakeup, err := wakeups.CreateForChat(ownerCtx, f.ws, privChat.ID, f.actor, service.CreateChatWakeupInput{
		DelayMinutes: &delay10,
		Prompt:       "Summarize overnight alerts",
	})
	if err != nil {
		t.Fatalf("create chat wakeup: %v", err)
	}

	// 3. Advance clock past fire_at and run 6 concurrent RunDueOnce workers under -race!
	advance(11 * time.Minute)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			wakeups.RunDueOnce(t.Context())
		}()
	}
	close(start)
	wg.Wait()

	issueWakeups, err := wakeups.ListForIssue(ownerCtx, f.ws, issue.Identifier)
	if err != nil {
		t.Fatal(err)
	}
	var firedIssueWakeup *service.Wakeup
	for i := range issueWakeups {
		if issueWakeups[i].ID == createdWakeups[0].ID {
			firedIssueWakeup = &issueWakeups[i]
		}
	}
	if firedIssueWakeup == nil || firedIssueWakeup.Status != "fired" || firedIssueWakeup.FiredRunID == nil {
		t.Fatalf("expected issue wakeup fired once, got %+v", firedIssueWakeup)
	}

	var wakeupRunCount int64
	if err := f.pool.QueryRow(t.Context(), `SELECT count(*) FROM runs WHERE workspace_id = $1 AND issue_id = $2 AND trigger_kind = 'wakeup'`, f.ws, issue.ID).Scan(&wakeupRunCount); err != nil {
		t.Fatal(err)
	}
	if wakeupRunCount != 1 {
		t.Fatalf("expected exactly 1 issue wakeup run, got %d", wakeupRunCount)
	}

	chatWakeups, err := wakeups.ListForChat(ownerCtx, f.ws, privChat.ID)
	if err != nil || len(chatWakeups) != 1 || chatWakeups[0].ID != chatWakeup.ID || chatWakeups[0].Status != "fired" || chatWakeups[0].FiredRunID == nil {
		t.Fatalf("expected chat wakeup fired once, got %+v, %v", chatWakeups, err)
	}

	// 4. Orphan cleanup: archiving an agent cancels its pending wakeups; deleting issue/chat deletes wakeups.
	runtimeRow := f.claim.RuntimeID
	secondAgent, err := agents.Create(ownerCtx, f.ws, f.owner, service.AgentInput{
		Name:      new("Temp Wakeup Agent"),
		RuntimeID: &pgtype.UUID{Bytes: runtimeRow, Valid: true},
	})
	if err != nil {
		t.Fatalf("create second agent: %v", err)
	}
	agentWakeup, err := wakeups.CreateForIssue(ownerCtx, f.ws, issue.Identifier, f.actor, service.CreateIssueWakeupInput{
		DelayMinutes: &delay30,
		Prompt:       "Will be cancelled on agent archive",
		AgentID:      &secondAgent.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := agents.Archive(ownerCtx, f.ws, secondAgent.ID); err != nil {
		t.Fatalf("archive second agent: %v", err)
	}
	afterArchive, err := wakeups.ListForIssue(ownerCtx, f.ws, issue.Identifier)
	if err != nil {
		t.Fatal(err)
	}
	foundCancelled := false
	for _, w := range afterArchive {
		if w.ID == agentWakeup.ID && w.Status == "cancelled" {
			foundCancelled = true
		}
	}
	if !foundCancelled {
		t.Fatalf("expected pending wakeup cancelled when agent archived, got %+v", afterArchive)
	}

	// Delete chat & issue -> zero orphan wakeups remain!
	if err := chats.Delete(ownerCtx, f.ws, f.owner, privChat.ID); err != nil {
		t.Fatalf("delete chat: %v", err)
	}
	if err := issues.Delete(ownerCtx, f.ws, issue.Identifier, f.actor, "owner"); err != nil {
		t.Fatalf("delete issue: %v", err)
	}
	var orphanWakeups int64
	if err := f.pool.QueryRow(t.Context(), `SELECT count(*) FROM wakeups WHERE workspace_id = $1 AND (issue_id = $2 OR chat_id = $3)`, f.ws, issue.ID, privChat.ID).Scan(&orphanWakeups); err != nil {
		t.Fatal(err)
	}
	if orphanWakeups != 0 {
		t.Fatalf("expected 0 orphan wakeups after issue & chat delete, got %d", orphanWakeups)
	}
	_ = db.Wakeup{}
}
