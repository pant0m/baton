import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";

export function issueTypesQueryOptions(api: ApiClient, wsId: string) {
  return queryOptions({
    queryKey: workKeys.issueTypes(wsId),
    queryFn: ({ signal }) => api.listIssueTypes({ workspaceId: wsId, signal }),
  });
}
