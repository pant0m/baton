"use client";

import {
  ApiError, membersQueryOptions, paths, squadQueryOptions, useArchiveSquadMutation,
  type Agent, type Member, type Runtime, type Squad, type SquadArchiveResult,
} from "@baton/core";
import { Avatar, Badge, Button, Callout, ConfirmDialog, StatusDot } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import { agentName, useWorkspaceAgents } from "../agents/actor-options";
import { t } from "../i18n";
import { formatSquads, tSquads } from "../i18n/zh-squads";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { RuntimeTimestamp, useRuntimes } from "../runtimes/runtime-display";
import { LoadFeedback } from "../settings/settings-controls";
import { canManageSquads, squadErrorMessage, SquadForm, squadModeDescription, squadModeLabel } from "./squad-form";
import { SquadModeDiagram } from "./squad-mode-diagram";
import { SquadRoster } from "./squad-roster";

type ArchiveFeedback = SquadArchiveResult & { leaderWasActive: boolean };

export function SquadDetailPage({ id }: { id: string }) {
  const workspace = useWorkspace();
  const api = useApi();
  const squad = useQuery(squadQueryOptions(api, workspace.id, id));
  const agents = useWorkspaceAgents();
  const members = useQuery(membersQueryOptions(api, workspace.id));
  const runtimes = useRuntimes();
  const notFound = squad.error instanceof ApiError && squad.error.status === 404;

  return (
    <section className="mx-auto grid max-w-5xl gap-5">
      <div className="justify-self-start">
        <NavigationLink variant="title" className="text-caption text-muted! hover:text-ink!" href={paths.squads(workspace.slug)}>{tSquads("squadBackToList")}</NavigationLink>
      </div>
      {notFound ? (
        <h1 className="text-title font-semibold tracking-tight">{tSquads("squadNotFound")}</h1>
      ) : (
        <>
          {!squad.data && <h1 className="text-title font-semibold tracking-tight">{tSquads("squads")}</h1>}
          <LoadFeedback queries={[squad, ...(agents.isError ? [agents] : []), ...(members.isError ? [members] : [])]} />
          {squad.data && (
            <SquadDetail key={squad.data.id} squad={squad.data} agents={agents.data?.agents}
              members={members.data?.members} membersTruncated={members.data?.truncated}
              runtimes={runtimes.data?.runtimes} />
          )}
        </>
      )}
    </section>
  );
}

function SquadDetail({ squad, agents, members, membersTruncated, runtimes }: {
  squad: Squad;
  agents?: readonly Agent[];
  members?: readonly Member[];
  membersTruncated?: boolean;
  runtimes?: readonly Runtime[];
}) {
  const workspace = useWorkspace();
  const api = useApi();
  const canManage = canManageSquads(workspace.role);
  const archive = useArchiveSquadMutation(api, workspace.id);
  const [editing, setEditing] = useState(false);
  const [confirmArchive, setConfirmArchive] = useState(false);
  const [archiveFeedback, setArchiveFeedback] = useState<ArchiveFeedback>();
  const [savedNotice, setSavedNotice] = useState(false);

  const leader = agents?.find(agent => agent.id === squad.leaderAgentId);
  const leaderActive = leader ? leader.archivedAt === null : true;
  const leaderDisplay = agentName(squad.leaderAgentId, agents);
  const leaderRuntime = leader?.runtimeId ? runtimes?.find(rt => rt.id === leader.runtimeId) : undefined;
  const leaderDotTone = !leaderActive ? "warning" : leaderRuntime?.online ? "online" : "offline";
  const modeDesc = squadModeDescription(squad.mode);

  function closeConfirmation() {
    archive.reset();
    setConfirmArchive(false);
  }

  return (
    <>
      <header className="grid gap-3.5 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card) md:p-5">
        <div className="flex flex-wrap items-start justify-between gap-4">
          <div className="flex min-w-0 items-start gap-3.5">
            <Avatar name={squad.name} kind="squad" size="lg" />
            <div className="grid min-w-0 gap-1.5">
              <div className="flex flex-wrap items-center gap-2">
                <h1 className="text-title font-semibold tracking-tight wrap-anywhere">{squad.name}</h1>
                <Badge tone={squad.mode === "direct_handoff" ? "success" : "info"}>{squadModeLabel(squad.mode)}</Badge>
                {squad.archivedAt && <Badge tone="neutral">{tSquads("squadArchived")}</Badge>}
              </div>
              {squad.description && <p className="max-w-prose whitespace-pre-wrap text-muted wrap-anywhere">{squad.description}</p>}
            </div>
          </div>
          {canManage && !squad.archivedAt && (
            <div className="flex flex-wrap items-center gap-2">
              <Button onClick={() => { setSavedNotice(false); setEditing(true); }}>{tSquads("squadEdit")}</Button>
              <Button variant="secondary" onClick={() => setConfirmArchive(true)}>{tSquads("squadArchive")}</Button>
            </div>
          )}
        </div>

        <dl className="flex flex-wrap gap-x-8 gap-y-3 border-t border-divider pt-3.5">
          <Detail label={tSquads("squadLeader")}>
            <span className="inline-flex items-center gap-1.5">
              <StatusDot tone={leaderDotTone} />
              <span>{leaderDisplay}</span>
            </span>
          </Detail>
          <Detail label={tSquads("squadMembers")}>{formatSquads("squadMemberCount", { count: squad.members.length })}</Detail>
          <Detail label={tSquads("squadCreatedAt")}><RuntimeTimestamp value={squad.createdAt} /></Detail>
          <Detail label={tSquads("squadUpdatedAt")}><RuntimeTimestamp value={squad.updatedAt} /></Detail>
          {squad.archivedAt && <Detail label={tSquads("squadArchivedAt")}><RuntimeTimestamp value={squad.archivedAt} /></Detail>}
        </dl>
      </header>

      {!leaderActive && !squad.archivedAt && (
        <Callout tone="warning" role="alert">{tSquads("squadLeaderArchivedWarning")}</Callout>
      )}

      {savedNotice && <Callout tone="info" role="status">{t("saved")}</Callout>}

      {archiveFeedback && (
        <Callout tone="info" role="status">
          {formatSquads(archiveFeedback.leaderWasActive ? "squadArchiveSuccess" : "squadArchiveSuccessCleared", {
            issues: archiveFeedback.transferredIssues,
            steps: archiveFeedback.transferredWorkflowSteps,
          })}
        </Callout>
      )}

      <div className="grid gap-4 lg:grid-cols-[minmax(0,1fr)_minmax(0,1.25fr)]">
        <section className="grid content-start gap-3 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)">
          <h2 className="text-heading font-semibold">{tSquads("squadOverviewHeading")}</h2>
          <SquadModeDiagram mode={squad.mode} />
          {modeDesc && <p className="text-caption text-muted">{modeDesc}</p>}
          {squad.mode === "direct_handoff" && <p className="text-caption text-muted">{tSquads("squadCapRulesHint")}</p>}
        </section>

        <section className="grid content-start gap-3 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)">
          <h2 className="text-heading font-semibold">{tSquads("squadInstructions")}</h2>
          <p className="max-w-prose whitespace-pre-wrap text-body wrap-anywhere">
            {squad.instructions || <span className="text-muted">{tSquads("squadNone")}</span>}
          </p>
        </section>
      </div>

      <SquadRoster squad={squad} slug={workspace.slug} agents={agents} members={members}
        runtimes={runtimes} membersTruncated={membersTruncated} />

      {canManage && !squad.archivedAt && editing && (
        <SquadForm
          squad={squad}
          agents={agents ?? []}
          members={members ?? []}
          membersTruncated={membersTruncated}
          onClose={() => setEditing(false)}
          onSaved={() => setSavedNotice(true)}
        />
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

function Detail({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="min-w-0">
      <dt className="text-caption text-muted">{label}</dt>
      <dd className="text-caption font-medium text-ink wrap-anywhere">{children}</dd>
    </div>
  );
}
