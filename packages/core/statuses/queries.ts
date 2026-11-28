import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";

export function statusesQueryOptions(api: ApiClient, wsId: string) {
  return queryOptions({ queryKey: workKeys.statuses(wsId), queryFn: ({ signal }) => api.listStatuses({ workspaceId: wsId, signal }) });
}
