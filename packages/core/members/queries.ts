import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";

export function membersQueryOptions(api: ApiClient, wsId: string) {
  return queryOptions({ queryKey: workKeys.members(wsId), queryFn: ({ signal }) => api.listMembers({ workspaceId: wsId, signal }) });
}
