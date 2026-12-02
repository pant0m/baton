import { queryOptions } from "@tanstack/react-query";
import type { ApiClient, RequestScope } from "../api/client";
import { workKeys } from "../workspace/work-keys";

export function fetchReviewDiff(client: ApiClient, issueId: string, reviewId: string, scope?: RequestScope & { commentsOnly?: boolean }) {
  return client.getReviewDiff(issueId, reviewId, scope);
}

export function reviewDiffQueryOptions(api: ApiClient, wsId: string, issueId: string, reviewId: string, commentsOnly = false) {
  const key = workKeys.reviewDiff(wsId, issueId, reviewId);
  return queryOptions({
    queryKey: commentsOnly ? [...key, "comments"] : key,
    queryFn: ({ signal }) => fetchReviewDiff(api, issueId, reviewId, { workspaceId: wsId, signal, ...(commentsOnly && { commentsOnly }) }),
  });
}
