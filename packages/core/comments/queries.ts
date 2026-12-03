import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";

export function commentsQueryOptions(api: ApiClient, wsId: string, issueId: string) {
  return queryOptions({ queryKey: workKeys.comments(wsId, issueId), queryFn: ({ signal }) => api.listComments(issueId, { workspaceId: wsId, signal }) });
}

export function commentRoutingPreviewQueryOptions(api: ApiClient, wsId: string, issueId: string, body: string, replyToId?: string) {
  return queryOptions({
    queryKey: workKeys.commentRoutingPreview(wsId, issueId, body, replyToId),
    queryFn: ({ signal }) => api.previewCommentRouting(issueId, { body, replyToId }, { workspaceId: wsId, signal }),
    retry: false,
    gcTime: 0,
  });
}
