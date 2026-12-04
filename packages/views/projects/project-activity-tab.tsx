"use client";

import {
  paths, projectActivitiesQueryOptions, statusesQueryOptions,
  type Agent, type Member, type ProjectActivity,
} from "@baton/core";
import { Badge } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { formatRelativeTime, t } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { findById, findMember } from "../shared/actor-directory";
import { useWorkspaceAgents } from "../shared/actor-options";
import { LoadFeedback } from "../shared/load-feedback";
import { statusKeyLabel, statusLabel } from "../shared/status-label";
import { projectPriorityLabel } from "./project-display";

function formatActor(
  actor: { type: string; id: string } | null,
  members?: readonly Member[],
  membersTruncated?: boolean,
  agents?: readonly Agent[],
): string {
  if (!actor) return t("issueUnassigned");
  if (actor.type === "agent") {
    return findById(agents, actor.id)?.name ?? t("issueUnknownAssignee");
  }
  if (actor.type === "squad") {
    return t("issueSquadAssignee");
  }
  if (actor.type === "member") {
    const member = findMember(members, actor.id);
    if (member) return member.name;
    return membersTruncated ? t("issueMemberUnavailable") : t("issueFormerMember");
  }
  return t("issueUnknownAssignee");
}

function describeActivity(
  actor: string,
  item: ProjectActivity,
  statusName: (key: string) => string,
  members?: readonly Member[],
  membersTruncated?: boolean,
  agents?: readonly Agent[],
): string {
  switch (item.action) {
    case "created":
      return t("issueActivityCreated", { actor });
    case "status_changed": {
      const { from, to, handoff, reason } = item.details;
      if (reason === "run_failed") return t("runFailedRollback", { to: statusName(to) });
      if (reason === "run_started") return t("runStartedAutoStatus", { to: statusName(to) });
      const reasons = {
        workflow_switch: "issueStatusFromWorkflowSwitch",
        workflow_step_removed: "issueStatusFromStepRemoval",
        project_move: "issueStatusFromProjectMove",
        unknown: undefined,
      } as const;
      const automatic = reason ? reasons[reason] : undefined;
      return t(automatic ? "issueAutomaticStatusChange" : "issueActivityStatus", {
        actor,
        from: statusName(from),
        to: statusName(to),
        handoff: handoff ? t("issueActivityHandoff", { member: formatActor(handoff, members, membersTruncated, agents) }) : "",
        reason: automatic ? t(automatic, { actor }) : "",
      });
    }
    case "priority_changed":
      return t("issueActivityPriority", {
        actor,
        from: projectPriorityLabel(item.details.from),
        to: projectPriorityLabel(item.details.to),
      });
    case "assignee_changed":
      return t("issueActivityAssignee", {
        actor,
        from: formatActor(item.details.from, members, membersTruncated, agents),
        to: formatActor(item.details.to, members, membersTruncated, agents),
      });
    case "title_changed":
      return t("issueActivityTitle", { actor, from: item.details.from, to: item.details.to });
    case "description_changed":
      return t("issueActivityDescription", { actor });
    case "project_archived": {
      const paused = item.details.paused_autopilot_ids.length;
      return paused > 0
        ? t("projectActivityArchivedPaused", { actor, count: paused })
        : t("projectActivityArchived", { actor });
    }
    case "project_restored":
      return t("projectActivityRestored", { actor });
    default:
      return t("issueActivityUnknown", { actor });
  }
}

export function ProjectActivityTab({
  projectId,
  members,
  membersTruncated,
}: {
  projectId: string;
  members?: readonly Member[];
  membersTruncated?: boolean;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const activitiesQuery = useQuery(projectActivitiesQueryOptions(api, workspace.id, projectId));
  const statusesQuery = useQuery(statusesQueryOptions(api, workspace.id));
  const agents = useWorkspaceAgents().data?.agents;

  const statuses = statusesQuery.data?.statuses ?? [];
  const statusName = (key: string) => {
    const status = statuses.find(s => s.key === key);
    return status ? statusLabel(status) : statusKeyLabel(key);
  };
  const items = activitiesQuery.data?.activities ?? [];

  return (
    <div data-project-activity-tab="" className="grid min-w-0 gap-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="text-heading font-semibold text-ink">{t("projectTabActivity")}</h2>
        {activitiesQuery.data?.truncated && (
          <span className="text-caption text-muted">{t("projectActivityTruncated")}</span>
        )}
      </div>
      <LoadFeedback queries={[activitiesQuery]} />
      {activitiesQuery.isSuccess && items.length === 0 ? (
        <p className="rounded-panel border border-dashed border-divider px-4 py-8 text-center text-control text-muted">
          {t("projectActivityEmpty")}
        </p>
      ) : items.length > 0 ? (
        <ul className="divide-y divide-divider/80 rounded-panel border border-divider bg-surface shadow-(--shadow-card)">
          {items.map(item => {
            const actorName = formatActor(item.actor, members, membersTruncated, agents);
            return (
              <li key={item.id} className="flex flex-wrap items-baseline justify-between gap-2 px-4 py-3 text-control">
                <div className="flex min-w-0 flex-wrap items-baseline gap-1.5">
                  <span className="text-ink">
                    {describeActivity(actorName, item, statusName, members, membersTruncated, agents)}
                  </span>
                  {item.issueIdentifier && (
                    <NavigationLink
                      variant="inline"
                      href={paths.issue(workspace.slug, item.issueIdentifier)}
                      className="inline-flex items-center gap-1"
                    >
                      <Badge tone="neutral">{item.issueIdentifier}</Badge>
                      <span className="truncate">{item.issueTitle}</span>
                    </NavigationLink>
                  )}
                </div>
                <time dateTime={item.createdAt} className="shrink-0 text-caption tabular-nums text-muted">
                  {formatRelativeTime(item.createdAt)}
                </time>
              </li>
            );
          })}
        </ul>
      ) : null}
    </div>
  );
}
