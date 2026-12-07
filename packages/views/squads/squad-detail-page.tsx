"use client";

import {
  ApiError, membersQueryOptions, paths, squadActiveGraphQueryOptions, squadBriefPreviewQueryOptions, squadQueryOptions,
  statusesQueryOptions, useArchiveSquadMutation,
  type Agent, type Member, type Runtime, type Squad, type SquadArchiveResult, type SquadMemberBriefPreview, type Status,
} from "@baton/core";
import { Avatar, Badge, Button, Callout, ConfirmDialog, CopyButton, StatusDot } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import { agentName, useWorkspaceAgents } from "../shared/actor-options";
import { t, useLanguage } from "../i18n";
import { GlobalCreateIssue } from "../issues/global-create-issue";
import { SubtaskDagSwimlane } from "../issues/subtask-dag-swimlane";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { RuntimeTimestamp, useRuntimes } from "../shared/runtime-display";
import { LoadFeedback } from "../shared/load-feedback";
import { SquadHandoffBadge, squadModeHandoffOutcomes } from "../shared/squad-handoff";
import { canManageSquads, squadErrorMessage, SquadForm, squadModeDescription, squadModeLabel, squadModeTone } from "./squad-form";
import { SquadModeDiagram } from "./squad-mode-diagram";
import { SquadRoster } from "./squad-roster";
import { findById } from "../shared/actor-directory";
import { TeamShell } from "../shared/team-shell";

type ArchiveFeedback = SquadArchiveResult & { leaderWasActive: boolean };

export function SquadDetailPage({ id }: { id: string }) {
  useLanguage();
  const workspace = useWorkspace();
  const api = useApi();
  const squad = useQuery({ ...squadQueryOptions(api, workspace.id, id), refetchInterval: 30_000 });
  const agents = useWorkspaceAgents();
  const members = useQuery(membersQueryOptions(api, workspace.id));
  const runtimes = useRuntimes();
  const notFound = squad.error instanceof ApiError && squad.error.status === 404;

  return (
    <TeamShell activeSection="squads">
      <section className="grid gap-5">
        <div className="justify-self-start">
          <NavigationLink variant="title" className="text-caption text-muted! hover:text-ink!" href={paths.squads(workspace.slug)}>{t("squadBackToList")}</NavigationLink>
        </div>
        {notFound ? (
          <h1 className="text-title font-semibold tracking-tight">{t("squadNotFound")}</h1>
        ) : (
          <>
            {!squad.data && <h1 className="text-title font-semibold tracking-tight">{t("squads")}</h1>}
            <LoadFeedback queries={[squad, ...(agents.isError ? [agents] : []), ...(members.isError ? [members] : [])]} />
            {squad.data && (
              <SquadDetail key={squad.data.id} squad={squad.data} agents={agents.data?.agents}
                members={members.data?.members} membersTruncated={members.data?.truncated}
                runtimes={runtimes.data?.runtimes} />
            )}
          </>
        )}
      </section>
    </TeamShell>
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
  const [assigningWork, setAssigningWork] = useState(false);
  const [confirmArchive, setConfirmArchive] = useState(false);
  const [archiveFeedback, setArchiveFeedback] = useState<ArchiveFeedback>();
  const [savedNotice, setSavedNotice] = useState(false);

  const leader = findById(agents, squad.leaderAgentId);
  const leaderActive = leader ? leader.archivedAt === null : true;
  const leaderDisplay = agentName(squad.leaderAgentId, agents);
  const leaderRuntime = leader?.runtimeId ? findById(runtimes, leader.runtimeId) : undefined;
  const leaderWork = squad.members.find(member => member.memberType === "agent" && member.memberId === squad.leaderAgentId)?.workload;
  const leaderOnline = leaderWork ? leaderWork.online || leaderWork.activeRunCount > 0 : leaderRuntime?.online;
  const leaderDotTone = !leaderActive ? "warning" : leaderOnline ? "online" : "offline";
  const modeDesc = squadModeDescription(squad.mode);
  const modeOutcomes = squadModeHandoffOutcomes(squad.mode);

  function closeConfirmation() {
    archive.reset();
    setConfirmArchive(false);
  }

  return (
    <>
      <header className="grid gap-3.5 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card) md:p-5">
        <div className="flex flex-wrap items-start justify-between gap-4">
          <div className="flex min-w-0 items-start gap-3.5">
            <Avatar name={squad.name} kind="squad" size="lg" seed={squad.id} />
            <div className="grid min-w-0 gap-1.5">
              <div className="flex flex-wrap items-center gap-2">
                <h1 className="text-title font-semibold tracking-tight wrap-anywhere">{squad.name}</h1>
                <Badge tone={squadModeTone(squad.mode)}>{squadModeLabel(squad.mode)}</Badge>
                {squad.archivedAt && <Badge tone="neutral">{t("squadArchived")}</Badge>}
              </div>
              {squad.description && <p className="max-w-prose whitespace-pre-wrap text-muted wrap-anywhere">{squad.description}</p>}
            </div>
          </div>
          {!squad.archivedAt && (
            <div className="flex flex-wrap items-center gap-2">
              {leaderActive && (
                <Button onClick={() => setAssigningWork(true)}>{t("squadAssignWork")}</Button>
              )}
              {canManage && (
                <>
                  <Button variant={leaderActive ? "secondary" : "primary"} onClick={() => { setSavedNotice(false); setEditing(true); }}>{t("squadEdit")}</Button>
                  <Button variant="secondary" onClick={() => setConfirmArchive(true)}>{t("squadArchive")}</Button>
                </>
              )}
            </div>
          )}
        </div>

        <dl className="flex flex-wrap gap-x-8 gap-y-3 border-t border-divider pt-3.5">
          <Detail label={t("squadLeader")}>
            <span className="inline-flex items-center gap-1.5">
              <StatusDot tone={leaderDotTone} />
              <span>{leaderDisplay}</span>
            </span>
          </Detail>
          <Detail label={t("squadMembers")}>{t("squadMemberCount", { count: squad.members.length })}</Detail>
          <Detail label={t("squadCreatedAt")}><RuntimeTimestamp value={squad.createdAt} /></Detail>
          <Detail label={t("squadUpdatedAt")}><RuntimeTimestamp value={squad.updatedAt} /></Detail>
          {squad.archivedAt && <Detail label={t("squadArchivedAt")}><RuntimeTimestamp value={squad.archivedAt} /></Detail>}
        </dl>
      </header>

      {!leaderActive && !squad.archivedAt && (
        <Callout tone="warning" role="alert">{t("squadLeaderArchivedWarning")}</Callout>
      )}

      {savedNotice && <Callout tone="info" role="status">{t("saved")}</Callout>}

      {archiveFeedback && (
        <Callout tone="info" role="status">
          {t(archiveFeedback.leaderWasActive ? "squadArchiveSuccess" : "squadArchiveSuccessCleared", {
            issues: archiveFeedback.transferredIssues,
            steps: archiveFeedback.transferredWorkflowSteps,
          })}
        </Callout>
      )}

      <div className="grid gap-4 lg:grid-cols-[minmax(0,1fr)_minmax(0,1.25fr)]">
        <section className="grid content-start gap-3 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)">
          <h2 className="text-heading font-semibold">{t("squadOverviewHeading")}</h2>
          <SquadModeDiagram mode={squad.mode} />
          {modeDesc && <p className="text-caption text-muted">{modeDesc}</p>}
          {squad.mode === "direct_handoff" && <p className="text-caption text-muted">{t("squadCapRulesHint")}</p>}
          {modeOutcomes.length > 0 && (
            <div className="grid gap-1.5 border-t border-divider pt-2.5">
              <p className="text-caption font-medium text-muted">{t("squadHandoffStagesLabel")}</p>
              <div className="flex flex-wrap gap-1.5">
                {modeOutcomes.map(outcome => <SquadHandoffBadge key={outcome} outcome={outcome} />)}
              </div>
            </div>
          )}
        </section>

        <section className="grid content-start gap-3 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)">
          <h2 className="text-heading font-semibold">{t("squadInstructions")}</h2>
          <p className="max-w-prose whitespace-pre-wrap text-body wrap-anywhere">
            {squad.instructions || <span className="text-muted">{t("squadNone")}</span>}
          </p>
        </section>
      </div>

      <SquadActiveDagSection
        squadId={squad.id}
        agents={agents}
        members={members}
        membersTruncated={membersTruncated}
      />

      <SquadRoster squad={squad} slug={workspace.slug} agents={agents} members={members}
        runtimes={runtimes} membersTruncated={membersTruncated} />

      <SquadBriefPreviewSection squad={squad} />

      {assigningWork && !squad.archivedAt && (
        <GlobalCreateIssue
          initialAssignee={{ type: "squad", id: squad.id }}
          onClose={() => setAssigningWork(false)}
        />
      )}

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
        <ConfirmDialog title={t("squadConfirmArchive")} cancelLabel={t("cancel")} pending={archive.isPending}
          error={archive.isError ? squadErrorMessage(archive.error) : undefined}
          onClose={closeConfirmation}
          onConfirm={() => archive.mutate(squad.id, {
            onSuccess: result => {
              setArchiveFeedback({ ...result, leaderWasActive: leaderActive });
              closeConfirmation();
            },
          })}>
          <div className="grid gap-2 text-muted">
            <p className="font-medium text-ink">{t("squadArchiveIrreversible")}</p>
            <p>{leaderActive
              ? t("squadArchiveTransferLeader", { leader: leaderDisplay })
              : t("squadArchiveTransferClear")}
            </p>
          </div>
        </ConfirmDialog>
      )}
    </>
  );
}

function SquadActiveDagSection({
  squadId,
  agents,
  members,
  membersTruncated,
}: {
  squadId: string;
  agents?: readonly Agent[];
  members?: readonly Member[];
  membersTruncated?: boolean;
}) {
  const workspace = useWorkspace();
  const api = useApi();
  const activeGraphQuery = useQuery({
    ...squadActiveGraphQueryOptions(api, workspace.id, squadId),
    retry: false,
  });
  const graphs = activeGraphQuery.data?.graphs ?? [];
  const statusesQuery = useQuery({
    ...statusesQueryOptions(api, workspace.id),
    enabled: graphs.length > 0,
    retry: false,
  });
  const statuses: readonly Status[] = statusesQuery.data?.statuses ?? [];

  if (graphs.length === 0) return null;

  return (
    <section
      aria-label={t("squadActiveDagTitle")}
      className="grid content-start gap-4 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <h2 className="text-heading font-semibold">{t("squadActiveDagTitle")}</h2>
          <Badge tone="info">{t("squadActiveDagCount", { count: graphs.length })}</Badge>
        </div>
      </div>

      <div className="grid gap-4">
        {graphs.map(graph => {
          const parentRef = graph.parent.identifier || graph.parent.id;
          return (
            <div key={graph.parent.id} className="grid gap-2">
              <div className="flex flex-wrap items-center gap-2">
                <NavigationLink
                  variant="title"
                  href={paths.issue(workspace.slug, parentRef)}
                  title={t("squadActiveDagParentLink", { identifier: parentRef })}
                  className="inline-flex min-w-0 items-center gap-2 text-control font-semibold"
                >
                  {graph.parent.identifier && (
                    <span className="shrink-0 rounded-control bg-surface-subtle px-2 py-0.5 font-mono text-caption font-medium whitespace-nowrap text-muted ring-1 ring-inset ring-divider tabular-nums">
                      {graph.parent.identifier}
                    </span>
                  )}
                  <span className="wrap-anywhere">{graph.parent.title}</span>
                </NavigationLink>
              </div>
              <SubtaskDagSwimlane
                graph={graph}
                statuses={statuses}
                members={members ?? []}
                membersTruncated={membersTruncated}
                agents={agents}
                slug={workspace.slug}
              />
            </div>
          );
        })}
      </div>
    </section>
  );
}

function SquadBriefPreviewSection({ squad }: { squad: Squad }) {
  const workspace = useWorkspace();
  const api = useApi();
  const previewQuery = useQuery(squadBriefPreviewQueryOptions(api, workspace.id, squad.id));
  const [selectedKey, setSelectedKey] = useState<string>();

  const orderedPreviews: SquadMemberBriefPreview[] = [...(previewQuery.data?.members ?? [])].sort(
    (left, right) => Number(right.isLeader) - Number(left.isLeader),
  );
  const memberKey = (item: SquadMemberBriefPreview) => `${item.memberType}:${item.memberId}`;
  const selected = orderedPreviews.find(item => memberKey(item) === selectedKey) ?? orderedPreviews[0];

  return (
    <section className="grid content-start gap-3 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="grid gap-1">
          <h2 className="text-heading font-semibold">{t("squadBriefPreviewTitle")}</h2>
          <p className="text-caption text-muted">{t("squadBriefPreviewHint")}</p>
        </div>
        {selected && selected.briefMarkdown && (
          <CopyButton
            variant="secondary"
            size="sm"
            value={selected.briefMarkdown}
            copyLabel={t("squadBriefPreviewCopy")}
            copiedLabel={t("squadBriefPreviewCopied")}
            failedLabel={t("squadBriefPreviewCopyFailed")}
          />
        )}
      </div>

      {orderedPreviews.length > 0 && selected ? (
        <div className="grid gap-3">
          <div
            role="tablist"
            aria-label={t("squadBriefPreviewMemberTabs")}
            className="flex flex-wrap gap-1.5 border-b border-divider pb-2.5"
          >
            {orderedPreviews.map(item => {
              const key = memberKey(item);
              const active = key === memberKey(selected);
              const label = item.name || item.memberId;
              return (
                <button
                  key={key}
                  type="button"
                  role="tab"
                  aria-selected={active}
                  onClick={() => setSelectedKey(key)}
                  className={`inline-flex cursor-pointer items-center gap-1.5 rounded-control border px-2.5 py-1 text-caption font-medium transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action ${
                    active
                      ? "border-action bg-info-surface text-ink"
                      : "border-divider bg-surface-subtle/40 text-muted hover:border-border-strong hover:text-ink"
                  }`}
                >
                  <span>{label}</span>
                  {item.isLeader && <Badge tone="info">{t("squadLeaderBadge")}</Badge>}
                </button>
              );
            })}
          </div>
          {selected.role && (
            <p className="text-caption text-muted">{selected.role}</p>
          )}
          <pre
            role="tabpanel"
            className="max-h-96 overflow-auto rounded-control border border-divider bg-canvas p-3.5 font-mono text-caption whitespace-pre-wrap text-ink wrap-anywhere"
          >
            {selected.briefMarkdown}
          </pre>
        </div>
      ) : (
        !previewQuery.isPending && (
          <p className="text-caption text-muted">{t("squadBriefPreviewEmpty")}</p>
        )
      )}
    </section>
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
