import type { Status } from "@baton/core";
import { t, type MessageKey } from "../i18n";

const builtinNames = new Map<string, MessageKey>([
  ["backlog", "statusBacklog"], ["todo", "statusTodo"], ["in_progress", "statusInProgress"],
  ["in_review", "statusInReview"], ["blocked", "statusBlocked"], ["done", "statusDone"], ["cancelled", "statusCancelled"],
]);

export function statusLabel(status: Pick<Status, "key" | "name" | "isBuiltin"> | string): string {
  if (typeof status === "string") return status;
  const label = status.isBuiltin ? builtinNames.get(status.key) : undefined;
  return label ? t(label) : status.name;
}

export function statusKeyLabel(key: string): string {
  const label = builtinNames.get(key);
  return label ? t(label) : key;
}
