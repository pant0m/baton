"use client";

import { membersQueryOptions, paths, squadsQueryOptions } from "@baton/core";
import { Badge, Button } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { agentName, useWorkspaceAgents } from "../agents/actor-options";
import { formatSquads, tSquads } from "../i18n/zh-squads";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { LoadFeedback } from "../settings/settings-controls";
import { canManageSquads, SquadForm, squadModeLabel } from "./squad-form";

export function SquadsPage() {
  const workspace = useWorkspace();
  const api = useApi();
  const { push } = useNavigation();
  const squadsQuery = useQuery(squadsQueryOptions(api, workspace.id, { includeArchived: true }));
  const agentsQuery = useWorkspaceAgents();
  const [archived, setArchived] = useState(false);
  const [creating, setCreating] = useState(false);
  const membersQuery = useQuery({ ...membersQueryOptions(api, workspace.id), enabled: creating });
  const canManage = canManageSquads(workspace.role);
  const agents = agentsQuery.data?.agents;
  const squads = squadsQuery.data?.squads.filter(squad => Boolean(squad.archivedAt) === archived);

  return (
    <section className="mx-auto grid max-w-5xl gap-6">
      <header className="flex flex-wrap items-start justify-between gap-4">
        <h1 className="text-title font-semibold tracking-tight">{tSquads("squads")}</h1>
        {canManage && <Button onClick={() => setCreating(true)}>{tSquads("squadCreate")}</Button>}
      </header>
      <div role="group" aria-label={tSquads("squadFilter")} className="flex flex-wrap gap-2">
        <Button variant={archived ? "ghost" : "primary"} aria-pressed={!archived}
          onClick={() => setArchived(false)}>{tSquads("squadActive")}</Button>
        <Button variant={archived ? "primary" : "ghost"} aria-pressed={archived}
          onClick={() => setArchived(true)}>{tSquads("squadArchived")}</Button>
      </div>
      <LoadFeedback queries={[squadsQuery, ...(agentsQuery.isError ? [agentsQuery] : [])]} />
      {squads?.length === 0 && (
        <p className="rounded-panel border border-divider bg-surface p-6 text-muted">
          {tSquads(archived ? "squadArchivedEmpty" : "squadActiveEmpty")}
        </p>
      )}
      {!!squads?.length && (
        <div className="overflow-x-auto rounded-panel border border-divider bg-surface">
          <table className="w-full text-left">
            <thead className="border-b border-divider text-caption text-muted">
              <tr>
                {(["squadName", "squadMode", "squadLeader", "squadMembers"] as const).map(key => (
                  <th key={key} scope="col" className="px-4 py-3 font-medium whitespace-nowrap">{tSquads(key)}</th>
                ))}
              </tr>
            </thead>
            <tbody className="divide-y divide-divider">
              {squads.map(squad => (
                <tr key={squad.id}>
                  <th scope="row" className="min-w-44 px-4 py-3 font-medium">
                    <div className="flex flex-wrap items-center gap-2">
                      <NavigationLink className="wrap-anywhere" href={paths.squad(workspace.slug, squad.id)}>
                        {squad.name}
                      </NavigationLink>
                      {squad.archivedAt && <Badge>{tSquads("squadArchived")}</Badge>}
                    </div>
                    {squad.description && (
                      <p className="mt-1 text-caption font-normal text-muted wrap-anywhere">{squad.description}</p>
                    )}
                  </th>
                  <td className="px-4 py-3 whitespace-nowrap">
                    <Badge>{squadModeLabel(squad.mode)}</Badge>
                  </td>
                  <td className="px-4 py-3 wrap-anywhere">{agentName(squad.leaderAgentId, agents)}</td>
                  <td className="px-4 py-3 tabular-nums whitespace-nowrap">
                    {formatSquads("squadMemberCount", { count: squad.members.length })}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {canManage && creating && (
        <SquadForm agents={agents ?? []} members={membersQuery.data?.members ?? []}
          membersTruncated={membersQuery.data?.truncated}
          onClose={() => setCreating(false)}
          onSaved={saved => push(paths.squad(workspace.slug, saved.id))} />
      )}
    </section>
  );
}
