import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { invalidateWithFreshRead } from "../issues/cache";
import { workKeys, workPrefixes } from "../workspace/work-keys";
import type { Agent, CreateAgentInput, GenerateAgentDraftInput, UpdateAgentInput } from "./schema";

function useAgentWrite<TInput>(wsId: string, mutationFn: (input: TInput) => Promise<Agent>) {
  const client = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: async ({ id }) => {
      await Promise.all([
        invalidateWithFreshRead(client, { queryKey: workKeys.agent(wsId, id), exact: true }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.agents(wsId) }),
        invalidateWithFreshRead(client, { queryKey: workKeys.agentPromptRevisions(wsId, id), exact: true }),
      ]);
    },
  });
}

export function useEnableChiefOfStaffMutation(api: ApiClient, wsId: string) {
  return useAgentWrite<void>(wsId, () => api.enableChiefOfStaff({ workspaceId: wsId }));
}

export function useCreateAgentMutation(api: ApiClient, wsId: string) {
  return useAgentWrite(wsId, (input: CreateAgentInput) => api.createAgent(input));
}

export function useUpdateAgentMutation(api: ApiClient, wsId: string) {
  return useAgentWrite(wsId, ({ id, input }: { id: string; input: UpdateAgentInput }) => api.updateAgent(id, input));
}

export function useRollbackAgentPromptMutation(api: ApiClient, wsId: string) {
  return useAgentWrite(wsId, ({ id, revision }: { id: string; revision: number }) =>
    api.rollbackAgentPrompt(id, revision, { workspaceId: wsId }));
}

export function useArchiveAgentMutation(api: ApiClient, wsId: string) {
  return useAgentWrite(wsId, (id: string) => api.archiveAgent(id));
}

export function useRestoreAgentMutation(api: ApiClient, wsId: string) {
  return useAgentWrite(wsId, (id: string) => api.restoreAgent(id));
}

export function useGenerateAgentDraftMutation(api: ApiClient) {
  return useMutation({ mutationFn: (input: GenerateAgentDraftInput) => api.generateAgentDraft(input) });
}

export function useSmokeTestAgentMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (agentId: string) => api.smokeTestAgent(agentId, { workspaceId: wsId }),
    onSuccess: async () => {
      await Promise.all([
        invalidateWithFreshRead(client, { queryKey: workPrefixes.chats(wsId) }),
        invalidateWithFreshRead(client, { queryKey: workKeys.agentWorkload(wsId), exact: true }),
      ]);
    },
  });
}
