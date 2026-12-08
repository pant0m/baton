import { infiniteQueryOptions, queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";
import type { IssueListFilters } from "./schema";

export type BoardColumnFilters = Omit<IssueListFilters, "statusKey">;

export function issuesQueryOptions(api: ApiClient, wsId: string, filters: IssueListFilters = {}) {
  return infiniteQueryOptions({
    queryKey: workKeys.issues(wsId, filters),
    queryFn: ({ pageParam, signal }) => api.listIssues({ ...filters, cursor: pageParam ?? undefined }, { workspaceId: wsId, signal }),
    initialPageParam: null as string | null,
    getNextPageParam: (last) => last.nextCursor,
  });
}

export function boardColumnQueryOptions(api: ApiClient, wsId: string, statusKey: string, filters: BoardColumnFilters = {}) {
  const { sort, order, ...rest } = filters;
  const sortFilters: IssueListFilters = sort && sort !== "position"
    ? { ...rest, statusKey, sort, order }
    : { ...rest, statusKey, sort: "position" };
  return issuesQueryOptions(api, wsId, sortFilters);
}

export function issueQueryOptions(api: ApiClient, wsId: string, idOrIdentifier: string) {
  return queryOptions({ queryKey: workKeys.issue(wsId, idOrIdentifier), queryFn: ({ signal }) => api.getIssue(idOrIdentifier, { workspaceId: wsId, signal }) });
}

export function issueChildrenQueryOptions(api: ApiClient, wsId: string, issueId: string) {
  return queryOptions({ queryKey: workKeys.issueChildren(wsId, issueId), queryFn: ({ signal }) => api.listChildren(issueId, { workspaceId: wsId, signal }) });
}

export function issueDependenciesQueryOptions(api: ApiClient, wsId: string, issueId: string) {
  return queryOptions({ queryKey: workKeys.issueDependencies(wsId, issueId), queryFn: ({ signal }) => api.listIssueDependencies(issueId, { workspaceId: wsId, signal }) });
}

export function issueDependenciesAmongQueryOptions(api: ApiClient, wsId: string, issueIds: readonly string[]) {
  const uniqueIds = Array.from(new Set(issueIds)).sort();
  return queryOptions({
    queryKey: workKeys.issueDependenciesAmong(wsId, uniqueIds),
    queryFn: ({ signal }) => api.listIssueDependenciesAmong(uniqueIds, { workspaceId: wsId, signal }),
  });
}

export function subtaskGraphQueryOptions(api: ApiClient, wsId: string, issueId: string) {
  return queryOptions({
    queryKey: workKeys.issueSubtaskGraph(wsId, issueId),
    queryFn: ({ signal }) => api.getIssueSubtaskGraph(issueId, { workspaceId: wsId, signal }),
  });
}

export function issueSummonsQueryOptions(api: ApiClient, wsId: string, issueId: string) {
  return queryOptions({
    queryKey: workKeys.issueSummons(wsId, issueId),
    queryFn: ({ signal }) => api.listIssueSummons(issueId, { workspaceId: wsId, signal }),
  });
}

/** A quick search of issues by text, used by the command palette. Kept apart from `issuesQueryOptions` lists. */
export function issueSearchQueryOptions(api: ApiClient, wsId: string, q: string, limit: number) {
  return queryOptions({
    queryKey: workKeys.issueSearch(wsId, q, limit),
    queryFn: ({ signal }) => api.listIssues({ q, limit }, { workspaceId: wsId, signal }),
  });
}
