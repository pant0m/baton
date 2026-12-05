import {
  agentsQueryOptions, encodeActorKey, squadsQueryOptions,
  type Agent, type AgentWorkload, type AssigneePick, type Member, type Squad,
} from "@baton/core";
import { useQuery } from "@tanstack/react-query";
import { t } from "../i18n";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { workloadOptionLabel } from "./agent-workload";
import { findById, findMember } from "./actor-directory";

export function useWorkspaceAgents(enabled = true) {
  const api = useApi();
  const { id } = useWorkspace();
  return useQuery({ ...agentsQueryOptions(api, id, { includeArchived: true }), enabled });
}

export function useWorkspaceSquads(enabled = true) {
  const api = useApi();
  const { id } = useWorkspace();
  const guest = useIsGuest();
  return useQuery({ ...squadsQueryOptions(api, id, { includeArchived: true }), enabled: enabled && !guest });
}

/** The agents or squads a member may hand work to; a guest hands work to people only. */
export function useAssignable<T>(items: readonly T[] | undefined): readonly T[] | undefined {
  return useIsGuest() ? [] : items;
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

const MAX_RECENT_ACTOR_OPTIONS = 5;

export function ActorOptions({ members, agents, squads, workload, showEmail = false, recentPicks }: {
  members?: readonly Member[];
  agents?: readonly Agent[];
  squads?: readonly Squad[];
  workload?: ReadonlyMap<string, AgentWorkload>;
  showEmail?: boolean;
  recentPicks?: readonly AssigneePick[];
}) {
  const guest = useIsGuest();
  const active = guest ? [] : agents?.filter(agent => agent.archivedAt === null);
  const activeSquads = guest ? [] : squads?.filter(squad => isSquadSelectable(squad, agents));
  const recentOptions: { key: string; label: string }[] = [];
  if (recentPicks?.length) {
    const seen = new Set<string>();
    for (const pick of recentPicks) {
      if (recentOptions.length >= MAX_RECENT_ACTOR_OPTIONS) break;
      const key = encodeActorKey(pick.type, pick.id);
      if (seen.has(key)) continue;
      if (pick.type === "member") {
        const member = findMember(members, pick.id);
        if (!member) continue;
        seen.add(key);
        recentOptions.push({
          key,
          label: showEmail ? `${member.name} · ${member.email}` : member.name,
        });
      } else if (pick.type === "agent") {
        const agent = findById(agents, pick.id);
        if (!agent || agent.archivedAt !== null) continue;
        seen.add(key);
        recentOptions.push({
          key,
          label: workloadOptionLabel(agent.name, workload?.get(agent.id)),
        });
      } else if (pick.type === "squad") {
        const squad = findById(squads, pick.id);
        if (!squad || !isSquadSelectable(squad, agents)) continue;
        seen.add(key);
        recentOptions.push({
          key,
          label: t("squadOptionLabel", { name: squad.name }),
        });
      }
    }
  }
  return <>
    {recentOptions.length > 0 && <optgroup label={t("actorGroupRecent")}>
      {recentOptions.map(option => <option key={option.key} value={option.key}>{option.label}</option>)}
    </optgroup>}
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
