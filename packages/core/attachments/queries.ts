import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";

export function issueAttachmentsQueryOptions(api: ApiClient, wsId: string, issueId: string) {
  return queryOptions({ queryKey: workKeys.issueAttachments(wsId, issueId), queryFn: ({ signal }) => api.listIssueAttachments(issueId, { workspaceId: wsId, signal }) });
}
