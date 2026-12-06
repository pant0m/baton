import type { AccountScope } from "./schema";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient, WriteScope } from "../api/client";
import { invalidateWithFreshRead } from "../issues/cache";
import { workKeys, workPrefixes } from "../workspace/work-keys";
import type { CreateAgentPrivateMCPServerInput, CreateMCPServerInput, UpdateAgentPrivateMCPInput, UpdateMCPServerInput } from "./schema";

function useMCPServerWrite<TInput, TData>(wsId: string, mutationFn: (input: TInput) => Promise<TData>, affectsBindings = false) {
  const client = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: async () => {
      const invalidations = [invalidateWithFreshRead(client, { queryKey: workKeys.mcpServers(wsId), exact: true })];
      if (affectsBindings) {
        invalidations.push(invalidateWithFreshRead(
          client, { queryKey: workPrefixes.agentMCPServers(wsId) },
          { shouldRestart: query => query.getObserversCount() > 0 },
        ));
      }
      await Promise.all(invalidations);
    },
  });
}

export function startMCPOAuth(api: ApiClient, id: string, scope?: WriteScope) {
  return api.startMCPOAuth(id, scope);
}

export function disconnectMCPOAuth(api: ApiClient, id: string, scope?: WriteScope) {
  return api.disconnectMCPOAuth(id, scope);
}

export function useCreateMCPServerMutation(api: ApiClient, wsId: string) {
  return useMCPServerWrite(wsId, (input: CreateMCPServerInput) => api.createMCPServer(input));
}

export function useUpdateMCPServerMutation(api: ApiClient, wsId: string) {
  return useMCPServerWrite(wsId, ({ id, input }: { id: string; input: UpdateMCPServerInput }) => api.updateMCPServer(id, input), true);
}

export function useDeleteMCPServerMutation(api: ApiClient, wsId: string) {
  return useMCPServerWrite(wsId, (id: string) => api.deleteMCPServer(id), true);
}

export function useStartMCPOAuthMutation(api: ApiClient, wsId: string) {
  return useMCPServerWrite(wsId, (id: string) => api.startMCPOAuth(id, { workspaceId: wsId }), true);
}

export function useDisconnectMCPOAuthMutation(api: ApiClient, wsId: string) {
  return useMCPServerWrite(wsId, (id: string) => api.disconnectMCPOAuth(id, { workspaceId: wsId }), true);
}

function useAgentMCPWrite<TInput extends { agentId: string }, TData>(
  wsId: string, mutationFn: (input: TInput) => Promise<TData>, isPrivate: boolean,
) {
  const client = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: async (_, { agentId }) => {
      const key = isPrivate ? workKeys.agentPrivateMCPServers : workKeys.agentMCPServers;
      const invalidations = [invalidateWithFreshRead(client, { queryKey: key(wsId, agentId), exact: true })];
      if (!isPrivate) invalidations.push(invalidateWithFreshRead(client, { queryKey: workKeys.mcpServers(wsId), exact: true }));
      await Promise.all(invalidations);
    },
  });
}

export function useBindAgentMCPMutation(api: ApiClient, wsId: string) {
  return useAgentMCPWrite(wsId, ({ agentId, mcpServerId, enabled, accountScope }: { agentId: string; mcpServerId: string; enabled: boolean; accountScope?: AccountScope }) =>
    api.bindAgentMCP(agentId, mcpServerId, enabled, accountScope), false);
}

export function useUnbindAgentMCPMutation(api: ApiClient, wsId: string) {
  return useAgentMCPWrite(wsId, ({ agentId, mcpServerId }: { agentId: string; mcpServerId: string }) =>
    api.unbindAgentMCP(agentId, mcpServerId), false);
}

export function useCreateAgentPrivateMCPMutation(api: ApiClient, wsId: string) {
  return useAgentMCPWrite(wsId, ({ agentId, input }: { agentId: string; input: CreateAgentPrivateMCPServerInput }) =>
    api.createAgentPrivateMCP(agentId, input), true);
}

export function useUpdateAgentPrivateMCPMutation(api: ApiClient, wsId: string) {
  return useAgentMCPWrite(wsId, ({ agentId, id, input }: { agentId: string; id: string; input: UpdateAgentPrivateMCPInput }) =>
    api.updateAgentPrivateMCP(agentId, id, input), true);
}

export function useDeleteAgentPrivateMCPMutation(api: ApiClient, wsId: string) {
  return useAgentMCPWrite(wsId, ({ agentId, id }: { agentId: string; id: string }) =>
    api.deleteAgentPrivateMCP(agentId, id), true);
}
