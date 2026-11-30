import { queryOptions } from "@tanstack/react-query";
import type { ApiClient, RequestScope } from "../api/client";
import { workKeys } from "../workspace/work-keys";

export function fetchIssuePullRequests(client: ApiClient, issueId: string, scope?: RequestScope) {
  return client.listIssuePullRequests(issueId, scope);
}

export function issuePullRequestsQueryOptions(api: ApiClient, workspaceId: string, issueId: string) {
  return queryOptions({
    queryKey: workKeys.issuePullRequests(workspaceId, issueId),
    queryFn: ({ signal }) => fetchIssuePullRequests(api, issueId, { workspaceId, signal }),
  });
}
