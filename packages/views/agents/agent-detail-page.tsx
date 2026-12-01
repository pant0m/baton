"use client";

import {
  agentQueryOptions, cliKindLabel, membersQueryOptions, messagingChannelsQueryOptions, paths, runsQueryOptions,
  useArchiveAgentMutation, useRestoreAgentMutation, useSmokeTestAgentMutation, type Agent, type Runtime,
} from "@baton/core";
import { Avatar, Badge, Button, Callout, ConfirmDialog, SettingsGearIcon, SpeechIcon, StatusDot } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import { NewChatDialog } from "../chats/new-chat-dialog";
import { useQuickChat } from "../chats/quick-chat-context";
import { errorMessage } from "../shared/error-message";
import { formatCount, formatDateTime, t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { AgentMCPPanel } from "../mcp/agent-mcp-panel";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { CLILogo } from "../shared/cli-logo";
import { RuntimeCLIBadge, RuntimeStatus, RuntimeTimestamp, useRuntimes } from "../shared/runtime-display";
import { LoadFeedback } from "../shared/load-feedback";
import { AgentRuntime, canManageAgents, thinkingLabel } from "../shared/agent-display";
import { AgentLastRunSummary, useAgentWorkload } from "../shared/agent-workload";
import { AgentGuardrailBadges } from "./agent-fields";
import { AgentForm } from "./agent-form";
import { AgentRecentRuns } from "./agent-recent-runs";
import { formatAgentRelativeTime } from "./agent-relative-time";
import { AgentSettingsDialog } from "./agent-settings-dialog";
import { AgentSkillsPanel } from "./agent-skills-panel";
import { AssignIssueDialog } from "./assign-issue-dialog";
import { AgentIMChannelsSection, imProviderLabel, isIMBotProvider } from "./im-channel-dialog";
import { findById, findMember } from "../shared/actor-directory";
import { TeamShell } from "../shared/team-shell";

const sevenDaysMs = 7 * 86_400_000;

export function AgentDetailPage({ id }: { id: string }) {
  const workspace = useWorkspace();
  const api = useApi();
  const agent = useQuery(agentQueryOptions(api, workspace.id, id));
  const runtimes = useRuntimes();

  return (
    <TeamShell activeSection="agents">
      <section className="grid gap-5 pb-16">
        <div className="justify-self-start">
          <NavigationLink variant="title" className="text-caption text-muted! hover:text-ink!" href={paths.agents(workspace.slug)}>{t("agentBackToList")}</NavigationLink>
        </div>
        {!agent.data && <h1 className="text-title font-semibold tracking-tight">{t("agents")}</h1>}
        <LoadFeedback queries={[agent, runtimes]} />
        {agent.data && <AgentDetail key={agent.data.id} agent={agent.data} runtimes={runtimes.data?.runtimes} />}
      </section>
    </TeamShell>
  );
}

function AgentDetail({ agent, runtimes }: { agent: Agent; runtimes?: readonly Runtime[] }) {
  const workspace = useWorkspace();
  const api = useApi();
  const members = useQuery(membersQueryOptions(api, workspace.id));
  const workloadByAgentId = useAgentWorkload();
  const workload = workloadByAgentId.get(agent.id);
  const recentRuns = useQuery({ ...runsQueryOptions(api, workspace.id, { agentId: agent.id, limit: 10 }), retry: false });
  const runningRuns = useQuery({ ...runsQueryOptions(api, workspace.id, { agentId: agent.id, status: "running", limit: 1 }), retry: false });
  const claimedRuns = useQuery({ ...runsQueryOptions(api, workspace.id, { agentId: agent.id, status: "claimed", limit: 1 }), retry: false });
  const messagingChannels = useQuery({ ...messagingChannelsQueryOptions(api, workspace.id, agent.id), retry: false });
  const creator = findMember(members.data?.members, agent.createdBy);
  const runtime = findById(runtimes, agent.runtimeId);
  const canManage = canManageAgents(workspace.role);
  const canUseActions = !agent.archivedAt;
  const connectedWeixin = Boolean(
    messagingChannels.data?.channels.some(channel => channel.provider.toLowerCase() === "weixin" && channel.status === "connected"),
  );
  const connectedIMChannels = (messagingChannels.data?.channels ?? []).filter(
    channel => isIMBotProvider(channel.provider) && channel.status === "connected",
  );
  const quickChat = useQuickChat();
  const archive = useArchiveAgentMutation(api, workspace.id);
  const restore = useRestoreAgentMutation(api, workspace.id);
  const smokeTest = useSmokeTestAgentMutation(api, workspace.id);
  const [dialog, setDialog] = useState<"settings" | "edit" | "archive" | "restore" | "chat" | "assign">();
  const [mountedAt] = useState(() => Date.now());
  const close = () => setDialog(undefined);
  const statusMutation = dialog === "archive" ? archive : restore;
  const isRunning = Boolean(runningRuns.data?.runs.length || claimedRuns.data?.runs.length);
  const dotTone = agent.archivedAt ? "warning" : runtime ? (runtime.online ? (isRunning ? "busy" : "online") : "offline") : undefined;

  const runsData = recentRuns.data;
  const runsLast7d = runsData
    ? runsData.runs.filter(run => {
      const parsed = Date.parse(run.createdAt);
      return !Number.isNaN(parsed) && mountedAt - parsed <= sevenDaysMs;
    }).length
    : undefined;
  const runsLast7dHasMore = Boolean(runsData && runsLast7d === runsData.runs.length && runsData.runs.length > 0 && runsData.nextCursor);

  const creatorLabel = creator?.name || agent.createdBy || t("agentNone");

  function closeConfirmation() {
    statusMutation.reset();
    close();
  }

  return (
    <>
      <header className="grid gap-3.5 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card) md:p-5">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="flex min-w-0 items-center gap-3">
            <Avatar name={agent.name} kind="agent" size="lg" avatar={agent.avatar} seed={agent.id} isChiefOfStaff={agent.isChiefOfStaff}
              badge={dotTone ? <StatusDot tone={dotTone} pulse={dotTone === "busy"} /> : undefined} />
            <div className="flex min-w-0 flex-wrap items-center gap-2">
              <h1 className="text-title font-semibold tracking-tight wrap-anywhere">{agent.name}</h1>
              {agent.archivedAt && <Badge tone="neutral">{t("agentArchived")}</Badge>}
              {connectedWeixin && (
                <Badge tone="success">
                  <StatusDot tone="online" />
                  {t("agentWeixinConnectedBadge")}
                </Badge>
              )}
              {connectedIMChannels.map(channel => (
                <Badge key={channel.id} tone="success">
                  <StatusDot tone="online" />
                  {imProviderLabel(channel.provider)}
                </Badge>
              ))}
            </div>
          </div>
          {canManage && (
            <div className="flex flex-wrap gap-2">
              <Button variant="secondary" size="sm" onClick={() => setDialog("settings")}>
                <SettingsGearIcon />
                {t("agentSettingsButton")}
              </Button>
              <Button variant="secondary" size="sm" onClick={() => setDialog("edit")}>{t("agentEdit")}</Button>
              {(!agent.isChiefOfStaff || agent.archivedAt) && (
                <Button variant="secondary" size="sm" onClick={() => setDialog(agent.archivedAt ? "restore" : "archive")}>
                  {t(agent.archivedAt ? "agentRestore" : "agentArchive")}
                </Button>
              )}
            </div>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
          {runtime && (
            <span className="inline-flex items-center gap-1.5 rounded-md border border-divider bg-surface-subtle/50 px-2 py-0.5 text-caption text-ink">
              <CLILogo cli={runtime.cliKind} size="xs" />
              <span className="font-medium">{cliKindLabel(runtime.cliKind)}</span>
              <span className="text-muted">· {runtime.machineName}</span>
            </span>
          )}
          <span className="inline-flex items-center rounded-md border border-divider bg-surface-subtle/50 px-2 py-0.5 font-mono text-dense text-ink">
            {agent.model || t("agentModelDefault")}
          </span>
          <span className="inline-flex items-center gap-1.5 text-caption text-muted tabular-nums">
            <span>{t("agentRunCount")}</span>
            <span className="font-medium text-ink">{formatCount(workload?.runCount ?? 0)}</span>
          </span>
          <span className="inline-flex items-center gap-1.5 text-caption text-muted tabular-nums">
            <span>{t("agentLastActive")}</span>
            <span className="font-medium text-ink">
              {workload?.lastActiveAt ? (
                <time dateTime={workload.lastActiveAt} title={formatDateTime(workload.lastActiveAt)}>
                  {formatAgentRelativeTime(workload.lastActiveAt, mountedAt)}
                </time>
              ) : (
                t("agentNeverRun")
              )}
            </span>
          </span>
        </div>
        {workload?.lastRunStatus && (
          <div data-agent-health={agent.id}>
            <AgentLastRunSummary workload={workload} showRunLink />
          </div>
        )}
        {agent.description && <p className="max-w-prose text-[13.5px] whitespace-pre-wrap text-muted wrap-anywhere">{agent.description}</p>}
        <div className="flex flex-wrap gap-2">
          {canUseActions && <>
            <Button onClick={() => setDialog("chat")}>{t("agentStartChat")}</Button>
            {quickChat && (
              <Button variant="secondary" aria-label={t("quickChatWithNamedAgent", { name: agent.name })}
                onClick={() => quickChat.openDrawer({ agentId: agent.id })}>
                <SpeechIcon />
                {t("quickChatWithAgent")}
              </Button>
            )}
            <Button variant="secondary" onClick={() => setDialog("assign")}>{t("agentAssignIssue")}</Button>
          </>}
          <Button variant="secondary" disabled={!canUseActions} loading={smokeTest.isPending}
            onClick={() => { void smokeTest.mutateAsync(agent.id).catch(() => undefined); }}>{t("agentSmokeTestButton")}</Button>
        </div>
        {smokeTest.data && <Callout tone="info" role="status">
          <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
            <span className="font-medium">{t("agentSmokeStarted")}</span>
            <NavigationLink href={paths.chat(workspace.slug, smokeTest.data.chatId)}>{t("agentSmokeOpenChat")}</NavigationLink>
            <NavigationLink href={paths.chat(workspace.slug, smokeTest.data.chatId, { runId: smokeTest.data.runId })}>{t("agentSmokeOpenRun")}</NavigationLink>
          </div>
        </Callout>}
        {smokeTest.isError && <Callout tone="warning" role="alert">{errorMessage(smokeTest.error)}</Callout>}
      </header>
      <div className="grid items-start gap-5 lg:grid-cols-[minmax(0,1fr)_minmax(0,18rem)]">
        <div className="grid min-w-0 gap-5">
          <AgentRecentRuns agentId={agent.id} />
          <section className="grid gap-3 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)">
            <div className="flex items-center justify-between gap-2">
              <h2 className="text-heading font-semibold">{t("agentInstructions")}</h2>
              {canManage && (
                <Button variant="ghost" size="sm" onClick={() => setDialog("edit")}>
                  {t("agentInstructionsEdit")}
                </Button>
              )}
            </div>
            <p className="max-w-prose whitespace-pre-wrap wrap-anywhere">{agent.instructions || t("agentNone")}</p>
          </section>
          <AgentSkillsPanel agentId={agent.id} canManage={canManage} runtime={runtime} />
          <AgentMCPPanel agentId={agent.id} canManage={canManage} />
          <AgentIMChannelsSection
            agentId={agent.id}
            agentName={agent.name}
            canManage={canManage}
            channels={messagingChannels.data?.channels ?? []}
          />
        </div>
        <section className="grid gap-4 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)">
          <h2 className="text-heading font-semibold">{t("agentExecutionConfig")}</h2>
          <dl className="grid gap-3">
            <Detail label={t("agentStatus")}>
              {agent.archivedAt ? (
                <Badge tone="neutral">
                  <StatusDot tone="warning" />
                  {t("agentStatusArchived")}
                </Badge>
              ) : runtime?.online ? (
                isRunning ? (
                  <Badge tone="info">
                    <StatusDot tone="busy" pulse />
                    {t("agentStatusOnlineRunning")}
                  </Badge>
                ) : (
                  <Badge tone="success">
                    <StatusDot tone="online" />
                    {t("agentStatusOnlineIdle")}
                  </Badge>
                )
              ) : (
                <Badge tone="neutral">
                  <StatusDot tone="offline" />
                  {t("agentStatusOffline")}
                </Badge>
              )}
            </Detail>
            <Detail label={t("agentCreator")}>
              <span className="inline-flex items-center gap-2">
                <Avatar kind="member" size="xs" name={creatorLabel} avatar={creator?.avatar} seed={creator?.userId ?? agent.createdBy} />
                <span className="wrap-anywhere">{creatorLabel}</span>
              </span>
            </Detail>
            <Detail label={t("agentRuntime")}>
              {runtime ? (
                <div className="grid gap-1.5">
                  <span className="flex flex-wrap items-center gap-2">
                    <StatusDot tone={runtime.online ? "online" : "offline"} />
                    <span className="wrap-anywhere">{runtime.machineName}</span>
                    <RuntimeStatus online={runtime.online} />
                  </span>
                  <div className="flex flex-wrap items-center gap-2 pt-0.5">
                    <span className="text-caption text-muted">{t("agentCli")}</span>
                    <RuntimeCLIBadge cliKind={runtime.cliKind} version={runtime.cliVersion} />
                  </div>
                </div>
              ) : (
                <AgentRuntime runtimeId={agent.runtimeId} runtimes={runtimes} cli="full" />
              )}
            </Detail>
            <Detail label={t("agentModel")}>{agent.model || t("agentDefault")}</Detail>
            <Detail label={t("agentThinking")}>{thinkingLabel(agent.thinkingLevel)}</Detail>
            <Detail label={t("agentConcurrency")}><span className="tabular-nums">{agent.maxConcurrency}</span></Detail>
            <Detail label={t("agentGuardrails")}>
              <AgentGuardrailBadges agent={agent} showDefaultDoomLoop />
            </Detail>
            <Detail label={t("agentCustomArgs")}>
              {agent.customArgs.length ? <ol className="list-decimal space-y-1 pl-5">
                {agent.customArgs.map((arg, index) => <li key={index}><code className="whitespace-pre-wrap">{arg}</code></li>)}
              </ol> : t("agentNone")}
            </Detail>
            <Detail label={t("agentEnvCount", { count: agent.envVarKeys.length })}>
              {agent.envVarKeys.length ? <ul className="flex flex-wrap gap-2">
                {agent.envVarKeys.map(key => <li key={key}><Badge tone="neutral"><code>{key}</code></Badge></li>)}
              </ul> : t("agentNone")}
            </Detail>
          </dl>
          <dl className="grid gap-3 border-t border-divider pt-4">
            <Detail label={t("agentRunsLast7d")}>
              <span className="tabular-nums">
                {runsLast7d === undefined
                  ? "—"
                  : t(runsLast7dHasMore ? "agentRunsLast7dMore" : "agentRunsLast7dCount", { count: runsLast7d })}
              </span>
            </Detail>
            <Detail label={t("agentCreatedAt")}><RuntimeTimestamp value={agent.createdAt} /></Detail>
            <Detail label={t("agentUpdatedAt")}><RuntimeTimestamp value={agent.updatedAt} /></Detail>
            {agent.archivedAt && <Detail label={t("agentArchivedAt")}><RuntimeTimestamp value={agent.archivedAt} /></Detail>}
          </dl>
          {canManage && (
            <div className="border-t border-divider pt-3">
              <Button variant="secondary" size="sm" className="w-full" onClick={() => setDialog("edit")}>
                {t("agentAllSettings")}
              </Button>
            </div>
          )}
        </section>
      </div>
      {canUseActions && dialog === "chat" && <NewChatDialog initialAgentId={agent.id} onClose={close} />}
      {canUseActions && dialog === "assign" && <AssignIssueDialog agentId={agent.id} onClose={close} />}
      {canManage && dialog === "settings" && (
        <AgentSettingsDialog agent={agent} runtimes={runtimes ?? []} canManage={canManage} onClose={close} />
      )}
      {canManage && dialog === "edit" && <AgentForm agent={agent} runtimes={runtimes ?? []} onClose={close} />}
      {canManage && (dialog === "archive" || dialog === "restore") && (
        <ConfirmDialog title={t(dialog === "archive" ? "agentConfirmArchive" : "agentConfirmRestore")}
          cancelLabel={t("cancel")} pending={statusMutation.isPending}
          error={statusMutation.isError ? errorMessage(statusMutation.error) : undefined}
          onClose={closeConfirmation} onConfirm={() => statusMutation.mutate(agent.id, { onSuccess: closeConfirmation })}>
          <p className="text-muted">{t(dialog === "archive" ? "agentArchiveWarning" : "agentRestoreHelp")}</p>
        </ConfirmDialog>
      )}
    </>
  );
}

function Detail({ label, children }: { label: string; children: ReactNode }) {
  return <div className="min-w-0">
    <dt className="text-caption text-muted">{label}</dt>
    <dd className="wrap-anywhere">{children}</dd>
  </div>;
}
