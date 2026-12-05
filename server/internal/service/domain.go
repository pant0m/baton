package service

import "slices"

// Workspace member roles, stored in members.role. A guest works only in the
// projects listed for them in project_members.
const (
	RoleOwner  = "owner"
	RoleAdmin  = "admin"
	RoleMember = "member"
	RoleGuest  = "guest"
)

// CanAdministerWorkspace reports whether a workspace member role may manage
// the workspace and moderate other members' content.
func CanAdministerWorkspace(role string) bool {
	return role == RoleOwner || role == RoleAdmin
}

// CanManageAgents reports whether a workspace member role may manage workspace
// agents and shared runtime policies.
func CanManageAgents(role string) bool {
	return CanAdministerWorkspace(role)
}

// Actor types name who did or owns something: comment authors, issue
// creators and assignees, workflow handlers, squad members.
const (
	ActorMember = "member"
	ActorAgent  = "agent"
	// ActorSquad is never a principal: a squad acts through its leader agent,
	// so it is only valid where work is assigned or routed.
	ActorSquad = "squad"
	// ActorAutopilot attributes automated chat prompts posted by run-only autopilots.
	ActorAutopilot = "autopilot"
)

// Squad run roles: the part an agent plays in a squad run (runs.squad_role and
// protocol.SquadBriefingSnapshot.Role). Unrelated to the workspace RoleMember.
const (
	SquadRoleLeader = "leader"
	SquadRoleMember = "member"
)

// ValidActorType reports whether t names a principal that can act or author
// on its own: a member or an agent. Use it for creators, authors and squad
// members.
func ValidActorType(t string) bool {
	return t == ActorMember || t == ActorAgent
}

// ValidAssigneeActorType reports whether t names something work can be
// assigned or routed to: a member, an agent or a squad. Use it for issue
// assignees, workflow step handlers and assignee filters.
func ValidAssigneeActorType(t string) bool {
	return ValidActorType(t) || t == ActorSquad
}

// Issue and project priorities, stored in issues.priority and
// projects.priority.
const (
	PriorityUrgent = "urgent"
	PriorityHigh   = "high"
	PriorityMedium = "medium"
	PriorityLow    = "low"
	PriorityNone   = "none"
)

// Priorities lists every priority from most to least urgent. The order is the
// sort rank of ListIssues (pkg/db/queries/issues.sql) and the CHECK
// constraints of the issues and projects tables; domain_test.go keeps them in
// step.
var Priorities = []string{PriorityUrgent, PriorityHigh, PriorityMedium, PriorityLow, PriorityNone}

// ValidPriority reports whether p is a known priority.
func ValidPriority(p string) bool {
	return slices.Contains(Priorities, p)
}
