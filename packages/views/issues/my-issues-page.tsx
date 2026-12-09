"use client";

import {
  agentsQueryOptions, encodeActorKey, issuesQueryOptions, membersQueryOptions, paths,
  projectsQueryOptions, statusesQueryOptions, workflowsQueryOptions,
  type Agent, type Issue, type IssueListFilters, type ProjectListItem, type Status,
} from "@baton/core";
import { Badge, Button, EmptyState, InboxIcon, Input, Menu, PlusIcon, SegmentedControl } from "@baton/ui";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { useEffect, useMemo, useState } from "react";
import { t, useLanguage, type MessageKey } from "../i18n";
import { LabelChips } from "../labels/label-chip";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { findById } from "../shared/actor-directory";
import { useWorkspaceSquads } from "../shared/actor-options";
import { LoadFeedback } from "../shared/load-feedback";
import { statusLabel } from "../shared/status-label";
import { TasksShell } from "../shared/tasks-shell";
import { CreateIssueDialog } from "./create-issue-dialog";
import { priorityTones } from "./issue-card";
import { IssueMenuContext, useIssueMenuTrigger } from "./issue-context-menu-trigger";
import { IssueWaitingBadge } from "./issue-dependencies";
import { IssueTime } from "./issue-display";
import { issuePriorityLabel, priorities } from "../shared/issue-priority";
import { useStandaloneIssueContextMenu } from "./use-standalone-issue-context-menu";

type Scope = "assigned" | "inProgress" | "created" | "agents" | "all";
type SortMode = "updated" | "priority" | "created";

const LIMIT = 100;

const PRIORITY_RANK: Record<string, number> = {
  urgent: 0,
  high: 1,
  medium: 2,
  low: 3,
  none: 4,
  unknown: 5,
};

const scopeCopy: Record<Scope, { label: MessageKey; empty: MessageKey; hint: MessageKey }> = {
  assigned: { label: "myIssuesAssigned", empty: "myIssuesEmptyAssigned", hint: "myIssuesEmptyAssignedHint" },
  inProgress: { label: "myIssuesInProgress", empty: "myIssuesEmptyInProgress", hint: "myIssuesEmptyInProgressHint" },
  created: { label: "myIssuesCreated", empty: "myIssuesEmptyCreated", hint: "myIssuesEmptyCreatedHint" },
  agents: { label: "myIssuesAgents", empty: "myIssuesEmptyAgents", hint: "myIssuesEmptyAgentsHint" },
  all: { label: "myIssuesAll", empty: "myIssuesEmptyAll", hint: "myIssuesEmptyAllHint" },
};

const SCOPE_ORDER: readonly Scope[] = ["assigned", "inProgress", "created", "agents", "all"];

function parseScope(search: string): Scope | null {
  const value = new URLSearchParams(search).get("scope");
  if (value === "assigned" || value === "inProgress" || value === "created" || value === "agents" || value === "all") {
    return value;
  }
  return null;
}

function dedupeIssues(lists: readonly (readonly Issue[] | undefined)[]): Issue[] | undefined {
  if (lists.every(list => list === undefined)) return undefined;
  const seen = new Set<string>();
  const out: Issue[] = [];
  for (const list of lists) {
    if (!list) continue;
    for (const issue of list) {
      if (seen.has(issue.id)) continue;
      seen.add(issue.id);
      out.push(issue);
    }
  }
  return out;
}

export function MyIssuesPage() {
  useLanguage();
  const api = useApi();
  const { me } = useAuth();
  const workspace = useWorkspace();
  const { pathname, search, replace } = useNavigation();

  const [scope, setScope] = useState<Scope>(() => parseScope(search) ?? "assigned");
  const [creating, setCreating] = useState(false);
  const [menuActivated, setMenuActivated] = useState(false);
  const [searchQuery, setSearchQuery] = useState("");
  const [priorityFilter, setPriorityFilter] = useState("");
  const [hideClosed, setHideClosed] = useState(false);
  const [sortMode, setSortMode] = useState<SortMode>("updated");
  const [groupByStatus, setGroupByStatus] = useState(false);

  useEffect(() => {
    const parsed = parseScope(search);
    if (parsed && parsed !== scope) setScope(parsed);
  }, [scope, search]);

  function selectScope(next: Scope) {
    setScope(next);
    const params = new URLSearchParams(search);
    if (next === "assigned") params.delete("scope");
    else params.set("scope", next);
    const nextSearch = params.toString();
    replace(nextSearch ? `${pathname}?${nextSearch}` : pathname);
  }

  const userId = me.user.id;
  const listFilters = (filters: IssueListFilters): IssueListFilters => ({ ...filters, sort: "updated", order: "desc", limit: LIMIT });

  const agentsQuery = useQuery({ ...agentsQueryOptions(api, workspace.id), retry: false });
  const myAgents = useMemo(
    () => (agentsQuery.data?.agents ?? []).filter(agent => agent.archivedAt === null && agent.createdBy === userId),
    [agentsQuery.data?.agents, userId],
  );
  const myAgentKeys = useMemo(
    () => myAgents.map(agent => encodeActorKey("agent", agent.id)),
    [myAgents],
  );

  const assignedQuery = useInfiniteQuery(issuesQueryOptions(api, workspace.id, listFilters({ assignee: encodeActorKey("member", userId) })));
  const createdQuery = useInfiniteQuery(issuesQueryOptions(api, workspace.id, listFilters({ creator: encodeActorKey("member", userId) })));
  const myAgentsIssuesQuery = useInfiniteQuery({
    ...issuesQueryOptions(api, workspace.id, listFilters({ assignees: myAgentKeys })),
    enabled: myAgentKeys.length > 0,
  });

  const lookupEnabled = creating || menuActivated;
  const statusesQuery = useQuery(statusesQueryOptions(api, workspace.id));
  const projectsQuery = useQuery(projectsQueryOptions(api, workspace.id));
  const workflowsQuery = useQuery({ ...workflowsQueryOptions(api, workspace.id), enabled: lookupEnabled });
  const membersQuery = useQuery({ ...membersQueryOptions(api, workspace.id), enabled: lookupEnabled });
  const squadsQuery = useWorkspaceSquads(lookupEnabled);

  const statuses = statusesQuery.data?.statuses ?? [];
  const statusOf = (key: string) => statuses.find(status => status.key === key);
  const statusName = (key: string) => statusLabel(statusOf(key) ?? key);

  const assigned = useMemo(() => assignedQuery.data?.pages.flatMap(page => page.issues), [assignedQuery.data?.pages]);
  const created = useMemo(() => createdQuery.data?.pages.flatMap(page => page.issues), [createdQuery.data?.pages]);
  const agentIssues = useMemo(
    () => (myAgentKeys.length === 0 ? [] : myAgentsIssuesQuery.data?.pages.flatMap(page => page.issues)),
    [myAgentKeys.length, myAgentsIssuesQuery.data?.pages],
  );
  // Status categories come from the status library, so the in-progress view waits for it.
  const inProgress = useMemo(
    () => (assigned && statusesQuery.data ? assigned.filter(issue => statusOf(issue.statusKey)?.category === "started") : undefined),
    [assigned, statusesQuery.data],
  );
  const allCombined = useMemo(
    () => dedupeIssues([assigned, created, agentIssues]),
    [agentIssues, assigned, created],
  );

  const lists: Record<Scope, Issue[] | undefined> = {
    assigned,
    inProgress,
    created,
    agents: agentIssues,
    all: allCombined,
  };

  const rawIssues = lists[scope];
  const hasFilters = Boolean(searchQuery.trim() || priorityFilter || hideClosed);

  const visibleIssues = useMemo(() => {
    if (!rawIssues) return undefined;
    const needle = searchQuery.trim().toLocaleLowerCase();
    const filtered = rawIssues.filter(issue => {
      if (hideClosed) {
        const cat = statusOf(issue.statusKey)?.category;
        if (cat === "done" || cat === "closed") return false;
      }
      if (priorityFilter && issue.priority !== priorityFilter) return false;
      if (needle) {
        const titleMatch = issue.title.toLocaleLowerCase().includes(needle);
        const idMatch = issue.identifier.toLocaleLowerCase().includes(needle);
        if (!titleMatch && !idMatch) return false;
      }
      return true;
    });
    return [...filtered].sort((a, b) => {
      if (sortMode === "priority") {
        const diff = (PRIORITY_RANK[a.priority] ?? 99) - (PRIORITY_RANK[b.priority] ?? 99);
        if (diff !== 0) return diff;
      } else if (sortMode === "created") {
        const diff = b.createdAt.localeCompare(a.createdAt);
        if (diff !== 0) return diff;
      }
      return b.updatedAt.localeCompare(a.updatedAt);
    });
  }, [hideClosed, priorityFilter, rawIssues, searchQuery, sortMode, statuses]);

  const groupedByStatus = useMemo(() => {
    if (!groupByStatus || !visibleIssues?.length) return null;
    const order = new Map(statuses.map((status, index) => [status.key, index]));
    const groups = new Map<string, { key: string; label: string; color?: string; issues: Issue[] }>();
    for (const issue of visibleIssues) {
      const status = statusOf(issue.statusKey);
      const entry = groups.get(issue.statusKey) ?? {
        key: issue.statusKey,
        label: statusName(issue.statusKey),
        color: status?.color,
        issues: [],
      };
      entry.issues.push(issue);
      groups.set(issue.statusKey, entry);
    }
    return [...groups.values()].sort((a, b) => (order.get(a.key) ?? 999) - (order.get(b.key) ?? 999));
  }, [groupByStatus, statuses, visibleIssues]);

  const sourceQueries = scope === "created"
    ? [createdQuery]
    : scope === "agents"
      ? (myAgentKeys.length > 0 ? [myAgentsIssuesQuery] : [])
      : scope === "all"
        ? [assignedQuery, createdQuery, ...(myAgentKeys.length > 0 ? [myAgentsIssuesQuery] : [])]
        : [assignedQuery];

  const hasNextPage = sourceQueries.some(query => query.hasNextPage);
  const fetchingNextPage = sourceQueries.some(query => query.isFetchingNextPage);

  function fetchNext() {
    for (const query of sourceQueries) {
      if (query.hasNextPage && !query.isFetchingNextPage) {
        void query.fetchNextPage();
      }
    }
  }

  const count = (key: Scope) => {
    const list = lists[key];
    const hasMore = key === "created"
      ? createdQuery.hasNextPage
      : key === "agents"
        ? myAgentKeys.length > 0 && myAgentsIssuesQuery.hasNextPage
        : key === "all"
          ? assignedQuery.hasNextPage || createdQuery.hasNextPage || (myAgentKeys.length > 0 && myAgentsIssuesQuery.hasNextPage)
          : assignedQuery.hasNextPage;
    return list && !hasMore ? list.length : undefined;
  };

  const copy = scopeCopy[scope];
  const noOwnedAgentsEmpty = scope === "agents" && agentsQuery.isSuccess && myAgentKeys.length === 0;
  const sortLabel = sortMode === "priority"
    ? t("myIssuesSortPriority")
    : sortMode === "created"
      ? t("createdAt")
      : t("myIssuesSortUpdated");

  const showFilterBar = Boolean((rawIssues && rawIssues.length > 0) || hasFilters);
  const toolbarMenuClass = "min-h-8! border border-divider bg-surface! px-2.5! text-control text-ink! shadow-xs hover:border-border-strong hover:bg-surface-subtle!";
  const issueMenu = useStandaloneIssueContextMenu({
    issues: visibleIssues ?? [],
    statuses,
    statusName,
    workflows: workflowsQuery.data?.workflows,
    projects: projectsQuery.data?.projects ?? [],
    members: membersQuery.data?.members,
    membersTruncated: membersQuery.data?.truncated,
    agents: agentsQuery.data?.agents,
    squads: squadsQuery.data?.squads,
    onOpen: () => setMenuActivated(true),
  });

  return (
    <TasksShell activeSection="my-issues">
      <section className="mx-auto grid w-full max-w-5xl min-w-0 gap-5">
        <header className="flex flex-wrap items-center justify-between gap-3">
          <h1 className="text-title font-semibold tracking-tight text-ink">{t("myIssues")}</h1>
          <Button onClick={() => setCreating(true)}>{t("issueNew")}</Button>
        </header>

        {issueMenu.notices}

        <SegmentedControl
          label={t("myIssuesTabs")}
          value={scope}
          onChange={selectScope}
          className="justify-self-start"
          options={SCOPE_ORDER.map(key => ({ value: key, label: t(scopeCopy[key].label), count: count(key) }))}
        />

        {showFilterBar && (
          <div className="flex flex-wrap items-center gap-2">
            <div className="min-w-44 flex-1 sm:max-w-64">
              <Input
                type="search"
                className="h-8!"
                aria-label={t("myIssuesSearchPlaceholder")}
                placeholder={t("myIssuesSearchPlaceholder")}
                value={searchQuery}
                onChange={event => setSearchQuery(event.currentTarget.value)}
              />
            </div>
            <Menu
              label={priorityFilter ? `${t("issuePriority")}: ${issuePriorityLabel(priorityFilter as Issue["priority"])}` : t("myIssuesFilterAllPriorities")}
              triggerClassName={toolbarMenuClass}
              panelClassName="end-0 w-44"
              items={[
                { id: "all", label: t("myIssuesFilterAllPriorities"), selected: priorityFilter === "", onSelect: () => setPriorityFilter("") },
                ...priorities.map(pr => ({
                  id: pr,
                  label: issuePriorityLabel(pr),
                  selected: priorityFilter === pr,
                  onSelect: () => setPriorityFilter(pr),
                })),
              ]}
            />
            <Button
              variant="secondary"
              size="sm"
              aria-pressed={hideClosed}
              className={hideClosed ? "border-action! bg-info-surface/60! text-info-ink!" : ""}
              onClick={() => setHideClosed(current => !current)}
            >
              {t("myIssuesHideClosed")}
            </Button>
            {hasFilters && (
              <Button
                variant="ghost"
                size="sm"
                onClick={() => {
                  setSearchQuery("");
                  setPriorityFilter("");
                  setHideClosed(false);
                }}
              >
                {t("myIssuesFilterReset")}
              </Button>
            )}
            <div className="flex flex-wrap items-center gap-1.5 sm:ms-auto">
              <Menu
                label={`${t("myIssuesSortLabel")}: ${sortLabel}`}
                triggerClassName={toolbarMenuClass}
                panelClassName="end-0 w-40"
                items={[
                  { id: "updated", label: t("myIssuesSortUpdated"), selected: sortMode === "updated", onSelect: () => setSortMode("updated") },
                  { id: "priority", label: t("myIssuesSortPriority"), selected: sortMode === "priority", onSelect: () => setSortMode("priority") },
                  { id: "created", label: t("createdAt"), selected: sortMode === "created", onSelect: () => setSortMode("created") },
                ]}
              />
              <Button
                variant="secondary"
                size="sm"
                aria-pressed={groupByStatus}
                className={groupByStatus ? "border-action! bg-info-surface/60! text-info-ink!" : ""}
                onClick={() => setGroupByStatus(current => !current)}
              >
                {t("myIssuesGroupByStatus")}
              </Button>
            </div>
          </div>
        )}

        <LoadFeedback queries={[...sourceQueries, ...(scope === "inProgress" || statusesQuery.isError ? [statusesQuery] : [])]} />

        {noOwnedAgentsEmpty && (
          <EmptyState
            icon={<InboxIcon />}
            title={t("myIssuesEmptyNoAgents")}
            description={t("myIssuesEmptyNoAgentsHint")}
            action={(
              <NavigationLink
                variant="title"
                href={paths.agents(workspace.slug)}
                className="inline-flex min-h-8 items-center rounded-control border border-divider bg-surface px-3 py-1 text-control font-medium text-ink shadow-xs hover:border-border-strong hover:bg-surface-subtle"
              >
                {t("myIssuesGoToAgents")}
              </NavigationLink>
            )}
          />
        )}

        {!noOwnedAgentsEmpty && rawIssues && rawIssues.length === 0 && !hasNextPage && (
          <EmptyState
            icon={<InboxIcon />}
            title={t(copy.empty)}
            description={t(copy.hint)}
            action={<Button variant="secondary" size="sm" onClick={() => setCreating(true)}><PlusIcon />{t("myIssuesCreateCta")}</Button>}
          />
        )}

        {!noOwnedAgentsEmpty && rawIssues && rawIssues.length > 0 && visibleIssues && visibleIssues.length === 0 && (
          <EmptyState
            icon={<InboxIcon />}
            title={t("myIssuesFilterEmpty")}
            description={t("projectFilterEmptyDesc")}
            action={(
              <Button
                variant="secondary"
                size="sm"
                onClick={() => {
                  setSearchQuery("");
                  setPriorityFilter("");
                  setHideClosed(false);
                }}
              >
                {t("myIssuesFilterReset")}
              </Button>
            )}
          />
        )}

        <IssueMenuContext.Provider value={issueMenu.contextValue}>
          {visibleIssues && visibleIssues.length > 0 && !groupedByStatus && (
            <ul aria-label={t("myIssuesList", { tab: t(copy.label) })}
              className="divide-y divide-divider/80 overflow-hidden rounded-panel border border-divider/80 bg-surface shadow-(--shadow-card)">
              {visibleIssues.map(issue => (
                <MyIssueRow
                  key={issue.id}
                  issue={issue}
                  status={statusOf(issue.statusKey)}
                  statusName={statusName}
                  project={projectsQuery.data?.projects.find(project => project.id === issue.projectId)}
                  agents={agentsQuery.data?.agents}
                  showAgentAssignee={scope === "agents" || scope === "all"}
                  slug={workspace.slug}
                />
              ))}
            </ul>
          )}

          {groupedByStatus && (
            <div className="grid gap-4">
              {groupedByStatus.map(group => (
                <section
                  key={group.key}
                  role="region"
                  aria-label={group.label}
                  className="overflow-hidden rounded-panel border border-divider/80 bg-surface shadow-(--shadow-card)"
                >
                  <header className="flex items-center gap-2 border-b border-divider bg-surface-subtle/60 px-4 py-2">
                    <span aria-hidden="true" className="size-2 shrink-0 rounded-full"
                      style={{ backgroundColor: group.color ?? "var(--color-border-strong)" }} />
                    <h2 className="text-control font-semibold text-ink">{group.label}</h2>
                    <span className="rounded-full bg-surface px-2 py-0.5 text-dense font-medium tabular-nums text-muted ring-1 ring-divider">
                      {group.issues.length}
                    </span>
                  </header>
                  <ul className="divide-y divide-divider/80">
                    {group.issues.map(issue => (
                      <MyIssueRow
                        key={issue.id}
                        issue={issue}
                        status={statusOf(issue.statusKey)}
                        statusName={statusName}
                        project={projectsQuery.data?.projects.find(project => project.id === issue.projectId)}
                        agents={agentsQuery.data?.agents}
                        showAgentAssignee={scope === "agents" || scope === "all"}
                        slug={workspace.slug}
                      />
                    ))}
                  </ul>
                </section>
              ))}
            </div>
          )}
        </IssueMenuContext.Provider>

        {hasNextPage && (
          <div className="justify-self-start">
            <Button
              variant="secondary"
              size="sm"
              loading={fetchingNextPage}
              onClick={fetchNext}
            >
              {t("issueLoadMore")}
            </Button>
          </div>
        )}

        {issueMenu.overlays}
        {creating && <CreateIssueDialog projects={projectsQuery.data?.projects ?? []} workflows={workflowsQuery.data?.workflows}
          members={membersQuery.data?.members} membersTruncated={membersQuery.data?.truncated} statusName={statusName}
          initialAssignee={{ type: "member", id: userId }}
          lookupFeedback={<LoadFeedback queries={[workflowsQuery, membersQuery].filter(query => query.isError)} />}
          onClose={() => setCreating(false)} />}
      </section>
    </TasksShell>
  );
}

function MyIssueRow({ issue, status, statusName, project, agents, showAgentAssignee, slug }: {
  issue: Issue;
  status?: Status;
  statusName: (key: string) => string;
  project?: ProjectListItem;
  agents?: readonly Agent[];
  showAgentAssignee: boolean;
  slug: string;
}) {
  const assignedAgent = showAgentAssignee && issue.assignee?.type === "agent"
    ? findById(agents, issue.assignee.id)
    : undefined;
  const menu = useIssueMenuTrigger(issue);

  return (
    <li data-issue-id={issue.id} {...menu.events} className="group flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1.5 px-4 py-2.5 transition-colors
      hover:bg-surface-subtle/50 focus-within:bg-surface-subtle/40 md:flex-nowrap">
      <span aria-hidden="true" className="size-2 shrink-0 rounded-full ring-1 ring-divider"
        style={{ backgroundColor: status?.color ?? "var(--color-border-strong)" }} />
      <span className="min-w-16 shrink-0 font-mono text-caption tabular-nums text-muted">{issue.identifier}</span>
      <NavigationLink variant="title" href={paths.issue(slug, issue.identifier)} title={issue.title}
        className="min-w-0 flex-1 basis-40 truncate text-[13.5px] leading-5">{issue.title}</NavigationLink>
      <LabelChips labels={issue.labels} className="shrink-0 flex-nowrap" />
      <div className="flex shrink-0 flex-wrap items-center gap-2">
        {assignedAgent && <Badge tone="info">{assignedAgent.name}</Badge>}
        <Badge tone="neutral">{statusName(issue.statusKey)}</Badge>
        <IssueWaitingBadge issue={issue} />
        {issue.priority !== "none" && <Badge tone={priorityTones[issue.priority]}>{issuePriorityLabel(issue.priority)}</Badge>}
        {project && <NavigationLink variant="title" href={paths.project(slug, project.id)} title={project.name}
          className="max-w-32 truncate rounded-full bg-surface-subtle px-2 py-0.5 text-[11.5px]! leading-4 text-muted! ring-1 ring-divider ring-inset hover:text-ink!">
          {project.name}
        </NavigationLink>}
        <span className="text-caption text-muted" title={t("myIssuesUpdated")}><IssueTime value={issue.updatedAt} /></span>
        {menu.button}
      </div>
    </li>
  );
}
