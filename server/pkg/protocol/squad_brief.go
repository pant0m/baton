package protocol

import (
	"fmt"
	"strings"
	"unicode"
)

// FormatSquadBrief previews the collaboration rules, including the conditional
// instructions for a leader running in an integration-enabled worktree.
func FormatSquadBrief(sq *SquadBriefingSnapshot, triggerKind string) string {
	return FormatSquadRunBrief(sq, triggerKind, true)
}

// FormatSquadRunBrief includes local delivery instructions only for an eligible run.
func FormatSquadRunBrief(sq *SquadBriefingSnapshot, triggerKind string, integratesChildren bool) string {
	return FormatSquadDeliveryBrief(sq, triggerKind, integratesChildren, "")
}

func FormatSquadDeliveryBrief(sq *SquadBriefingSnapshot, triggerKind string, integratesChildren bool, deliveryStatus string) string {
	if deliveryStatus == "" {
		deliveryStatus = "in_review"
	}
	if sq == nil {
		return ""
	}
	var prompt strings.Builder
	prompt.WriteString("## Squad Collaboration\n")
	fmt.Fprintf(&prompt, "Squad: %s\nMode: %s\nYour role: %s\n", sq.Name, sq.Mode, sq.Role)

	if sq.IsGuest {
		prompt.WriteString("Guest note: You are participating on this issue as a guest squad. Do NOT change the issue status; ownership and status authority remain with the issue owner.\n")
	}

	switch sq.Role {
	case "leader":
		if integratesChildren {
			prompt.WriteString("In local worktrees with automatic source integration, Baton merges finished sub-issues for you at the start of your run. Review the integrated work and any exceptions in Task Branch & Delivery Rules. Do not organize separate integration branches or repeat completed merges.\n")
		}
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
		if sq.Mode != "parallel_review" && !(sq.Mode == "maker_checker" && triggerKind == "squad_review") {
			fmt.Fprintf(&prompt, "Sub-Issue Decomposition: When a task spans multiple modules or roles (e.g. backend, frontend, UI, QA/ops) or when the user asks to split and track work in parallel, "+
				"create real Baton sub-issues with `\"$BATON_CLI\" issue create --parent <ISSUE_ID> --title \"<Sub-task>\" --description \"<Details>\" --assignee agent:<AGENT_ID>` or `baton_create_issue`. The project is inherited from the parent automatically. "+
				"When sub-issues must run in order, create the later sub-issue with `--depends-on <prerequisite-sub-issue>` or the `depends_on` field of `baton_create_issue`. "+
				"Set prerequisites at creation because assigned sub-issues without prerequisites start immediately. An assigned sub-issue starts automatically once all prerequisites are done. A cancelled prerequisite keeps it waiting. "+
				"As squad leader, you can set prerequisites on this issue and its direct sub-issues. "+
				"Each sub-issue tracks its own live status (`todo -> in_progress -> done`). Baton automatically wakes you once all sub-issues finish so you can review their deliveries, synthesize the results, and advance the parent issue to `%s`. "+
				"An @-mention in any comment starts a run for that member on this issue; a member who has an open sub-issue is not started again by a mention here, so talk to them on their sub-issue; refer to members by name without the mention token when you only want to name them. "+
				"You can comment on direct sub-issues to reach their assigned agent. @mention a workspace member assigned to the sub-issue to reach them. "+
				"You can also reassign direct sub-issues with \"$BATON_CLI\" issue assign, or cancel them with \"$BATON_CLI\" issue status <SUB_ISSUE> cancelled. For single-module tasks, direct @-mention dispatch on the current issue is fine.\n", deliveryStatus)
		}
		writeSquadBriefRoster(&prompt, "Active Squad Roster", sq.Members)
		if sq.Instructions != "" {
			fmt.Fprintf(&prompt, "Squad Instructions:\n%s\n", sq.Instructions)
		}
	case "member":
		if sq.RoleDescription != "" {
			fmt.Fprintf(&prompt, "Your Role Description:\n%s\n", sq.RoleDescription)
		}
		writeSquadBriefRoster(&prompt, "Active Peer Roster", sq.Members)
		if sq.Instructions != "" {
			fmt.Fprintf(&prompt, "Squad Instructions:\n%s\n", sq.Instructions)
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
		writeSquadBriefRoster(&prompt, "Active Squad Roster", sq.Members)
		if sq.Instructions != "" {
			fmt.Fprintf(&prompt, "Squad Instructions:\n%s\n", sq.Instructions)
		}
	}
	return prompt.String()
}

func writeSquadBriefRoster(prompt *strings.Builder, heading string, members []SquadMemberSnapshot) {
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
		label := sanitizeBriefMentionLabel(name, m.MemberID.String())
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
			escapeBriefTableCell(name), token, escapeBriefTableCell(m.MemberType), escapeBriefTableCell(role))
	}
}

func sanitizeBriefMentionLabel(name, fallback string) string {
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

func escapeBriefTableCell(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "|", `\|`)
	return s
}
