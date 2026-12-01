import { queryOptions } from "@tanstack/react-query";
import type { ApiClient, RequestScope } from "../api/client";
import { workKeys } from "../workspace/work-keys";

export function fetchReviewDiff(client: ApiClient, issueId: string, reviewId: string, scope?: RequestScope) {
  return client.getReviewDiff(issueId, reviewId, scope);
}

export function reviewDiffQueryOptions(api: ApiClient, wsId: string, issueId: string, reviewId: string) {
  return queryOptions({
    queryKey: workKeys.reviewDiff(wsId, issueId, reviewId),
    queryFn: ({ signal }) => fetchReviewDiff(api, issueId, reviewId, { workspaceId: wsId, signal }),
  });
}
