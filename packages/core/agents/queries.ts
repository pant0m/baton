import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";
import type { ListAgentsInput } from "./schema";

export function agentsQueryOptions(api: ApiClient, wsId: string, options: ListAgentsInput = {}) {
  return queryOptions({ queryKey: workKeys.agents(wsId, options.includeArchived), queryFn: ({ signal }) => api.listAgents(options, { workspaceId: wsId, signal }) });
}

export function agentQueryOptions(api: ApiClient, wsId: string, id: string) {
  return queryOptions({ queryKey: workKeys.agent(wsId, id), queryFn: ({ signal }) => api.getAgent(id, { workspaceId: wsId, signal }) });
}

export function agentWorkloadQueryOptions(api: ApiClient, wsId: string) {
  return queryOptions({
    queryKey: workKeys.agentWorkload(wsId),
    queryFn: ({ signal }) => api.getAgentWorkload({ workspaceId: wsId, signal }),
  });
}

export function agentPromptRevisionsQueryOptions(api: ApiClient, wsId: string, agentId: string) {
  return queryOptions({
    queryKey: workKeys.agentPromptRevisions(wsId, agentId),
    queryFn: ({ signal }) => api.listAgentPromptRevisions(agentId, { workspaceId: wsId, signal }),
  });
}

/** A revision never changes once written, so its snapshot stays fresh. */
export function agentPromptRevisionQueryOptions(api: ApiClient, wsId: string, agentId: string, revision: number) {
  return queryOptions({
    queryKey: workKeys.agentPromptRevision(wsId, agentId, revision),
    queryFn: ({ signal }) => api.getAgentPromptRevision(agentId, revision, { workspaceId: wsId, signal }),
    staleTime: Infinity,
  });
}
