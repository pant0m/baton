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
