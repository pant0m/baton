import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys, workPrefixes } from "../workspace/work-keys";
import type { CreateLabelInput, UpdateLabelInput } from "./schema";

// Issues embed label summaries, so renames, recolours and deletions must refresh every issue cache.
function useLabelMutation<TInput, TData>(wsId: string, mutationFn: (input: TInput) => Promise<TData>, touchesIssues: boolean) {
  const client = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: async () => {
      await Promise.all([
        client.invalidateQueries({ queryKey: workKeys.labels(wsId) }),
        ...(touchesIssues ? [
          client.invalidateQueries({ queryKey: workPrefixes.issues(wsId) }),
          client.invalidateQueries({ queryKey: workPrefixes.issue(wsId) }),
          client.invalidateQueries({ queryKey: workPrefixes.issueChildren(wsId) }),
        ] : []),
      ]);
    },
  });
}

export function useCreateLabelMutation(api: ApiClient, wsId: string) {
  return useLabelMutation(wsId, (input: CreateLabelInput) => api.createLabel(input), false);
}

export function useUpdateLabelMutation(api: ApiClient, wsId: string) {
  return useLabelMutation(wsId, ({ id, input }: { id: string; input: UpdateLabelInput }) => api.updateLabel(id, input), true);
}

export function useDeleteLabelMutation(api: ApiClient, wsId: string) {
  return useLabelMutation(wsId, (id: string) => api.deleteLabel(id), true);
}
