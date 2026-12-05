import type { WorkspaceRole } from "../api/schema";
import type { DocActorType } from "./schema";

export interface DeletableDocResource {
  createdByType: DocActorType;
  createdById: string;
}

export interface DocAgentOwner {
  id: string;
  createdBy: string;
}

/**
 * Mirrors server authorization for deleting documents and folders:
 * workspace owners/admins, the human creator, or the creator of the authoring agent.
 * Guests never delete.
 */
export function canDeleteDocResource(
  item: DeletableDocResource,
  userId: string,
  role: WorkspaceRole,
  agents: readonly DocAgentOwner[],
): boolean {
  if (role === "owner" || role === "admin") return true;
  if (role === "guest") return false;
  if (item.createdByType === "member") {
    return item.createdById === userId;
  }
  if (item.createdByType === "agent") {
    return agents.some((agent) => agent.id === item.createdById && agent.createdBy === userId);
  }
  return false;
}
