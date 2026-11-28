import { agentsQueryOptions, encodeActorKey, squadsQueryOptions, type Agent, type AgentWorkload, type Member, type Squad } from "@baton/core";
import { useQuery } from "@tanstack/react-query";
import { t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { workloadOptionLabel } from "./agent-workload";
import { findById } from "../shared/actor-directory";

export function useWorkspaceAgents(enabled = true) {
  const api = useApi();
  const { id } = useWorkspace();
  return useQuery({ ...agentsQueryOptions(api, id, { includeArchived: true }), enabled });
}

export function useWorkspaceSquads(enabled = true) {
  const api = useApi();
  const { id } = useWorkspace();
  return useQuery({ ...squadsQueryOptions(api, id, { includeArchived: true }), enabled });
}

export function isSquadSelectable(squad: Squad, agents?: readonly Agent[]): boolean {
  if (squad.archivedAt !== null) return false;
  if (!agents) return true;
  const leader = findById(agents, squad.leaderAgentId);
  return leader ? leader.archivedAt === null : agents.length === 0;
}

export function agentName(id: string | null, agents?: readonly Agent[]) {
  const agent = findById(agents, id);
  if (!agent) return t("issueAgentUnavailable");
  return agent.archivedAt !== null ? t("agentArchivedName", { name: agent.name }) : agent.name;
}

export function squadName(id: string | null, squads?: readonly Squad[], agents?: readonly Agent[]) {
  const squad = findById(squads, id);
  if (!squad) return t("squadUnavailable");
  if (squad.archivedAt !== null) return t("squadArchivedName", { name: squad.name });
  const leader = findById(agents, squad.leaderAgentId);
  if (leader && leader.archivedAt !== null) return t("squadLeaderInactiveName", { name: squad.name });
  return t("squadOptionLabel", { name: squad.name });
}

export function ActorOptions({ members, agents, squads, workload, showEmail = false }: {
  members?: readonly Member[];
  agents?: readonly Agent[];
  squads?: readonly Squad[];
  workload?: ReadonlyMap<string, AgentWorkload>;
  showEmail?: boolean;
}) {
  const active = agents?.filter(agent => agent.archivedAt === null);
  const activeSquads = squads?.filter(squad => isSquadSelectable(squad, agents));
  return <>
    {!!members?.length && <optgroup label={t("actorMembers")}>
      {members.map(member => <option key={member.userId} value={encodeActorKey("member", member.userId)}>
        {showEmail ? `${member.name} · ${member.email}` : member.name}
      </option>)}
    </optgroup>}
    {!!active?.length && <optgroup label={t("agents")}>
      {active.map(agent => <option key={agent.id} value={encodeActorKey("agent", agent.id)}>{workloadOptionLabel(agent.name, workload?.get(agent.id))}</option>)}
    </optgroup>}
    {!!activeSquads?.length && <optgroup label={t("actorSquads")}>
      {activeSquads.map(squad => <option key={squad.id} value={encodeActorKey("squad", squad.id)}>
        {t("squadOptionLabel", { name: squad.name })}
      </option>)}
    </optgroup>}
  </>;
}
