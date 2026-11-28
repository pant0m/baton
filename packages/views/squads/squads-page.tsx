"use client";

import { membersQueryOptions, paths, squadsQueryOptions, type Agent, type Member, type Runtime, type Squad, type SquadMode } from "@baton/core";
import { Avatar, AvatarGroup, Badge, Button, EmptyState, LeadBadgeIcon, SegmentedControl, StatusDot, TeamIcon } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { agentName, useWorkspaceAgents } from "../agents/actor-options";
import { WorkforceHeader } from "../agents/workforce-header";
import { formatSquads, tSquads } from "../i18n/zh-squads";
import { memberName } from "../issues/issue-display";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useRuntimes } from "../runtimes/runtime-display";
import { LoadFeedback } from "../settings/settings-controls";
import { canManageSquads, SquadForm, squadModeLabel } from "./squad-form";

type ModeFilter = "all" | SquadMode;

function memberBreakdown(squad: Squad): string {
  const agents = squad.members.filter(item => item.memberType === "agent").length;
  const humans = squad.members.filter(item => item.memberType === "member").length;
  if (agents > 0 && humans > 0) return formatSquads("squadMemberBreakdown", { agents, members: humans });
  if (agents > 0) return formatSquads("squadMemberAgentsOnly", { agents });
  if (humans > 0) return formatSquads("squadMemberHumansOnly", { members: humans });
  return formatSquads("squadMemberCount", { count: squad.members.length });
}

export function SquadsPage() {
  const workspace = useWorkspace();
  const api = useApi();
  const { push } = useNavigation();
  const squadsQuery = useQuery(squadsQueryOptions(api, workspace.id, { includeArchived: true }));
  const agentsQuery = useWorkspaceAgents();
  const runtimesQuery = useRuntimes();
  const membersQuery = useQuery(membersQueryOptions(api, workspace.id));
  const [archived, setArchived] = useState(false);
  const [modeFilter, setModeFilter] = useState<ModeFilter>("all");
  const [creating, setCreating] = useState(false);
  const canManage = canManageSquads(workspace.role);

  const agents = agentsQuery.data?.agents;
  const runtimes = runtimesQuery.data?.runtimes;
  const members = membersQuery.data?.members;
  const allSquads = squadsQuery.data?.squads;
  const activeCount = allSquads?.filter(squad => !squad.archivedAt).length;
  const archivedCount = allSquads?.filter(squad => Boolean(squad.archivedAt)).length;
  const byArchive = allSquads?.filter(squad => Boolean(squad.archivedAt) === archived);
  const squads = byArchive?.filter(squad => modeFilter === "all" || squad.mode === modeFilter);
  // The empty state carries the create action itself, so the header must not render a second one.
  const emptyStateCreates = canManage && squads?.length === 0 && !archived && modeFilter === "all";
  const createButton = <Button onClick={() => setCreating(true)}>{tSquads("squadCreate")}</Button>;

  return (
    <section className="mx-auto grid max-w-5xl gap-6">
      <WorkforceHeader
        activeTab="squads"
        actions={canManage && !emptyStateCreates && createButton}
      />

      <div className="flex flex-wrap items-center justify-between gap-3">
        <SegmentedControl
          label={tSquads("squadFilter")}
          value={archived ? "archived" : "active"}
          onChange={value => setArchived(value === "archived")}
          options={[
            { value: "active", label: tSquads("squadActive"), count: activeCount },
            { value: "archived", label: tSquads("squadArchived"), count: archivedCount },
          ]}
        />
        <SegmentedControl
          label={tSquads("squadModeFilter")}
          value={modeFilter}
          onChange={setModeFilter}
          size="sm"
          options={[
            { value: "all", label: tSquads("squadModeAll") },
            { value: "leader_dispatch", label: tSquads("squadModeLeaderDispatch") },
            { value: "direct_handoff", label: tSquads("squadModeDirectHandoff") },
          ]}
        />
      </div>

      <LoadFeedback queries={[squadsQuery, ...(agentsQuery.isError ? [agentsQuery] : [])]} />

      {squads?.length === 0 && (
        <EmptyState
          icon={<TeamIcon />}
          title={modeFilter !== "all"
            ? tSquads("squadFilteredEmpty")
            : tSquads(archived ? "squadArchivedEmpty" : "squadActiveEmpty")}
          action={emptyStateCreates ? createButton : undefined}
        />
      )}

      {!!squads?.length && (
        <ul className="grid gap-4 md:grid-cols-2">
          {squads.map(squad => (
            <li key={squad.id} className="min-w-0">
              <SquadCard
                squad={squad}
                slug={workspace.slug}
                agents={agents}
                members={members}
                membersTruncated={membersQuery.data?.truncated}
                runtimes={runtimes}
              />
            </li>
          ))}
        </ul>
      )}

      {canManage && creating && (
        <SquadForm agents={agents ?? []} members={members ?? []}
          membersTruncated={membersQuery.data?.truncated}
          onClose={() => setCreating(false)}
          onSaved={saved => push(paths.squad(workspace.slug, saved.id))} />
      )}
    </section>
  );
}

function SquadCard({ squad, slug, agents, members, membersTruncated, runtimes }: {
  squad: Squad;
  slug: string;
  agents?: readonly Agent[];
  members?: readonly Member[];
  membersTruncated?: boolean;
  runtimes?: readonly Runtime[];
}) {
  const leader = agents?.find(agent => agent.id === squad.leaderAgentId);
  const leaderDisplay = agentName(squad.leaderAgentId, agents);
  const leaderArchived = Boolean(leader?.archivedAt);
  const leaderRuntime = leader?.runtimeId ? runtimes?.find(rt => rt.id === leader.runtimeId) : undefined;
  const leaderDotTone = leaderArchived ? "warning" : leaderRuntime?.online ? "online" : "offline";

  const avatarItems = squad.members.map(item => ({
    key: `${item.memberType}:${item.memberId}`,
    name: item.memberType === "agent"
      ? agentName(item.memberId, agents)
      : item.memberType === "member"
        ? memberName(item.memberId, members, membersTruncated)
        : item.memberId,
    kind: item.memberType === "agent" ? ("agent" as const) : ("member" as const),
  }));

  return (
    <article className="relative flex h-full flex-col gap-3 rounded-panel border border-divider bg-surface p-5 shadow-(--shadow-card) transition-colors hover:border-border-strong">
      <div className="flex items-start gap-3">
        <Avatar name={squad.name} kind="squad" size="md" />
        <div className="grid min-w-0 flex-1 gap-1.5">
          <div className="flex flex-wrap items-center gap-2">
            <NavigationLink
              href={paths.squad(slug, squad.id)}
              className="font-semibold text-ink no-underline! after:absolute after:inset-0 after:rounded-panel hover:text-action wrap-anywhere"
            >
              {squad.name}
            </NavigationLink>
            <Badge tone={squad.mode === "direct_handoff" ? "success" : "info"}>
              {squadModeLabel(squad.mode)}
            </Badge>
            {squad.archivedAt && <Badge tone="neutral">{tSquads("squadArchived")}</Badge>}
            {!squad.archivedAt && leaderArchived && <Badge tone="warning">{tSquads("squadLeaderArchivedTag")}</Badge>}
          </div>
          {squad.description && (
            <p className="line-clamp-2 text-caption text-muted wrap-anywhere">{squad.description}</p>
          )}
        </div>
      </div>

      <div className="mt-auto flex flex-wrap items-center justify-between gap-3 border-t border-divider pt-3 text-caption">
        <div className="flex min-w-0 items-center gap-2">
          <span className="inline-flex items-center gap-1 text-muted">
            <LeadBadgeIcon />
            <span>{tSquads("squadLeader")}</span>
          </span>
          <span className="inline-flex min-w-0 items-center gap-1.5 rounded-full bg-surface-subtle px-2 py-0.5 font-medium text-ink">
            <StatusDot tone={leaderDotTone} />
            <span className="truncate">{leaderDisplay}</span>
          </span>
        </div>

        <div className="flex items-center gap-2.5">
          {avatarItems.length > 0 && <AvatarGroup items={avatarItems} max={4} size="xs" />}
          <span className="text-muted tabular-nums whitespace-nowrap" title={memberBreakdown(squad)}>
            {formatSquads("squadMemberCount", { count: squad.members.length })}
          </span>
        </div>
      </div>
    </article>
  );
}
