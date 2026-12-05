import type { WorkspaceRole } from "@baton/core";
import { Badge, type BadgeTone } from "@baton/ui";
import { t } from "../i18n";

const roleCopy = { owner: "roleOwner", admin: "roleAdmin", member: "roleMember", guest: "roleGuest" } as const;
const roleTones: Record<WorkspaceRole, BadgeTone> = { owner: "info", admin: "success", member: "neutral", guest: "accent" };

export function roleLabel(role: WorkspaceRole): string {
  return t(roleCopy[role]);
}

export function RoleBadge({ role }: { role: WorkspaceRole }) {
  return <Badge tone={roleTones[role]}>{roleLabel(role)}</Badge>;
}
