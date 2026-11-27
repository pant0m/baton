import {
  activitiesQueryOptions, commentsQueryOptions, issueQueryOptions,
  type Activity, type Agent, type Actor, type Member, type ProjectListItem, type RunList, type Status,
} from "@baton/core";
import { useQueries, useQuery } from "@tanstack/react-query";
import { useId } from "react";
import { agentName } from "../agents/actor-options";
import { RunLogsLink, RunStatusBadge, runTriggerLabel } from "../runs/run-display";
import { format, t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { projectPriorityLabel } from "../projects/project-display";
import { LoadFeedback } from "../settings/settings-controls";
import { statusLabel } from "../status-label";
import { buildTimeline } from "./build-timeline";
import { CommentThread, NewComment } from "./comment-thread";
import { actorLabel, IssueTime } from "./issue-display";

type Names = { agents?: readonly Agent[]; members: readonly Member[]; membersReady: boolean; membersTruncated?: boolean; statuses: readonly Status[]; projects: readonly ProjectListItem[] };

function activityMessage(activity: Activity, { members, membersReady, membersTruncated, agents, statuses, projects }: Names, parent: (id: string) => string) {
  const label = (actor: Actor | null) => actorLabel(actor, membersReady ? members : undefined, membersTruncated, agents);
  const actor = label(activity.actor);
  const unset = t("projectUnset");
  const status = (key: string) => statusLabel(statuses.find(item => item.key === key) ?? key);
  const project = (id: string | null) => id ? projects.find(item => item.id === id)?.name ?? t("issueUnknownProject") : unset;
  switch (activity.action) {
    case "created": return format(t("issueActivityCreated"), { actor });
    case "description_changed": return format(t("issueActivityDescription"), { actor });
    case "status_changed": {
      const { from, to, handoff, reason } = activity.details;
      if (reason === "run_failed") return format(t("runFailedRollback"), { to: status(to) });
      const reasons = {
        workflow_switch: t("issueStatusFromWorkflowSwitch"),
        workflow_step_removed: t("issueStatusFromStepRemoval"),
        project_move: t("issueStatusFromProjectMove"),
        unknown: "",
      };
      const automatic = reason ? reasons[reason] : "";
      return format(t(automatic ? "issueAutomaticStatusChange" : "issueActivityStatus"), {
        actor, from: status(from), to: status(to),
        handoff: handoff ? format(t("issueActivityHandoff"), { member: label(handoff) }) : "",
        reason: format(automatic, { actor }),
      });
    }
    case "assignee_changed": return format(t("issueActivityAssignee"), { actor,
      from: label(activity.details.from), to: label(activity.details.to) });
    case "priority_changed": return format(t("issueActivityPriority"), { actor,
      from: projectPriorityLabel(activity.details.from), to: projectPriorityLabel(activity.details.to) });
    case "title_changed": return format(t("issueActivityTitle"), { actor, ...activity.details });
    case "start_date_changed": return format(t("issueActivityStart"), { actor, from: activity.details.from ?? unset, to: activity.details.to ?? unset });
    case "due_date_changed": return format(t("issueActivityDue"), { actor, from: activity.details.from ?? unset, to: activity.details.to ?? unset });
    case "parent_changed": return format(t("issueActivityParent"), { actor,
      from: activity.details.from ? parent(activity.details.from) : unset, to: activity.details.to ? parent(activity.details.to) : unset });
    case "project_changed": return format(t("issueActivityProject"), { actor,
      from: project(activity.details.from), to: project(activity.details.to) });
    case "unknown": return format(t("issueActivityUnknown"), { actor });
  }
}

function ActivityLine({ activity, count, names }: { activity: Activity; count: number; names: Names }) {
  const api = useApi();
  const { id } = useWorkspace();
  const ids = activity.action === "parent_changed"
    ? [...new Set([activity.details.from, activity.details.to])].filter(value => value !== null)
    : [];
  const parents = useQueries({ queries: ids.map(parent => issueQueryOptions(api, id, parent)) });
  return <div className="flex flex-wrap justify-between gap-x-3 gap-y-1 text-caption text-muted">
    <p className="wrap-anywhere">{activityMessage(activity, names,
      value => {
        const parent = parents[ids.indexOf(value)];
        return parent?.data?.identifier ?? t(parent?.isPending ? "loading" : "issueUnknownParent");
      })}
      {activity.action === "status_changed" && count > 1 && format(t("issueFoldedStatusChanges"), { count })}
    </p>
    <IssueTime value={activity.createdAt} />
  </div>;
}

export function Timeline({ issueId, apiBase, runs, ...names }: Names & { issueId: string; apiBase: string; runs?: RunList }) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const heading = useId();
  const comments = useQuery(commentsQueryOptions(api, id, issueId));
  const activities = useQuery(activitiesQueryOptions(api, id, issueId));
  const timeline = buildTimeline(comments.data ?? { comments: [], truncated: false },
    activities.data ?? { activities: [], truncated: false }, runs);
  const context = { issueId, apiBase, members: names.members, membersReady: names.membersReady,
    membersTruncated: names.membersTruncated, agents: names.agents };
  return <section aria-labelledby={heading} className="grid min-w-0 gap-4 border-t border-divider pt-5">
    <h2 id={heading} className="text-heading font-semibold">{t("issueActivityHeading")}</h2>
    <LoadFeedback queries={[comments, activities]} />
    {timeline.truncated && <p className="text-caption text-muted">{t("issueTimelineTruncated")}</p>}
    {timeline.rows.length > 0 ? <ol className="grid min-w-0 divide-y divide-divider">
      {timeline.rows.map(row => {
        if (row.kind === "thread") return <li key={`thread-${row.id}`} className="py-3"><CommentThread {...context}
          root={row.root} replies={row.replies} /></li>;
        if (row.kind === "run") return <li key={`run-${row.run.id}`} className="flex flex-wrap items-center justify-between gap-2 py-3 text-caption">
          <div className="flex flex-wrap items-center gap-2">
            <RunStatusBadge status={row.run.status} />
            <span>{agentName(row.run.agentId, names.agents)}</span>
            <span className="text-muted">{runTriggerLabel(row.run.triggerKind)}</span>
            <RunLogsLink slug={slug} id={row.run.id} />
          </div>
          <span className="text-muted"><IssueTime value={row.run.createdAt} /></span>
        </li>;
        if (row.kind === "activity") return <li key={`activity-${row.activity.id}`} className="py-3">
          <ActivityLine activity={row.activity} count={row.count} names={names} /></li>;
        return <li key={`updates-${row.id}`} className="py-3">
          <details className="text-caption">
            <summary className="w-fit cursor-pointer rounded-control text-action">
              {format(t("issueActivityCount"), { count: row.rows.reduce((count, item) => count + item.count, 0) })}
            </summary>
            <ol className="mt-2 grid gap-2 border-s border-divider ps-4">
              {row.rows.map(entry => <li key={entry.activity.id}><ActivityLine activity={entry.activity} count={entry.count} names={names} /></li>)}
            </ol>
          </details>
        </li>;
      })}
    </ol> : comments.isSuccess && activities.isSuccess && <p className="text-muted">{t("issueTimelineEmpty")}</p>}
    <NewComment {...context} />
  </section>;
}
