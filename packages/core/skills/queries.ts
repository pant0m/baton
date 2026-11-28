import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";

export function skillsQueryOptions(api: ApiClient, wsId: string) {
  return queryOptions({ queryKey: workKeys.skills(wsId), queryFn: ({ signal }) => api.listSkills({ workspaceId: wsId, signal }) });
}

export function skillQueryOptions(api: ApiClient, wsId: string, id: string) {
  return queryOptions({ queryKey: workKeys.skill(wsId, id), queryFn: ({ signal }) => api.getSkill(id, { workspaceId: wsId, signal }) });
}

export function agentSkillsQueryOptions(api: ApiClient, wsId: string, agentId: string) {
  return queryOptions({ queryKey: workKeys.agentSkills(wsId, agentId), queryFn: ({ signal }) => api.listAgentSkills(agentId, { workspaceId: wsId, signal }) });
}
