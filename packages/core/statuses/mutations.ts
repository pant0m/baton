import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";
import type { CreateStatusInput, ReorderStatusesInput, UpdateStatusInput } from "./schema";

function useStatusMutation<TInput, TData>(wsId: string, mutationFn: (input: TInput) => Promise<TData>) {
  const client = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: () => client.invalidateQueries({ queryKey: workKeys.statuses(wsId) }),
  });
}

export function useCreateStatusMutation(api: ApiClient, wsId: string) {
  return useStatusMutation(wsId, (input: CreateStatusInput) => api.createStatus(input));
}

export function useUpdateStatusMutation(api: ApiClient, wsId: string) {
  return useStatusMutation(wsId, ({ key, input }: { key: string; input: UpdateStatusInput }) => api.updateStatus(key, input));
}

export function useReorderStatusesMutation(api: ApiClient, wsId: string) {
  return useStatusMutation(wsId, (input: ReorderStatusesInput) => api.reorderStatuses(input));
}

export function useArchiveStatusMutation(api: ApiClient, wsId: string) {
  return useStatusMutation(wsId, (key: string) => api.archiveStatus(key));
}
