import type { Issue } from "@baton/core";
import { t, type MessageKey } from "../i18n";

const labels = {
  none: "issuePriorityNone",
  urgent: "issuePriorityUrgent",
  high: "issuePriorityHigh",
  medium: "issuePriorityMedium",
  low: "issuePriorityLow",
} as const satisfies Record<Exclude<Issue["priority"], "unknown">, MessageKey>;

export const priorities = Object.keys(labels) as (keyof typeof labels)[];

export function issuePriorityLabel(priority: Issue["priority"]) {
  return t(priority === "unknown" ? "issueUnknownPriority" : labels[priority]);
}
