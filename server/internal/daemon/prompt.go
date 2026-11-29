package daemon

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"baton/server/pkg/protocol"
)

const (
	maxPromptInputsBytes = 64 << 10
	maxFinalTextBytes    = 256 << 10

	issueCommentsTruncatedNotice = "[Earlier comments truncated — use baton_issue_get / baton_issue_comments to read full thread]"
	chatHistoryTruncatedNotice   = "[Earlier chat history truncated]"
)

// truncateUTF8 trims s to at most maxBytes without splitting a multi-byte UTF-8 rune.
func truncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	end := 0
	for end < len(s) {
		_, size := utf8.DecodeRuneInString(s[end:])
		if end+size > maxBytes {
			break
		}
		end += size
	}
	return s[:end]
}

var piSessionID = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._-]*[A-Za-z0-9])?$`)

// hasLocalSession checks whether sessionDir contains a regular .jsonl session file
// matching Pi 1.6.1's exact-ID session discovery: safe Pi session ID, pinned non-symlink
// directory, regular non-symlink .jsonl file, JSON header type == "session", id == sessionID,
// and matching cwd after path normalization.
func hasLocalSession(sessionDir, sessionID, workDir string) bool {
	if sessionDir == "" || workDir == "" || !validSessionID(sessionID) || !piSessionID.MatchString(sessionID) {
		return false
	}
	wantCwd := filepath.Clean(workDir)
	dirInfo, err := os.Lstat(sessionDir)
	if err != nil || dirInfo.Mode()&os.ModeSymlink != 0 || !dirInfo.IsDir() {
		return false
	}
	root, err := os.OpenRoot(sessionDir)
	if err != nil {
		return false
	}
	defer root.Close()
	rootInfo, err := root.Stat(".")
	if err != nil || !os.SameFile(dirInfo, rootInfo) {
		return false
	}
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return false
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		entryInfo, err := root.Lstat(name)
		if err != nil || entryInfo.Mode()&os.ModeSymlink != 0 || !entryInfo.Mode().IsRegular() {
			continue
		}
		if sessionFileMatches(root, name, entryInfo, sessionID, wantCwd) {
			return true
		}
	}
	return false
}

func sessionFileMatches(root *os.Root, name string, expected os.FileInfo, sessionID, wantCwd string) bool {
	f, err := root.OpenFile(name, os.O_RDONLY|noFollowNonblockFlags, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || !os.SameFile(expected, fi) {
		return false
	}
	reader := bufio.NewReader(io.LimitReader(f, 64<<10))
	line, err := reader.ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return false
	}
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return false
	}
	var header struct {
		Type string `json:"type"`
		ID   string `json:"id"`
		Cwd  string `json:"cwd"`
	}
	if json.Unmarshal(line, &header) != nil {
		return false
	}
	if header.Type != "session" || header.ID != sessionID || header.Cwd == "" || !filepath.IsAbs(header.Cwd) {
		return false
	}
	return filepath.Clean(header.Cwd) == wantCwd
}

func buildRunPrompt(bundle *protocol.RunExecutionBundle, resumed bool) string {
	return buildRunPromptWithWorktree(bundle, resumed, nil)
}

func buildRunPromptWithWorktree(bundle *protocol.RunExecutionBundle, resumed bool, worktree *localWorktreeSession) string {
	if bundle == nil {
		return ""
	}
	if bundle.Run.Scope == "chat" {
		return buildChatPrompt(bundle, resumed)
	}
	return buildIssuePrompt(bundle, worktree)
}

func buildIssuePrompt(bundle *protocol.RunExecutionBundle, worktree *localWorktreeSession) string {
	issue := bundle.Issue
	var prompt strings.Builder
	fmt.Fprintf(&prompt, "Baton issue %s: %s\nPriority: %s\nStatus: %s\n", issue.Identifier, issue.Title, issue.Priority, issue.StatusKey)
	if bundle.Project != nil && bundle.Project.Name != "" {
		fmt.Fprintf(&prompt, "Project: %s\n", bundle.Project.Name)
	}
	prompt.WriteString("\nUse the baton_* tools or the baton CLI to read the issue, post progress comments, or update its status.\n")
	fmt.Fprintf(&prompt, "For a signed delivery, use baton_issue_comment or run the CLI at BATON_CLI: \"$BATON_CLI\" issue comment add %s --body-file <report>. Use the run's environment. A harness task list cannot publish a Baton issue or delivery.\n", issue.Identifier)
	if issue.DirectAssignee && bundle.Squad == nil {
		fmt.Fprintf(&prompt, "Assignment: this issue is assigned directly to you. You own the delivery and the requested handoff. After posting the report, use baton_issue_status or \"$BATON_CLI\" issue status %s <status-key> for the requested next step.\n", issue.Identifier)
	}
	fmt.Fprintf(&prompt, "\nDescription:\n%s\n", issue.Description)
	if issue.AcceptanceCriteria != "" {
		fmt.Fprintf(&prompt, "\nAcceptance criteria:\n%s\n", issue.AcceptanceCriteria)
	}
	if issue.ReviewFeedback != "" {
		fmt.Fprintf(&prompt, "\nReviewer requested changes:\n%s\n", issue.ReviewFeedback)
	}

	if step := bundle.WorkflowStep; step != nil {
		prompt.WriteString("\n## Workflow Step\n")
		fmt.Fprintf(&prompt, "Status: %s\n", step.StatusKey)
		if step.NextStatusKey != "" {
			fmt.Fprintf(&prompt, "Next status: %s\n", step.NextStatusKey)
		}
		if step.BackStatusKey != "" {
			fmt.Fprintf(&prompt, "Back status: %s\n", step.BackStatusKey)
		}
		if step.Instructions != "" {
			fmt.Fprintf(&prompt, "Instructions:\n%s\n", step.Instructions)
		}
		prompt.WriteString("You decide when this step is complete and when to move the issue using baton_issue_status or the baton CLI.\n")
	}

	if bundle.Run.TriggerKind == "ci_fix" {
		prompt.WriteString("\n## CI Auto-Fix\n")
		prompt.WriteString("This run was triggered automatically because a CI check failed. Inspect the CI failure summary in Triggering Comments, reproduce and fix the failure on the task branch, run verification tests locally, commit your fix, and post a concise comment summarizing what was fixed.\n")
	}

	if sq := bundle.Squad; sq != nil {
		writeSquadSection(&prompt, sq, bundle.Run.TriggerKind)
	}

	if len(bundle.Inputs) > 0 {
		entries := make([]string, 0, len(bundle.Inputs))
		for _, inp := range bundle.Inputs {
			author := inp.AuthorName
			if author == "" {
				author = inp.AuthorType
			}
			header := author
			if inp.AuthorType != "" && inp.AuthorName != "" {
				header = fmt.Sprintf("%s (%s)", inp.AuthorName, inp.AuthorType)
			}
			if inp.Kind != "" {
				header = fmt.Sprintf("[%s | %s]", header, inp.Kind)
			} else {
				header = fmt.Sprintf("[%s]", header)
			}
			entries = append(entries, header+"\n"+inp.Body)
		}
		bounded := formatBoundedEntries(entries, maxPromptInputsBytes, issueCommentsTruncatedNotice)
		prompt.WriteString("\n## Triggering Comments\n")
		prompt.WriteString(bounded)
		prompt.WriteByte('\n')
	}

	if worktree != nil {
		writeWorktreeSections(&prompt, worktree)
	}

	return prompt.String()
}

const maxPromptConflictBytes = 4 << 10

func writeWorktreeSections(prompt *strings.Builder, wt *localWorktreeSession) {
	if len(wt.replayConflicts) > 0 {
		prompt.WriteString("\n## Unresolved Merge Conflicts\n")
		prompt.WriteString("This branch continues your earlier work. Local edits made in the user's directory since the previous turn conflicted with the branch on these files (Go-quoted paths):\n")
		used := 0
		listed := 0
		for _, path := range wt.replayConflicts {
			line := fmt.Sprintf("- %q\n", path)
			if used+len(line) > maxPromptConflictBytes {
				break
			}
			prompt.WriteString(line)
			used += len(line)
			listed++
		}
		if listed < len(wt.replayConflicts) {
			fmt.Fprintf(prompt, "- ...and %d more (run `git status` to inspect all)\n", len(wt.replayConflicts)-listed)
		}
		prompt.WriteString("Resolve every unmerged file first (`git status` / `git add`), then finish the task. If any file remains unmerged when the run ends, the branch will not be delivered.\n")
	}
	if wt.branch != "" && wt.baseCommit != "" {
		prompt.WriteString("\n## Task Branch & Delivery Rules\n")
		fmt.Fprintf(prompt, "You are working in an isolated git worktree on branch `%s` starting from commit `%s`.\n", wt.branch, wt.baseCommit)
		fmt.Fprintf(prompt, "- Keep HEAD on `%s` and add commits only on top of `%s`. Do not switch branches, detach HEAD, squash, amend, rebase, or reset past `%s`.\n", wt.branch, wt.baseCommit, wt.baseCommit)
		if wt.commitsAllLeftovers() {
			prompt.WriteString("- Because this run starts by completing a merge of local edits, all non-ignored files left at the end will be committed onto this branch (without commit hooks). Remove temporary files before finishing.\n")
		} else {
			prompt.WriteString("- If you make commits, only your commits are delivered on this branch; any remaining uncommitted files are saved off-branch under a hidden ref.\n")
			prompt.WriteString("- If you make no commits, all non-ignored changes left at the end are auto-committed onto this branch (without commit hooks). Remove temporary files before finishing.\n")
		}
	}
}

func buildWorktreeRepairPrompt(plan *deliveryRepairPlan) string {
	var b strings.Builder
	b.WriteString("Your previous turn in this git worktree finished, but the branch cannot be delivered yet.\n\n")
	fmt.Fprintf(&b, "Reason: %s\n", plan.Reason)
	fmt.Fprintf(&b, "Final HEAD must be attached to `%s` with commits on top of `%s`. Run the following git commands to place your work back onto the branch without losing changes:\n\n```sh\n", plan.Branch, plan.BaseCommit)
	for _, step := range plan.Steps() {
		b.WriteString("git")
		for _, arg := range step {
			if strings.ContainsAny(arg, " '\"") {
				arg = "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
			}
			b.WriteByte(' ')
			b.WriteString(arg)
		}
		b.WriteByte('\n')
	}
	b.WriteString("```\n\nDo only this repair — do not post comments or change issue status. Reply briefly once done.\n")
	return b.String()
}

func writeSquadSection(prompt *strings.Builder, sq *protocol.SquadBriefingSnapshot, triggerKind string) {
	prompt.WriteString("\n## Squad Collaboration\n")
	fmt.Fprintf(prompt, "Squad: %s\nMode: %s\nYour role: %s\n", sq.Name, sq.Mode, sq.Role)

	if sq.IsGuest {
		prompt.WriteString("Guest note: You are participating on this issue as a guest squad. Do NOT change the issue status; ownership and status authority remain with the issue owner.\n")
	}

	switch sq.Role {
	case "leader":
		switch sq.Mode {
		case "direct_handoff":
			prompt.WriteString("Rules (direct_handoff): You are the squad leader. Dispatch tasks to active squad members by @-mentioning their exact mention token in a comment. Members may hand off directly to other squad members (subject to caps: 3 back-and-forth rounds per pair and 20 direct handoffs per 24 hours on this issue) and will escalate back to you if blocked or when caps are reached.\n")
		case "parallel_review":
			if triggerKind == "squad_synthesis" {
				prompt.WriteString("Rules (parallel_review synthesis): All parallel reviewers have completed their turns. Read their review comments on this issue (using baton_issue_comments or issue comment list), synthesize their findings, resolve any conflicting recommendations, post a consolidated synthesis report comment, and move the issue forward if ready.\n")
			} else {
				prompt.WriteString("Rules (parallel_review): You are the synthesizer and leader of this parallel review squad. Synthesize parallel reviewer findings into a unified decision and coordinate next steps.\n")
			}
		case "maker_checker":
			if triggerKind == "squad_review" {
				prompt.WriteString("Rules (maker_checker checker): You are the Checker (Reviewer). Audit the Maker's commits, diff, and test results against the issue requirements and acceptance criteria. If changes are needed, post a comment @-mentioning the Maker using their exact mention token from the roster with actionable fixes (do NOT move the issue forward). If approved, post your approval summary and move the issue forward.\n")
			} else {
				prompt.WriteString("Rules (maker_checker): You are the Checker (Reviewer) and squad leader. Audit work produced by the Maker; @-mention the Maker with actionable fixes if changes are required, or approve and advance the issue when verified.\n")
			}
		default:
			prompt.WriteString("Rules (leader_dispatch): You are the squad leader. Dispatch tasks to active squad members by @-mentioning their exact mention token in a comment. Members return their results directly to you when they reply; synthesize their work and coordinate next steps.\n")
		}
		writeSquadRoster(prompt, "Active Squad Roster", sq.Members)
		if sq.Instructions != "" {
			fmt.Fprintf(prompt, "Squad Instructions:\n%s\n", sq.Instructions)
		}
	case "member":
		if sq.RoleDescription != "" {
			fmt.Fprintf(prompt, "Your Role Description:\n%s\n", sq.RoleDescription)
		}
		writeSquadRoster(prompt, "Active Peer Roster", sq.Members)
		if sq.Instructions != "" {
			fmt.Fprintf(prompt, "Squad Instructions:\n%s\n", sq.Instructions)
		}
		switch sq.Mode {
		case "direct_handoff":
			prompt.WriteString("Handoff Rule (direct_handoff): To hand off directly, @-mention the next squad member or the squad leader using their exact mention token from the roster above. Direct handoffs are capped (3 alternating rounds per pair, 20 per 24h) and escalate to the leader if exceeded or if no next member is mentioned.\n")
		case "parallel_review":
			prompt.WriteString("Review Rule (parallel_review): Post a structured review comment covering your perspective WITHOUT @-mentioning peers or changing the issue status. Once all parallel reviewers finish, Baton automatically dispatches the squad leader to synthesize the reviews.\n")
		case "maker_checker":
			prompt.WriteString("Maker Rule (maker_checker): You are the Maker (Builder). Implement the changes, run tests, commit your work cleanly on the task branch, and post a concise implementation summary comment WITHOUT moving the issue status. When your run completes, Baton automatically dispatches the Checker (squad leader) to audit your work.\n")
		default:
			prompt.WriteString("Return Rule (leader_dispatch): Post your results in a reply comment without handing off to peers; your reply will automatically return results to the squad leader.\n")
		}
	default:
		writeSquadRoster(prompt, "Active Squad Roster", sq.Members)
		if sq.Instructions != "" {
			fmt.Fprintf(prompt, "Squad Instructions:\n%s\n", sq.Instructions)
		}
	}
}

func writeSquadRoster(prompt *strings.Builder, heading string, members []protocol.SquadMemberSnapshot) {
	if len(members) == 0 {
		return
	}
	fmt.Fprintf(prompt, "%s:\n", heading)
	prompt.WriteString("| Member | Mention Token | Type | Role |\n")
	prompt.WriteString("| --- | --- | --- | --- |\n")
	for _, m := range members {
		mentionKind := "member"
		if m.MemberType == "agent" {
			mentionKind = "agent"
		}
		name := m.Name
		if name == "" {
			name = m.MemberID.String()
		}
		label := sanitizeMentionLabel(name, m.MemberID.String())
		token := fmt.Sprintf("[%s](mention://%s/%s)", label, mentionKind, m.MemberID.String())
		role := m.Role
		if m.IsLeader {
			if role != "" {
				role = "(leader) " + role
			} else {
				role = "(leader)"
			}
		}
		fmt.Fprintf(prompt, "| %s | %s | %s | %s |\n",
			escapeTableCell(name), token, escapeTableCell(m.MemberType), escapeTableCell(role))
	}
}

// sanitizeMentionLabel builds a parser-safe markdown link label for [Label](mention://...)
// by removing characters that could terminate or break mention parsing or table cells.
func sanitizeMentionLabel(name, fallback string) string {
	var b strings.Builder
	prevSpace := true
	for _, r := range name {
		if unicode.IsControl(r) || r == '[' || r == ']' || r == '\\' || r == '`' || r == '<' || r == '>' || r == '|' {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		if unicode.IsSpace(r) {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		b.WriteRune(r)
		prevSpace = false
	}
	label := strings.TrimSpace(b.String())
	if label == "" {
		return fallback
	}
	return label
}

func escapeTableCell(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "|", `\|`)
	return s
}

func buildChatPrompt(bundle *protocol.RunExecutionBundle, resumed bool) string {
	chat := bundle.Chat
	if chat == nil {
		return ""
	}
	if resumed {
		if chat.Title != "" && chat.TriggerBody == "" {
			return fmt.Sprintf("Chat: %s\n", chat.Title)
		}
		return chat.TriggerBody
	}

	var prefix strings.Builder
	if chat.Title != "" {
		fmt.Fprintf(&prefix, "Chat: %s\n\n", chat.Title)
	}

	// Filter history to messages up to TurnSeq, avoiding duplicating the current trigger message if appended.
	history := make([]protocol.ChatHistoryMessage, 0, len(chat.History))
	for _, msg := range chat.History {
		if chat.TurnSeq > 0 && msg.TurnSeq > chat.TurnSeq {
			continue
		}
		history = append(history, msg)
	}
	if len(history) > 0 {
		last := history[len(history)-1]
		if chat.TurnSeq > 0 && last.TurnSeq == chat.TurnSeq && last.Role == "user" && last.Body == chat.TriggerBody {
			history = history[:len(history)-1]
		}
	}

	if len(history) == 0 {
		return prefix.String() + chat.TriggerBody
	}

	entries := make([]string, 0, len(history))
	for _, msg := range history {
		label := msg.Role
		if msg.AuthorName != "" {
			if msg.Role != "" {
				label = fmt.Sprintf("%s (%s)", msg.AuthorName, msg.Role)
			} else {
				label = msg.AuthorName
			}
		}
		entries = append(entries, label+":\n"+msg.Body)
	}

	boundedHistory := formatBoundedEntries(entries, maxPromptInputsBytes, chatHistoryTruncatedNotice)
	return prefix.String() + "Conversation history:\n" + boundedHistory + "\n\nCurrent message:\n" + chat.TriggerBody
}

// formatBoundedEntries joins entries with "\n\n" up to maxBytes. If the full list exceeds
// maxBytes, it drops oldest entries first so the newest entries are preserved in full, and
// prepends notice.
func formatBoundedEntries(entries []string, maxBytes int, notice string) string {
	if len(entries) == 0 || maxBytes <= 0 {
		return ""
	}
	total := 0
	for i, e := range entries {
		if i > 0 {
			total += 2
		}
		total += len(e)
	}
	if total <= maxBytes {
		return strings.Join(entries, "\n\n")
	}

	prefix := notice + "\n\n"
	if len(prefix) >= maxBytes {
		return truncateUTF8(notice, maxBytes)
	}
	budget := maxBytes - len(prefix)

	var keptReversed []string
	used := 0
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		sep := 0
		if len(keptReversed) > 0 {
			sep = 2
		}
		if used+sep+len(e) <= budget {
			keptReversed = append(keptReversed, e)
			used += sep + len(e)
			continue
		}
		if len(keptReversed) == 0 {
			keptReversed = append(keptReversed, truncateUTF8(e, budget))
		}
		break
	}

	for i, j := 0, len(keptReversed)-1; i < j; i, j = i+1, j-1 {
		keptReversed[i], keptReversed[j] = keptReversed[j], keptReversed[i]
	}
	return prefix + strings.Join(keptReversed, "\n\n")
}
