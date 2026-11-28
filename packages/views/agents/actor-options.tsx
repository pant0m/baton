import { agentsQueryOptions, squadsQueryOptions, type Agent, type AgentWorkload, type Member, type Squad } from "@baton/core";
import { useQuery } from "@tanstack/react-query";
import { format, t } from "../i18n";
import { formatSquads, tSquads } from "../i18n/zh-squads";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { workloadOptionLabel } from "./agent-workload";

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
  const leader = agents.find(agent => agent.id === squad.leaderAgentId);
  return leader ? leader.archivedAt === null : agents.length === 0;
}

export function agentName(id: string | null, agents?: readonly Agent[]) {
  const agent = agents?.find(item => item.id === id);
  if (!agent) return t("issueAgentUnavailable");
  return agent.archivedAt !== null ? format(t("agentArchivedName"), { name: agent.name }) : agent.name;
}

export function squadName(id: string | null, squads?: readonly Squad[], agents?: readonly Agent[]) {
  const squad = squads?.find(item => item.id === id);
  if (!squad) return tSquads("squadUnavailable");
  if (squad.archivedAt !== null) return formatSquads("squadArchivedName", { name: squad.name });
  const leader = agents?.find(agent => agent.id === squad.leaderAgentId);
  if (leader && leader.archivedAt !== null) return formatSquads("squadLeaderInactiveName", { name: squad.name });
  return formatSquads("squadOptionLabel", { name: squad.name });
}

export function actorOption(actor: { type: string; id: string | null } | null) {
  return actor?.id ? `${actor.type}:${actor.id}` : "";
}

export function selectableActor(value: string): { type: "member" | "agent" | "squad"; id: string } | null {
  const separator = value.indexOf(":");
  if (separator === -1) return null;
  const type = value.slice(0, separator);
  const id = value.slice(separator + 1);
  return id && (type === "member" || type === "agent" || type === "squad") ? { type, id } : null;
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
      {members.map(member => <option key={member.userId} value={`member:${member.userId}`}>
        {showEmail ? `${member.name} · ${member.email}` : member.name}
      </option>)}
    </optgroup>}
    {!!active?.length && <optgroup label={t("agents")}>
      {active.map(agent => <option key={agent.id} value={`agent:${agent.id}`}>{workloadOptionLabel(agent.name, workload?.get(agent.id))}</option>)}
    </optgroup>}
    {!!activeSquads?.length && <optgroup label={tSquads("actorSquads")}>
      {activeSquads.map(squad => <option key={squad.id} value={`squad:${squad.id}`}>
        {formatSquads("squadOptionLabel", { name: squad.name })}
      </option>)}
    </optgroup>}
  </>;
}
