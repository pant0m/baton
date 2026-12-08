import { notifyManager, type InfiniteData, type Query, type QueryClient, type QueryFilters, type QueryKey } from "@tanstack/react-query";
import { ApiError } from "../api/errors";
import { encodeActorKey } from "../actors/index";
import { issueListKeyFilters, workKeyEntityId, workKeys, workPrefixes } from "../workspace/work-keys";
import { issueDateWindowMs, type Issue, type IssueChildren, type IssueDetail, type IssueList } from "./schema";

export type CachedIssues = InfiniteData<IssueList, string | null>;

export function issueRefs(issue: Issue) {
  return [issue.id, issue.identifier];
}

export function issueLists(client: QueryClient, wsId: string) {
  return client.getQueriesData<CachedIssues>({ queryKey: workPrefixes.issues(wsId) })
    .flatMap(([key, data]) => data ? [{ key, data, filters: listFilters(key) }] : []);
}

export function cachedIssue(client: QueryClient, wsId: string, ref: string) {
  const exact = client.getQueryData<Issue>(workKeys.issue(wsId, ref));
  if (exact) return exact;
  const hasRef = (issue: Issue) => issueRefs(issue).includes(ref);
  for (const [, issue] of client.getQueriesData<Issue>({ queryKey: workPrefixes.issue(wsId) })) {
    if (issue && hasRef(issue)) return issue;
  }
  for (const { data } of issueLists(client, wsId)) {
    const issue = data.pages.flatMap(page => page.issues).find(hasRef);
    if (issue) return issue;
  }
  for (const [, data] of client.getQueriesData<IssueChildren>({ queryKey: workPrefixes.issueChildren(wsId) })) {
    const issue = data?.issues.find(hasRef);
    if (issue) return issue;
  }
}

export function writeIssue(client: QueryClient, wsId: string, issue: IssueDetail, ref = issue.id) {
  for (const alias of new Set([ref, ...issueRefs(issue)])) client.setQueryData(workKeys.issue(wsId, alias), issue);
}

function patchQueryPreservingInvalidation<T>(client: QueryClient, key: QueryKey, next: T): void {
  const prev = client.getQueryState(key);
  client.setQueryData<T>(key, next, prev?.dataUpdatedAt ? { updatedAt: prev.dataUpdatedAt } : undefined);
  if (prev?.isInvalidated) {
    void client.invalidateQueries({ queryKey: key, exact: true, refetchType: "none" });
  }
}

/** Patches `unread: false` in-place across cached issue details, lists, and children so marking an issue read does not refetch the board. */
export function patchIssueReadInCache(client: QueryClient, wsId: string, issueId: string): void {
  const alias = cachedIssue(client, wsId, issueId)?.identifier;
  for (const [key, issue] of client.getQueriesData<Issue>({ queryKey: workPrefixes.issue(wsId) })) {
    const ref = workKeyEntityId(key);
    if (issue && (issue.id === issueId || ref === issueId || (alias !== undefined && ref === alias)) && issue.unread) {
      patchQueryPreservingInvalidation<Issue>(client, key, { ...issue, unread: false });
    }
  }
  for (const { key, data } of issueLists(client, wsId)) {
    let changed = false;
    const pages = data.pages.map(page => {
      let pageChanged = false;
      const issues = page.issues.map(issue => {
        if (issue.id !== issueId || !issue.unread) return issue;
        pageChanged = true;
        return { ...issue, unread: false };
      });
      if (!pageChanged) return page;
      changed = true;
      return { ...page, issues };
    });
    if (changed) patchQueryPreservingInvalidation<CachedIssues>(client, key, { ...data, pages });
  }
  for (const [key, children] of client.getQueriesData<IssueChildren>({ queryKey: workPrefixes.issueChildren(wsId) })) {
    if (!children) continue;
    let changed = false;
    const issues = children.issues.map(issue => {
      if (issue.id !== issueId || !issue.unread) return issue;
      changed = true;
      return { ...issue, unread: false };
    });
    if (changed) patchQueryPreservingInvalidation<IssueChildren>(client, key, { ...children, issues });
  }
}

export function listFilters(key: QueryKey) {
  return issueListKeyFilters(key);
}

export function matchesIssue(issue: Issue, filters: ReturnType<typeof listFilters>) {
  const statuses = filters.statusKey;
  if (statuses.length && !statuses.includes(issue.statusKey)) return false;
  if (filters.includeSubtasks === false && issue.parentId !== null) return false;
  if (filters.projectId !== undefined && filters.projectId !== (issue.projectId ?? "none")) return false;
  if (filters.projectIds?.length && !filters.projectIds.includes(issue.projectId ?? "none")) return false;
  if (filters.parentId !== undefined && filters.parentId !== issue.parentId) return false;
  if (filters.priority !== undefined && filters.priority !== issue.priority) return false;
  if (filters.priorities?.length && !filters.priorities.includes(issue.priority)) return false;
  if (filters.labelId !== undefined && !issue.labels.some(label => label.id === filters.labelId)) return false;
  if (filters.labelIds?.length && !issue.labels.some(label => filters.labelIds!.includes(label.id))) return false;
  if (filters.typeKey !== undefined && (issue.issueTypeKey ?? "task") !== filters.typeKey) return false;
  if (filters.creator !== undefined && filters.creator !== encodeActorKey(issue.creator.type, issue.creator.id)) return false;
  if (filters.creators?.length && !filters.creators.includes(encodeActorKey(issue.creator.type, issue.creator.id))) return false;
  if (filters.assignee !== undefined &&
    filters.assignee !== (issue.assignee ? encodeActorKey(issue.assignee.type, issue.assignee.id) : "none")) return false;
  if (filters.assignees?.length &&
    !filters.assignees.includes(issue.assignee ? encodeActorKey(issue.assignee.type, issue.assignee.id) : "none")) return false;
  if (filters.assigneeType !== undefined) {
    const kind = issue.assignee ? issue.assignee.type : "unassigned";
    if (filters.assigneeType !== kind) return false;
  }
  if (filters.subscribed !== undefined && issue.subscribed !== filters.subscribed) return false;
  if (filters.selfCompleted !== undefined && issue.selfCompleted !== filters.selfCompleted) return false;
  if (filters.readState === "unread" && !issue.unread) return false;
  if (filters.readState === "read" && issue.unread) return false;
  if (filters.createdWindow !== undefined) {
    const createdMs = Date.parse(issue.createdAt);
    if (Number.isNaN(createdMs) || createdMs < Date.now() - issueDateWindowMs(filters.createdWindow)) return false;
  }
  if (filters.updatedWindow !== undefined) {
    const updatedMs = Date.parse(issue.updatedAt);
    if (Number.isNaN(updatedMs) || updatedMs < Date.now() - issueDateWindowMs(filters.updatedWindow)) return false;
  }
  if (filters.createdAfter !== undefined) {
    const createdMs = Date.parse(issue.createdAt);
    const thresholdMs = Date.parse(filters.createdAfter);
    if (!Number.isNaN(thresholdMs) && (Number.isNaN(createdMs) || createdMs < thresholdMs)) return false;
  }
  if (filters.updatedAfter !== undefined) {
    const updatedMs = Date.parse(issue.updatedAt);
    const thresholdMs = Date.parse(filters.updatedAfter);
    if (!Number.isNaN(thresholdMs) && (Number.isNaN(updatedMs) || updatedMs < thresholdMs)) return false;
  }
  return !filters.q || issue.title.toLowerCase().includes(filters.q.toLowerCase());
}

export function issueChangeFilters(
  client: QueryClient, wsId: string,
  { before, after, deletedRef, refreshedColumns, refreshRelations = true }: {
    before?: Issue; after?: Issue; deletedRef?: string; refreshedColumns?: Set<string>;
    refreshRelations?: boolean;
  },
): QueryFilters[] {
  const affected = [before, after].filter(issue => issue !== undefined);
  const childrenOfDeleted = deletedRef ? before?.id ?? deletedRef : undefined;
  const parentIds = new Set(refreshRelations ? affected.flatMap(issue => issue.parentId ? [issue.parentId] : []) : []);
  const parentRefs = new Set(parentIds);
  for (const id of parentIds) {
    const parent = cachedIssue(client, wsId, id);
    if (parent) parentRefs.add(parent.identifier);
  }
  const projectIds = new Set(refreshRelations ? affected.flatMap(issue => issue.projectId ? [issue.projectId] : []) : []);
  const containsChanged = (issue: Issue) =>
    affected.some(candidate => candidate.id === issue.id) ||
    parentIds.has(issue.id) ||
    (childrenOfDeleted !== undefined && issue.parentId === childrenOfDeleted);

  const filters: QueryFilters[] = [{
    queryKey: workPrefixes.issues(wsId),
    predicate: query => {
      const data = client.getQueryData<CachedIssues>(query.queryKey);
      if (refreshedColumns?.has(query.queryHash)) {
        return before?.statusKey !== after?.statusKey &&
          !!data?.pages.some(page => page.issues.some(issue => parentIds.has(issue.id)));
      }
      return affected.some(issue => matchesIssue(issue, listFilters(query.queryKey))) ||
        !!data?.pages.some(page => page.issues.some(containsChanged)) ||
        (childrenOfDeleted !== undefined && listFilters(query.queryKey).parentId === childrenOfDeleted);
    },
  }];
  if (refreshRelations) {
    filters.push({
      queryKey: workPrefixes.issue(wsId),
      predicate: query => {
        const issue = client.getQueryData<Issue>(query.queryKey);
        return parentRefs.has(workKeyEntityId(query.queryKey) ?? "") ||
          (!!issue && childrenOfDeleted !== undefined && issue.parentId === childrenOfDeleted);
      },
    }, {
      queryKey: workPrefixes.issueChildren(wsId),
      predicate: query => parentRefs.has(workKeyEntityId(query.queryKey) ?? "") ||
        !!client.getQueryData<IssueChildren>(query.queryKey)?.issues.some(containsChanged),
    });
  }
  if (projectIds.size) {
    filters.push(
      { queryKey: workKeys.projects(wsId) },
      {
        queryKey: workPrefixes.project(wsId),
        predicate: query => projectIds.has(workKeyEntityId(query.queryKey) ?? ""),
      },
    );
  }
  return filters;
}

export async function refreshIssueChange(client: QueryClient, wsId: string, change: Parameters<typeof issueChangeFilters>[2]) {
  await Promise.all(issueChangeFilters(client, wsId, change).map(filters => client.invalidateQueries(filters)));
}

export async function refreshProjectIssues(
  client: QueryClient, wsId: string, affectsProject: (id: string) => boolean, detaches = false,
) {
  const affected = (issue: Issue) => issue.projectId !== null && affectsProject(issue.projectId);
  await Promise.all([
    client.invalidateQueries({
      queryKey: workPrefixes.issues(wsId),
      predicate: ({ queryKey }) => {
        const { projectId } = listFilters(queryKey);
        return projectId === undefined || (projectId === "none" ? detaches : affectsProject(projectId));
      },
    }),
    client.invalidateQueries({
      queryKey: workPrefixes.issue(wsId),
      predicate: ({ queryKey }) => {
        const issue = client.getQueryData<Issue>(queryKey);
        return !!issue && affected(issue);
      },
    }),
    client.invalidateQueries({
      queryKey: workPrefixes.issueChildren(wsId),
      predicate: ({ queryKey }) => !!client.getQueryData<IssueChildren>(queryKey)?.issues.some(affected),
    }),
  ]);
}

export function issueDetailFilter(client: QueryClient, wsId: string, issueId: string, identifier?: string): QueryFilters {
  const alias = identifier ?? cachedIssue(client, wsId, issueId)?.identifier;
  return {
    queryKey: workPrefixes.issue(wsId),
    predicate: ({ queryKey }) => {
      const ref = workKeyEntityId(queryKey);
      return ref === issueId || (alias !== undefined && ref === alias) ||
        client.getQueryData<Issue>(queryKey)?.id === issueId;
    },
  };
}

export function removeUnobservedQueries(client: QueryClient, filters: QueryFilters): void {
  client.removeQueries({
    ...filters,
    predicate: query => query.getObserversCount() === 0 && (filters.predicate?.(query) ?? true),
  });
}

const replacementGeneration = new WeakMap<Query, number>();

export function invalidateWithFreshRead(
  client: QueryClient, filters: QueryFilters,
  { shouldRestart = () => true, evictUnobservedOnNotFound }: {
    shouldRestart?: (query: Query) => boolean;
    evictUnobservedOnNotFound?: (query: Query) => boolean;
  } = {},
): Promise<void> {
  return notifyManager.batch(() => {
    const inFlight = new Set(client.getQueryCache().findAll(filters)
      .filter(query => query.state.fetchStatus !== "idle" && shouldRestart(query)));
    const replacements = Array.from(inFlight, query => {
      query.invalidate();
      // Start the replacement synchronously so TanStack chains existing callers to it.
      void query.cancel({ silent: true });
      const dataUpdates = evictUnobservedOnNotFound?.(query) ? query.state.dataUpdateCount : undefined;
      const generation = (replacementGeneration.get(query) ?? 0) + 1;
      replacementGeneration.set(query, generation);
      const replacement = query.fetch().catch((error: unknown) => {
        if (dataUpdates !== undefined && error instanceof ApiError && error.status === 404 &&
          replacementGeneration.get(query) === generation &&
          query.getObserversCount() === 0 && query.state.fetchStatus === "idle" &&
          query.state.dataUpdateCount === dataUpdates && query.state.error === error) {
          client.getQueryCache().remove(query);
        }
      });
      return query.state.fetchStatus === "paused" ? undefined : replacement;
    });
    return Promise.all([
      ...replacements,
      client.invalidateQueries({
        ...filters,
        predicate: query => !inFlight.has(query) && (filters.predicate?.(query) ?? true),
      }),
    ]).then(() => {});
  });
}
