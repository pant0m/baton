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
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"baton/server/pkg/protocol"
)

const (
	maxPromptInputsBytes = 64 << 10
	maxFinalTextBytes    = 256 << 10

	issueCommentsTruncatedNotice = "[Earlier comments truncated — read the full thread with: baton issue comment list <issue>]"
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
	return buildIssuePrompt(bundle, resumed, worktree)
}

func formatDeltaCommentEntry(c protocol.IssueDeltaComment) string {
	author := c.AuthorName
	if author == "" {
		author = c.AuthorType
	}
	if c.AuthorType != "" && c.AuthorName != "" {
		author = fmt.Sprintf("%s (%s)", c.AuthorName, c.AuthorType)
	}
	header := fmt.Sprintf("[%s | #%d]", author, c.IssueSeq)
	return header + "\n" + c.Body
}

func buildIssuePrompt(bundle *protocol.RunExecutionBundle, resumed bool, worktree *localWorktreeSession) string {
	issue := bundle.Issue
	resumedDelta := resumed && issue.SessionSynced

	var prompt strings.Builder
	if !resumedDelta {
		if about := strings.TrimSpace(bundle.UserAboutMe); about != "" {
			fmt.Fprintf(&prompt, "## About the User\n%s\n\n", about)
		}
	}
	fmt.Fprintf(&prompt, "Baton issue %s: %s\nPriority: %s\nStatus: %s\n", issue.Identifier, issue.Title, issue.Priority, issue.StatusKey)
	for _, doc := range issue.Documents {
		fmt.Fprintf(&prompt, "Document %s (%s): %s\n", doc.Label, doc.ID, doc.Summary)
	}
	if bundle.Project != nil && bundle.Project.Name != "" {
		fmt.Fprintf(&prompt, "Project: %s\n", bundle.Project.Name)
	}
	if tz := strings.TrimSpace(bundle.UserTimezone); tz != "" {
		fmt.Fprintf(&prompt, "Member timezone: %s\n", tz)
	}
	prompt.WriteString("\nUse the baton CLI at \"$BATON_CLI\" (or the baton tools in your tool list, when it has the one you need) to read the issue, post progress comments, or update its status. Before guessing a command or flag, run \"$BATON_CLI\" <command> --help.\n")
	fmt.Fprintf(&prompt, "For a signed delivery, post a comment: \"$BATON_CLI\" issue comment add %s --body-file <report>. Use the run's environment. A harness task list cannot publish a Baton issue or delivery.\n", issue.Identifier)
	prompt.WriteString("In comments, copy the teammate's Markdown mention link from the roster: [Name](mention://agent/<uuid>). Plain @Name is ordinary text.\n")
	fmt.Fprintf(&prompt, "For teammate questions without changing issue ownership, run \"$BATON_CLI\" peer ask %s --to \"@Name\" --body \"<question>\". If you need the reply to proceed, end this turn without closing the issue. Baton queues a continuation when the reply arrives. Waiting or polling inside this run can hold the task worktree that the teammate needs.\n", issue.Identifier)
	prompt.WriteString("For multi-stage long tasks, run \"$BATON_CLI\" issue checkpoint <issue> --body \"<summary>\" --continue to hand off cleanly at major milestones.\n")
	if issue.NoBlockedStatus {
		prompt.WriteString("If you cannot continue without a person (a decision, a permission or a credential), write exactly what you need in a comment and end the run. This issue's workflow has no `blocked` status, so the comment is your request.\n")
	} else {
		// Moving to blocked is the only signal that puts an agent's request in a person's inbox.
		fmt.Fprintf(&prompt, "If you cannot continue without a person (a decision, a permission or a credential), write exactly what you need in a comment, then move %s to `blocked`. Moving it to blocked is what notifies the people responsible for the issue.\n", issue.Identifier)
	}
	if issue.DeliveryStatus != "" && (issue.DirectAssignee || bundle.Squad != nil && bundle.Squad.Role == "leader" && !bundle.Squad.IsGuest) {
		fmt.Fprintf(&prompt, "After posting the delivery comment, move %s to `%s`.\n", issue.Identifier, issue.DeliveryStatus)
	}
	if issue.DirectAssignee && bundle.Squad == nil {
		fmt.Fprintf(&prompt, "Assignment: this issue is assigned directly to you. You own the delivery and the requested handoff. After posting the report, run \"$BATON_CLI\" issue status %s <status-key> for the requested next step.\n", issue.Identifier)
		if issue.DeliveryStatus == "" && issue.ParentID != nil && *issue.ParentID != uuid.Nil {
			fmt.Fprintf(&prompt, "Sub-issue completion: this is a sub-issue. Once you complete your part and post your report comment, move %s to `done` (unless your workflow step requires review first) so the parent issue automatically wakes up for synthesis.\n", issue.Identifier)
		}
	}

	if !resumedDelta {
		fmt.Fprintf(&prompt, "\nDescription:\n%s\n", issue.Description)
		if issue.AcceptanceCriteria != "" {
			fmt.Fprintf(&prompt, "\nAcceptance criteria:\n%s\n", issue.AcceptanceCriteria)
		}
		writeDoneChecksPrompt(&prompt, bundle.DoneChecks)
		if issue.ReviewFeedback != "" {
			fmt.Fprintf(&prompt, "\nReviewer requested changes:\n%s\n", issue.ReviewFeedback)
		}
	} else if issue.DescriptionChanged {
		prompt.WriteString("\n## Updated Issue Specification\n")
		fmt.Fprintf(&prompt, "Description:\n%s\n", issue.Description)
		if issue.AcceptanceCriteria != "" {
			fmt.Fprintf(&prompt, "\nAcceptance criteria:\n%s\n", issue.AcceptanceCriteria)
		}
		if issue.ReviewFeedback != "" && !issue.ReviewFeedbackSynced {
			feedback := issue.ReviewFeedbackDelta
			if feedback == "" {
				feedback = issue.ReviewFeedback
			}
			fmt.Fprintf(&prompt, "\nReviewer requested changes:\n%s\n", feedback)
		}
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
		prompt.WriteString("You decide when this step is complete and when to move the issue with \"$BATON_CLI\" issue status <issue> <status-key>.\n")
	}

	if bundle.Run.TriggerKind == "ci_fix" {
		prompt.WriteString("\n## CI Auto-Fix\n")
		prompt.WriteString("This run was triggered automatically because a CI check failed. Inspect the CI failure summary in Triggering Comments, reproduce and fix the failure on the task branch, run verification tests locally, commit your fix, and post a concise comment summarizing what was fixed.\n")
	}

	if sq := bundle.Squad; sq != nil {
		rel := bundle.TaskRelationships
		integratesChildren := worktree != nil && worktree.integration && rel != nil && (!rel.SquadAssigned || rel.Responsible)
		prompt.WriteByte('\n')
		prompt.WriteString(protocol.FormatSquadDeliveryBrief(sq, bundle.Run.TriggerKind, integratesChildren, issue.DeliveryStatus))
	}

	if failure := bundle.ChildFailure; failure != nil {
		fmt.Fprintf(&prompt, "\n## Sub-Issue Run Failed\n%s, run %s: %s\nInspect the failed sub-issue and coordinate recovery before closing the parent.\n", failure.Identifier, failure.RunID, failure.Reason)
	}
	writePreviousRunFailure(&prompt, bundle.PreviousFailure)
	if len(bundle.JoinedChildren) > 0 {
		prompt.WriteString("\n## All Sub-Issues Completed\n")
		for _, child := range bundle.JoinedChildren {
			fmt.Fprintf(&prompt, "- %s: %s [%s]\n", child.Identifier, child.Title, child.StatusKey)
		}
		prompt.WriteString("All sub-issues have completed. Review all sub-issue deliveries and comments, synthesize the findings, and advance this parent issue.\n")
	}

	if resumedDelta {
		statusChanged := issue.PreviousStatusKey != "" && issue.PreviousStatusKey != issue.StatusKey
		if statusChanged || len(issue.DeltaComments) > 0 {
			prompt.WriteString("\n## Since Your Last Run\n")
			if statusChanged {
				fmt.Fprintf(&prompt, "Status changed: %s -> %s\n", issue.PreviousStatusKey, issue.StatusKey)
			}
			if len(issue.DeltaComments) > 0 {
				if statusChanged {
					prompt.WriteByte('\n')
				}
				deltaEntries := make([]string, 0, len(issue.DeltaComments))
				for _, c := range issue.DeltaComments {
					deltaEntries = append(deltaEntries, formatDeltaCommentEntry(c))
				}
				boundedDelta := formatBoundedEntries(deltaEntries, maxPromptInputsBytes, issueCommentsTruncatedNotice)
				prompt.WriteString(boundedDelta)
				prompt.WriteByte('\n')
			}
		}
	} else {
		comments := issue.Comments
		if len(comments) == 0 {
			comments = issue.DeltaComments
		}
		if len(comments) > 0 {
			prompt.WriteString("\n## Issue Comments\n")
			entries := make([]string, 0, len(comments))
			for _, c := range comments {
				entries = append(entries, formatDeltaCommentEntry(c))
			}
			prompt.WriteString(formatBoundedEntries(entries, maxPromptInputsBytes, issueCommentsTruncatedNotice))
			prompt.WriteByte('\n')
		}
	}

	if p := issue.PeerContext; p != nil {
		switch p.Kind {
		case "ask":
			asker := strings.TrimPrefix(strings.TrimSpace(p.AskerAgentName), "@")
			prompt.WriteString("\n## Peer Question\n")
			fmt.Fprintf(&prompt, "Ask ID: %s\n", p.AskID)
			fmt.Fprintf(&prompt, "From: @%s\n", asker)
			fmt.Fprintf(&prompt, "Question:\n%s\n\n", p.QuestionBody)
			fmt.Fprintf(&prompt, "Answer this teammate question with \"$BATON_CLI\" peer reply %s %s --body \"<answer>\" (or provide your answer clearly in your final response).\n", issue.Identifier, p.AskID)
		case "reply":
			target := strings.TrimPrefix(strings.TrimSpace(p.TargetAgentName), "@")
			prompt.WriteString("\n## Peer Reply Received\n")
			fmt.Fprintf(&prompt, "Ask ID: %s\n", p.AskID)
			fmt.Fprintf(&prompt, "Teammate: @%s\n", target)
			if p.Resolution != "" {
				fmt.Fprintf(&prompt, "Status: %s (%s)\n", p.Status, p.Resolution)
			} else {
				fmt.Fprintf(&prompt, "Status: %s\n", p.Status)
			}
			fmt.Fprintf(&prompt, "Your original question:\n%s\n\n", p.QuestionBody)
			fmt.Fprintf(&prompt, "Reply:\n%s\n\n", p.ReplyBody)
			prompt.WriteString("Continue your work on this issue using the reply above.\n")
		}
	}

	if summary := strings.TrimSpace(issue.ContinuationSummary); summary != "" {
		hop := issue.ContinuationHop
		if hop <= 0 {
			hop = 1
		}
		fmt.Fprintf(&prompt, "\n## Milestone Checkpoint Handoff (Continuation #%d)\n", hop)
		fmt.Fprintf(&prompt, "Previous leg checkpoint summary:\n%s\n\n", summary)
		fmt.Fprintf(&prompt, "Inspect recent git commits and working tree state on this branch, then continue with the remaining acceptance criteria. If another clean context handoff is needed after completing a major milestone, run \"$BATON_CLI\" issue checkpoint %s --body \"<summary>\" --continue.\n", issue.Identifier)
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
	if wt.readOnly {
		fmt.Fprintf(prompt, "\n## Read-Only Snapshot\nThis worktree is a read-only snapshot of this issue's code at commit `%s`. Do not commit, and do not rely on file changes: nothing you change here is delivered. Post your findings as a comment on the issue.\n", wt.baseCommit)
		return
	}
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
			if wt.integration && wt.container {
				fmt.Fprintf(prompt, "- ...and %d more\n", len(wt.replayConflicts)-listed)
			} else {
				fmt.Fprintf(prompt, "- ...and %d more (run `git status` to inspect all)\n", len(wt.replayConflicts)-listed)
			}
		}
		if wt.integration && wt.container {
			prompt.WriteString("Edit the conflicted files and remove conflict markers before finishing.\n")
		} else {
			prompt.WriteString("Resolve every unmerged file first (`git status` / `git add`), then finish the task. If any file remains unmerged when the run ends, the branch will not be delivered.\n")
		}
	}
	if wt.branch != "" && wt.baseCommit != "" {
		prompt.WriteString("\n## Task Branch & Delivery Rules\n")
		if wt.taskModel {
			fmt.Fprintf(prompt, "You are working in an isolated git worktree on the task branch `%s`, starting from commit `%s`. Every run on this issue uses this branch, so commits made earlier by you or by your teammates are already in this worktree.\n", wt.branch, wt.baseCommit)
		} else {
			fmt.Fprintf(prompt, "You are working in an isolated git worktree on branch `%s` starting from commit `%s`.\n", wt.branch, wt.baseCommit)
		}
		if wt.integration {
			prompt.WriteString("Baton integrates eligible finished sub-issues and prerequisites at run start. Do not repeat these merges.\n")
			for _, s := range wt.sources {
				fmt.Fprintf(prompt, "- %s %s: %s", s.kind, s.issue.Identifier, s.status)
				if s.branch != "" {
					fmt.Fprintf(prompt, " (%s)", s.branch)
				}
				if s.status == "pending" && !wt.container {
					fmt.Fprintf(prompt, "; after resolving the current conflict you may run `git merge --no-ff %s` for this verified revision", s.tip)
				}
				prompt.WriteByte('\n')
			}
			for _, path := range wt.mergeConflicts {
				fmt.Fprintf(prompt, "- Conflicted file: %q\n", path)
			}
			if wt.container {
				prompt.WriteString("Do not run Git commands in this container. Edit the files, remove conflict markers and clean up temporary files. Baton stages resolved files and completes the merge. Pending sources remain for the next eligible run.\n")
				return
			}
			hasPending := slices.ContainsFunc(wt.sources, func(s taskSource) bool { return s.status == "pending" })
			switch {
			case hasPending:
				prompt.WriteString("Resolve conflicts in the files. You may stage and commit the resolution, then merge only the pending revisions listed above.\n")
			case len(wt.mergeConflicts) > 0 || len(wt.replayConflicts) > 0:
				prompt.WriteString("Resolve conflicts in the files. You may stage and commit the resolution.\n")
			}
		}
		fmt.Fprintf(prompt, "- Keep HEAD on `%s` and add commits only on top of `%s`. Do not switch branches, detach HEAD, squash, amend, rebase, or reset past `%s`.\n", wt.branch, wt.deliveryBase(), wt.deliveryBase())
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

func chatModeInstructions(bundle *protocol.RunExecutionBundle) string {
	chat := bundle.Chat
	if chat == nil {
		return ""
	}
	var instructions string
	if bundle.PlatformInstructions != nil {
		if mode := strings.TrimSpace(bundle.PlatformInstructions.ChatModeSection); mode != "" {
			instructions = "\n" + mode
		}
	}
	if chat.Visibility == "workspace" {
		instructions += "\nThis is a shared workspace topic visible to all team members; address speakers clearly and avoid echoing private secrets."
	}
	if bundle.Run.TriggerKind == "autopilot" {
		instructions += "\nThis turn was triggered automatically by a workspace autopilot. Complete the prompt directly and write a concise final report for the user in this chat."
	}
	return instructions
}

func filterChatMessages(messages []protocol.ChatHistoryMessage, turnSeq int64, triggerBody string) []protocol.ChatHistoryMessage {
	filtered := make([]protocol.ChatHistoryMessage, 0, len(messages))
	for _, msg := range messages {
		if turnSeq > 0 && msg.TurnSeq > turnSeq {
			continue
		}
		filtered = append(filtered, msg)
	}
	if len(filtered) > 0 {
		last := filtered[len(filtered)-1]
		if turnSeq > 0 && last.TurnSeq == turnSeq && last.Role == "user" && last.Body == triggerBody {
			filtered = filtered[:len(filtered)-1]
		}
	}
	return filtered
}

func formatChatMessageEntry(msg protocol.ChatHistoryMessage) string {
	label := msg.Role
	if msg.AuthorName != "" {
		if msg.Role != "" {
			if msg.Steered {
				label = fmt.Sprintf("%s (%s, steered)", msg.AuthorName, msg.Role)
			} else {
				label = fmt.Sprintf("%s (%s)", msg.AuthorName, msg.Role)
			}
		} else if msg.Steered {
			label = fmt.Sprintf("%s (steered)", msg.AuthorName)
		} else {
			label = msg.AuthorName
		}
	} else if msg.Steered {
		if label != "" {
			label = fmt.Sprintf("%s (steered)", label)
		} else {
			label = "steered"
		}
	}
	return label + ":\n" + protocol.AppendAttachmentInstructions(msg.Body, msg.Attachments)
}

func buildChatPrompt(bundle *protocol.RunExecutionBundle, resumed bool) string {
	chat := bundle.Chat
	if chat == nil {
		return ""
	}
	mode := strings.TrimSpace(chatModeInstructions(bundle))
	if mode != "" {
		mode += "\n\n"
	}
	if chat.SuggestFollowUps {
		mode += `After a substantive reply, append 2–3 short follow-up prompts from the user's perspective in the user's language. Use the conversation for context and ground each prompt in a specific decision or next action from this reply, such as "Add the weekend discount" after drafting a café promotion. Omit the block for greetings, brief acknowledgments, or replies with no useful next action. Put the block at the very end with one prompt per line and no bullets or code fences, using this exact format:
<baton-followups>
First contextual follow-up
Second contextual follow-up
Optional third contextual follow-up
</baton-followups>

`
	}
	tzLine := ""
	if tz := strings.TrimSpace(bundle.UserTimezone); tz != "" {
		tzLine = fmt.Sprintf("Member timezone: %s\n\n", tz)
	}
	if resumed && chat.SessionSynced {
		delta := filterChatMessages(chat.Delta, chat.TurnSeq, chat.TriggerBody)
		if len(delta) == 0 {
			base := chat.TriggerBody
			if chat.Title != "" && chat.TriggerBody == "" {
				base = fmt.Sprintf("Chat: %s\n", chat.Title)
			}
			return appendChatTurnSuffix(mode+tzLine+base, chat)
		}
		entries := make([]string, 0, len(delta))
		for _, msg := range delta {
			entries = append(entries, formatChatMessageEntry(msg))
		}
		boundedDelta := formatBoundedEntries(entries, maxPromptInputsBytes, chatHistoryTruncatedNotice)
		body := fmt.Sprintf(
			"%s%s## Intervening Conversation Delta\nOther participants contributed these turns since your last turn in this chat (use baton tools if earlier context is needed):\n%s\n\nCurrent message:\n%s",
			mode, tzLine, boundedDelta, chat.TriggerBody,
		)
		return appendChatTurnSuffix(body, chat)
	}

	var prefix strings.Builder
	prefix.WriteString(mode)
	if strings.TrimSpace(bundle.Run.SessionID) != "" && !resumed {
		prefix.WriteString("[Session Continuity Notice] The previous native CLI session could not be resumed for this turn, so you are continuing in a fresh session. Treat the conversation history below and live workspace state as authoritative (use `baton chat history` or `baton_chat_history` if earlier turns were truncated); private working memory from the prior process was not carried over.\n\n")
	}
	if chat.OpeningAlreadySent {
		prefix.WriteString("<opening-already-sent>The UI has already displayed your welcome greeting and starter cards to the user. Continue seamlessly with their request without re-introducing yourself.</opening-already-sent>\n\n")
	}
	if about := strings.TrimSpace(bundle.UserAboutMe); about != "" {
		fmt.Fprintf(&prefix, "## About the User\n%s\n\n", about)
	}
	if tzLine != "" {
		prefix.WriteString(tzLine)
	}
	if chat.Title != "" {
		fmt.Fprintf(&prefix, "Chat: %s\n\n", chat.Title)
	}

	// Filter history to messages up to TurnSeq, avoiding duplicating the current trigger message if appended.
	history := filterChatMessages(chat.History, chat.TurnSeq, chat.TriggerBody)
	if len(history) == 0 {
		return appendChatTurnSuffix(prefix.String()+chat.TriggerBody, chat)
	}

	entries := make([]string, 0, len(history))
	for _, msg := range history {
		entries = append(entries, formatChatMessageEntry(msg))
	}

	boundedHistory := formatBoundedEntries(entries, maxPromptInputsBytes, chatHistoryTruncatedNotice)
	return appendChatTurnSuffix(prefix.String()+"Conversation history:\n"+boundedHistory+"\n\nCurrent message:\n"+chat.TriggerBody, chat)
}

func requestedSkillName(chat *protocol.ChatExecutionSnapshot) string {
	if chat == nil {
		return ""
	}
	if chat.RequestedSkill != nil && strings.TrimSpace(chat.RequestedSkill.Name) != "" {
		return chat.RequestedSkill.Name
	}
	if chat.RequestedSkillRef != nil && strings.TrimSpace(chat.RequestedSkillRef.Name) != "" {
		return chat.RequestedSkillRef.Name
	}
	return ""
}

func appendChatTurnSuffix(base string, chat *protocol.ChatExecutionSnapshot) string {
	base = protocol.AppendAttachmentInstructions(base, chat.TriggerAttachments)
	skillName := requestedSkillName(chat)
	if len(chat.ContextItems) == 0 && skillName == "" {
		return base
	}
	var b strings.Builder
	b.WriteString(base)
	if len(chat.ContextItems) > 0 {
		b.WriteString("\n\n## Referenced Workspace Context\n")
		for _, item := range chat.ContextItems {
			if summary := strings.TrimSpace(item.Summary); summary != "" {
				fmt.Fprintf(&b, "- [%s] %s (%s): %s\n", item.Kind, item.Label, item.ID, summary)
			} else {
				fmt.Fprintf(&b, "- [%s] %s (%s)\n", item.Kind, item.Label, item.ID)
			}
		}
	}
	if skillName != "" {
		if len(chat.ContextItems) > 0 {
			b.WriteByte('\n')
		} else {
			b.WriteString("\n\n")
		}
		fmt.Fprintf(&b, "## Requested Skill\nUse skill %q for this turn.\n", skillName)
	}
	return b.String()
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
