import {
  activitiesQueryOptions, commentsQueryOptions, issueQueryOptions,
  type Activity, type Member, type Project, type Status,
} from "@baton/core";
import { useQueries, useQuery } from "@tanstack/react-query";
import { useId } from "react";
import { format, t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { projectPriorityLabel } from "../projects/project-display";
import { LoadFeedback } from "../settings/settings-controls";
import { statusLabel } from "../status-label";
import { buildTimeline } from "./build-timeline";
import { CommentThread, NewComment } from "./comment-thread";
import { actorLabel, IssueTime } from "./issue-display";

type Names = { members: readonly Member[]; statuses: readonly Status[]; projects: readonly Project[] };

function activityMessage(activity: Activity, { members, statuses, projects }: Names, parent: (id: string) => string) {
  const actor = actorLabel(activity.actor, members);
  const unset = t("projectUnset");
  const status = (key: string) => statusLabel(statuses.find(item => item.key === key) ?? key);
  const project = (id: string | null) => id ? projects.find(item => item.id === id)?.name ?? t("issueUnknownProject") : unset;
  switch (activity.action) {
    case "created": return format(t("issueActivityCreated"), { actor });
    case "description_changed": return format(t("issueActivityDescription"), { actor });
    case "status_changed": {
      const { from, to, handoff, reason } = activity.details;
      const reasons = {
        workflow_switch: t("issueActivityWorkflowSwitch"),
        workflow_step_removed: t("issueActivityStepRemoved"),
        project_move: t("issueActivityProjectMove"),
        unknown: "",
      };
      return format(t("issueActivityStatus"), { actor, from: status(from), to: status(to),
        handoff: handoff ? format(t("issueActivityHandoff"), { member: actorLabel(handoff, members) }) : "",
        reason: reason ? reasons[reason] : "" });
    }
    case "assignee_changed": return format(t("issueActivityAssignee"), { actor,
      from: actorLabel(activity.details.from, members), to: actorLabel(activity.details.to, members) });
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

function ActivityLine({ activity, names }: { activity: Activity; names: Names }) {
  const api = useApi();
  const { id } = useWorkspace();
  const ids = activity.action === "parent_changed"
    ? [...new Set([activity.details.from, activity.details.to])].filter(value => value !== null)
    : [];
  const parents = useQueries({ queries: ids.map(parent => issueQueryOptions(api, id, parent)) });
  return <div className="flex flex-wrap justify-between gap-x-3 gap-y-1 text-caption text-muted">
    <p className="wrap-anywhere">{activityMessage(activity, names,
      value => parents[ids.indexOf(value)]?.data?.identifier ?? t("issueUnknownParent"))}</p>
    <IssueTime value={activity.createdAt} />
  </div>;
}

export function Timeline({ issueId, apiBase, ...names }: Names & { issueId: string; apiBase: string }) {
  const api = useApi();
  const { id } = useWorkspace();
  const heading = useId();
  const comments = useQuery(commentsQueryOptions(api, id, issueId));
  const activities = useQuery(activitiesQueryOptions(api, id, issueId));
  const timeline = buildTimeline(comments.data ?? { comments: [], truncated: false },
    activities.data ?? { activities: [], truncated: false });
  const context = { issueId, apiBase, members: names.members };
  return <section aria-labelledby={heading} className="grid min-w-0 gap-4 border-t border-divider pt-5">
    <h2 id={heading} className="text-heading font-semibold">{t("issueTimeline")}</h2>
    <LoadFeedback queries={[comments, activities]} />
    {timeline.truncated && <p className="text-caption text-muted">{t("issueTimelineTruncated")}</p>}
    {timeline.rows.length > 0 ? <ol className="grid min-w-0 divide-y divide-divider">
      {timeline.rows.map(row => {
        if (row.kind === "thread") return <li key={`thread-${row.id}`} className="py-3"><CommentThread {...context}
          root={row.root} replies={row.replies} /></li>;
        if (row.kind === "activity") return <li key={`activity-${row.activity.id}`} className="py-3">
          <ActivityLine activity={row.activity} names={names} /></li>;
        return <li key={`updates-${row.id}`} className="py-3">
          <details className="text-caption">
            <summary className="w-fit cursor-pointer rounded-control text-action">
              {format(t("issueUpdates"), { count: row.rows.reduce((count, item) => count + item.count, 0) })}
            </summary>
            <ol className="mt-2 grid gap-2 border-s border-divider ps-4">
              {row.rows.map(entry => <li key={entry.activity.id}><ActivityLine activity={entry.activity} names={names} /></li>)}
            </ol>
          </details>
        </li>;
      })}
    </ol> : comments.isSuccess && activities.isSuccess && <p className="text-muted">{t("issueTimelineEmpty")}</p>}
    <NewComment {...context} />
  </section>;
}
