package service

import (
	_ "embed"
	"strings"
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
