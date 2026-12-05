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

export function skillRevisionsQueryOptions(api: ApiClient, wsId: string, skillId: string) {
  return queryOptions({
    queryKey: workKeys.skillRevisions(wsId, skillId),
    queryFn: ({ signal }) => api.listSkillRevisions(skillId, { workspaceId: wsId, signal }),
  });
}

/** A revision never changes once written, so its snapshot stays fresh. */
export function skillRevisionQueryOptions(api: ApiClient, wsId: string, skillId: string, revision: number) {
  return queryOptions({
    queryKey: workKeys.skillRevision(wsId, skillId, revision),
    queryFn: ({ signal }) => api.getSkillRevision(skillId, revision, { workspaceId: wsId, signal }),
    staleTime: Infinity,
  });
}
