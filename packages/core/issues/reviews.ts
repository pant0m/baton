import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";

export * from "./reviews-schema";

export const issueReviewsQuery = (api: ApiClient, ws: string, id: string) =>
  queryOptions({
    queryKey: workKeys.issueReviews(ws, id),
    queryFn: ({ signal }) => api.listIssueReviews(id, { workspaceId: ws, signal }),
  });
export const myReviewsQuery = (api: ApiClient, ws: string, user: string) =>
  queryOptions({
    queryKey: workKeys.myIssueReviews(ws, user),
    queryFn: ({ signal }) => api.listMyReviews({ workspaceId: ws, signal }),
  });
