import type { Member, Project, ProjectListItem } from "@baton/core";
import type { BadgeTone } from "@baton/ui";
import { formatCalendarDate, t, type MessageKey } from "../i18n";
import { findMember } from "../shared/actor-directory";

type Translation = MessageKey;

export const projectStatuses = {
  planned: "projectPlanned", in_progress: "projectInProgress", paused: "projectPaused",
  completed: "projectCompleted", cancelled: "projectCancelled",
} as const satisfies Record<Exclude<Project["status"], "unknown">, Translation>;

export const projectPriorities = {
  none: "projectPriorityNone", urgent: "projectPriorityUrgent", high: "projectPriorityHigh", medium: "projectPriorityMedium",
  low: "projectPriorityLow",
} as const satisfies Record<Exclude<Project["priority"], "unknown">, Translation>;

export const projectStatusTones = {
  planned: "neutral", in_progress: "info", paused: "warning", completed: "success", cancelled: "neutral", unknown: "neutral",
} as const satisfies Record<Project["status"], BadgeTone>;

export function projectStatusLabel(status: Project["status"]) {
  return t(status === "unknown" ? "projectUnknownStatus" : projectStatuses[status]);
}

export function projectPriorityLabel(priority: Project["priority"]) {
  return t(priority === "unknown" ? "projectUnknownPriority" : projectPriorities[priority]);
}

export function projectLeadLabel(lead: Project["lead"], members: readonly Member[], membersTruncated = false) {
  if (!lead) return t("projectUnset");
  if (lead.type === "member") return findMember(members, lead.id)?.name ?? t(membersTruncated ? "issueMemberUnavailable" : "workflowFormerMember");
  return t(lead.type === "agent" ? "workflowAgentHandler" : lead.type === "squad" ? "workflowSquadHandler" : "projectUnknownLead");
}

export function ProjectDate({ value }: { value: string | null }) {
  return value ? <time dateTime={value}>{formatCalendarDate(value)}</time> : t("projectUnset");
}

export function ProjectIcon({ icon }: { icon: string }) {
  return icon ? <span aria-hidden="true" className="shrink-0">{icon}</span> : null;
}

export function ProjectProgressBar({ project }: { project: ProjectListItem }) {
  return <progress className="h-2 w-full min-w-16 accent-action" max={100} value={project.progress.percent}
    aria-label={t("projectProgressAccessible", { name: project.name })} />;
}
