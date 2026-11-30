package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"baton/server/internal/service"
	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

func TestTruncateUTF8PreservesRunes(t *testing.T) {
	// Each CJK rune is 3 bytes in UTF-8.
	s := "你好世界测试"
	got := truncateUTF8(s, 7)
	if !utf8.ValidString(got) || got != "你好" || len(got) != 6 {
		t.Fatalf("truncateUTF8(%q, 7) = %q (len=%d)", s, got, len(got))
	}
	if truncateUTF8(s, len(s)) != s {
		t.Fatal("truncateUTF8 modified string within budget")
	}
	if truncateUTF8(s, 0) != "" {
		t.Fatal("truncateUTF8(0) was not empty")
	}
}

func piSessionHeaderLine(t *testing.T, id, cwd string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"type":      "session",
		"version":   3,
		"id":        id,
		"timestamp": "2026-11-27T12:00:00.000Z",
		"cwd":       cwd,
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw) + "\n"
}

func TestHasLocalSession(t *testing.T) {
	dir := t.TempDir()
	workDir := t.TempDir()
	otherWorkDir := t.TempDir()

	if hasLocalSession(dir, "missing", workDir) {
		t.Fatal("matched non-existent session")
	}
	for _, bad := range []string{"", "bad\x01id", "../escape", "a/b", `a\b`, ".", "..", "foo.jsonl", "bad id"} {
		if hasLocalSession(dir, bad, workDir) {
			t.Fatalf("accepted invalid session ID %q", bad)
		}
	}
	if hasLocalSession("", "abc", workDir) || hasLocalSession(dir, "abc", "") {
		t.Fatal("accepted empty sessionDir or workDir")
	}

	// Valid Pi 1.6.1 JSONL session headers matching workDir.
	writeTestFile(t, filepath.Join(dir, "2026-11-27T12-00-00-000Z_sess-ts.jsonl"), piSessionHeaderLine(t, "sess-ts", workDir)+`{"type":"message"}`+"\n")
	writeTestFile(t, filepath.Join(dir, "opaque.jsonl"), piSessionHeaderLine(t, "sess-header", workDir)+`{"type":"message"}`+"\n")

	// Empty file or filename-only match MUST NOT match.
	writeTestFile(t, filepath.Join(dir, "sess-empty.jsonl"), "")
	writeTestFile(t, filepath.Join(dir, "sess-braces.jsonl"), `{}`+"\n")
	writeTestFile(t, filepath.Join(dir, "2026-11-27_sess-notype.jsonl"), `{"id":"sess-notype","cwd":"`+workDir+`"}`+"\n")
	// Wrong cwd MUST NOT match (Pi would create a fresh session).
	writeTestFile(t, filepath.Join(dir, "2026-11-27_sess-wrong-cwd.jsonl"), piSessionHeaderLine(t, "sess-wrong-cwd", otherWorkDir))
	// Non-jsonl file MUST NOT match.
	writeTestFile(t, filepath.Join(dir, "sess-txt.txt"), piSessionHeaderLine(t, "sess-txt", workDir))

	for _, id := range []string{"sess-ts", "sess-header"} {
		if !hasLocalSession(dir, id, workDir) {
			t.Errorf("expected local session %q to be found", id)
		}
	}
	for _, id := range []string{"sess-empty", "sess-braces", "sess-notype", "sess-wrong-cwd", "sess-txt", "unknown"} {
		if hasLocalSession(dir, id, workDir) {
			t.Errorf("unexpectedly matched session %q", id)
		}
	}
}

func TestHasLocalSessionMatchesPiLookup(t *testing.T) {
	dir, workDir := t.TempDir(), t.TempDir()
	alias := filepath.Join(t.TempDir(), "work-alias")
	if err := os.Symlink(workDir, alias); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id, cwd string
		want    bool
	}{
		{"-abc", workDir, false},
		{"a..b", workDir + "/./", true},
		{"a.jsonl", workDir, true},
		{"tail-", workDir, false},
		{"alias", alias, false},
	} {
		writeTestFile(t, filepath.Join(dir, tc.id+".jsonl"), piSessionHeaderLine(t, tc.id, tc.cwd))
		if got := hasLocalSession(dir, tc.id, workDir); got != tc.want {
			t.Errorf("hasLocalSession for %q with cwd %q = %t, want %t", tc.id, tc.cwd, got, tc.want)
		}
	}
}

func TestBuildIssuePromptWorkflowSquadAndGuest(t *testing.T) {
	leaderID := uuid.New()
	memberAgentID := uuid.New()
	humanMemberID := uuid.New()

	base := protocol.RunExecutionBundle{
		Run: protocol.RunDescriptor{Scope: "issue"},
		Issue: protocol.IssueSnapshot{
			Identifier:  "ENG-42",
			Title:       "Ship squads",
			Priority:    "high",
			StatusKey:   "in_progress",
			Description: "Coordinate backend and review.",
		},
		Project: &protocol.ProjectSnapshot{Name: "Core Platform"},
		WorkflowStep: &protocol.WorkflowStepSnapshot{
			WorkflowID:    uuid.New(),
			StatusKey:     "in_progress",
			Instructions:  "Implement and run unit tests before moving.",
			NextStatusKey: "in_review",
			BackStatusKey: "todo",
		},
		Squad: &protocol.SquadBriefingSnapshot{
			ID:            uuid.New(),
			Name:          "Backend Squad",
			Mode:          "leader_dispatch",
			Role:          "leader",
			Instructions:  "Keep diffs minimal and well-tested.",
			IsGuest:       true,
			LeaderAgentID: leaderID,
			Members: []protocol.SquadMemberSnapshot{
				{MemberType: "agent", MemberID: leaderID, Name: "Lead Bot", Role: "Coordinator", IsLeader: true},
				{MemberType: "agent", MemberID: memberAgentID, Name: "Coder Bot", Role: "Go implementation"},
				{MemberType: "member", MemberID: humanMemberID, Name: "Alice", Role: "Reviewer"},
			},
		},
		Inputs: []protocol.RunInputSnapshot{
			{ID: uuid.New(), Kind: "initial_comment", AuthorType: "member", AuthorName: "Alice", Body: "Please handle edge cases."},
		},
	}

	got := buildRunPrompt(&base, false)
	for _, want := range []string{
		"Baton issue ENG-42: Ship squads",
		"Priority: high",
		"Status: in_progress",
		"Project: Core Platform",
		"Coordinate backend and review.",
		"## Workflow Step",
		"Next status: in_review",
		"Back status: todo",
		"Implement and run unit tests before moving.",
		"baton_issue_status",
		"## Squad Collaboration",
		"Squad: Backend Squad",
		"Mode: leader_dispatch",
		"Your role: leader",
		"Do NOT change the issue status",
		"[Lead Bot](mention://agent/" + leaderID.String() + ")",
		"[Coder Bot](mention://agent/" + memberAgentID.String() + ")",
		"[Alice](mention://member/" + humanMemberID.String() + ")",
		"Go implementation",
		"Keep diffs minimal and well-tested.",
		"## Triggering Comments",
		"Alice (member)",
		"Please handle edge cases.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("leader issue prompt missing %q\n--- prompt ---\n%s", want, got)
		}
	}

	// Member role in direct_handoff mode (non-guest).
	memberBundle := base
	memberSq := *base.Squad
	memberSq.Mode = "direct_handoff"
	memberSq.Role = "member"
	memberSq.RoleDescription = "Write Go tests and hand off to reviewer."
	memberSq.IsGuest = false
	memberBundle.Squad = &memberSq
	memberBundle.WorkflowStep = nil

	memberPrompt := buildRunPrompt(&memberBundle, false)
	for _, want := range []string{
		"Mode: direct_handoff",
		"Your role: member",
		"Write Go tests and hand off to reviewer.",
		"Handoff Rule (direct_handoff)",
		"3 alternating rounds",
		"[Coder Bot](mention://agent/" + memberAgentID.String() + ")",
	} {
		if !strings.Contains(memberPrompt, want) {
			t.Errorf("member issue prompt missing %q\n--- prompt ---\n%s", want, memberPrompt)
		}
	}
	if strings.Contains(memberPrompt, "Do NOT change the issue status") {
		t.Fatal("non-guest squad prompt unexpectedly included guest status restriction")
	}

	// Member role in leader_dispatch mode.
	memberSq.Mode = "leader_dispatch"
	dispatchPrompt := buildRunPrompt(&memberBundle, false)
	if !strings.Contains(dispatchPrompt, "Return Rule (leader_dispatch)") {
		t.Fatalf("leader_dispatch member prompt missing return rule:\n%s", dispatchPrompt)
	}
}

func TestIssuePromptIdentifiesDirectHandoffForASquadMember(t *testing.T) {
	bundle := protocol.RunExecutionBundle{Issue: protocol.IssueSnapshot{Identifier: "ENG-42", DirectAssignee: true}}
	prompt := buildRunPrompt(&bundle, false)
	if !strings.Contains(prompt, "assigned directly to you") || !strings.Contains(prompt, `"$BATON_CLI" issue status ENG-42`) {
		t.Fatalf("direct run has no handoff instructions: %s", prompt)
	}
	bundle.Squad = &protocol.SquadBriefingSnapshot{Role: "member", Mode: "leader_dispatch"}
	if strings.Contains(buildRunPrompt(&bundle, false), "assigned directly to you") {
		t.Fatal("squad member received the direct owner's handoff")
	}
}

func TestBuildIssuePromptCommentsTruncatesOldestAt64KiB(t *testing.T) {
	// 5 comments of 20 KiB each -> 100 KiB total; newest 2 (~40 KiB) fit in 64 KiB, oldest are dropped.
	var inputs []protocol.RunInputSnapshot
	for i := 1; i <= 5; i++ {
		marker := strings.Repeat(string(rune('A'+i-1)), 20*1024)
		inputs = append(inputs, protocol.RunInputSnapshot{
			ID:         uuid.New(),
			Kind:       "coalesced_comment",
			AuthorType: "member",
			AuthorName: "User",
			Body:       "COMMENT-" + string(rune('0'+i)) + ":" + marker,
		})
	}
	bundle := &protocol.RunExecutionBundle{
		Run:    protocol.RunDescriptor{Scope: "issue"},
		Issue:  protocol.IssueSnapshot{Identifier: "ENG-9", Title: "Cap test", StatusKey: "todo", Priority: "low"},
		Inputs: inputs,
	}
	got := buildRunPrompt(bundle, false)
	_, section, ok := strings.Cut(got, "## Triggering Comments\n")
	if !ok {
		t.Fatal("missing Triggering Comments section")
	}
	// Strip trailing newline added after bounded section.
	section = strings.TrimSuffix(section, "\n")
	if len(section) > maxPromptInputsBytes {
		t.Fatalf("comments section size = %d, exceeds 64 KiB (%d)", len(section), maxPromptInputsBytes)
	}
	if !utf8.ValidString(section) {
		t.Fatal("truncated comments section is not valid UTF-8")
	}
	if !strings.HasPrefix(section, issueCommentsTruncatedNotice) {
		t.Fatalf("missing truncation notice prefix: %.120q", section)
	}
	if !strings.Contains(section, "COMMENT-5:") || !strings.Contains(section, "COMMENT-4:") {
		t.Fatal("newest comments were not preserved in full")
	}
	if strings.Contains(section, "COMMENT-1:") || strings.Contains(section, "COMMENT-2:") {
		t.Fatal("oldest comments should have been truncated")
	}
}

func TestBuildChatPromptResumedVsFreshAnd64KiBCap(t *testing.T) {
	chatID := uuid.New()
	bundle := &protocol.RunExecutionBundle{
		Run: protocol.RunDescriptor{Scope: "chat", ChatID: &chatID},
		Chat: &protocol.ChatExecutionSnapshot{
			ID:          chatID,
			Title:       "Architecture brainstorm",
			TurnSeq:     3,
			TriggerBody: "What about locking order?",
			History: []protocol.ChatHistoryMessage{
				{TurnSeq: 1, Role: "user", AuthorName: "Ada", Body: "Let us design direct chat."},
				{TurnSeq: 1, Role: "assistant", AuthorName: "Bot", Body: "Sure, we can isolate per owner."},
				{TurnSeq: 2, Role: "user", AuthorName: "Ada", Body: "How should sessions persist?"},
				{TurnSeq: 3, Role: "user", AuthorName: "Ada", Body: "What about locking order?"},
				{TurnSeq: 4, Role: "user", AuthorName: "Ada", Body: "FUTURE TURN MUST NOT APPEAR"},
			},
		},
	}

	// Resumed session sends only TriggerBody (no history).
	resumedPrompt := buildRunPrompt(bundle, true)
	if resumedPrompt != "What about locking order?" {
		t.Fatalf("resumed prompt = %q", resumedPrompt)
	}

	// Fresh session includes history <= TurnSeq (without duplicating trigger), omits future turn 4.
	freshPrompt := buildRunPrompt(bundle, false)
	for _, want := range []string{
		"Chat: Architecture brainstorm",
		"Ada (user):\nLet us design direct chat.",
		"Bot (assistant):\nSure, we can isolate per owner.",
		"How should sessions persist?",
		"Current message:\nWhat about locking order?",
	} {
		if !strings.Contains(freshPrompt, want) {
			t.Errorf("fresh chat prompt missing %q\n--- prompt ---\n%s", want, freshPrompt)
		}
	}
	if strings.Contains(freshPrompt, "FUTURE TURN MUST NOT APPEAR") {
		t.Fatal("fresh chat prompt leaked future turn beyond TurnSeq")
	}
	if strings.Count(freshPrompt, "What about locking order?") != 1 {
		t.Fatalf("trigger body was duplicated in fresh chat prompt:\n%s", freshPrompt)
	}

	// Fresh chat history exceeding 64 KiB preserves newest turns and stays <= 64 KiB valid UTF-8.
	var bigHistory []protocol.ChatHistoryMessage
	for i := int64(1); i <= 6; i++ {
		bigHistory = append(bigHistory, protocol.ChatHistoryMessage{
			TurnSeq:    i,
			Role:       "user",
			AuthorName: "Ada",
			Body:       "TURN-" + string(rune('0'+i)) + ":" + strings.Repeat("你", 6000), // ~18 KiB UTF-8 each
		})
	}
	bundle.Chat.TurnSeq = 7
	bundle.Chat.History = bigHistory
	bundle.Chat.TriggerBody = "Latest question"

	capped := buildRunPrompt(bundle, false)
	_, rest, ok := strings.Cut(capped, "Conversation history:\n")
	if !ok {
		t.Fatal("capped chat prompt missing Conversation history header")
	}
	historyPart, triggerPart, ok := strings.Cut(rest, "\n\nCurrent message:\n")
	if !ok {
		t.Fatal("capped chat prompt missing Current message section")
	}
	if len(historyPart) > maxPromptInputsBytes {
		t.Fatalf("history section length = %d, exceeds 64 KiB (%d)", len(historyPart), maxPromptInputsBytes)
	}
	if !utf8.ValidString(capped) {
		t.Fatal("capped chat prompt is not valid UTF-8")
	}
	if !strings.Contains(historyPart, chatHistoryTruncatedNotice) {
		t.Fatal("capped chat prompt missing truncation notice")
	}
	if !strings.Contains(historyPart, "TURN-6:") || !strings.Contains(historyPart, "TURN-5:") || triggerPart != "Latest question" {
		t.Fatal("capped chat prompt did not preserve newest history turns and trigger body")
	}
	if strings.Contains(historyPart, "TURN-1:") || strings.Contains(historyPart, "TURN-2:") {
		t.Fatal("capped chat prompt kept oldest history turns")
	}

	// Regression: trigger body > 64 KiB with history MUST preserve the full trigger intact.
	longTrigger := "START-TRIGGER:" + strings.Repeat("x", maxPromptInputsBytes+8192) + ":END-TRIGGER"
	bundle.Chat.TriggerBody = longTrigger
	withLongTrigger := buildRunPrompt(bundle, false)
	if !strings.Contains(withLongTrigger, longTrigger) {
		t.Fatalf("fresh chat prompt truncated >64 KiB trigger body (prompt len=%d, trigger len=%d)", len(withLongTrigger), len(longTrigger))
	}
	_, restLong, ok := strings.Cut(withLongTrigger, "Conversation history:\n")
	if !ok {
		t.Fatal("long-trigger chat prompt missing Conversation history header")
	}
	histLong, trigLong, ok := strings.Cut(restLong, "\n\nCurrent message:\n")
	if !ok || trigLong != longTrigger {
		t.Fatal("long-trigger chat prompt did not append full trigger body verbatim")
	}
	if len(histLong) > maxPromptInputsBytes {
		t.Fatalf("long-trigger history section = %d, exceeds 64 KiB", len(histLong))
	}
}

func TestHasLocalSessionIgnoresSymlinkAndDirectory(t *testing.T) {
	dir := t.TempDir()
	workDir := t.TempDir()
	outside := t.TempDir()
	writeTestFile(t, filepath.Join(outside, "escaped.jsonl"), piSessionHeaderLine(t, "escaped", workDir))
	if err := os.Symlink(filepath.Join(outside, "escaped.jsonl"), filepath.Join(dir, "escaped.jsonl")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "dir.jsonl"), 0700); err != nil {
		t.Fatal(err)
	}
	if hasLocalSession(dir, "escaped", workDir) || hasLocalSession(dir, "dir", workDir) {
		t.Fatal("hasLocalSession matched symlink or directory")
	}

	// Symlinked sessionDir itself must also be rejected.
	symDir := filepath.Join(t.TempDir(), "sessions-link")
	if err := os.Symlink(outside, symDir); err != nil {
		t.Fatal(err)
	}
	if hasLocalSession(symDir, "escaped", workDir) {
		t.Fatal("hasLocalSession followed symlinked sessionDir")
	}
}

func TestSquadRosterMentionTokensParseCleanly(t *testing.T) {
	devTeamID := uuid.New()
	backslashID := uuid.New()
	backtickID := uuid.New()
	specialOnlyID := uuid.New()
	humanID := uuid.New()

	bundle := &protocol.RunExecutionBundle{
		Run:   protocol.RunDescriptor{Scope: "issue"},
		Issue: protocol.IssueSnapshot{Identifier: "ENG-7", Title: "Mention safety", Priority: "medium", StatusKey: "in_progress"},
		Squad: &protocol.SquadBriefingSnapshot{
			ID:            uuid.New(),
			Name:          "Platform",
			Mode:          "direct_handoff",
			Role:          "leader",
			LeaderAgentID: devTeamID,
			Members: []protocol.SquadMemberSnapshot{
				{MemberType: "agent", MemberID: devTeamID, Name: "Dev [Team]", Role: "Lead", IsLeader: true},
				{MemberType: "agent", MemberID: backslashID, Name: `Ops\Bot\`, Role: "Infra"},
				{MemberType: "agent", MemberID: backtickID, Name: "Code `]` <!--Bot", Role: "Tools"},
				{MemberType: "agent", MemberID: specialOnlyID, Name: "[]\\|`", Role: "Edge"},
				{MemberType: "member", MemberID: humanID, Name: "Ada [Admin]\nLead", Role: "Owner"},
			},
		},
	}

	prompt := buildRunPrompt(bundle, false)
	// Raw display name remains visible in its own table cell.
	if !strings.Contains(prompt, "| Dev [Team] |") {
		t.Fatalf("roster did not keep raw display name in Member cell:\n%s", prompt)
	}

	mentions := service.ParseMentions(prompt)
	want := map[service.Mention]bool{
		{Type: "agent", ID: devTeamID}:     true,
		{Type: "agent", ID: backslashID}:   true,
		{Type: "agent", ID: backtickID}:    true,
		{Type: "agent", ID: specialOnlyID}: true,
		{Type: "member", ID: humanID}:      true,
	}
	for _, m := range mentions {
		delete(want, m)
	}
	if len(want) != 0 {
		t.Fatalf("service.ParseMentions missed generated squad tokens: %+v\nparsed=%+v\nprompt=\n%s", want, mentions, prompt)
	}
}

func TestPromptSquadModesAndCIFixInstructions(t *testing.T) {
	leaderID, makerID := uuid.New(), uuid.New()
	roster := []protocol.SquadMemberSnapshot{
		{MemberType: "agent", MemberID: leaderID, Name: "Checker Lead", IsLeader: true},
		{MemberType: "agent", MemberID: makerID, Name: "Maker Bot", Role: "Builder"},
	}

	// parallel_review reviewer vs synthesis leader
	parReviewer := buildRunPrompt(&protocol.RunExecutionBundle{
		Run:   protocol.RunDescriptor{Scope: "issue", TriggerKind: "squad_parallel"},
		Issue: protocol.IssueSnapshot{Identifier: "ENG-10", Title: "Review API", Priority: "high", StatusKey: "in_progress"},
		Squad: &protocol.SquadBriefingSnapshot{ID: uuid.New(), Name: "Reviewers", Mode: "parallel_review", Role: "member", LeaderAgentID: leaderID, Members: roster},
	}, false)
	if !strings.Contains(parReviewer, "Review Rule (parallel_review)") || !strings.Contains(parReviewer, "WITHOUT @-mentioning peers") {
		t.Fatalf("unexpected parallel_review member prompt:\n%s", parReviewer)
	}

	parSynth := buildRunPrompt(&protocol.RunExecutionBundle{
		Run:   protocol.RunDescriptor{Scope: "issue", TriggerKind: "squad_synthesis"},
		Issue: protocol.IssueSnapshot{Identifier: "ENG-10", Title: "Review API", Priority: "high", StatusKey: "in_progress"},
		Squad: &protocol.SquadBriefingSnapshot{ID: uuid.New(), Name: "Reviewers", Mode: "parallel_review", Role: "leader", LeaderAgentID: leaderID, Members: roster},
	}, false)
	if !strings.Contains(parSynth, "Rules (parallel_review synthesis)") {
		t.Fatalf("unexpected parallel_review synthesis prompt:\n%s", parSynth)
	}

	// maker_checker Maker vs Checker
	makerPrompt := buildRunPrompt(&protocol.RunExecutionBundle{
		Run:   protocol.RunDescriptor{Scope: "issue", TriggerKind: "squad_dispatch"},
		Issue: protocol.IssueSnapshot{Identifier: "ENG-11", Title: "Build cache", Priority: "medium", StatusKey: "in_progress"},
		Squad: &protocol.SquadBriefingSnapshot{ID: uuid.New(), Name: "Builders", Mode: "maker_checker", Role: "member", LeaderAgentID: leaderID, Members: roster},
	}, false)
	if !strings.Contains(makerPrompt, "Maker Rule (maker_checker)") {
		t.Fatalf("unexpected maker_checker member prompt:\n%s", makerPrompt)
	}

	checkerPrompt := buildRunPrompt(&protocol.RunExecutionBundle{
		Run:   protocol.RunDescriptor{Scope: "issue", TriggerKind: "squad_review"},
		Issue: protocol.IssueSnapshot{Identifier: "ENG-11", Title: "Build cache", Priority: "medium", StatusKey: "in_progress"},
		Squad: &protocol.SquadBriefingSnapshot{ID: uuid.New(), Name: "Builders", Mode: "maker_checker", Role: "leader", LeaderAgentID: leaderID, Members: roster},
	}, false)
	if !strings.Contains(checkerPrompt, "Rules (maker_checker checker)") {
		t.Fatalf("unexpected maker_checker checker prompt:\n%s", checkerPrompt)
	}

	// ci_fix prompt section
	ciFixPrompt := buildRunPrompt(&protocol.RunExecutionBundle{
		Run:   protocol.RunDescriptor{Scope: "issue", TriggerKind: "ci_fix"},
		Issue: protocol.IssueSnapshot{Identifier: "ENG-12", Title: "Fix CI", Priority: "urgent", StatusKey: "in_progress"},
	}, false)
	if !strings.Contains(ciFixPrompt, "## CI Auto-Fix") {
		t.Fatalf("missing CI Auto-Fix section:\n%s", ciFixPrompt)
	}
}

func TestPromptUserAboutMeJoinedChildrenAndChatContextSkill(t *testing.T) {
	// Issue prompt prepends UserAboutMe and appends JoinedChildren.
	issueBundle := &protocol.RunExecutionBundle{
		Run:         protocol.RunDescriptor{Scope: "issue"},
		UserAboutMe: "  I prefer concise Go code with table-driven tests.  ",
		Issue: protocol.IssueSnapshot{
			Identifier:  "BAT-100",
			Title:       "Parent Epic",
			Priority:    "high",
			StatusKey:   "in_progress",
			Description: "Coordinate all child tasks.",
		},
		JoinedChildren: []protocol.JoinedChildSnapshot{
			{ID: uuid.New(), Identifier: "BAT-101", Title: "Backend API", StatusKey: "done", Category: "completed"},
			{ID: uuid.New(), Identifier: "BAT-102", Title: "CLI commands", StatusKey: "done", Category: "completed"},
		},
	}
	issuePrompt := buildRunPrompt(issueBundle, false)
	if !strings.HasPrefix(issuePrompt, "## About the User\nI prefer concise Go code with table-driven tests.\n\n") {
		t.Fatalf("issue prompt did not prepend UserAboutMe:\n%s", issuePrompt)
	}
	for _, want := range []string{
		"## All Sub-Issues Completed",
		"- BAT-101: Backend API [done]",
		"- BAT-102: CLI commands [done]",
		"synthesize",
	} {
		if !strings.Contains(issuePrompt, want) {
			t.Errorf("issue prompt missing %q:\n%s", want, issuePrompt)
		}
	}

	// Chat prompt: fresh turn prepends UserAboutMe and appends ContextItems + RequestedSkill.
	chatID := uuid.New()
	chatBundle := &protocol.RunExecutionBundle{
		Run:         protocol.RunDescriptor{Scope: "chat", ChatID: &chatID},
		UserAboutMe: "Staff engineer working on Go and TypeScript.",
		Chat: &protocol.ChatExecutionSnapshot{
			ID:          chatID,
			Title:       "Setup workspace",
			TurnSeq:     1,
			TriggerBody: "Create a squad for Core Platform.",
			ContextItems: []protocol.ChatContextItem{
				{Kind: "project", ID: "proj-1", Label: "Core Platform", Summary: "Main Go backend"},
				{Kind: "agent", ID: "agent-1", Label: "Builder Bot"},
			},
			RequestedSkill: &protocol.SkillBundle{
				ID:   uuid.New(),
				Name: "baton-chief-of-staff",
			},
		},
	}

	freshChat := buildRunPrompt(chatBundle, false)
	if !strings.HasPrefix(freshChat, "## About the User\nStaff engineer working on Go and TypeScript.\n\n") {
		t.Fatalf("fresh chat prompt did not prepend UserAboutMe:\n%s", freshChat)
	}
	for _, want := range []string{
		"## Referenced Workspace Context",
		"- [project] Core Platform (proj-1): Main Go backend",
		"- [agent] Builder Bot (agent-1)",
		"## Requested Skill\nUse skill \"baton-chief-of-staff\" for this turn.",
	} {
		if !strings.Contains(freshChat, want) {
			t.Errorf("fresh chat prompt missing %q:\n%s", want, freshChat)
		}
	}

	// Resumed chat turn omits UserAboutMe but still appends turn-specific ContextItems and RequestedSkill.
	resumedChat := buildRunPrompt(chatBundle, true)
	if strings.Contains(resumedChat, "## About the User") {
		t.Fatalf("resumed chat prompt should not prepend UserAboutMe:\n%s", resumedChat)
	}
	if !strings.Contains(resumedChat, "## Referenced Workspace Context") || !strings.Contains(resumedChat, `Use skill "baton-chief-of-staff" for this turn.`) {
		t.Fatalf("resumed chat prompt missing context or requested skill:\n%s", resumedChat)
	}
}
