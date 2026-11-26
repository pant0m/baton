import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { refreshIssueAttachments } from "./cache";
import type { UploadAttachmentOptions } from "./upload";

export function useUploadAttachmentMutation(api: ApiClient) {
  return useMutation({
    mutationFn: ({ file, options }: { file: File; options?: UploadAttachmentOptions }) => api.uploadAttachment(file, options),
    retry: false,
  });
}

export function useDeleteAttachmentMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ id }: { issueId: string; id: string }) => api.deleteAttachment(id),
    onSuccess: (_, { issueId }) => refreshIssueAttachments(client, wsId, issueId),
  });
}
