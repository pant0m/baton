import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";

export function labelsQueryOptions(api: ApiClient, wsId: string) {
  return queryOptions({ queryKey: workKeys.labels(wsId), queryFn: ({ signal }) => api.listLabels({ workspaceId: wsId, signal }) });
}
