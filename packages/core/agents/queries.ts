import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";
import type { ListAgentsInput } from "./schema";

export function agentsQueryOptions(api: ApiClient, wsId: string, options: ListAgentsInput = {}) {
  return queryOptions({ queryKey: workKeys.agents(wsId, options.includeArchived), queryFn: () => api.listAgents(options) });
}

export function agentQueryOptions(api: ApiClient, wsId: string, id: string) {
  return queryOptions({ queryKey: workKeys.agent(wsId, id), queryFn: () => api.getAgent(id) });
}
