package service_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/config"
	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

func TestChiefOfStaffSeedingAutoBindAndArchiveProtection(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	ctx := t.Context()
	q := db.New(pool)

	owner := createWorkspaceUser(t, q, "cos-owner@example.com")
	wsSvc := service.NewWorkspaceService(pool, q, statusClock)
	ws, err := wsSvc.Create(ctx, owner, service.CreateWorkspaceInput{Name: "Chief WS", Slug: "chief-ws"})
	if err != nil {
		t.Fatal(err)
	}

	agents := service.NewAgentService(pool, q, statusClock)
	list, err := agents.List(ctx, ws.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("new workspace agents = %+v, want 1 chief of staff", list)
	}
	chief := list[0]
	if !chief.IsChiefOfStaff || chief.Name != service.ChiefOfStaffDefaultName || chief.Description != service.ChiefOfStaffDefaultDescription || chief.RuntimeID != nil {
		t.Fatalf("seeded chief = %+v", chief)
	}

	// Safe Chief archive & restore without creating a duplicate Chief
	archived, err := agents.Archive(ctx, ws.ID, chief.ID)
	if err != nil || archived.ArchivedAt == nil {
		t.Fatalf("Archive(chief) = %+v, %v", archived, err)
	}
	// EnsureChiefOfStaff while archived must return the existing archived Chief without duplicating.
	ensuredWhileArchived, err := agents.EnsureChiefOfStaff(ctx, ws.ID, owner)
	if err != nil || ensuredWhileArchived.ID != chief.ID || ensuredWhileArchived.ArchivedAt == nil {
		t.Fatalf("EnsureChiefOfStaff while archived = %+v, %v", ensuredWhileArchived, err)
	}
	restored, err := agents.Restore(ctx, ws.ID, chief.ID)
	if err != nil || restored.ArchivedAt != nil {
		t.Fatalf("Restore(chief) = %+v, %v", restored, err)
	}

	// EnsureChiefOfStaff is idempotent
	ensured, err := agents.EnsureChiefOfStaff(ctx, ws.ID, owner)
	if err != nil || ensured.ID != chief.ID {
		t.Fatalf("EnsureChiefOfStaff = %+v, %v", ensured, err)
	}

	// Auto-bind on first runtime registration + publish EventAgentChanged
	runtimes := service.NewRuntimeService(pool, q, statusClock)
	var events []string
	runtimes.SetPublisher(testEventPublisher(func(ev service.Event) {
		if ev.Type == service.EventAgentChanged {
			events = append(events, fmt.Sprintf("%s:%v", ev.Type, ev.Value))
		}
	}))
	reg1, err := runtimes.Register(ctx, ws.ID, owner, runtimeInput())
	if err != nil {
		t.Fatal(err)
	}
	firstRuntimeID := reg1.Runtimes[0].ID

	after1, err := agents.Get(ctx, ws.ID, chief.ID)
	if err != nil || after1.RuntimeID == nil || *after1.RuntimeID != firstRuntimeID {
		t.Fatalf("chief after first runtime register = %+v, %v; want runtime %s", after1, err, firstRuntimeID)
	}
	if !slices.Contains(events, fmt.Sprintf("%s:%s", service.EventAgentChanged, chief.ID)) {
		t.Fatalf("expected EventAgentChanged for chief %s, got %v", chief.ID, events)
	}

	// Second runtime registration must NOT overwrite already-bound runtime
	events = nil
	in2 := runtimeInput()
	in2.MachineID = "machine-02"
	in2.MachineName = "Second Machine"
	if _, err := runtimes.Register(ctx, ws.ID, owner, in2); err != nil {
		t.Fatal(err)
	}
	after2, err := agents.Get(ctx, ws.ID, chief.ID)
	if err != nil || after2.RuntimeID == nil || *after2.RuntimeID != firstRuntimeID {
		t.Fatalf("chief after second runtime register = %+v, %v; want unchanged runtime %s", after2, err, firstRuntimeID)
	}
	if len(events) != 0 {
		t.Fatalf("unexpected EventAgentChanged on second runtime register: %v", events)
	}
}

type testEventPublisher func(service.Event)

func (f testEventPublisher) Publish(ev service.Event) {
	f(ev)
}

func TestSixKindMentionsParsingAndValidation(t *testing.T) {
	t.Parallel()
	f := newMultiAgentSquadFixture(t)
	ctx := t.Context()

	worker := f.createBoundAgent(t, "MentionWorker")
	squad, err := f.squads.Create(ctx, f.ws, f.owner, service.SquadInput{
		Name:          new("MentionSquad"),
		LeaderAgentID: &worker.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	proj, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("MentionProject")})
	if err != nil {
		t.Fatal(err)
	}
	wfID, err := f.q.GetDefaultWorkflowID(ctx, f.ws)
	if err != nil {
		t.Fatal(err)
	}
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("MentionIssue")})
	if err != nil {
		t.Fatal(err)
	}

	body := strings.Join([]string{
		fmt.Sprintf("[Owner](mention://member/%s)", f.owner),
		fmt.Sprintf("[Worker](mention://agent/%s)", worker.ID),
		fmt.Sprintf("[Squad](mention://squad/%s)", squad.ID),
		fmt.Sprintf("[Issue](mention://issue/%s)", issue.ID),
		fmt.Sprintf("[Project](mention://project/%s)", proj.ID),
		fmt.Sprintf("[Workflow](mention://workflow/%s)", wfID),
		fmt.Sprintf("[Bad](mention://unknown/%s)", uuid.New()),
	}, " ")

	parsed := service.ParseMentions(body)
	want := []service.Mention{
		{Type: "member", ID: f.owner},
		{Type: "agent", ID: worker.ID},
		{Type: "squad", ID: squad.ID},
		{Type: "issue", ID: issue.ID},
		{Type: "project", ID: proj.ID},
		{Type: "workflow", ID: wfID},
	}
	if !slices.Equal(parsed, want) {
		t.Fatalf("ParseMentions = %+v, want %+v", parsed, want)
	}

	// Valid 6-kind comment mention succeeds
	if _, err := f.comments.Create(ctx, f.ws, issue.Identifier, f.actor, service.CreateCommentInput{Body: body}); err != nil {
		t.Fatalf("Create comment with 6-kind mentions failed: %v", err)
	}

	// An unavailable target does not prevent a comment from being saved.
	wsSvc := service.NewWorkspaceService(f.pool, f.q, statusClock)
	otherWSRow, err := wsSvc.Create(ctx, f.owner, service.CreateWorkspaceInput{Name: "Other", Slug: "other-mentions"})
	if err != nil {
		t.Fatal(err)
	}
	otherWS := otherWSRow.ID
	otherProj, err := projects.Create(ctx, otherWS, f.owner, service.ProjectInput{Name: new("OtherProj")})
	if err != nil {
		t.Fatal(err)
	}
	otherWF, err := f.q.GetDefaultWorkflowID(ctx, otherWS)
	if err != nil {
		t.Fatal(err)
	}
	for _, badBody := range []string{
		fmt.Sprintf("[CrossProj](mention://project/%s)", otherProj.ID),
		fmt.Sprintf("[MissingProj](mention://project/%s)", uuid.New()),
		fmt.Sprintf("[CrossWF](mention://workflow/%s)", otherWF),
		fmt.Sprintf("[MissingWF](mention://workflow/%s)", uuid.New()),
	} {
		saved, err := f.comments.Create(ctx, f.ws, issue.Identifier, f.actor, service.CreateCommentInput{Body: badBody})
		if err != nil || saved.Body != badBody {
			t.Errorf("save unavailable target %q: %v", badBody, err)
		}
	}
}

func TestChatContextSkillAndAboutMeBundleAssembly(t *testing.T) {
	t.Parallel()
	f := newMultiAgentSquadFixture(t)
	ctx := t.Context()

	account := service.NewAccountService(f.pool, f.q, config.Config{}, statusClock, nil)
	if _, err := account.UpdateAboutMe(ctx, f.owner, "  Platform architect focused on Go & Vue.  "); err != nil {
		t.Fatal(err)
	}

	chief, err := f.agents.EnsureChiefOfStaff(ctx, f.ws, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	worker := f.createBoundAgent(t, "BackendWorker")
	squad, err := f.squads.Create(ctx, f.ws, f.owner, service.SquadInput{
		Name:          new("ReviewSquad"),
		Description:   new("Handles backend reviews"),
		Mode:          new("parallel_review"),
		LeaderAgentID: &worker.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	proj, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{
		Name:        new("Baton Core"),
		Description: new("Core platform repo"),
	})
	if err != nil {
		t.Fatal(err)
	}
	wfID, err := f.q.GetDefaultWorkflowID(ctx, f.ws)
	if err != nil {
		t.Fatal(err)
	}
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title:       new("Implement Feature X"),
		Description: new("Feature X details"),
		Priority:    new("high"),
	})
	if err != nil {
		t.Fatal(err)
	}

	skills := service.NewSkillService(f.pool, f.q, statusClock)
	imported, err := skills.ImportBundle(ctx, f.ws, f.owner, service.SkillImportBundle{
		Name:        "code-review",
		Description: "Structured code review checklist",
		Content:     "# Review Checklist\nCheck tests.",
		Files:       []service.SkillFileInput{{RelPath: "checklist.md", Content: "Verify edge cases"}},
	}, "abort")
	if err != nil {
		t.Fatal(err)
	}
	skill := imported.Skill

	wsSvc := service.NewWorkspaceService(f.pool, f.q, statusClock)
	otherWSRow, err := wsSvc.Create(ctx, f.owner, service.CreateWorkspaceInput{Name: "OtherChatWS", Slug: "other-chat-ws"})
	if err != nil {
		t.Fatal(err)
	}
	otherWS := otherWSRow.ID
	otherProj, err := projects.Create(ctx, otherWS, f.owner, service.ProjectInput{Name: new("SecretProject")})
	if err != nil {
		t.Fatal(err)
	}

	chats := service.NewChatService(f.pool, f.q, statusClock, f.runs)
	chat, err := chats.Create(ctx, f.ws, f.owner, service.CreateChatInput{AgentID: chief.ID})
	if err != nil {
		t.Fatal(err)
	}

	msgBody := strings.Join([]string{
		fmt.Sprintf("Review [Baton Core](mention://project/%s)", proj.ID), // duplicates ContextProjectID
		fmt.Sprintf("with [BackendWorker](mention://agent/%s)", worker.ID),
		fmt.Sprintf("and [ReviewSquad](mention://squad/%s)", squad.ID),
		fmt.Sprintf("for [Issue](mention://issue/%s)", issue.ID),
		fmt.Sprintf("using [Workflow](mention://workflow/%s)", wfID),
		fmt.Sprintf("cc [Owner](mention://member/%s)", f.owner),
		fmt.Sprintf("ignore [Other](mention://project/%s)", otherProj.ID),
	}, " ")

	sent, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{
		Body:             msgBody,
		SkillSlug:        "CODE-REVIEW", // case-insensitive match for "code-review"
		ContextProjectID: &proj.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	bundle := f.claimByRunID(t, sent.Run.ID)
	if !bundle.Agent.IsChiefOfStaff {
		t.Fatal("expected bundle.Agent.IsChiefOfStaff == true")
	}
	if bundle.UserAboutMe != "Platform architect focused on Go & Vue." {
		t.Fatalf("bundle.UserAboutMe = %q", bundle.UserAboutMe)
	}
	if bundle.Chat == nil {
		t.Fatal("expected bundle.Chat to be populated")
	}
	if bundle.Chat.RequestedSkill == nil || bundle.Chat.RequestedSkill.ID != skill.ID || len(bundle.Chat.RequestedSkill.Files) != 1 {
		t.Fatalf("bundle.Chat.RequestedSkill = %+v, want skill %s with 1 file", bundle.Chat.RequestedSkill, skill.ID)
	}
	if len(bundle.Chat.ContextItems) != 6 {
		t.Fatalf("bundle.Chat.ContextItems len = %d (%+v), want 6 deduplicated workspace-scoped items", len(bundle.Chat.ContextItems), bundle.Chat.ContextItems)
	}
	kinds := map[string]protocol.ChatContextItem{}
	for _, item := range bundle.Chat.ContextItems {
		kinds[item.Kind] = item
		if item.ID == otherProj.ID.String() {
			t.Fatal("cross-workspace project leaked into Chat.ContextItems")
		}
	}
	for _, wantKind := range []string{"project", "agent", "squad", "issue", "workflow", "member"} {
		if _, ok := kinds[wantKind]; !ok {
			t.Errorf("missing context item kind %q in %+v", wantKind, bundle.Chat.ContextItems)
		}
	}
}

func TestJoinedParentWakeup(t *testing.T) {
	t.Parallel()
	f := newMultiAgentSquadFixture(t)
	ctx := t.Context()

	parentAgent := f.createBoundAgent(t, "ParentOrchestrator")
	parent, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title:       new("Epic Task"),
		StatusKey:   new("backlog"), // avoid initial assign run
		SetAssignee: true,
		Assignee:    &service.Actor{Type: service.ActorAgent, ID: parentAgent.ID},
	})
	if err != nil {
		t.Fatal(err)
	}

	child1, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title:    new("Subtask 1"),
		ParentID: new(pgconv.UUID(parent.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	child2, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title:    new("Subtask 2"),
		ParentID: new(pgconv.UUID(parent.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}

	listParentRuns := func(issueID uuid.UUID) []db.Run {
		t.Helper()
		runs, _, err := f.runs.List(ctx, f.ws, service.RunListInput{IssueID: pgconv.UUID(issueID), Limit: 20})
		if err != nil {
			t.Fatal(err)
		}
		return runs
	}

	// 1 of 2 children done -> NO wakeup on parent
	ctxActor := service.WithMemberActor(ctx, f.owner)
	if _, err := f.issues.Move(ctxActor, f.ws, child1.Identifier, service.IssueMoveInput{StatusKey: "done"}); err != nil {
		t.Fatal(err)
	}
	if runs := listParentRuns(parent.ID); len(runs) != 0 {
		t.Fatalf("after 1 of 2 done, parent runs = %+v, want 0", runs)
	}

	// 2 of 2 children done (via Update) -> EXACTLY 1 children_completed wakeup on parent
	if _, err := f.issues.Update(ctxActor, f.ws, child2.Identifier, service.IssueInput{StatusKey: new("done")}); err != nil {
		t.Fatal(err)
	}
	runs := listParentRuns(parent.ID)
	if len(runs) != 1 || runs[0].TriggerKind != "children_completed" || runs[0].AgentID != parentAgent.ID {
		t.Fatalf("after 2 of 2 done, parent runs = %+v, want 1 children_completed for %s", runs, parentAgent.ID)
	}

	// Idempotent dedup: moving child2 to cancelled (closed category) while children_completed is queued must NOT enqueue a second run
	if _, err := f.issues.Move(ctxActor, f.ws, child2.Identifier, service.IssueMoveInput{StatusKey: "cancelled"}); err != nil {
		t.Fatal(err)
	}
	if runsAfter := listParentRuns(parent.ID); len(runsAfter) != 1 {
		t.Fatalf("after duplicate terminal child move, parent runs = %d, want 1", len(runsAfter))
	}

	// Claim parent run -> bundle.JoinedChildren contains both children!
	bundle := f.claimByRunID(t, runs[0].ID)
	if len(bundle.JoinedChildren) != 2 {
		t.Fatalf("bundle.JoinedChildren = %+v, want 2 children", bundle.JoinedChildren)
	}
	if bundle.JoinedChildren[0].ID != child1.ID || bundle.JoinedChildren[0].Category != "done" ||
		bundle.JoinedChildren[1].ID != child2.ID || bundle.JoinedChildren[1].Category != "closed" {
		t.Fatalf("unexpected JoinedChildren = %+v", bundle.JoinedChildren)
	}

	// Squad-assigned parent with all children cancelled -> wakes squad leader; moving child to done after consuming wakes again!
	leader := f.createBoundAgent(t, "SquadParentLeader")
	sq, err := f.squads.Create(ctx, f.ws, f.owner, service.SquadInput{
		Name:          new("ParentSquad"),
		LeaderAgentID: &leader.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	sqParent, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title:       new("Squad Epic"),
		StatusKey:   new("backlog"),
		SetAssignee: true,
		Assignee:    &service.Actor{Type: service.ActorSquad, ID: sq.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	sqChild, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title:    new("Squad Subtask"),
		ParentID: new(pgconv.UUID(sqParent.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Move(ctxActor, f.ws, sqChild.Identifier, service.IssueMoveInput{StatusKey: "cancelled"}); err != nil {
		t.Fatal(err)
	}
	sqRuns := listParentRuns(sqParent.ID)
	if len(sqRuns) != 1 || sqRuns[0].TriggerKind != "children_completed" || sqRuns[0].AgentID != leader.ID || sqRuns[0].SquadID.Bytes != sq.ID {
		t.Fatalf("all-cancelled children should wake squad parent leader: runs=%+v", sqRuns)
	}
	sqClaim := f.claimByRunID(t, sqRuns[0].ID)
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, sqClaim.Run.ID, protocol.FinishRunRequest{RuntimeID: f.runtime.ID, Generation: f.runtime.Generation, Outcome: "completed"}); err != nil {
		t.Fatal(err)
	}
	// Moving child to done yields a new status token and wakes squad leader again!
	if _, err := f.issues.Move(ctxActor, f.ws, sqChild.Identifier, service.IssueMoveInput{StatusKey: "done"}); err != nil {
		t.Fatal(err)
	}
	sqRuns = listParentRuns(sqParent.ID)
	if len(sqRuns) != 2 {
		t.Fatalf("squad parent wakeup runs after done transition = %+v, want 2", sqRuns)
	}
}

func TestSquadBriefPreviewAndAccountAboutMe(t *testing.T) {
	t.Parallel()
	f := newMultiAgentSquadFixture(t)
	ctx := t.Context()

	leader := f.createBoundAgent(t, "Synthesizer")
	rev := f.createBoundAgent(t, "SecReviewer")

	prSquad, err := f.squads.Create(ctx, f.ws, f.owner, service.SquadInput{
		Name:          new("Parallel Review"),
		Mode:          new("parallel_review"),
		Instructions:  new("Check security and tests."),
		LeaderAgentID: &leader.ID,
		Members: &[]service.SquadMemberInput{
			{MemberType: service.ActorAgent, MemberID: leader.ID, Role: "Lead Synthesizer"},
			{MemberType: service.ActorAgent, MemberID: rev.ID, Role: "Security Reviewer"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	previews, err := f.squads.BriefPreview(ctx, f.ws, prSquad.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(previews) != 2 {
		t.Fatalf("BriefPreview len = %d, want 2", len(previews))
	}
	var leaderPreview, memberPreview service.SquadMemberBriefPreview
	for _, p := range previews {
		if p.IsLeader {
			leaderPreview = p
		} else {
			memberPreview = p
		}
	}
	if !strings.Contains(leaderPreview.BriefMarkdown, "Rules (parallel_review synthesis)") {
		t.Errorf("leader brief missing synthesis rules:\n%s", leaderPreview.BriefMarkdown)
	}
	if !strings.Contains(memberPreview.BriefMarkdown, "Review Rule (parallel_review)") || !strings.Contains(memberPreview.BriefMarkdown, "Security Reviewer") {
		t.Errorf("member brief missing reviewer rules/role:\n%s", memberPreview.BriefMarkdown)
	}

	// Maker-checker brief preview
	mcSquad, err := f.squads.Create(ctx, f.ws, f.owner, service.SquadInput{
		Name:          new("Maker Checker"),
		Mode:          new("maker_checker"),
		LeaderAgentID: &leader.ID,
		Members: &[]service.SquadMemberInput{
			{MemberType: service.ActorAgent, MemberID: leader.ID, Role: "Checker"},
			{MemberType: service.ActorAgent, MemberID: rev.ID, Role: "Maker"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	mcPreviews, err := f.squads.BriefPreview(ctx, f.ws, mcSquad.ID)
	if err != nil || len(mcPreviews) != 2 {
		t.Fatalf("mc BriefPreview = %+v, %v", mcPreviews, err)
	}
	for _, p := range mcPreviews {
		if p.IsLeader && !strings.Contains(p.BriefMarkdown, "Rules (maker_checker checker)") {
			t.Errorf("mc leader brief missing checker rules:\n%s", p.BriefMarkdown)
		}
		if !p.IsLeader && !strings.Contains(p.BriefMarkdown, "Maker Rule (maker_checker)") {
			t.Errorf("mc member brief missing maker rules:\n%s", p.BriefMarkdown)
		}
	}

	// AccountService UpdateAboutMe validation
	account := service.NewAccountService(f.pool, f.q, config.Config{}, statusClock, nil)
	if _, err := account.UpdateAboutMe(ctx, f.owner, strings.Repeat("a", 2001)); !errors.As(err, new(service.ErrValidation)) {
		t.Fatalf("2001-rune about_me err = %v, want ErrValidation", err)
	}
	if _, err := account.UpdateAboutMe(ctx, f.owner, "bad\x00text"); !errors.As(err, new(service.ErrValidation)) {
		t.Fatalf("NUL about_me err = %v, want ErrValidation", err)
	}
	updated, err := account.UpdateAboutMe(ctx, f.owner, "  Hello Baton  ")
	if err != nil || updated.AboutMe != "Hello Baton" {
		t.Fatalf("UpdateAboutMe = %+v, %v", updated, err)
	}
}

func claimAssignedIssue(t *testing.T, f multiAgentSquadFixture, agentID uuid.UUID) *protocol.RunExecutionBundle {
	t.Helper()
	issue, err := f.issues.Create(t.Context(), f.ws, f.actor, service.IssueInput{
		Title: new("Verify role"), StatusKey: new("todo"), SetAssignee: true, Assignee: &service.Actor{Type: service.ActorAgent, ID: agentID},
	})
	if err != nil {
		t.Fatal(err)
	}
	runs, _, err := f.runs.List(t.Context(), f.ws, service.RunListInput{IssueID: pgconv.UUID(issue.ID), Limit: 2})
	if err != nil || len(runs) != 1 {
		t.Fatalf("assigned issue runs = %v, err = %v", runs, err)
	}
	return f.claimByRunID(t, runs[0].ID)
}

func TestClaimedChiefRunCarriesBuiltinInstructions(t *testing.T) {
	t.Parallel()
	f := newMultiAgentSquadFixture(t)
	ctx := t.Context()
	chief, err := f.agents.EnsureChiefOfStaff(ctx, f.ws, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	const notes = "只用中文。"
	_, err = f.agents.Update(ctx, f.ws, chief.ID, service.AgentInput{Instructions: new(notes), MaxConcurrency: new(int32(3))})
	if err != nil {
		t.Fatal(err)
	}
	want := service.ChiefBuiltinInstructions(chief.Name) + "\n\n## 工作区备注\n以下是本工作区追加的要求。与上面的默认做法冲突时以这里为准，但不能取消你的身份和确认要求。\n\n" + notes
	if got := claimAssignedIssue(t, f, chief.ID).Agent.Instructions; got != want {
		t.Fatalf("issue instructions = %q", got)
	}
	chats := service.NewChatService(f.pool, f.q, statusClock, f.runs)
	chat, err := chats.Create(ctx, f.ws, f.owner, service.CreateChatInput{AgentID: chief.ID})
	if err != nil {
		t.Fatal(err)
	}
	sent, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "Hello"})
	if err != nil {
		t.Fatal(err)
	}
	if got := f.claimByRunID(t, sent.Run.ID).Agent.Instructions; got != want {
		t.Fatalf("chat instructions = %q", got)
	}
	_, err = f.agents.Update(ctx, f.ws, chief.ID, service.AgentInput{Name: new("总管")})
	if err != nil {
		t.Fatal(err)
	}
	if got := claimAssignedIssue(t, f, chief.ID).Agent.Instructions; !strings.HasPrefix(got, "你是「总管」") {
		t.Fatalf("renamed chief instructions = %q", got)
	}
}

func TestClaimedOrdinaryAgentInstructionsUnchanged(t *testing.T) {
	t.Parallel()
	f := newMultiAgentSquadFixture(t)
	worker := f.createBoundAgent(t, "Worker")
	const notes = "build things"
	_, err := f.agents.Update(t.Context(), f.ws, worker.ID, service.AgentInput{Instructions: new(notes)})
	if err != nil {
		t.Fatal(err)
	}
	if got := claimAssignedIssue(t, f, worker.ID).Agent.Instructions; got != notes {
		t.Fatalf("worker instructions = %q", got)
	}
}

func TestAgentResponseExposesBuiltinInstructionsOnlyForChief(t *testing.T) {
	t.Parallel()
	f := newMultiAgentSquadFixture(t)
	chief, err := f.agents.EnsureChiefOfStaff(t.Context(), f.ws, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	chief, err = f.agents.Update(t.Context(), f.ws, chief.ID, service.AgentInput{Instructions: new("只用中文。")})
	if err != nil {
		t.Fatal(err)
	}
	if chief.BuiltinInstructions != service.ChiefBuiltinInstructions(chief.Name) || chief.Instructions != "只用中文。" {
		t.Fatalf("unexpected chief response: %+v", chief)
	}
	raw, err := json.Marshal(f.createBoundAgent(t, "Worker"))
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	if _, ok := fields["builtin_instructions"]; ok {
		t.Fatal("ordinary agent exposes builtin_instructions")
	}
}
