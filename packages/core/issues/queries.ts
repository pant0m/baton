import { infiniteQueryOptions, queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";
import type { IssueListFilters } from "./schema";

export type BoardColumnFilters = Omit<IssueListFilters, "statusKey" | "sort" | "order">;

export function issuesQueryOptions(api: ApiClient, wsId: string, filters: IssueListFilters = {}) {
  return infiniteQueryOptions({
    queryKey: workKeys.issues(wsId, filters),
    queryFn: ({ pageParam }) => api.listIssues({ ...filters, cursor: pageParam ?? undefined }),
    initialPageParam: null as string | null,
    getNextPageParam: (last) => last.nextCursor,
  });
}

export function boardColumnQueryOptions(api: ApiClient, wsId: string, statusKey: string, filters: BoardColumnFilters = {}) {
  return issuesQueryOptions(api, wsId, { ...filters, statusKey, sort: "position" });
}

export function issueQueryOptions(api: ApiClient, wsId: string, idOrIdentifier: string) {
  return queryOptions({ queryKey: workKeys.issue(wsId, idOrIdentifier), queryFn: () => api.getIssue(idOrIdentifier) });
}

export function issueChildrenQueryOptions(api: ApiClient, wsId: string, issueId: string) {
  return queryOptions({ queryKey: workKeys.issueChildren(wsId, issueId), queryFn: () => api.listChildren(issueId) });
}

export function issueDependenciesQueryOptions(api: ApiClient, wsId: string, issueId: string) {
  return queryOptions({ queryKey: workKeys.issueDependencies(wsId, issueId), queryFn: () => api.listIssueDependencies(issueId) });
}
