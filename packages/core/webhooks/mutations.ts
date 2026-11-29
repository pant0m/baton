import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";
import type { UpdateWebhookInput } from "./schema";

function useWebhookMutation<TInput, TData>(wsId: string, mutationFn: (input: TInput) => Promise<TData>) {
  const client = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: () => client.invalidateQueries({ queryKey: workKeys.webhooks(wsId) }),
  });
}

export function useUpdateWebhookMutation(api: ApiClient, wsId: string) {
  return useWebhookMutation(
    wsId,
    ({ id, input }: { id: string; input: UpdateWebhookInput }) => api.updateWebhook(id, input),
  );
}

export function useDeleteWebhookMutation(api: ApiClient, wsId: string) {
  return useWebhookMutation(wsId, (id: string) => api.deleteWebhook(id));
}

export function useTestWebhookMutation(api: ApiClient, wsId: string) {
  return useWebhookMutation(wsId, (id: string) => api.testWebhook(id));
}
