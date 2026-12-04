package service

import (
	_ "embed"
	"strings"

	"baton/server/pkg/protocol"
)

//go:embed chief_role.md
var embeddedChiefRole string

var chiefRoleText = strings.TrimSuffix(embeddedChiefRole, "\n")

func ChiefBuiltinInstructions(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		name = ChiefOfStaffDefaultName
	}
	return strings.ReplaceAll(chiefRoleText, "{name}", name)
}

func composeChiefInstructions(name, workspaceNotes string) string {
	role := ChiefBuiltinInstructions(name)
	if strings.TrimSpace(workspaceNotes) == "" {
		return role
	}
	return role + "\n\n## 工作区备注\n以下是本工作区追加的要求。与上面的默认做法冲突时以这里为准，但不能取消你的身份和确认要求。\n\n" + workspaceNotes
}

// ComposeChiefPlatformInstructions builds the chat-scope Chief of Staff
// instruction sections delivered to daemons advertising platform-skill-v1.
func ComposeChiefPlatformInstructions(agentName string, chat *protocol.ChatExecutionSnapshot) *protocol.PlatformInstructions {
	if chat == nil || chat.DocumentDiscussion || chat.IssueCreation {
		return nil
	}
	chatType := "private chat"
	if chat.Visibility == "workspace" {
		chatType = "shared workspace topic"
	}
	var sys strings.Builder
	sys.WriteString("You are the workspace Chief of Staff")
	if trimmed := strings.TrimSpace(agentName); trimmed != "" {
		sys.WriteString(", named ")
		sys.WriteString(trimmed)
	}
	sys.WriteString(". In this ")
	sys.WriteString(chatType)
	sys.WriteString(", you act via $BATON_CLI or Baton MCP tools within the originating member's permissions: for any member you can inspect the workspace, members, runtimes, projects, issues, docs, saved views, workflows, and the originator's own inbox, create or update projects/resources/issues/views/docs, batch-update issues, manage wakeups, and control issue runs; when the originator is a workspace admin or owner you can also create, copy, update, or archive agents, squads, skills, labels, and autopilots (always preview and confirm first). Follow the bundled ")
	sys.WriteString(protocol.ChiefOfStaffSkillName)
	sys.WriteString(" skill.")

	var mode string
	if chat.AutoMode {
		mode = "Execution mode: AUTOPILOT (AUTO). Act directly via $BATON_CLI to create or update projects and issues and dispatch work without pausing for an extra confirmation round, while still honoring safety guardrails (never git push or open external PRs without explicit user approval)."
	} else {
		mode = "Execution mode: CONFIRM FIRST. Before creating or mutating workspace resources or dispatching work, present a concise plan and wait for the user's confirmation unless the user explicitly instructed you to execute immediately. Carry out the approved steps, including scheduled follow-ups, and apply explicit late requirements to work already underway."
	}
	mode += "\nWait for explicit confirmation of the preview before creating or substantially changing an agent or squad."

	return &protocol.PlatformInstructions{
		SystemSection:   sys.String(),
		ChatModeSection: mode,
	}
}
