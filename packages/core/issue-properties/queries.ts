import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";

export function issuePropertiesQueryOptions(api: ApiClient, wsId: string) {
  return queryOptions({
    queryKey: workKeys.issueProperties(wsId),
    queryFn: ({ signal }) => api.listIssueProperties({ workspaceId: wsId, signal }),
  });
}
