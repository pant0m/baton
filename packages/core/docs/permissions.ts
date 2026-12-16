import type { WorkspaceRole } from "../api/schema";
import type { DocActorType, DocVisibility } from "./schema";

export interface DeletableDocResource {
  createdByType: DocActorType;
  createdById: string;
  visibility?: DocVisibility;
}

export interface DocAgentOwner {
  id: string;
  createdBy: string;
}

/**
 * Only the non-guest human creator can publish a private document to the workspace
 * or reclaim an eligible workspace document back to private.
 */
export function canChangeDocVisibility(
  item: Pick<DeletableDocResource, "createdByType" | "createdById">,
  userId: string,
  role: WorkspaceRole,
): boolean {
  if (role === "guest") return false;
  return item.createdByType === "member" && item.createdById === userId;
}

/**
 * Mirrors server authorization for deleting documents and folders:
 * - Private documents: only the non-guest human creator.
 * - Workspace documents/folders: workspace owners/admins, the human creator, or the creator of the authoring agent.
 * Guests never delete.
 */
export function canDeleteDocResource(
  item: DeletableDocResource,
  userId: string,
  role: WorkspaceRole,
  agents: readonly DocAgentOwner[],
): boolean {
  if (role === "guest") return false;
  if (item.visibility === "private") {
    return item.createdByType === "member" && item.createdById === userId;
  }
  if (role === "owner" || role === "admin") return true;
  if (item.createdByType === "member") {
    return item.createdById === userId;
  }
  if (item.createdByType === "agent") {
    return agents.some((agent) => agent.id === item.createdById && agent.createdBy === userId);
  }
  return false;
}
