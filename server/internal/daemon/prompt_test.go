package daemon

import (
	"os"
	"path/filepath"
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

func TestHasLocalSession(t *testing.T) {
	dir := t.TempDir()
	if hasLocalSession(dir, "missing") {
		t.Fatal("matched non-existent session")
	}
	if hasLocalSession("", "abc") || hasLocalSession(dir, "") || hasLocalSession(dir, "bad\x01id") {
		t.Fatal("accepted invalid session lookup")
	}

	// Exact filename match and timestamp-prefixed filename match.
	writeTestFile(t, filepath.Join(dir, "sess-exact.jsonl"), `{}`)
	writeTestFile(t, filepath.Join(dir, "2026-11-27_sess-ts.jsonl"), `{}`)
	// Arbitrary filename with matching JSON header.
	writeTestFile(t, filepath.Join(dir, "opaque.jsonl"), `{"type":"session","id":"sess-header"}`+"\n"+`{"type":"message"}`+"\n")
	// Non-matching prefix and non-jsonl file.
	writeTestFile(t, filepath.Join(dir, "sess-12.jsonl"), `{}`)
	writeTestFile(t, filepath.Join(dir, "sess-txt.txt"), `{"type":"session","id":"sess-txt"}`+"\n")

	for _, id := range []string{"sess-exact", "sess-ts", "sess-header"} {
		if !hasLocalSession(dir, id) {
			t.Errorf("expected local session %q to be found", id)
		}
	}
	for _, id := range []string{"sess-1", "12", "sess-txt", "unknown"} {
		if hasLocalSession(dir, id) {
			t.Errorf("unexpectedly matched session %q", id)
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
	if len(capped) > maxPromptInputsBytes {
		t.Fatalf("fresh chat prompt length = %d, exceeds 64 KiB (%d)", len(capped), maxPromptInputsBytes)
	}
	if !utf8.ValidString(capped) {
		t.Fatal("capped chat prompt is not valid UTF-8")
	}
	if !strings.Contains(capped, chatHistoryTruncatedNotice) {
		t.Fatal("capped chat prompt missing truncation notice")
	}
	if !strings.Contains(capped, "TURN-6:") || !strings.Contains(capped, "TURN-5:") || !strings.Contains(capped, "Latest question") {
		t.Fatal("capped chat prompt did not preserve newest history turns and trigger body")
	}
	if strings.Contains(capped, "TURN-1:") || strings.Contains(capped, "TURN-2:") {
		t.Fatal("capped chat prompt kept oldest history turns")
	}
}

func TestHasLocalSessionIgnoresSymlinkAndDirectory(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	writeTestFile(t, filepath.Join(outside, "escaped.jsonl"), `{"type":"session","id":"escaped"}`+"\n")
	if err := os.Symlink(filepath.Join(outside, "escaped.jsonl"), filepath.Join(dir, "escaped.jsonl")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "dir.jsonl"), 0700); err != nil {
		t.Fatal(err)
	}
	if hasLocalSession(dir, "escaped") || hasLocalSession(dir, "dir") {
		t.Fatal("hasLocalSession matched symlink or directory")
	}
}
