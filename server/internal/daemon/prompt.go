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
	"strings"
	"syscall"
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

func validPiSessionID(id string) bool {
	if !validSessionID(id) {
		return false
	}
	if id == "." || id == ".." || strings.Contains(id, "..") || strings.ContainsAny(id, "/\\") ||
		strings.HasSuffix(id, ".jsonl") || strings.ContainsFunc(id, unicode.IsSpace) {
		return false
	}
	return true
}

// hasLocalSession checks whether sessionDir contains a regular .jsonl session file
// matching Pi 1.6.1's exact-ID session discovery: safe Pi session ID, pinned non-symlink
// directory, regular non-symlink .jsonl file, JSON header type == "session", id == sessionID,
// and resolved cwd matching canonicalized workDir.
func hasLocalSession(sessionDir, sessionID, workDir string) bool {
	if sessionDir == "" || workDir == "" || !validPiSessionID(sessionID) {
		return false
	}
	wantCwd, err := canonicalPath(workDir)
	if err != nil || wantCwd == "" {
		return false
	}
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
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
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
	gotCwd, err := canonicalPath(header.Cwd)
	return err == nil && gotCwd == wantCwd
}

func buildRunPrompt(bundle *protocol.RunExecutionBundle, resumed bool) string {
	if bundle == nil {
		return ""
	}
	if bundle.Run.Scope == "chat" {
		return buildChatPrompt(bundle, resumed)
	}
	return buildIssuePrompt(bundle)
}

func buildIssuePrompt(bundle *protocol.RunExecutionBundle) string {
	issue := bundle.Issue
	var prompt strings.Builder
	fmt.Fprintf(&prompt, "Baton issue %s: %s\nPriority: %s\nStatus: %s\n", issue.Identifier, issue.Title, issue.Priority, issue.StatusKey)
	if bundle.Project != nil && bundle.Project.Name != "" {
		fmt.Fprintf(&prompt, "Project: %s\n", bundle.Project.Name)
	}
	prompt.WriteString("\nUse the baton_* tools or the baton CLI to read the issue, post progress comments, or update its status.\n")
	fmt.Fprintf(&prompt, "\nDescription:\n%s\n", issue.Description)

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

	if sq := bundle.Squad; sq != nil {
		writeSquadSection(&prompt, sq)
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

	return prompt.String()
}

func writeSquadSection(prompt *strings.Builder, sq *protocol.SquadBriefingSnapshot) {
	prompt.WriteString("\n## Squad Collaboration\n")
	fmt.Fprintf(prompt, "Squad: %s\nMode: %s\nYour role: %s\n", sq.Name, sq.Mode, sq.Role)

	if sq.IsGuest {
		prompt.WriteString("Guest note: You are participating on this issue as a guest squad. Do NOT change the issue status; ownership and status authority remain with the issue owner.\n")
	}

	switch sq.Role {
	case "leader":
		if sq.Mode == "direct_handoff" {
			prompt.WriteString("Rules (direct_handoff): You are the squad leader. Dispatch tasks to active squad members by @-mentioning their exact mention token in a comment. Members may hand off directly to other squad members (subject to caps: 3 back-and-forth rounds per pair and 20 direct handoffs per 24 hours on this issue) and will escalate back to you if blocked or when caps are reached.\n")
		} else {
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
		if sq.Mode == "direct_handoff" {
			prompt.WriteString("Handoff Rule (direct_handoff): To hand off directly, @-mention the next squad member or the squad leader using their exact mention token from the roster above. Direct handoffs are capped (3 alternating rounds per pair, 20 per 24h) and escalate to the leader if exceeded or if no next member is mentioned.\n")
		} else {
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
