import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient, WriteScope } from "../api/client";
import { workPrefixes } from "../workspace/work-keys";
import type { MessagingChannelProvider, UpsertMessagingChannelInput } from "./schema";

export function startWeixinQR(client: ApiClient, agentId: string, scope?: WriteScope) {
  return client.startWeixinQR(agentId, scope);
}

export function upsertAgentMessagingChannel(
  client: ApiClient,
  agentId: string,
  provider: MessagingChannelProvider,
  body: UpsertMessagingChannelInput,
  scope?: WriteScope,
) {
  return client.upsertAgentMessagingChannel(agentId, provider, body, scope);
}

export function deleteMessagingChannel(client: ApiClient, id: string, scope?: WriteScope) {
  return client.deleteMessagingChannel(id, scope);
}

export function useStartWeixinQRMutation(api: ApiClient, wsId?: string) {
  return useMutation({
    mutationFn: (agentId: string) =>
      startWeixinQR(api, agentId, wsId === undefined ? undefined : { workspaceId: wsId }),
  });
}

export function useUpsertAgentMessagingChannelMutation(api: ApiClient, wsId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({
      agentId,
      provider,
      body,
    }: {
      agentId: string;
      provider: MessagingChannelProvider;
      body: UpsertMessagingChannelInput;
    }) => upsertAgentMessagingChannel(api, agentId, provider, body, { workspaceId: wsId }),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: workPrefixes.messagingChannels(wsId) }),
  });
}

export function useDeleteMessagingChannelMutation(api: ApiClient, wsId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => deleteMessagingChannel(api, id, { workspaceId: wsId }),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: workPrefixes.messagingChannels(wsId) }),
  });
}
