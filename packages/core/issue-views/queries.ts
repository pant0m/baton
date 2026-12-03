import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";

/** Lists the saved views of one page: the issues page when `projectId` is omitted, otherwise that project's page. */
export function savedIssueViewsQueryOptions(api: ApiClient, wsId: string, projectId?: string, options?: { includeCounts?: boolean }) {
  const includeCounts = options?.includeCounts ?? false;
  return queryOptions({
    queryKey: workKeys.issueViews(wsId, projectId, includeCounts),
    queryFn: ({ signal }) => api.listIssueViews(projectId, { workspaceId: wsId, signal, ...(includeCounts ? { includeCounts: true } : {}) }),
  });
}

export function savedIssueViewQueryOptions(api: ApiClient, wsId: string, id: string) {
  return queryOptions({ queryKey: workKeys.issueView(wsId, id), queryFn: ({ signal }) => api.getIssueView(id, { workspaceId: wsId, signal }) });
}
