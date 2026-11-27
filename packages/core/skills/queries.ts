import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";

export function skillsQueryOptions(api: ApiClient, wsId: string) {
  return queryOptions({ queryKey: workKeys.skills(wsId), queryFn: () => api.listSkills() });
}

export function skillQueryOptions(api: ApiClient, wsId: string, id: string) {
  return queryOptions({ queryKey: workKeys.skill(wsId, id), queryFn: () => api.getSkill(id) });
}

export function agentSkillsQueryOptions(api: ApiClient, wsId: string, agentId: string) {
  return queryOptions({ queryKey: workKeys.agentSkills(wsId, agentId), queryFn: () => api.listAgentSkills(agentId) });
}
