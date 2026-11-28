import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";

export function commentsQueryOptions(api: ApiClient, wsId: string, issueId: string) {
  return queryOptions({ queryKey: workKeys.comments(wsId, issueId), queryFn: ({ signal }) => api.listComments(issueId, { workspaceId: wsId, signal }) });
}
