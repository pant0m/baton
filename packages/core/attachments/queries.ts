import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";

export function issueAttachmentsQueryOptions(api: ApiClient, wsId: string, issueId: string) {
  return queryOptions({ queryKey: workKeys.issueAttachments(wsId, issueId), queryFn: ({ signal }) => api.listIssueAttachments(issueId, { workspaceId: wsId, signal }) });
}

export function attachmentPreviewQueryOptions(api: ApiClient, wsId: string, id: string) {
  return queryOptions({
    queryKey: workKeys.attachmentPreview(wsId, id),
    queryFn: ({ signal }) => api.previewAttachment(id, { workspaceId: wsId, signal }),
    // Attachment files never change after upload, so a loaded preview stays current.
    staleTime: Infinity,
  });
}

/** The whole text of an attachment; dropped from the cache as soon as nothing reads it. */
export function attachmentTextQueryOptions(api: ApiClient, wsId: string, id: string) {
  return queryOptions({
    queryKey: workKeys.attachmentText(wsId, id),
    queryFn: ({ signal }) => api.attachmentText(id, { workspaceId: wsId, signal }),
    staleTime: Infinity,
    gcTime: 0,
  });
}
