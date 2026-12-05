import type { WorkspaceRole } from "../api/schema";

/** Owners and admins manage the workspace, its members and other members' content. */
export function canAdministerWorkspace(role: WorkspaceRole): boolean {
  return role === "owner" || role === "admin";
}

/** A guest works only in the projects an owner or admin opened to them, and never with agents. */
export function isWorkspaceGuest(role: WorkspaceRole): boolean {
  return role === "guest";
}
