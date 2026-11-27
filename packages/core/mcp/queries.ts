import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";

export function mcpServersQueryOptions(api: ApiClient, wsId: string) {
  return queryOptions({ queryKey: workKeys.mcpServers(wsId), queryFn: () => api.listMCPServers() });
}

export function agentMCPServersQueryOptions(api: ApiClient, wsId: string, agentId: string) {
  return queryOptions({ queryKey: workKeys.agentMCPServers(wsId, agentId), queryFn: () => api.listAgentMCPServers(agentId) });
}

export function agentPrivateMCPServersQueryOptions(api: ApiClient, wsId: string, agentId: string) {
  return queryOptions({ queryKey: workKeys.agentPrivateMCPServers(wsId, agentId), queryFn: () => api.listAgentPrivateMCPServers(agentId) });
}
