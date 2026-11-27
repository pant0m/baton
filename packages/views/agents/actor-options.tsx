import { agentsQueryOptions, type Agent, type Member } from "@baton/core";
import { useQuery } from "@tanstack/react-query";
import { format, t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";

export function useWorkspaceAgents(enabled = true) {
  const api = useApi();
  const { id } = useWorkspace();
  return useQuery({ ...agentsQueryOptions(api, id, { includeArchived: true }), enabled });
}

export function agentName(id: string | null, agents?: readonly Agent[]) {
  const agent = agents?.find(item => item.id === id);
  if (!agent) return t("issueAgentUnavailable");
  return agent.archivedAt !== null ? format(t("agentArchivedName"), { name: agent.name }) : agent.name;
}

export function actorOption(actor: { type: string; id: string | null } | null) {
  return actor?.id ? `${actor.type}:${actor.id}` : "";
}

export function selectableActor(value: string): { type: "member" | "agent"; id: string } | null {
  const separator = value.indexOf(":");
  if (separator === -1) return null;
  const type = value.slice(0, separator);
  const id = value.slice(separator + 1);
  return id && (type === "member" || type === "agent") ? { type, id } : null;
}

export function ActorOptions({ members, agents, showEmail = false }: {
  members?: readonly Member[];
  agents?: readonly Agent[];
  showEmail?: boolean;
}) {
  const active = agents?.filter(agent => agent.archivedAt === null);
  return <>
    {!!members?.length && <optgroup label={t("actorMembers")}>
      {members.map(member => <option key={member.userId} value={`member:${member.userId}`}>
        {showEmail ? `${member.name} · ${member.email}` : member.name}
      </option>)}
    </optgroup>}
    {!!active?.length && <optgroup label={t("agents")}>
      {active.map(agent => <option key={agent.id} value={`agent:${agent.id}`}>{agent.name}</option>)}
    </optgroup>}
  </>;
}
