import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { refreshIssueAttachments } from "./cache";

export function useDeleteAttachmentMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ id }: { issueId: string; id: string }) => api.deleteAttachment(id),
    onSuccess: (_, { issueId }) => refreshIssueAttachments(client, wsId, issueId),
  });
}
