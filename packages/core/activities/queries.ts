import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";

export function activitiesQueryOptions(api: ApiClient, wsId: string, issueId: string) {
  return queryOptions({ queryKey: workKeys.activities(wsId, issueId), queryFn: ({ signal }) => api.listActivities(issueId, { workspaceId: wsId, signal }) });
}
