import { queryOptions } from "@tanstack/react-query";
import type { ApiClient, RequestScope } from "../api/client";
import { workKeys } from "../workspace/work-keys";

export function fetchMessagingChannels(client: ApiClient, agentId?: string, scope?: RequestScope) {
  return client.listMessagingChannels(agentId, scope);
}

export function messagingChannelsQueryOptions(client: ApiClient, workspaceId: string, agentId?: string) {
  return queryOptions({
    queryKey: workKeys.messagingChannels(workspaceId, agentId),
    queryFn: ({ signal }) => fetchMessagingChannels(client, agentId, { workspaceId, signal }),
  });
}

export function pollWeixinQR(client: ApiClient, agentId: string, sessionId: string, scope?: RequestScope) {
  return client.pollWeixinQR(agentId, sessionId, scope);
}

export function messageDraftQueryOptions(client: ApiClient, workspaceId: string, userId: string, id: string) {
  return queryOptions({
    queryKey: workKeys.messageDraft(workspaceId, userId, id),
    queryFn: ({ signal }) => client.getMessageDraft(id, { workspaceId, signal }),
    staleTime: 0,
  });
}

export function messagingBindingsQueryOptions(client: ApiClient, workspaceId: string, userId: string) {
  return queryOptions({
    queryKey: workKeys.messagingBindings(workspaceId, userId),
    queryFn: ({ signal }) => client.listMessagingBindings({ workspaceId, signal }),
  });
}

export function messagingBindingPreviewQueryOptions(client: ApiClient, workspaceId: string, userId: string, code: string) {
  return queryOptions({
    queryKey: [...workKeys.messagingBindings(workspaceId, userId), "preview", code] as const,
    queryFn: ({ signal }) => client.previewMessagingBinding(code, { workspaceId, signal }),
    staleTime: 0,
  });
}
