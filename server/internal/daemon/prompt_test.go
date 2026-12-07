package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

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
		"issue status <issue> <status-key>",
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

func TestIssuePromptAsksForBlockedOnlyWhenTheWorkflowHasIt(t *testing.T) {
	bundle := protocol.RunExecutionBundle{Issue: protocol.IssueSnapshot{Identifier: "ENG-42"}}
	if prompt := buildRunPrompt(&bundle, false); !strings.Contains(prompt, "move ENG-42 to `blocked`") {
		t.Fatalf("prompt does not ask for blocked: %s", prompt)
	}
	bundle.Issue.NoBlockedStatus = true
	prompt := buildRunPrompt(&bundle, false)
	if strings.Contains(prompt, "to `blocked`") || !strings.Contains(prompt, "write exactly what you need in a comment and end the run") {
		t.Fatalf("prompt for a workflow without blocked: %s", prompt)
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

func TestBuildChatPromptSuggestFollowUps(t *testing.T) {
	bundle := &protocol.RunExecutionBundle{
		Run: protocol.RunDescriptor{Scope: "chat"},
		Chat: &protocol.ChatExecutionSnapshot{
			TriggerBody:   "怎样验证 GIN 索引生效？",
			SessionSynced: true,
		},
	}
	for _, resumed := range []bool{false, true} {
		bundle.Chat.SuggestFollowUps = false
		if got := buildRunPrompt(bundle, resumed); got != bundle.Chat.TriggerBody {
			t.Fatalf("document discussion prompt (resumed=%t) = %q", resumed, got)
		}
		bundle.Chat.SuggestFollowUps = true
		got := buildRunPrompt(bundle, resumed)
		for _, want := range []string{
			"append 2–3 short follow-up prompts",
			"from the user's perspective in the user's language",
			"ground each prompt in a specific decision or next action from this reply",
			"Omit the block for greetings, brief acknowledgments, or replies with no useful next action.",
			"<baton-followups>\nFirst contextual follow-up\nSecond contextual follow-up\nOptional third contextual follow-up\n</baton-followups>",
			bundle.Chat.TriggerBody,
		} {
			if !strings.Contains(got, want) {
				t.Errorf("chat prompt (resumed=%t) missing %q:\n%s", resumed, want, got)
			}
		}
	}
}

func TestBuildChatPromptOpeningAlreadySent(t *testing.T) {
	bundle := &protocol.RunExecutionBundle{
		Run:   protocol.RunDescriptor{Scope: "chat"},
		Agent: protocol.AgentExecutionConfig{IsChiefOfStaff: true},
		Chat: &protocol.ChatExecutionSnapshot{
			TurnSeq:            1,
			TriggerBody:        "帮我搭好任务看板",
			OpeningAlreadySent: true,
		},
	}
	got := buildRunPrompt(bundle, false)
	if !strings.Contains(got, "<opening-already-sent>") || !strings.Contains(got, "</opening-already-sent>") {
		t.Fatalf("expected <opening-already-sent> kickoff note, got:\n%s", got)
	}
	bundle.Chat.OpeningAlreadySent = false
	if got := buildRunPrompt(bundle, false); strings.Contains(got, "<opening-already-sent>") {
		t.Fatalf("unexpected <opening-already-sent> when false:\n%s", got)
	}
}

func TestBuildChatPromptSessionContinuityNotice(t *testing.T) {
	chatID := uuid.New()
	bundle := &protocol.RunExecutionBundle{
		Run: protocol.RunDescriptor{Scope: "chat", ChatID: &chatID, SessionID: "sess-prev-123"},
		Chat: &protocol.ChatExecutionSnapshot{
			ID:            chatID,
			TurnSeq:       2,
			TriggerBody:   "Continue from earlier",
			SessionSynced: true,
			History: []protocol.ChatHistoryMessage{
				{TurnSeq: 1, Role: "user", AuthorName: "Ada", Body: "First turn"},
				{TurnSeq: 1, Role: "assistant", AuthorName: "Chief", Body: "First reply"},
			},
		},
	}

	fallback := buildRunPrompt(bundle, false)
	if !strings.Contains(fallback, "[Session Continuity Notice]") || !strings.Contains(fallback, "baton chat history") {
		t.Fatalf("expected session continuity notice when previous session was not resumed, got:\n%s", fallback)
	}

	resumed := buildRunPrompt(bundle, true)
	if strings.Contains(resumed, "[Session Continuity Notice]") {
		t.Fatalf("did not expect session continuity notice on resumed turn, got:\n%s", resumed)
	}

	bundle.Run.SessionID = ""
	fresh := buildRunPrompt(bundle, false)
	if strings.Contains(fresh, "[Session Continuity Notice]") {
		t.Fatalf("did not expect session continuity notice when no previous session existed, got:\n%s", fresh)
	}
}

func TestBuildChatPromptResumedVsFreshAnd64KiBCap(t *testing.T) {
	chatID := uuid.New()
	bundle := &protocol.RunExecutionBundle{
		Run: protocol.RunDescriptor{Scope: "chat", ChatID: &chatID},
		Chat: &protocol.ChatExecutionSnapshot{
			ID:            chatID,
			Title:         "Architecture brainstorm",
			TurnSeq:       3,
			TriggerBody:   "What about locking order?",
			SessionSynced: true,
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

	mentions := parseTestPromptMentions(prompt)
	want := map[testPromptMention]bool{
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
		t.Fatalf("mention parser missed generated squad tokens: %+v\nparsed=%+v\nprompt=\n%s", want, mentions, prompt)
	}
}

type testPromptMention struct {
	Type string
	ID   uuid.UUID
}

var testMentionTokenRe = regexp.MustCompile(`\[([^\[\]\\` + "`" + `<>|\r\n]+)\]\(mention://(agent|member)/([0-9a-fA-F-]{36})\)`)

func parseTestPromptMentions(body string) []testPromptMention {
	// Strip matched inline code spans and matched inline HTML comments within each paragraph
	// (matching CommonMark / service.ParseMentions rules where unmatched openers stay literal text).
	var out []testPromptMention
	for para := range strings.SplitSeq(body, "\n\n") {
		var cleaned strings.Builder
		for i := 0; i < len(para); {
			if para[i] == '`' {
				if end := strings.IndexByte(para[i+1:], '`'); end >= 0 {
					i += end + 2
					continue
				}
			}
			if strings.HasPrefix(para[i:], "<!--") {
				if end := strings.Index(para[i+4:], "-->"); end >= 0 {
					i += end + 7
					continue
				}
			}
			cleaned.WriteByte(para[i])
			i++
		}
		for _, m := range testMentionTokenRe.FindAllStringSubmatch(cleaned.String(), -1) {
			if id, err := uuid.Parse(m[3]); err == nil {
				out = append(out, testPromptMention{Type: m[2], ID: id})
			}
		}
	}
	return out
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
			ID:            chatID,
			Title:         "Setup workspace",
			TurnSeq:       1,
			TriggerBody:   "Create a squad for Core Platform.",
			SessionSynced: true,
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

func TestPromptUserTimezoneIncludedOnFreshAndResumedRuns(t *testing.T) {
	issueBundle := &protocol.RunExecutionBundle{
		Run:          protocol.RunDescriptor{Scope: "issue"},
		UserAboutMe:  "Prefers concise summaries.",
		UserTimezone: "Asia/Shanghai",
		Issue: protocol.IssueSnapshot{
			Identifier:    "BAT-42",
			Title:         "Schedule digest",
			Priority:      "medium",
			StatusKey:     "in_progress",
			Description:   "Set up daily digest.",
			SessionSynced: true,
		},
	}
	for _, resumed := range []bool{false, true} {
		got := buildRunPrompt(issueBundle, resumed)
		if !strings.Contains(got, "Member timezone: Asia/Shanghai\n") {
			t.Fatalf("issue prompt (resumed=%v) missing Member timezone:\n%s", resumed, got)
		}
	}

	chatID := uuid.New()
	chatBundle := &protocol.RunExecutionBundle{
		Run:          protocol.RunDescriptor{Scope: "chat", ChatID: &chatID},
		UserTimezone: "Europe/Berlin",
		Chat: &protocol.ChatExecutionSnapshot{
			ID:            chatID,
			Title:         "Daily Digest",
			TurnSeq:       2,
			TriggerBody:   "Remind me tomorrow at 9am.",
			SessionSynced: true,
		},
	}
	if got := buildRunPrompt(chatBundle, false); !strings.Contains(got, "Member timezone: Europe/Berlin\n") {
		t.Fatalf("fresh chat prompt missing Member timezone:\n%s", got)
	}
	if got := buildRunPrompt(chatBundle, true); !strings.Contains(got, "Member timezone: Europe/Berlin\n") {
		t.Fatalf("resumed chat prompt (no delta) missing Member timezone:\n%s", got)
	}
	chatBundle.Chat.Delta = []protocol.ChatHistoryMessage{
		{TurnSeq: 1, Role: "user", AuthorName: "Alice", Body: "Earlier message"},
	}
	if got := buildRunPrompt(chatBundle, true); !strings.Contains(got, "Member timezone: Europe/Berlin\n") {
		t.Fatalf("resumed chat prompt (with delta) missing Member timezone:\n%s", got)
	}

	// Empty timezone must not emit the Member timezone line.
	issueBundle.UserTimezone = ""
	chatBundle.UserTimezone = ""
	if strings.Contains(buildRunPrompt(issueBundle, false), "Member timezone:") ||
		strings.Contains(buildRunPrompt(chatBundle, false), "Member timezone:") ||
		strings.Contains(buildRunPrompt(chatBundle, true), "Member timezone:") {
		t.Fatal("empty UserTimezone emitted Member timezone line")
	}
}

func TestV110ChatPromptDeltaSteeredAndUnsyncedFallback(t *testing.T) {
	chatID := uuid.New()
	bundle := &protocol.RunExecutionBundle{
		Run:         protocol.RunDescriptor{Scope: "chat", ChatID: &chatID},
		UserAboutMe: "Principal distributed systems engineer.",
		Agent: protocol.AgentExecutionConfig{IsChiefOfStaff: true},
		PlatformInstructions: &protocol.PlatformInstructions{
			ChatModeSection: "Execution mode: AUTOPILOT (AUTO).",
		},
		Chat: &protocol.ChatExecutionSnapshot{
			ID:            chatID,
			Title:         "Multi-agent design room",
			Visibility:    "workspace",
			AutoMode:      true,
			TurnSeq:       5,
			TriggerBody:   "Can you verify lock ordering on peer_asks?",
			SessionSynced: true,
			History: []protocol.ChatHistoryMessage{
				{TurnSeq: 1, Role: "user", AuthorName: "Alice", Body: "Turn 1 user question."},
				{TurnSeq: 1, Role: "assistant", AuthorName: "ArchitectBot", Body: "Turn 1 reply."},
				{TurnSeq: 2, Role: "user", AuthorName: "Alice", Body: "Steer update", Steered: true},
				{TurnSeq: 3, Role: "user", Body: "Anonymous steered note", Steered: true},
				{TurnSeq: 4, Role: "assistant", AuthorName: "SecurityBot", Body: "I checked authz boundaries."},
				{TurnSeq: 5, Role: "user", AuthorName: "Alice", Body: "Can you verify lock ordering on peer_asks?"},
				{TurnSeq: 6, Role: "user", AuthorName: "Bob", Body: "FUTURE TURN MUST NOT LEAK"},
			},
			Delta: []protocol.ChatHistoryMessage{
				{TurnSeq: 2, Role: "user", AuthorName: "Alice", Body: "Steer update", Steered: true},
				{TurnSeq: 3, Role: "user", Body: "Anonymous steered note", Steered: true},
				{TurnSeq: 4, Role: "assistant", AuthorName: "SecurityBot", Body: "I checked authz boundaries."},
				{TurnSeq: 5, Role: "user", AuthorName: "Alice", Body: "Can you verify lock ordering on peer_asks?"},
				{TurnSeq: 6, Role: "user", AuthorName: "Bob", Body: "FUTURE DELTA MUST NOT LEAK"},
			},
			ContextItems: []protocol.ChatContextItem{
				{Kind: "issue", ID: "BAT-77", Label: "Peer Ask Spec"},
			},
		},
	}

	// 1. Resumed + SessionSynced + non-empty Delta -> renders Intervening Conversation Delta (without full Turn 1 history).
	resumedDelta := buildRunPrompt(bundle, true)
	for _, want := range []string{
		"Execution mode: AUTOPILOT (AUTO).",
		"## Intervening Conversation Delta",
		"Other participants contributed these turns since your last turn in this chat (use baton tools if earlier context is needed):",
		"Alice (user, steered):\nSteer update",
		"user (steered):\nAnonymous steered note",
		"SecurityBot (assistant):\nI checked authz boundaries.",
		"Current message:\nCan you verify lock ordering on peer_asks?",
		"## Referenced Workspace Context\n- [issue] Peer Ask Spec (BAT-77)",
	} {
		if !strings.Contains(resumedDelta, want) {
			t.Errorf("resumed delta chat prompt missing %q\n--- prompt ---\n%s", want, resumedDelta)
		}
	}
	for _, unwanted := range []string{
		"Turn 1 user question.",
		"Turn 1 reply.",
		"## About the User",
		"FUTURE DELTA MUST NOT LEAK",
		"Conversation history:",
	} {
		if strings.Contains(resumedDelta, unwanted) {
			t.Errorf("resumed delta chat prompt unexpectedly contained %q\n--- prompt ---\n%s", unwanted, resumedDelta)
		}
	}
	if strings.Count(resumedDelta, "Can you verify lock ordering on peer_asks?") != 1 {
		t.Fatalf("trigger message duplicated in resumed delta prompt:\n%s", resumedDelta)
	}

	// 2. Resumed + !SessionSynced -> falls back to full cold-start History (including steered labels).
	bundle.Chat.SessionSynced = false
	unsyncedFallback := buildRunPrompt(bundle, true)
	for _, want := range []string{
		"## About the User\nPrincipal distributed systems engineer.",
		"Conversation history:",
		"Turn 1 user question.",
		"Alice (user, steered):\nSteer update",
		"user (steered):\nAnonymous steered note",
		"Current message:\nCan you verify lock ordering on peer_asks?",
	} {
		if !strings.Contains(unsyncedFallback, want) {
			t.Errorf("unsynced fallback chat prompt missing %q\n--- prompt ---\n%s", want, unsyncedFallback)
		}
	}
	if strings.Contains(unsyncedFallback, "FUTURE TURN MUST NOT LEAK") {
		t.Fatal("unsynced fallback leaked future turn")
	}

	// 3. Delta > 64 KiB is bounded with chatHistoryTruncatedNotice, preserving newest delta entries.
	bundle.Chat.SessionSynced = true
	var hugeDelta []protocol.ChatHistoryMessage
	for i := int64(1); i <= 6; i++ {
		hugeDelta = append(hugeDelta, protocol.ChatHistoryMessage{
			TurnSeq:    i,
			Role:       "assistant",
			AuthorName: "TeammateBot",
			Body:       "DELTA-" + string(rune('0'+i)) + ":" + strings.Repeat("测", 6000),
		})
	}
	bundle.Chat.TurnSeq = 7
	bundle.Chat.Delta = hugeDelta
	cappedDeltaPrompt := buildRunPrompt(bundle, true)
	_, afterHeader, ok := strings.Cut(cappedDeltaPrompt, "Other participants contributed these turns since your last turn in this chat (use baton tools if earlier context is needed):\n")
	if !ok {
		t.Fatalf("missing delta intro header:\n%s", cappedDeltaPrompt)
	}
	deltaSection, _, ok := strings.Cut(afterHeader, "\n\nCurrent message:\n")
	if !ok {
		t.Fatalf("missing Current message separator:\n%s", cappedDeltaPrompt)
	}
	if len(deltaSection) > maxPromptInputsBytes || !utf8.ValidString(deltaSection) {
		t.Fatalf("deltaSection len=%d (max=%d) validUTF8=%t", len(deltaSection), maxPromptInputsBytes, utf8.ValidString(deltaSection))
	}
	if !strings.HasPrefix(deltaSection, chatHistoryTruncatedNotice) || !strings.Contains(deltaSection, "DELTA-6:") || strings.Contains(deltaSection, "DELTA-1:") {
		t.Fatalf("deltaSection did not truncate oldest entries properly: %.140q", deltaSection)
	}
}

func TestV110IssuePromptResumedDeltaPeerContextAndCheckpoints(t *testing.T) {
	askID := uuid.New()
	parentID := uuid.New()
	wt := &localWorktreeSession{branch: "baton/eng-200", baseCommit: "deadbeef1234"}

	bundle := &protocol.RunExecutionBundle{
		Run:         protocol.RunDescriptor{Scope: "issue", TriggerKind: "peer_reply"},
		UserAboutMe: "Prefer small focused commits.",
		Project:     &protocol.ProjectSnapshot{Name: "Orchestrator"},
		Issue: protocol.IssueSnapshot{
			ID:                 uuid.New(),
			Identifier:         "ENG-200",
			Title:              "Cross-harness handoff",
			Priority:           "urgent",
			StatusKey:          "in_progress",
			PreviousStatusKey:  "todo",
			ParentID:           &parentID,
			DirectAssignee:     true,
			Description:        "Full long specification that is already in turn 1.",
			AcceptanceCriteria: "1. Zero regressions.\n2. Deterministic tests.",
			ReviewFeedback:     "Address edge cases.",
			SessionSynced:      true,
			DescriptionChanged: false,
			DeltaComments: []protocol.IssueDeltaComment{
				{IssueSeq: 4, AuthorType: "member", AuthorName: "Alice", Body: "Moved to in_progress; please check schema."},
				{IssueSeq: 5, AuthorType: "agent", AuthorName: "SecurityBot", Body: "Confirmed workspace scoping."},
			},
			PeerContext: &protocol.PeerExecutionContext{
				AskID:           askID,
				Kind:            "reply",
				TargetAgentName: "SecurityBot",
				Status:          "answered",
				Resolution:      "agent_reply",
				QuestionBody:    "Does lock rank 15 allow locking peer_asks after run_inputs?",
				ReplyBody:       "Yes, peer_asks is rank 15 strictly after run_inputs (rank 14).",
			},
			ContinuationSummary: "Completed migration 054 and sqlc queries; CLI and MCP wiring remain.",
			ContinuationHop:     2,
		},
		WorkflowStep: &protocol.WorkflowStepSnapshot{
			StatusKey:     "in_progress",
			NextStatusKey: "in_review",
			Instructions:  "Run full test suite.",
		},
		JoinedChildren: []protocol.JoinedChildSnapshot{
			{ID: uuid.New(), Identifier: "ENG-201", Title: "Schema migration", StatusKey: "done"},
		},
		Inputs: []protocol.RunInputSnapshot{
			{ID: uuid.New(), Kind: "peer_reply", AuthorType: "agent", AuthorName: "SecurityBot", Body: "Reply trigger comment"},
		},
	}

	// 1. Resumed + SessionSynced + !DescriptionChanged: omits UserAboutMe & unchanged spec, emits Since Your Last Run + Peer Reply + Checkpoint + Worktree.
	resumedGot := buildRunPromptWithWorktree(bundle, true, wt)
	for _, want := range []string{
		"Baton issue ENG-200: Cross-harness handoff\nPriority: urgent\nStatus: in_progress\nProject: Orchestrator\n",
		"peer ask ENG-200 --to",
		"issue checkpoint <issue> --body",
		"Assignment: this issue is assigned directly to you.",
		"Sub-issue completion: this is a sub-issue.",
		"## Workflow Step",
		"## All Sub-Issues Completed",
		"## Since Your Last Run\nStatus changed: todo -> in_progress\n\n[Alice (member) | #4]\nMoved to in_progress; please check schema.\n\n[SecurityBot (agent) | #5]\nConfirmed workspace scoping.\n",
		"## Peer Reply Received\nAsk ID: " + askID.String() + "\nTeammate: @SecurityBot\nStatus: answered (agent_reply)\nYour original question:\nDoes lock rank 15 allow locking peer_asks after run_inputs?\n\nReply:\nYes, peer_asks is rank 15 strictly after run_inputs (rank 14).\n\nContinue your work on this issue using the reply above.",
		"## Milestone Checkpoint Handoff (Continuation #2)\nPrevious leg checkpoint summary:\nCompleted migration 054 and sqlc queries; CLI and MCP wiring remain.\n\nInspect recent git commits and working tree state on this branch, then continue with the remaining acceptance criteria. If another clean context handoff is needed after completing a major milestone, run \"$BATON_CLI\" issue checkpoint ENG-200 --body \"<summary>\" --continue.",
		"## Triggering Comments",
		"## Task Branch & Delivery Rules",
	} {
		if !strings.Contains(resumedGot, want) {
			t.Errorf("resumed issue prompt missing %q\n--- prompt ---\n%s", want, resumedGot)
		}
	}
	for _, unwanted := range []string{
		"## About the User",
		"Full long specification that is already in turn 1.",
		"Zero regressions.",
		"Address edge cases.",
		"## Updated Issue Specification",
	} {
		if strings.Contains(resumedGot, unwanted) {
			t.Errorf("resumed issue prompt with unchanged spec unexpectedly contained %q\n--- prompt ---\n%s", unwanted, resumedGot)
		}
	}

	// 2. Resumed + SessionSynced + DescriptionChanged=true -> includes Updated Issue Specification!
	bundle.Issue.DescriptionChanged = true
	bundle.Issue.PreviousStatusKey = "in_progress" // unchanged status
	bundle.Issue.DeltaComments = nil               // no delta comments -> omit Since Your Last Run
	bundle.Issue.PeerContext = &protocol.PeerExecutionContext{
		AskID:          askID,
		Kind:           "ask",
		AskerAgentName: "@BuilderBot",
		QuestionBody:   "Should baton peer ask accept case-insensitive agent names?",
	}
	changedSpecGot := buildRunPrompt(bundle, true)
	for _, want := range []string{
		"## Updated Issue Specification\nDescription:\nFull long specification that is already in turn 1.",
		"Acceptance criteria:\n1. Zero regressions.\n2. Deterministic tests.",
		"Reviewer requested changes:\nAddress edge cases.",
		"## Peer Question\nAsk ID: " + askID.String() + "\nFrom: @BuilderBot\nQuestion:\nShould baton peer ask accept case-insensitive agent names?\n\nAnswer this teammate question with \"$BATON_CLI\" peer reply ENG-200 " + askID.String() + " --body \"<answer>\" (or provide your answer clearly in your final response).",
	} {
		if !strings.Contains(changedSpecGot, want) {
			t.Errorf("resumed changed-spec prompt missing %q\n--- prompt ---\n%s", want, changedSpecGot)
		}
	}
	if strings.Contains(changedSpecGot, "## Since Your Last Run") {
		t.Fatalf("unchanged status with empty delta comments should omit Since Your Last Run:\n%s", changedSpecGot)
	}

	bundle.Issue.ReviewFeedbackSynced = true
	if strings.Contains(buildRunPrompt(bundle, true), bundle.Issue.ReviewFeedback) {
		t.Fatal("an unrelated specification edit repeated the return feedback")
	}
	if strings.Count(buildRunPrompt(bundle, false), bundle.Issue.ReviewFeedback) != 1 {
		t.Fatal("a fresh session must receive the return feedback once")
	}

	// 3. Cold-start mode (!resumed || !SessionSynced) preserves full UserAboutMe + Description AND still renders Peer Question & Checkpoint!
	coldGot := buildRunPrompt(bundle, false)
	for _, want := range []string{
		"## About the User\nPrefer small focused commits.",
		"\nDescription:\nFull long specification that is already in turn 1.",
		"## Peer Question",
		"## Milestone Checkpoint Handoff (Continuation #2)",
	} {
		if !strings.Contains(coldGot, want) {
			t.Errorf("cold-start issue prompt missing %q\n--- prompt ---\n%s", want, coldGot)
		}
	}
	if strings.Contains(coldGot, "## Updated Issue Specification") || strings.Contains(coldGot, "## Since Your Last Run") {
		t.Fatalf("cold-start issue prompt unexpectedly included resumed-only headers:\n%s", coldGot)
	}

	// 4. DeltaComments > 64 KiB truncates oldest entries cleanly.
	var bigDeltas []protocol.IssueDeltaComment
	for i := 1; i <= 5; i++ {
		bigDeltas = append(bigDeltas, protocol.IssueDeltaComment{
			IssueSeq:   int64(i),
			AuthorType: "member",
			AuthorName: "Alice",
			Body:       "DCOMMENT-" + string(rune('0'+i)) + ":" + strings.Repeat("B", 20*1024),
		})
	}
	bundle.Issue.DeltaComments = bigDeltas
	bundle.Issue.PeerContext = nil
	bundle.Issue.ContinuationSummary = ""
	bundle.Inputs = nil
	cappedIssueDelta := buildRunPrompt(bundle, true)
	_, sinceBody, ok := strings.Cut(cappedIssueDelta, "## Since Your Last Run\n")
	if !ok {
		t.Fatalf("missing Since Your Last Run section:\n%s", cappedIssueDelta)
	}
	sinceBody = strings.TrimSuffix(sinceBody, "\n")
	if len(sinceBody) > maxPromptInputsBytes || !strings.HasPrefix(sinceBody, issueCommentsTruncatedNotice) {
		t.Fatalf("sinceBody len=%d, prefix=%.120q", len(sinceBody), sinceBody)
	}
	if !strings.Contains(sinceBody, "DCOMMENT-5:") || strings.Contains(sinceBody, "DCOMMENT-1:") {
		t.Fatal("DeltaComments 64 KiB cap did not preserve newest and drop oldest")
	}
}

func TestPromptDescribesSharedTaskBranch(t *testing.T) {
	var b strings.Builder
	writeWorktreeSections(&b, &localWorktreeSession{branch: "baton/bat-7", baseCommit: "abc", taskModel: true})
	if !strings.Contains(b.String(), "Every run on this issue uses this branch") {
		t.Fatal(b.String())
	}
}

func TestPromptForReadOnlySnapshot(t *testing.T) {
	var b strings.Builder
	writeWorktreeSections(&b, &localWorktreeSession{baseCommit: "abc", taskModel: true, readOnly: true})
	if !strings.Contains(b.String(), "## Read-Only Snapshot") || strings.Contains(b.String(), "Task Branch & Delivery Rules") {
		t.Fatal(b.String())
	}
}

func TestPromptLegacyBranchWordingUnchanged(t *testing.T) {
	var b strings.Builder
	writeWorktreeSections(&b, &localWorktreeSession{branch: "baton/maker/bat-7", baseCommit: "abc"})
	want := "\n## Task Branch & Delivery Rules\n" +
		"You are working in an isolated git worktree on branch `baton/maker/bat-7` starting from commit `abc`.\n" +
		"- Keep HEAD on `baton/maker/bat-7` and add commits only on top of `abc`. Do not switch branches, detach HEAD, squash, amend, rebase, or reset past `abc`.\n" +
		"- If you make commits, only your commits are delivered on this branch; any remaining uncommitted files are saved off-branch under a hidden ref.\n" +
		"- If you make no commits, all non-ignored changes left at the end are auto-committed onto this branch (without commit hooks). Remove temporary files before finishing.\n"
	if b.String() != want {
		t.Fatal(b.String())
	}
}

func TestPromptNamesConflictResolutionOnlyWhenThereIsSomethingToResolve(t *testing.T) {
	const sentence = "Resolve conflicts in the files."
	finished := taskSource{issue: protocol.RelatedIssue{Identifier: "BAT-2"}, kind: "sub-issue", branch: "baton/maker/bat-2", tip: "def", status: "merged"}
	pending := taskSource{issue: protocol.RelatedIssue{Identifier: "BAT-3"}, kind: "prerequisite", branch: "baton/maker/bat-3", tip: "fed", status: "pending"}
	cases := []struct {
		name         string
		wt           localWorktreeSession
		wantSentence bool
		wantPending  bool
	}{
		{"nothing to merge", localWorktreeSession{sources: []taskSource{finished}}, false, false},
		{"no sources at all", localWorktreeSession{}, false, false},
		{"conflict in a merged source", localWorktreeSession{sources: []taskSource{{issue: finished.issue, kind: "sub-issue", status: "conflict"}}, mergeConflicts: []string{"a.go"}}, true, false},
		{"conflict with a pending source", localWorktreeSession{sources: []taskSource{finished, pending}, mergeConflicts: []string{"a.go"}}, true, true},
		{"replay conflict only", localWorktreeSession{sources: []taskSource{finished}, replayConflicts: []string{"b.go"}}, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wt := tc.wt
			wt.branch, wt.baseCommit, wt.integration, wt.taskModel = "baton/maker/bat-1", "abc", true, true
			var b strings.Builder
			writeWorktreeSections(&b, &wt)
			got := b.String()
			if strings.Contains(got, sentence) != tc.wantSentence {
				t.Errorf("contains %q = %t, want %t\n%s", sentence, !tc.wantSentence, tc.wantSentence, got)
			}
			if strings.Contains(got, "merge only the pending revisions listed above") != tc.wantPending {
				t.Errorf("pending-revisions clause present = %t, want %t\n%s", !tc.wantPending, tc.wantPending, got)
			}
		})
	}
}

func TestPeerInstructionsReleaseTaskForReply(t *testing.T) {
	b := &protocol.RunExecutionBundle{}
	b.Issue.Identifier = "BAT-7"
	for _, resumed := range []bool{false, true} {
		b.Issue.SessionSynced = resumed
		p := buildIssuePrompt(b, resumed, nil)
		for _, want := range []string{"[Name](mention://agent/<uuid>)", "peer ask BAT-7 --to", "end this turn", "issue comment add BAT-7 --body-file"} {
			if !strings.Contains(p, want) {
				t.Errorf("prompt missing %q", want)
			}
		}
	}
}

func TestFreshPromptIncludesTaskComments(t *testing.T) {
	bundle := &protocol.RunExecutionBundle{
		Run: protocol.RunDescriptor{Scope: "issue", SessionID: "dead-sess"},
		Issue: protocol.IssueSnapshot{
			Identifier:    "BAT-55",
			Title:         "Preserve comments on fallback",
			Priority:      "high",
			StatusKey:     "in_progress",
			Description:   "Full issue description.",
			SessionSynced: true,
			DeltaComments: []protocol.IssueDeltaComment{
				{IssueSeq: 4, AuthorType: "member", AuthorName: "Alice", Body: "Keep UTC timestamps in logs."},
			},
		},
	}
	fresh := buildRunPromptWithWorktree(bundle, false, nil)
	if !strings.Contains(fresh, "Keep UTC timestamps in logs.") {
		t.Fatalf("FreshPrompt dropped Issue.DeltaComments:\n%s", fresh)
	}
	if strings.Contains(fresh, "## Since Your Last Run") {
		t.Fatalf("FreshPrompt unexpectedly used resumed header:\n%s", fresh)
	}

	bundle.Issue.Comments = []protocol.IssueDeltaComment{
		{IssueSeq: 2, AuthorType: "member", AuthorName: "Bob", Body: "Initial context from turn 1."},
		{IssueSeq: 4, AuthorType: "member", AuthorName: "Alice", Body: "Keep UTC timestamps in logs."},
	}
	freshWithFull := buildRunPromptWithWorktree(bundle, false, nil)
	if !strings.Contains(freshWithFull, "Initial context from turn 1.") || !strings.Contains(freshWithFull, "Keep UTC timestamps in logs.") {
		t.Fatalf("FreshPrompt missing full Issue.Comments:\n%s", freshWithFull)
	}
}

func TestChatPromptIncludesAttachmentDownloadForFreshAndResumedRuns(t *testing.T) {
	id := uuid.NewString()
	var chat protocol.ChatExecutionSnapshot
	raw := `{"session_synced":true,"trigger_attachments":[{"id":"` + id + `","filename":"mock.png","content_type":"image/png","size":42}]}`
	if err := json.Unmarshal([]byte(raw), &chat); err != nil {
		t.Fatal(err)
	}
	for _, resumed := range []bool{false, true} {
		got := buildChatPrompt(&protocol.RunExecutionBundle{Chat: &chat}, resumed)
		for _, want := range []string{"mock.png", "image/png", "42 bytes", "baton attachment download " + id + " --output " + id} {
			if !strings.Contains(got, want) {
				t.Errorf("resumed=%t: prompt is missing %q: %q", resumed, want, got)
			}
		}
	}
}

func TestChatPromptIncludesAutopilotModeInstructions(t *testing.T) {
	got := buildChatPrompt(&protocol.RunExecutionBundle{
		Run: protocol.RunDescriptor{Scope: "chat", TriggerKind: "autopilot"},
		Chat: &protocol.ChatExecutionSnapshot{
			Title:       "Nightly Digest",
			TriggerBody: "Summarize merged PRs.",
		},
	}, false)
	if !strings.Contains(got, "triggered automatically by a workspace autopilot") || !strings.Contains(got, "Summarize merged PRs.") {
		t.Fatalf("autopilot chat prompt missing expected guidance:\n%s", got)
	}
}
