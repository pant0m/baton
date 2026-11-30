import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient, WriteScope } from "../api/client";
import { refreshQuickActions } from "../workspace/invalidation";
import { workKeys, workPrefixes } from "../workspace/work-keys";
import type { CreateQuickActionInput, RunQuickActionInput, UpdateQuickActionInput } from "./schema";

export function createQuickAction(client: ApiClient, input: CreateQuickActionInput, scope?: WriteScope) {
  return client.createQuickAction(input, scope);
}

export function updateQuickAction(client: ApiClient, id: string, input: UpdateQuickActionInput, scope?: WriteScope) {
  return client.updateQuickAction(id, input, scope);
}

export function deleteQuickAction(client: ApiClient, id: string, scope?: WriteScope) {
  return client.deleteQuickAction(id, scope);
}

export function runQuickAction(client: ApiClient, id: string, issueId: string, scope?: WriteScope) {
  return client.runQuickAction(id, issueId, scope);
}

export function useCreateQuickActionMutation(api: ApiClient, wsId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: CreateQuickActionInput) => createQuickAction(api, input, { workspaceId: wsId }),
    onSuccess: () => refreshQuickActions(queryClient, wsId),
  });
}

export function useUpdateQuickActionMutation(api: ApiClient, wsId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ id, input }: { id: string; input: UpdateQuickActionInput }) =>
      updateQuickAction(api, id, input, { workspaceId: wsId }),
    onSuccess: () => refreshQuickActions(queryClient, wsId),
  });
}

export function useDeleteQuickActionMutation(api: ApiClient, wsId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => deleteQuickAction(api, id, { workspaceId: wsId }),
    onSuccess: () => refreshQuickActions(queryClient, wsId),
  });
}

export function useRunQuickActionMutation(api: ApiClient, wsId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ id, issueId }: RunQuickActionInput) => runQuickAction(api, id, issueId, { workspaceId: wsId }),
    onSuccess: async (_, { issueId }) => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: workKeys.quickActions(wsId), exact: true }),
        queryClient.invalidateQueries({ queryKey: workKeys.comments(wsId, issueId), exact: true }),
        queryClient.invalidateQueries({ queryKey: workKeys.activities(wsId, issueId), exact: true }),
        queryClient.invalidateQueries({ queryKey: workPrefixes.issue(wsId) }),
        queryClient.invalidateQueries({ queryKey: workPrefixes.issues(wsId) }),
      ]);
    },
  });
}
