import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";

export function webhooksQueryOptions(api: ApiClient, wsId: string) {
  return queryOptions({
    queryKey: workKeys.webhooks(wsId),
    queryFn: ({ signal }) => api.listWebhooks({ workspaceId: wsId, signal }),
  });
}
