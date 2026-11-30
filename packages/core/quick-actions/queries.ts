import { queryOptions } from "@tanstack/react-query";
import type { ApiClient, RequestScope } from "../api/client";
import { workKeys } from "../workspace/work-keys";

export function fetchQuickActions(client: ApiClient, scope?: RequestScope) {
  return client.listQuickActions(scope);
}

export function quickActionsQueryOptions(api: ApiClient, wsId: string) {
  return queryOptions({
    queryKey: workKeys.quickActions(wsId),
    queryFn: ({ signal }) => fetchQuickActions(api, { workspaceId: wsId, signal }),
  });
}
