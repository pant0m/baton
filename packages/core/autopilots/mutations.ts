import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient, WriteScope } from "../api/client";
import { refreshAutopilots } from "../workspace/invalidation";
import { workKeys, workPrefixes } from "../workspace/work-keys";
import type { CreateAutopilotInput, UpdateAutopilotInput } from "./schema";

export function createAutopilot(client: ApiClient, input: CreateAutopilotInput, scope?: WriteScope) {
  return client.createAutopilot(input, scope);
}

export function updateAutopilot(client: ApiClient, id: string, input: UpdateAutopilotInput, scope?: WriteScope) {
  return client.updateAutopilot(id, input, scope);
}

export function deleteAutopilot(client: ApiClient, id: string, scope?: WriteScope) {
  return client.deleteAutopilot(id, scope);
}

export function triggerAutopilot(client: ApiClient, id: string, scope?: WriteScope) {
  return client.triggerAutopilot(id, scope);
}

export function useCreateAutopilotMutation(api: ApiClient, wsId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: CreateAutopilotInput) => createAutopilot(api, input, { workspaceId: wsId }),
    onSuccess: () => refreshAutopilots(queryClient, wsId),
  });
}

export function useUpdateAutopilotMutation(api: ApiClient, wsId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ id, input }: { id: string; input: UpdateAutopilotInput }) =>
      updateAutopilot(api, id, input, { workspaceId: wsId }),
    onSuccess: () => refreshAutopilots(queryClient, wsId),
  });
}

export function useDeleteAutopilotMutation(api: ApiClient, wsId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => deleteAutopilot(api, id, { workspaceId: wsId }),
    onSuccess: async (_, id) => {
      queryClient.removeQueries({ queryKey: workKeys.autopilotRuns(wsId, id), exact: true });
      await queryClient.invalidateQueries({ queryKey: workKeys.autopilots(wsId), exact: true });
    },
  });
}

export function useTriggerAutopilotMutation(api: ApiClient, wsId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => triggerAutopilot(api, id, { workspaceId: wsId }),
    onSuccess: async (_, id) => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: workKeys.autopilots(wsId), exact: true }),
        queryClient.invalidateQueries({ queryKey: workKeys.autopilotRuns(wsId, id), exact: true }),
        queryClient.invalidateQueries({ queryKey: workPrefixes.issues(wsId) }),
        queryClient.invalidateQueries({ queryKey: workPrefixes.chats(wsId) }),
        queryClient.invalidateQueries({ queryKey: workKeys.chatSummary(wsId), exact: true }),
      ]);
    },
  });
}
