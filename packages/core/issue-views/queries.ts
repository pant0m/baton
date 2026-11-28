import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";

/** Lists the saved views of one page: the issues page when `projectId` is omitted, otherwise that project's page. */
export function savedIssueViewsQueryOptions(api: ApiClient, wsId: string, projectId?: string) {
  return queryOptions({ queryKey: workKeys.issueViews(wsId, projectId), queryFn: () => api.listIssueViews(projectId) });
}

export function savedIssueViewQueryOptions(api: ApiClient, wsId: string, id: string) {
  return queryOptions({ queryKey: workKeys.issueView(wsId, id), queryFn: () => api.getIssueView(id) });
}
