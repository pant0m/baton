"use client";

import {
  encodeActorKey, issuesQueryOptions, paths, projectActivitiesQueryOptions, statusesQueryOptions,
  type ActorKey, type Member, type Project,
} from "@baton/core";
import { Button } from "@baton/ui";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { lazy, Suspense, useId, useMemo, useState } from "react";
import { formatRelativeTime, t } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { findById, findMember } from "../shared/actor-directory";
import { useWorkspaceAgents, useWorkspaceSquads } from "../shared/actor-options";
import { useOptionalIssueView } from "../shared/issue-view-provider";
import { ProjectProgressBar } from "./project-display";

const ProjectProgressTrend = lazy(() =>
  import("./project-progress-trend").then(({ ProjectProgressTrend }) => ({ default: ProjectProgressTrend })),
);

type BreakdownDimension = "assignee" | "label";

export function ProjectInsightsPanel({
  project,
  members,
  membersTruncated,
  deleting,
  showRecentActivity,
  onFilterTasks,
  onViewAllActivity,
}: {
  project: Project;
  members?: readonly Member[];
  membersTruncated?: boolean;
  deleting: boolean;
  showRecentActivity: boolean;
  onFilterTasks: () => void;
  onViewAllActivity: () => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const issueView = useOptionalIssueView(workspace.id);
  const progressHeading = useId();
  const breakdownHeading = useId();
  const recentHeading = useId();
  const [dimension, setDimension] = useState<BreakdownDimension>("assignee");

  const issuesQuery = useInfiniteQuery({
    ...issuesQueryOptions(api, workspace.id, { projectId: project.id, sort: "updated", order: "desc", limit: 100 }),
    enabled: !deleting,
    retry: false,
  });
  const issues = useMemo(
    () => issuesQuery.data?.pages.flatMap(page => page.issues) ?? [],
    [issuesQuery.data?.pages],
  );
  const hasIssues = !deleting && issues.length > 0;
  const statusesQuery = useQuery({
    ...statusesQueryOptions(api, workspace.id),
    enabled: hasIssues,
    retry: false,
  });
  const activitiesQuery = useQuery({
    ...projectActivitiesQueryOptions(api, workspace.id, project.id),
    enabled: !deleting && showRecentActivity,
    retry: false,
  });
  const agents = useWorkspaceAgents(hasIssues).data?.agents;
  const squads = useWorkspaceSquads(hasIssues).data?.squads;
  const statusCategory = useMemo(
    () => new Map((statusesQuery.data?.statuses ?? []).map(status => [status.key, status.category])),
    [statusesQuery.data?.statuses],
  );

  const assigneeRows = useMemo(() => {
    const map = new Map<string, { key: "none" | ActorKey; label: string; total: number; done: number }>();
    for (const issue of issues) {
      if (statusCategory.get(issue.statusKey) === "closed") continue;
      const isDone = statusCategory.get(issue.statusKey) === "done";
      const key: "none" | ActorKey = issue.assignee && (issue.assignee.type === "member" || issue.assignee.type === "agent" || issue.assignee.type === "squad")
        ? encodeActorKey(issue.assignee.type, issue.assignee.id)
        : "none";
      const label = !issue.assignee
        ? t("projectBreakdownUnassigned")
        : issue.assignee.type === "member"
          ? (findMember(members, issue.assignee.id)?.name ?? t(membersTruncated ? "issueMemberUnavailable" : "workflowFormerMember"))
          : issue.assignee.type === "agent"
            ? (findById(agents, issue.assignee.id)?.name ?? t("issueUnknownAssignee"))
            : issue.assignee.type === "squad"
              ? (findById(squads, issue.assignee.id)?.name ?? t("issueSquadAssignee"))
              : t("issueUnknownAssignee");
      const entry = map.get(key) ?? { key, label, total: 0, done: 0 };
      entry.total += 1;
      if (isDone) entry.done += 1;
      map.set(key, entry);
    }
    return [...map.values()].sort((a, b) => b.total - a.total).slice(0, 6);
  }, [agents, issues, members, membersTruncated, squads, statusCategory]);

  const labelRows = useMemo(() => {
    const map = new Map<string, { id: string; name: string; color: string; total: number; done: number }>();
    for (const issue of issues) {
      if (statusCategory.get(issue.statusKey) === "closed") continue;
      const isDone = statusCategory.get(issue.statusKey) === "done";
      for (const label of issue.labels) {
        const entry = map.get(label.id) ?? { id: label.id, name: label.name, color: label.color, total: 0, done: 0 };
        entry.total += 1;
        if (isDone) entry.done += 1;
        map.set(label.id, entry);
      }
    }
    return [...map.values()].sort((a, b) => b.total - a.total).slice(0, 6);
  }, [issues, statusCategory]);

  const recentActivities = (activitiesQuery.data?.activities ?? []).slice(0, 5);
  const { done, total, cancelled, percent } = project.progress;
  const selfCompletedCount = useMemo(
    () => issues.filter(issue => issue.selfCompleted).length,
    [issues],
  );

  return (
    <>
      <section aria-labelledby={progressHeading}
        className="grid min-w-0 gap-3 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h2 id={progressHeading} className="text-heading font-semibold">{t("projectProgress")}</h2>
          <p className="font-medium tabular-nums">{t("projectPercent", { percent })}</p>
        </div>
        <ProjectProgressBar project={project} />
        <dl className="flex flex-wrap gap-x-6 gap-y-2 tabular-nums">
          {([
            ["projectDoneCount", done], ["projectTotalCount", total], ["projectCancelledCountLabel", cancelled],
          ] as const).map(([label, value]) => (
            <div key={label}>
              <dt className="text-caption text-muted">{t(label)}</dt>
              <dd className="font-medium">{value}</dd>
            </div>
          ))}
          {selfCompletedCount > 0 && (
            <div>
              <dt className="text-caption text-muted">{t("projectSelfCompletedCount")}</dt>
              <dd className="font-medium">
                <button
                  type="button"
                  aria-label={`${t("projectSelfCompletedCount")} ${selfCompletedCount}`}
                  onClick={() => {
                    issueView?.setFilters(project.id, { selfCompleted: true });
                    onFilterTasks();
                  }}
                  className="-mx-1 cursor-pointer rounded-control px-1 text-action underline-offset-2 hover:underline"
                >
                  {selfCompletedCount}
                </button>
              </dd>
            </div>
          )}
        </dl>
        {!deleting && total > 0 && (
          <div className="border-t border-divider/70 pt-3">
            <Suspense fallback={<div className="h-24 animate-pulse rounded-control bg-surface-subtle/60 motion-reduce:animate-none" aria-hidden="true" />}>
              <ProjectProgressTrend projectId={project.id} targetDate={project.targetDate} enabled={!deleting} />
            </Suspense>
          </div>
        )}
      </section>

      {issues.length > 0 && (
        <section aria-labelledby={breakdownHeading}
          className="grid min-w-0 gap-3 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h2 id={breakdownHeading} className="text-control font-semibold text-ink">{t("projectBreakdownHeading")}</h2>
            <div className="inline-flex rounded-control border border-divider bg-surface-subtle p-0.5 text-[11.5px]">
              <button
                type="button"
                aria-pressed={dimension === "assignee"}
                onClick={() => setDimension("assignee")}
                className={`cursor-pointer rounded-xs px-2 py-0.5 transition-colors ${
                  dimension === "assignee" ? "bg-surface font-medium text-ink shadow-xs" : "text-muted hover:text-ink"
                }`}
              >
                {t("projectBreakdownByAssignee")}
              </button>
              <button
                type="button"
                aria-pressed={dimension === "label"}
                onClick={() => setDimension("label")}
                className={`cursor-pointer rounded-xs px-2 py-0.5 transition-colors ${
                  dimension === "label" ? "bg-surface font-medium text-ink shadow-xs" : "text-muted hover:text-ink"
                }`}
              >
                {t("projectBreakdownByLabel")}
              </button>
            </div>
          </div>

          {dimension === "assignee" ? (
            assigneeRows.length === 0 ? (
              <p className="text-caption text-muted">{t("projectBreakdownEmpty")}</p>
            ) : (
              <ul className="grid min-w-0 gap-1.5">
                {assigneeRows.map(row => (
                  <li key={row.key} className="min-w-0">
                    <button
                      type="button"
                      onClick={() => {
                        issueView?.setFilters(project.id, { assignee: row.key });
                        onFilterTasks();
                      }}
                      className="flex w-full cursor-pointer items-center justify-between gap-2 rounded-control px-2 py-1 text-left text-caption transition-colors hover:bg-surface-subtle"
                    >
                      <span className="min-w-0 truncate text-ink">{row.label}</span>
                      <span className="shrink-0 tabular-nums text-muted">{row.done}/{row.total}</span>
                    </button>
                  </li>
                ))}
              </ul>
            )
          ) : (
            labelRows.length === 0 ? (
              <p className="text-caption text-muted">{t("projectBreakdownNoLabels")}</p>
            ) : (
              <ul className="grid min-w-0 gap-1.5">
                {labelRows.map(row => (
                  <li key={row.id} className="min-w-0">
                    <button
                      type="button"
                      onClick={() => {
                        issueView?.setFilters(project.id, { labelId: row.id });
                        onFilterTasks();
                      }}
                      className="flex w-full cursor-pointer items-center justify-between gap-2 rounded-control px-2 py-1 text-left text-caption transition-colors hover:bg-surface-subtle"
                    >
                      <span className="inline-flex min-w-0 items-center gap-1.5 truncate text-ink">
                        <span aria-hidden="true" className="size-2 shrink-0 rounded-full" style={{ backgroundColor: row.color }} />
                        <span className="truncate">{row.name}</span>
                      </span>
                      <span className="shrink-0 tabular-nums text-muted">{row.done}/{row.total}</span>
                    </button>
                  </li>
                ))}
              </ul>
            )
          )}
        </section>
      )}

      {showRecentActivity && recentActivities.length > 0 && (
        <section aria-labelledby={recentHeading}
          className="grid min-w-0 gap-2.5 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)">
          <div className="flex items-center justify-between gap-2">
            <h2 id={recentHeading} className="text-control font-semibold text-ink">{t("projectRecentActivityHeading")}</h2>
            <Button variant="ghost" size="sm" className="min-h-6! px-1.5! text-caption!" onClick={onViewAllActivity}>
              {t("projectRecentActivityViewAll")}
            </Button>
          </div>
          <ul className="grid min-w-0 gap-2">
            {recentActivities.map(item => (
              <li key={item.id} className="flex min-w-0 items-baseline justify-between gap-2 text-caption">
                {item.issueIdentifier ? (
                  <NavigationLink
                    variant="title"
                    href={paths.issue(workspace.slug, item.issueIdentifier)}
                    className="min-w-0 truncate text-ink!"
                  >
                    <span className="mr-1.5 font-mono text-muted">{item.issueIdentifier}</span>
                    <span>{item.issueTitle}</span>
                  </NavigationLink>
                ) : (
                  <span className="min-w-0 truncate text-ink">
                    {item.action === "project_archived"
                      ? t("projectActivityArchivedShort")
                      : item.action === "project_restored"
                        ? t("projectActivityRestoredShort")
                        : t("projectTabActivity")}
                  </span>
                )}
                <span className="shrink-0 text-dense text-muted">{formatRelativeTime(item.createdAt)}</span>
              </li>
            ))}
          </ul>
        </section>
      )}
    </>
  );
}
