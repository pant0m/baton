"use client";

import {
  ApiError, membersQueryOptions, paths, squadQueryOptions, useArchiveSquadMutation,
  type Agent, type Member, type Squad, type SquadArchiveResult,
} from "@baton/core";
import { Badge, Button, Callout, ConfirmDialog } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import { agentName, useWorkspaceAgents } from "../agents/actor-options";
import { t } from "../i18n";
import { formatSquads, tSquads } from "../i18n/zh-squads";
import { memberName } from "../issues/issue-display";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { RuntimeTimestamp } from "../runtimes/runtime-display";
import { LoadFeedback } from "../settings/settings-controls";
import { canManageSquads, squadErrorMessage, SquadForm, squadModeDescription, squadModeLabel } from "./squad-form";

type ArchiveFeedback = SquadArchiveResult & { leaderWasActive: boolean };

export function SquadDetailPage({ id }: { id: string }) {
  const workspace = useWorkspace();
  const api = useApi();
  const squad = useQuery(squadQueryOptions(api, workspace.id, id));
  const agents = useWorkspaceAgents();
  const members = useQuery(membersQueryOptions(api, workspace.id));
  const notFound = squad.error instanceof ApiError && squad.error.status === 404;

  return (
    <section className="mx-auto grid max-w-5xl gap-6">
      <div className="justify-self-start">
        <NavigationLink href={paths.squads(workspace.slug)}>{tSquads("squadBackToList")}</NavigationLink>
      </div>
      {notFound ? (
        <h1 className="text-title font-semibold tracking-tight">{tSquads("squadNotFound")}</h1>
      ) : (
        <>
          {!squad.data && <h1 className="text-title font-semibold tracking-tight">{tSquads("squads")}</h1>}
          <LoadFeedback queries={[squad, ...(agents.isError ? [agents] : []), ...(members.isError ? [members] : [])]} />
          {squad.data && (
            <SquadDetail key={squad.data.id} squad={squad.data} agents={agents.data?.agents}
              members={members.data?.members} membersTruncated={members.data?.truncated} />
          )}
        </>
      )}
    </section>
  );
}

function SquadDetail({ squad, agents, members, membersTruncated }: {
  squad: Squad;
  agents?: readonly Agent[];
  members?: readonly Member[];
  membersTruncated?: boolean;
}) {
  const workspace = useWorkspace();
  const api = useApi();
  const canManage = canManageSquads(workspace.role);
  const archive = useArchiveSquadMutation(api, workspace.id);
  const [confirmArchive, setConfirmArchive] = useState(false);
  const [archiveFeedback, setArchiveFeedback] = useState<ArchiveFeedback>();

  const leader = agents?.find(agent => agent.id === squad.leaderAgentId);
  const leaderActive = leader ? leader.archivedAt === null : true;
  const leaderDisplay = agentName(squad.leaderAgentId, agents);

  function closeConfirmation() {
    archive.reset();
    setConfirmArchive(false);
  }

  return (
    <>
      <header className="grid gap-3">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="flex flex-wrap items-center gap-2">
            <h1 className="text-title font-semibold tracking-tight wrap-anywhere">{squad.name}</h1>
            <Badge>{squadModeLabel(squad.mode)}</Badge>
            {squad.archivedAt && <Badge>{tSquads("squadArchived")}</Badge>}
          </div>
          {canManage && !squad.archivedAt && (
            <Button variant="ghost" onClick={() => setConfirmArchive(true)}>{tSquads("squadArchive")}</Button>
          )}
        </div>
        {squad.description && <p className="max-w-prose whitespace-pre-wrap wrap-anywhere">{squad.description}</p>}
        <dl className="flex flex-wrap gap-x-8 gap-y-3">
          <Detail label={tSquads("squadMode")}>{squadModeLabel(squad.mode)}</Detail>
          <Detail label={tSquads("squadLeader")}>{leaderDisplay}</Detail>
          <Detail label={tSquads("squadMembers")}>{formatSquads("squadMemberCount", { count: squad.members.length })}</Detail>
          <Detail label={tSquads("squadCreatedAt")}><RuntimeTimestamp value={squad.createdAt} /></Detail>
          <Detail label={tSquads("squadUpdatedAt")}><RuntimeTimestamp value={squad.updatedAt} /></Detail>
          {squad.archivedAt && <Detail label={tSquads("squadArchivedAt")}><RuntimeTimestamp value={squad.archivedAt} /></Detail>}
        </dl>
      </header>
      {archiveFeedback && (
        <Callout tone="info" role="status">
          {formatSquads(archiveFeedback.leaderWasActive ? "squadArchiveSuccess" : "squadArchiveSuccessCleared", {
            issues: archiveFeedback.transferredIssues,
            steps: archiveFeedback.transferredWorkflowSteps,
          })}
        </Callout>
      )}
      {canManage && !squad.archivedAt ? (
        <SquadForm inline squad={squad} agents={agents ?? []} members={members ?? []} membersTruncated={membersTruncated} />
      ) : (
        <ReadonlySquadBody squad={squad} agents={agents} members={members} membersTruncated={membersTruncated} />
      )}
      {canManage && !squad.archivedAt && confirmArchive && (
        <ConfirmDialog title={tSquads("squadConfirmArchive")} cancelLabel={t("cancel")} pending={archive.isPending}
          error={archive.isError ? squadErrorMessage(archive.error) : undefined}
          onClose={closeConfirmation}
          onConfirm={() => archive.mutate(squad.id, {
            onSuccess: result => {
              setArchiveFeedback({ ...result, leaderWasActive: leaderActive });
              closeConfirmation();
            },
          })}>
          <div className="grid gap-2 text-muted">
            <p className="font-medium text-ink">{tSquads("squadArchiveIrreversible")}</p>
            <p>{leaderActive
              ? formatSquads("squadArchiveTransferLeader", { leader: leaderDisplay })
              : tSquads("squadArchiveTransferClear")}
            </p>
          </div>
        </ConfirmDialog>
      )}
    </>
  );
}

function ReadonlySquadBody({ squad, agents, members, membersTruncated }: {
  squad: Squad;
  agents?: readonly Agent[];
  members?: readonly Member[];
  membersTruncated?: boolean;
}) {
  const modeDesc = squadModeDescription(squad.mode);
  return (
    <>
      {modeDesc && (
        <section className="grid gap-2 rounded-panel border border-divider bg-surface p-4">
          <h2 className="text-heading font-semibold">{tSquads("squadMode")}</h2>
          <p className="max-w-prose text-muted">{modeDesc}</p>
          {squad.mode === "direct_handoff" && <p className="text-caption text-muted">{tSquads("squadCapRulesHint")}</p>}
        </section>
      )}
      <section className="grid gap-3 rounded-panel border border-divider bg-surface p-4">
        <h2 className="text-heading font-semibold">{tSquads("squadInstructions")}</h2>
        <p className="max-w-prose whitespace-pre-wrap wrap-anywhere">{squad.instructions || tSquads("squadNone")}</p>
      </section>
      <section className="grid gap-3 rounded-panel border border-divider bg-surface p-4">
        <h2 className="text-heading font-semibold">{tSquads("squadMembers")}</h2>
        {squad.members.length === 0 ? (
          <p className="text-muted">{tSquads("squadMemberEmpty")}</p>
        ) : (
          <ul className="divide-y divide-divider">
            {squad.members.map(item => {
              const isLeader = item.isLeader || (item.memberType === "agent" && item.memberId === squad.leaderAgentId);
              const name = item.memberType === "agent"
                ? agentName(item.memberId, agents)
                : item.memberType === "member"
                  ? memberName(item.memberId, members, membersTruncated)
                  : item.memberId;
              const typeLabel = item.memberType === "agent"
                ? tSquads("squadMemberTypeAgent")
                : item.memberType === "member"
                  ? tSquads("squadMemberTypeMember")
                  : tSquads("squadMemberTypeUnknown");
              return (
                <li key={`${item.memberType}:${item.memberId}`} className="grid gap-1 py-3 first:pt-0 last:pb-0">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-medium wrap-anywhere">{name}</span>
                    <Badge>{typeLabel}</Badge>
                    {isLeader && <Badge>{tSquads("squadLeaderBadge")}</Badge>}
                  </div>
                  {item.role && <p className="text-caption text-muted wrap-anywhere">{item.role}</p>}
                </li>
              );
            })}
          </ul>
        )}
      </section>
    </>
  );
}

function Detail({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="min-w-0">
      <dt className="text-caption text-muted">{label}</dt>
      <dd className="wrap-anywhere">{children}</dd>
    </div>
  );
}
