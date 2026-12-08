package service_test

import (
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/pkg/agent"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

func TestBuiltinSkillsCatalogAndEngineNeutrality(t *testing.T) {
	t.Parallel()
	chiefSkills := service.BuiltinSkillsForRun(true)
	if len(chiefSkills) == 0 {
		t.Fatal("expected at least one built-in skill for Chief of Staff")
	}
	skill := chiefSkills[0]
	if skill.ID != protocol.ChiefOfStaffSkillID || skill.Name != protocol.ChiefOfStaffSkillName {
		t.Fatalf("unexpected chief built-in skill metadata: %+v", skill)
	}
	if skill.Source != protocol.SkillSourceBuiltin {
		t.Fatalf("source = %q, want %q", skill.Source, protocol.SkillSourceBuiltin)
	}
	if !protocol.IsValidSkillContentHash(skill.ContentHash) || skill.ContentHash != protocol.SkillBundleHash(skill) {
		t.Fatalf("invalid or mismatched content hash: %q", skill.ContentHash)
	}
	if skill.SizeBytes != protocol.SkillBundleSizeBytes(skill) || skill.SizeBytes <= 0 {
		t.Fatalf("unexpected size_bytes: %d", skill.SizeBytes)
	}
	if strings.Contains(skill.Content, "领航狐") || strings.Contains(skill.Description, "领航狐") {
		t.Fatal("built-in skill contains a fixed agent name")
	}
	for _, want := range []string{
		`Chief of Staff`,
		`"$BATON_CLI" runtime list --output json`,
		`"$BATON_CLI" project create`,
		`"$BATON_CLI" project resource add`,
		`"$BATON_CLI" agent create`,
		`"$BATON_CLI" skill list --output json`,
		`baton_update_issue`,
		`--steer`,
		`--summary`,
		`review-decided`,
		`inline review card`,
		`wakeup's creation time`,
		`Do not post an acceptance comment`,
		`all other pending wakeups in this chat`,
		`baton_wakeup_cancel`,
		`"$BATON_CLI" squad create`,
		`leader_dispatch`,
		`direct_handoff`,
		`parallel_review`,
		`maker_checker`,
		`"$BATON_CLI" issue create`,
		`"$BATON_CLI" issue get`,
		`mention://project/`,
		`mention://issue/`,
		`mention://agent/`,
		`mention://squad/`,
		`Member timezone`,
		`git push`,
	} {
		if !strings.Contains(skill.Content, want) {
			t.Errorf("built-in chief-of-staff SKILL.md missing %q", want)
		}
	}

	// Embedded server built-in skills must remain engine-neutral (no concrete CLI names).
	for _, kind := range append(agent.EngineKinds(), "opencode") {
		re := regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(kind) + `\b`)
		if re.MatchString(skill.Content) || re.MatchString(skill.Description) {
			t.Errorf("built-in skill mentions concrete CLI name %q", kind)
		}
	}

	// Non-chief runs do not receive chief-only built-in skills.
	for _, s := range service.BuiltinSkillsForRun(false) {
		if s.ID == protocol.ChiefOfStaffSkillID || s.Name == protocol.ChiefOfStaffSkillName {
			t.Fatalf("non-chief run received chief built-in skill: %+v", s)
		}
	}
}

func TestComposeChiefPlatformInstructions(t *testing.T) {
	t.Parallel()
	if got := service.ComposeChiefPlatformInstructions("接力官", nil); got != nil {
		t.Fatalf("nil chat returned %+v, want nil", got)
	}
	if got := service.ComposeChiefPlatformInstructions("接力官", &protocol.ChatExecutionSnapshot{DocumentDiscussion: true}); got != nil {
		t.Fatalf("doc discussion returned %+v, want nil", got)
	}
	if got := service.ComposeChiefPlatformInstructions("接力官", &protocol.ChatExecutionSnapshot{IssueCreation: true}); got != nil {
		t.Fatalf("issue creation returned %+v, want nil", got)
	}

	for _, tc := range []struct {
		name       string
		agentName  string
		visibility string
		auto       bool
		wantSys    []string
		wantMode   string
		forbidMode string
	}{
		{
			name: "private confirm first", agentName: "接力官", visibility: "private", auto: false,
			wantSys:    []string{"You are the workspace Chief of Staff, named 接力官.", "In this private chat,", "Follow the bundled baton-chief-of-staff skill."},
			wantMode:   "Execution mode: CONFIRM FIRST.",
			forbidMode: "Execution mode: AUTOPILOT",
		},
		{
			name: "workspace autopilot unnamed", agentName: "", visibility: "workspace", auto: true,
			wantSys:    []string{"You are the workspace Chief of Staff.", "In this shared workspace topic,", "originator's own inbox", "originator is a workspace admin or owner"},
			wantMode:   "Execution mode: AUTOPILOT (AUTO).",
			forbidMode: "Execution mode: CONFIRM FIRST",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := service.ComposeChiefPlatformInstructions(tc.agentName, &protocol.ChatExecutionSnapshot{
				Visibility: tc.visibility,
				AutoMode:   tc.auto,
			})
			if got == nil {
				t.Fatal("expected non-nil PlatformInstructions")
			}
			for _, want := range tc.wantSys {
				if !strings.Contains(got.SystemSection, want) {
					t.Errorf("SystemSection missing %q: %q", want, got.SystemSection)
				}
			}
			if !strings.Contains(got.ChatModeSection, tc.wantMode) {
				t.Errorf("ChatModeSection missing %q: %q", tc.wantMode, got.ChatModeSection)
			}
			if strings.Contains(got.ChatModeSection, tc.forbidMode) {
				t.Errorf("ChatModeSection unexpectedly contains %q: %q", tc.forbidMode, got.ChatModeSection)
			}
			if !strings.Contains(got.ChatModeSection, "Wait for explicit confirmation of the preview before creating or substantially changing an agent or squad.") {
				t.Errorf("ChatModeSection missing preview confirmation: %q", got.ChatModeSection)
			}
		})
	}
}

func TestRunClaimCapabilityMatrixReceiptAndResolveAuthorization(t *testing.T) {
	t.Parallel()
	f := newMultiAgentSquadFixture(t)
	ctx := t.Context()

	chief, err := f.agents.EnsureChiefOfStaff(ctx, f.ws, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	worker := f.createBoundAgent(t, "SkillWorker")
	skills := service.NewSkillService(f.pool, f.q, statusClock)

	boundImp, err := skills.ImportBundle(ctx, f.ws, f.owner, service.SkillImportBundle{
		Name:        "workspace-check",
		Description: "Check workspace conventions",
		Content:     "# Workspace Check\nVerify conventions.\n",
		Files:       []service.SkillFileInput{{RelPath: "rules/check.md", Content: "Rule 1"}},
	}, "abort")
	if err != nil {
		t.Fatal(err)
	}
	slashImp, err := skills.ImportBundle(ctx, f.ws, f.owner, service.SkillImportBundle{
		Name:        "slash-helper",
		Description: "One-turn slash skill",
		Content:     "# Slash Helper\nHelp with one turn.\n",
	}, "abort")
	if err != nil {
		t.Fatal(err)
	}
	unboundImp, err := skills.ImportBundle(ctx, f.ws, f.owner, service.SkillImportBundle{
		Name:        "unbound-secret",
		Description: "Not attached to chief",
		Content:     "# Unbound\nPrivate instructions.\n",
	}, "abort")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := skills.BindSkill(ctx, f.ws, chief.ID, boundImp.Skill.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := skills.BindSkill(ctx, f.ws, worker.ID, boundImp.Skill.ID, true); err != nil {
		t.Fatal(err)
	}

	// Create a second workspace with its own skill and runtime to test cross-workspace isolation.
	wsSvc := service.NewWorkspaceService(f.pool, f.q, statusClock)
	otherWSRow, err := wsSvc.Create(ctx, f.owner, service.CreateWorkspaceInput{Name: "Other Skill WS", Slug: "other-skill-ws"})
	if err != nil {
		t.Fatal(err)
	}
	otherSkill, err := skills.ImportBundle(ctx, otherWSRow.ID, f.owner, service.SkillImportBundle{
		Name:        "other-ws-skill",
		Description: "Other workspace skill",
		Content:     "# Other WS\nDo not leak.\n",
	}, "abort")
	if err != nil {
		t.Fatal(err)
	}
	otherReg, err := f.runtimes.Register(ctx, otherWSRow.ID, f.owner, runtimeInput())
	if err != nil {
		t.Fatal(err)
	}
	otherWSRuntime := otherReg.Runtimes[0]

	// Register a second runtime in the SAME workspace (different machine) to test wrong-runtime rejection.
	secondRTIn := runtimeInput()
	secondRTIn.MachineID = "machine-second"
	secondReg, err := f.runtimes.Register(ctx, f.ws, f.owner, secondRTIn)
	if err != nil {
		t.Fatal(err)
	}
	secondRT := secondReg.Runtimes[0]

	claimWithCaps := func(t *testing.T, runID uuid.UUID, caps []string) *protocol.RunExecutionBundle {
		t.Helper()
		for range 12 {
			bundle, err := f.runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{
				RuntimeID:    f.runtime.ID,
				Generation:   f.runtime.Generation,
				Capabilities: caps,
			})
			if err != nil {
				t.Fatalf("Claim(%v): %v", caps, err)
			}
			if bundle == nil {
				t.Fatalf("Claim(%v) returned nil waiting for run %s", caps, runID)
			}
			if bundle.Run.ID == runID {
				return bundle
			}
			if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bundle.Run.ID, protocol.FinishRunRequest{
				RuntimeID: f.runtime.ID, Generation: f.runtime.Generation, Outcome: "completed",
			}); err != nil {
				t.Fatal(err)
			}
		}
		t.Fatalf("did not claim run %s", runID)
		return nil
	}

	// 1. Old daemon (no capabilities) claims a Chief issue run -> inline skills with built-in first, no SkillRefs, no PlatformInstructions, receipt lists built-in + workspace skill.
	oldIssue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title: new("Old daemon chief issue"), StatusKey: new("todo"), SetAssignee: true,
		Assignee: &service.Actor{Type: service.ActorAgent, ID: chief.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	oldIssueRuns, _, err := f.runs.List(ctx, f.ws, service.RunListInput{IssueID: pgconv.UUID(oldIssue.ID), Limit: 2})
	if err != nil || len(oldIssueRuns) != 1 {
		t.Fatalf("old issue runs = %v, %v", oldIssueRuns, err)
	}
	oldBundle := claimWithCaps(t, oldIssueRuns[0].ID, nil)
	if len(oldBundle.SkillRefs) != 0 || oldBundle.PlatformInstructions != nil {
		t.Fatalf("old daemon unexpectedly got refs=%+v platform=%+v", oldBundle.SkillRefs, oldBundle.PlatformInstructions)
	}
	if len(oldBundle.Skills) != 2 || oldBundle.Skills[0].ID != protocol.ChiefOfStaffSkillID || oldBundle.Skills[1].ID != boundImp.Skill.ID {
		t.Fatalf("old daemon skills = %+v, want [chief-builtin, workspace-check]", oldBundle.Skills)
	}
	if oldBundle.Skills[0].Content == "" || oldBundle.Skills[1].Content == "" {
		t.Fatal("old daemon expected full inline skill content")
	}
	oldRunRow, err := f.runs.Get(ctx, f.ws, oldBundle.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(oldRunRow.ContextReceipt), protocol.ChiefOfStaffSkillName) || !strings.Contains(string(oldRunRow.ContextReceipt), "workspace-check") {
		t.Fatalf("old daemon receipt missing skills: %s", oldRunRow.ContextReceipt)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, oldBundle.Run.ID, protocol.FinishRunRequest{
		RuntimeID: f.runtime.ID, Generation: f.runtime.Generation, Outcome: "completed",
	}); err != nil {
		t.Fatal(err)
	}

	// 2. New daemon (skill-bundles-v1 + platform-skill-v1) claims a Chief issue run -> SkillRefs only, receipt still lists both skills!
	newIssue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title: new("New daemon chief issue"), StatusKey: new("todo"), SetAssignee: true,
		Assignee: &service.Actor{Type: service.ActorAgent, ID: chief.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	newIssueRuns, _, err := f.runs.List(ctx, f.ws, service.RunListInput{IssueID: pgconv.UUID(newIssue.ID), Limit: 2})
	if err != nil || len(newIssueRuns) != 1 {
		t.Fatalf("new issue runs = %v, %v", newIssueRuns, err)
	}
	newCaps := []string{protocol.DaemonCapabilitySkillBundlesV1, protocol.DaemonCapabilityPlatformSkillV1}
	newIssueBundle := claimWithCaps(t, newIssueRuns[0].ID, newCaps)
	if len(newIssueBundle.Skills) != 0 {
		t.Fatalf("new daemon got inline skills: %+v", newIssueBundle.Skills)
	}
	if newIssueBundle.PlatformInstructions != nil {
		t.Fatalf("issue run should not carry chat PlatformInstructions: %+v", newIssueBundle.PlatformInstructions)
	}
	if len(newIssueBundle.SkillRefs) != 2 ||
		newIssueBundle.SkillRefs[0].ID != protocol.ChiefOfStaffSkillID ||
		newIssueBundle.SkillRefs[0].Source != protocol.SkillSourceBuiltin ||
		newIssueBundle.SkillRefs[1].ID != boundImp.Skill.ID ||
		newIssueBundle.SkillRefs[1].Source != protocol.SkillSourceWorkspace ||
		newIssueBundle.SkillRefs[1].FileCount != 1 {
		t.Fatalf("unexpected SkillRefs = %+v", newIssueBundle.SkillRefs)
	}
	newRunRow, err := f.runs.Get(ctx, f.ws, newIssueBundle.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(newRunRow.ContextReceipt), protocol.ChiefOfStaffSkillName) || !strings.Contains(string(newRunRow.ContextReceipt), "workspace-check") {
		t.Fatalf("new daemon receipt missing skills: %s", newRunRow.ContextReceipt)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, newIssueBundle.Run.ID, protocol.FinishRunRequest{
		RuntimeID: f.runtime.ID, Generation: f.runtime.Generation, Outcome: "completed",
	}); err != nil {
		t.Fatal(err)
	}

	// 3. New daemon claims a Chief chat run with a /slash skill -> SkillRefs + RequestedSkillRef + PlatformInstructions!
	chats := service.NewChatService(f.pool, f.q, statusClock, f.runs)
	chat, err := chats.Create(ctx, f.ws, f.owner, service.CreateChatInput{AgentID: chief.ID})
	if err != nil {
		t.Fatal(err)
	}
	sent, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{
		Body:      "Run with slash skill",
		SkillSlug: "slash-helper",
	})
	if err != nil {
		t.Fatal(err)
	}
	chatBundle := claimWithCaps(t, sent.Run.ID, newCaps)
	if len(chatBundle.Skills) != 0 || chatBundle.Chat == nil || chatBundle.Chat.RequestedSkill != nil {
		t.Fatalf("new daemon chat got inline skills: skills=%+v requested=%+v", chatBundle.Skills, chatBundle.Chat)
	}
	if len(chatBundle.SkillRefs) != 2 || chatBundle.SkillRefs[0].ID != protocol.ChiefOfStaffSkillID || chatBundle.SkillRefs[1].ID != boundImp.Skill.ID {
		t.Fatalf("new daemon chat SkillRefs = %+v", chatBundle.SkillRefs)
	}
	if chatBundle.Chat.RequestedSkillRef == nil || chatBundle.Chat.RequestedSkillRef.ID != slashImp.Skill.ID {
		t.Fatalf("new daemon chat RequestedSkillRef = %+v", chatBundle.Chat.RequestedSkillRef)
	}
	if chatBundle.PlatformInstructions == nil ||
		!strings.Contains(chatBundle.PlatformInstructions.SystemSection, "Chief of Staff") ||
		!strings.Contains(chatBundle.PlatformInstructions.ChatModeSection, "Execution mode: CONFIRM FIRST") {
		t.Fatalf("unexpected chat PlatformInstructions = %+v", chatBundle.PlatformInstructions)
	}

	// 4. ResolveRunSkills happy path: resolves builtin + bound workspace + slash requested skills.
	builtinRef := chatBundle.SkillRefs[0]
	boundRef := chatBundle.SkillRefs[1]
	slashRef := *chatBundle.Chat.RequestedSkillRef
	resolved, err := f.runs.ResolveRunSkills(ctx, f.ws, f.owner, chatBundle.Run.ID, protocol.ResolveRunSkillsRequest{
		RuntimeID:  f.runtime.ID,
		Generation: f.runtime.Generation,
		Refs: []protocol.ResolveRunSkillRef{
			{ID: builtinRef.ID, Source: builtinRef.Source, ContentHash: builtinRef.ContentHash},
			{ID: boundRef.ID, Source: boundRef.Source, ContentHash: boundRef.ContentHash},
			{ID: slashRef.ID, Source: slashRef.Source, ContentHash: slashRef.ContentHash},
		},
	})
	if err != nil {
		t.Fatalf("ResolveRunSkills happy path failed: %v", err)
	}
	if len(resolved.Skills) != 3 ||
		resolved.Skills[0].ID != protocol.ChiefOfStaffSkillID || resolved.Skills[0].ContentHash != builtinRef.ContentHash ||
		resolved.Skills[1].ID != boundImp.Skill.ID || len(resolved.Skills[1].Files) != 1 ||
		resolved.Skills[2].ID != slashImp.Skill.ID {
		t.Fatalf("unexpected resolved skills: %+v", resolved.Skills)
	}

	// 5. ResolveRunSkills authorization & integrity checks:
	// a) Wrong runtime in same workspace -> ErrRuntimeForbidden
	if _, err := f.runs.ResolveRunSkills(ctx, f.ws, f.owner, chatBundle.Run.ID, protocol.ResolveRunSkillsRequest{
		RuntimeID:  secondRT.ID,
		Generation: secondRT.Generation,
		Refs:       []protocol.ResolveRunSkillRef{{ID: builtinRef.ID, Source: builtinRef.Source, ContentHash: builtinRef.ContentHash}},
	}); !errors.Is(err, service.ErrRuntimeForbidden) {
		t.Fatalf("wrong runtime err = %v, want ErrRuntimeForbidden", err)
	}
	// b) Wrong workspace -> ErrRunNotFound (using otherWSRuntime) or ErrRuntimeForbidden (using f.runtime in otherWS)
	if _, err := f.runs.ResolveRunSkills(ctx, otherWSRow.ID, f.owner, chatBundle.Run.ID, protocol.ResolveRunSkillsRequest{
		RuntimeID:  otherWSRuntime.ID,
		Generation: otherWSRuntime.Generation,
		Refs:       []protocol.ResolveRunSkillRef{{ID: builtinRef.ID, Source: builtinRef.Source, ContentHash: builtinRef.ContentHash}},
	}); !errors.Is(err, service.ErrRunNotFound) {
		t.Fatalf("wrong workspace err = %v, want ErrRunNotFound", err)
	}
	// c) Other workspace's skill ID requested on valid run -> ErrRunSkillNotFound
	otherHash := protocol.SkillBundleHash(protocol.SkillBundle{
		Name: otherSkill.Skill.Name, Description: otherSkill.Skill.Description, Content: otherSkill.Skill.Content,
	})
	if _, err := f.runs.ResolveRunSkills(ctx, f.ws, f.owner, chatBundle.Run.ID, protocol.ResolveRunSkillsRequest{
		RuntimeID:  f.runtime.ID,
		Generation: f.runtime.Generation,
		Refs:       []protocol.ResolveRunSkillRef{{ID: otherSkill.Skill.ID, Source: protocol.SkillSourceWorkspace, ContentHash: otherHash}},
	}); !errors.Is(err, service.ErrRunSkillNotFound) {
		t.Fatalf("other workspace skill err = %v, want ErrRunSkillNotFound", err)
	}
	// d) Unbound skill in same workspace -> ErrRunSkillNotFound
	unboundHash := protocol.SkillBundleHash(protocol.SkillBundle{
		Name: unboundImp.Skill.Name, Description: unboundImp.Skill.Description, Content: unboundImp.Skill.Content,
	})
	if _, err := f.runs.ResolveRunSkills(ctx, f.ws, f.owner, chatBundle.Run.ID, protocol.ResolveRunSkillsRequest{
		RuntimeID:  f.runtime.ID,
		Generation: f.runtime.Generation,
		Refs:       []protocol.ResolveRunSkillRef{{ID: unboundImp.Skill.ID, Source: protocol.SkillSourceWorkspace, ContentHash: unboundHash}},
	}); !errors.Is(err, service.ErrRunSkillNotFound) {
		t.Fatalf("unbound skill err = %v, want ErrRunSkillNotFound", err)
	}
	// e) Unknown / mismatched hash on a valid skill -> ErrRunSkillHashMismatch
	if _, err := f.runs.ResolveRunSkills(ctx, f.ws, f.owner, chatBundle.Run.ID, protocol.ResolveRunSkillsRequest{
		RuntimeID:  f.runtime.ID,
		Generation: f.runtime.Generation,
		Refs:       []protocol.ResolveRunSkillRef{{ID: boundRef.ID, Source: boundRef.Source, ContentHash: strings.Repeat("0", 64)}},
	}); !errors.Is(err, service.ErrRunSkillHashMismatch) {
		t.Fatalf("unknown hash err = %v, want ErrRunSkillHashMismatch", err)
	}
	// f) Finished run -> ErrRunNotActive
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, chatBundle.Run.ID, protocol.FinishRunRequest{
		RuntimeID: f.runtime.ID, Generation: f.runtime.Generation, Outcome: "completed", FinalText: "done",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runs.ResolveRunSkills(ctx, f.ws, f.owner, chatBundle.Run.ID, protocol.ResolveRunSkillsRequest{
		RuntimeID:  f.runtime.ID,
		Generation: f.runtime.Generation,
		Refs:       []protocol.ResolveRunSkillRef{{ID: builtinRef.ID, Source: builtinRef.Source, ContentHash: builtinRef.ContentHash}},
	}); !errors.Is(err, service.ErrRunNotActive) {
		t.Fatalf("finished run err = %v, want ErrRunNotActive", err)
	}

	// 6. Non-chief run cannot resolve chief built-in skill!
	workerIssue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title: new("Worker issue"), StatusKey: new("todo"), SetAssignee: true,
		Assignee: &service.Actor{Type: service.ActorAgent, ID: worker.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	workerRuns, _, err := f.runs.List(ctx, f.ws, service.RunListInput{IssueID: pgconv.UUID(workerIssue.ID), Limit: 2})
	if err != nil || len(workerRuns) != 1 {
		t.Fatalf("worker runs = %v, %v", workerRuns, err)
	}
	workerBundle := claimWithCaps(t, workerRuns[0].ID, newCaps)
	if len(workerBundle.SkillRefs) != 1 || workerBundle.SkillRefs[0].ID != boundImp.Skill.ID {
		t.Fatalf("worker SkillRefs = %+v, want only workspace-check", workerBundle.SkillRefs)
	}
	if _, err := f.runs.ResolveRunSkills(ctx, f.ws, f.owner, workerBundle.Run.ID, protocol.ResolveRunSkillsRequest{
		RuntimeID:  f.runtime.ID,
		Generation: f.runtime.Generation,
		Refs:       []protocol.ResolveRunSkillRef{{ID: builtinRef.ID, Source: builtinRef.Source, ContentHash: builtinRef.ContentHash}},
	}); !errors.Is(err, service.ErrRunSkillNotFound) {
		t.Fatalf("non-chief requesting chief skill err = %v, want ErrRunSkillNotFound", err)
	}
}
