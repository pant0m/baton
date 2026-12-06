import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";

export function mcpServersQueryOptions(api: ApiClient, wsId: string) {
  return queryOptions({ queryKey: workKeys.mcpServers(wsId), queryFn: ({ signal }) => api.listMCPServers({ workspaceId: wsId, signal }) });
}

export function agentMCPServersQueryOptions(api: ApiClient, wsId: string, agentId: string) {
  return queryOptions({ queryKey: workKeys.agentMCPServers(wsId, agentId), queryFn: ({ signal }) => api.listAgentMCPServers(agentId, { workspaceId: wsId, signal }) });
}

export function agentPrivateMCPServersQueryOptions(api: ApiClient, wsId: string, agentId: string) {
  return queryOptions({ queryKey: workKeys.agentPrivateMCPServers(wsId, agentId), queryFn: ({ signal }) => api.listAgentPrivateMCPServers(agentId, { workspaceId: wsId, signal }) });
}

export function appsQueryOptions(api: ApiClient, wsId: string, userId: string) {
  return queryOptions({ queryKey: workKeys.apps(wsId, userId), queryFn: ({ signal }) => api.listApps({ workspaceId: wsId, signal }) });
}
