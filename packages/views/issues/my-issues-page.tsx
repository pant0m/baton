"use client";

import { IssueWaitingBadge } from "./issue-dependencies";
import {
  encodeActorKey, issuesQueryOptions, membersQueryOptions, paths, projectsQueryOptions, statusesQueryOptions, workflowsQueryOptions,
  type Issue, type IssueListFilters, type ProjectListItem, type Status,
} from "@baton/core";
import { Badge, Button, EmptyState, InboxIcon, PlusIcon, SegmentedControl } from "@baton/ui";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { t, useLanguage } from "../i18n";
import { LabelChips } from "../labels/label-chip";
import { useAuth } from "../platform/auth-context";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { LoadFeedback } from "../shared/load-feedback";
import { TasksShell } from "../shared/tasks-shell";
import { statusLabel } from "../shared/status-label";
import { CreateIssueDialog } from "./create-issue-dialog";
import { priorityTones } from "./issue-card";
import { IssueTime } from "./issue-display";
import { issuePriorityLabel } from "./issue-priority";

type Tab = "assigned" | "inProgress" | "created";

const LIMIT = 100;

const tabCopy = {
  assigned: { label: "myIssuesAssigned", empty: "myIssuesEmptyAssigned", hint: "myIssuesEmptyAssignedHint" },
  inProgress: { label: "myIssuesInProgress", empty: "myIssuesEmptyInProgress", hint: "myIssuesEmptyInProgressHint" },
  created: { label: "myIssuesCreated", empty: "myIssuesEmptyCreated", hint: "myIssuesEmptyCreatedHint" },
} as const;

export function MyIssuesPage() {
  useLanguage();
  const api = useApi();
  const { me } = useAuth();
  const workspace = useWorkspace();
  const [tab, setTab] = useState<Tab>("assigned");
  const [creating, setCreating] = useState(false);
  const userId = me.user.id;
  const listFilters = (filters: IssueListFilters): IssueListFilters => ({ ...filters, sort: "updated", order: "desc", limit: LIMIT });
  const assignedQuery = useInfiniteQuery(issuesQueryOptions(api, workspace.id, listFilters({ assignee: encodeActorKey("member", userId) })));
  const createdQuery = useInfiniteQuery(issuesQueryOptions(api, workspace.id, listFilters({ creator: encodeActorKey("member", userId) })));
  const statusesQuery = useQuery(statusesQueryOptions(api, workspace.id));
  const projectsQuery = useQuery(projectsQueryOptions(api, workspace.id));
  const workflowsQuery = useQuery({ ...workflowsQueryOptions(api, workspace.id), enabled: creating });
  const membersQuery = useQuery({ ...membersQueryOptions(api, workspace.id), enabled: creating });

  const statuses = statusesQuery.data?.statuses ?? [];
  const statusOf = (key: string) => statuses.find(status => status.key === key);
  const statusName = (key: string) => statusLabel(statusOf(key) ?? key);
  const assigned = assignedQuery.data?.pages.flatMap(page => page.issues);
  const created = createdQuery.data?.pages.flatMap(page => page.issues);
  // Status categories come from the status library, so the in-progress view waits for it.
  const inProgress = assigned && statusesQuery.data ? assigned.filter(issue => statusOf(issue.statusKey)?.category === "started") : undefined;
  const lists = { assigned, inProgress, created };
  const sourceQuery = tab === "created" ? createdQuery : assignedQuery;
  const issues = lists[tab];
  const count = (key: Tab) => {
    const list = lists[key];
    const hasMore = (key === "created" ? createdQuery : assignedQuery).hasNextPage;
    return list && !hasMore ? list.length : undefined;
  };
  const copy = tabCopy[tab];

  return (
    <TasksShell activeSection="my-issues">
    <section className="mx-auto grid w-full max-w-5xl min-w-0 gap-5">
      <header className="flex flex-wrap items-end justify-between gap-3">
        <div className="grid min-w-0 gap-1">
          <h1 className="text-title font-semibold tracking-tight text-ink">{t("myIssues")}</h1>
          <p className="text-control text-muted">{t("myIssuesIntro")}</p>
        </div>
        <Button onClick={() => setCreating(true)}>{t("issueNew")}</Button>
      </header>
      <SegmentedControl label={t("myIssuesTabs")} value={tab} onChange={setTab} className="justify-self-start"
        options={(Object.keys(tabCopy) as Tab[]).map(key => ({ value: key, label: t(tabCopy[key].label), count: count(key) }))} />
      <LoadFeedback queries={[sourceQuery, ...(tab === "inProgress" || statusesQuery.isError ? [statusesQuery] : [])]} />
      {issues && issues.length === 0 && !sourceQuery.hasNextPage && <EmptyState icon={<InboxIcon />} title={t(copy.empty)} description={t(copy.hint)}
        action={<Button variant="secondary" size="sm" onClick={() => setCreating(true)}><PlusIcon />{t("myIssuesCreateCta")}</Button>} />}
      {issues && issues.length > 0 && (
        <ul aria-label={t("myIssuesList", { tab: t(copy.label) })}
          className="divide-y divide-divider/80 overflow-hidden rounded-panel border border-divider/80 bg-surface shadow-(--shadow-card)">
          {issues.map(issue => <MyIssueRow key={issue.id} issue={issue} status={statusOf(issue.statusKey)} statusName={statusName}
            project={projectsQuery.data?.projects.find(project => project.id === issue.projectId)} slug={workspace.slug} />)}
        </ul>
      )}
      {sourceQuery.hasNextPage && (
        <div className="justify-self-start">
          <Button
            variant="secondary"
            size="sm"
            loading={sourceQuery.isFetchingNextPage}
            onClick={() => { void sourceQuery.fetchNextPage(); }}
          >
            {t("issueLoadMore")}
          </Button>
        </div>
      )}
      {creating && <CreateIssueDialog projects={projectsQuery.data?.projects ?? []} workflows={workflowsQuery.data?.workflows}
        members={membersQuery.data?.members} membersTruncated={membersQuery.data?.truncated} statusName={statusName}
        initialAssignee={{ type: "member", id: userId }}
        lookupFeedback={<LoadFeedback queries={[workflowsQuery, membersQuery].filter(query => query.isError)} />}
        onClose={() => setCreating(false)} />}
    </section>
    </TasksShell>
  );
}

function MyIssueRow({ issue, status, statusName, project, slug }: {
  issue: Issue;
  status?: Status;
  statusName: (key: string) => string;
  project?: ProjectListItem;
  slug: string;
}) {
  return (
    <li data-issue-id={issue.id} className="group flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1.5 px-4 py-2.5 transition-colors
      hover:bg-surface-subtle/50 focus-within:bg-surface-subtle/40 md:flex-nowrap">
      <span aria-hidden="true" className="size-2 shrink-0 rounded-full ring-1 ring-black/5 dark:ring-white/10"
        style={{ backgroundColor: status?.color ?? "var(--color-border-strong)" }} />
      <span className="min-w-16 shrink-0 font-mono text-caption tabular-nums text-muted">{issue.identifier}</span>
      <NavigationLink variant="title" href={paths.issue(slug, issue.identifier)} title={issue.title}
        className="min-w-0 flex-1 basis-40 truncate text-[13.5px] leading-5">{issue.title}</NavigationLink>
      <LabelChips labels={issue.labels} className="shrink-0 flex-nowrap" />
      <div className="flex shrink-0 flex-wrap items-center gap-2">
        <Badge tone="neutral">{statusName(issue.statusKey)}</Badge>
        <IssueWaitingBadge issue={issue} />
        {issue.priority !== "none" && <Badge tone={priorityTones[issue.priority]}>{issuePriorityLabel(issue.priority)}</Badge>}
        {project && <NavigationLink variant="title" href={paths.project(slug, project.id)} title={project.name}
          className="max-w-32 truncate rounded-full bg-surface-subtle px-2 py-0.5 text-[11.5px]! leading-4 text-muted! ring-1 ring-divider ring-inset hover:text-ink!">
          {project.name}
        </NavigationLink>}
        <span className="text-caption text-muted" title={t("myIssuesUpdated")}><IssueTime value={issue.updatedAt} /></span>
      </div>
    </li>
  );
}
