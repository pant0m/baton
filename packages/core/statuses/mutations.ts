import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeyEntityId, workKeys, workPrefixes } from "../workspace/work-keys";
import type { Workflow } from "../workflows/schema";
import type { CreateStatusInput, ReorderStatusesInput, UpdateStatusInput } from "./schema";

function useStatusMutation<TInput, TData>(wsId: string, mutationFn: (input: TInput) => Promise<TData>, changesDefault: boolean) {
  const client = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: async () => {
      const invalidations = [client.invalidateQueries({ queryKey: workKeys.statuses(wsId) })];
      if (changesDefault) {
        const list = client.getQueryData<{ workflows: Workflow[] }>(workKeys.workflows(wsId));
        const defaultId = list?.workflows.find(workflow => workflow.isDefault)?.id;
        invalidations.push(
          client.invalidateQueries({ queryKey: workKeys.workflows(wsId) }),
          client.invalidateQueries({
            queryKey: workPrefixes.workflows(wsId),
            predicate: ({ queryKey }) => (defaultId !== undefined && workKeyEntityId(queryKey) === defaultId) || client.getQueryData<Workflow>(queryKey)?.isDefault === true,
          }),
        );
      }
      await Promise.all(invalidations);
    },
  });
}

export function useCreateStatusMutation(api: ApiClient, wsId: string) {
  return useStatusMutation(wsId, (input: CreateStatusInput) => api.createStatus(input), true);
}

export function useUpdateStatusMutation(api: ApiClient, wsId: string) {
  return useStatusMutation(wsId, ({ key, input }: { key: string; input: UpdateStatusInput }) => api.updateStatus(key, input), false);
}

export function useReorderStatusesMutation(api: ApiClient, wsId: string) {
  return useStatusMutation(wsId, (input: ReorderStatusesInput) => api.reorderStatuses(input), true);
}

export function useArchiveStatusMutation(api: ApiClient, wsId: string) {
  return useStatusMutation(wsId, (key: string) => api.archiveStatus(key), true);
}
