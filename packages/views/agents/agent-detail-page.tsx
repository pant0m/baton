"use client";

import {
  agentQueryOptions, chatPinnedAgentsQueryOptions, membersQueryOptions, messagingChannelsQueryOptions, paths, runsQueryOptions,
  useArchiveAgentMutation, useRestoreAgentMutation, useSmokeTestAgentMutation, useUpdateAgentMutation,
  type Agent, type AgentConversationStarter, type Runtime,
} from "@baton/core";
import {
  Avatar, Badge, Button, Callout, ConfirmDialog, Field, IconButton, Input, Menu, MoreHorizontalIcon,
  PlusIcon, SlidersIcon, SpeechIcon, SplitPaneIcon, StatusDot, Textarea,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useId, useState, type ReactNode } from "react";
import { NewChatDialog } from "../chats/new-chat-dialog";
import { useQuickChat } from "../chats/quick-chat-context";
import { errorMessage } from "../shared/error-message";
import { formatCount, formatDateTime, t, useLanguage } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { AgentMCPPanel } from "../mcp/agent-mcp-panel";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { RuntimeTimestamp, useRuntimes } from "../shared/runtime-display";
import { LoadFeedback } from "../shared/load-feedback";
import { AgentRuntime, agentRuntimeStatus, canManageAgents, thinkingLabel } from "../shared/agent-display";
import { RunDuration, RunStatusBadge } from "../runs/run-display";
import { AgentLastRunSummary, useAgentWorkload } from "../shared/agent-workload";
import { AgentGuardrailBadges } from "./agent-fields";
import { AgentForm } from "./agent-form";
import { AgentPromptHistoryDialog } from "./agent-prompt-history";
import { AgentRecentRuns } from "./agent-recent-runs";
import { formatAgentRelativeTime } from "./agent-relative-time";
import { AgentRuntimePopover, AgentRuntimeValue } from "./agent-runtime-popover";
import { AgentSettingsDialog } from "./agent-settings-dialog";
import { AgentSkillsPanel } from "./agent-skills-panel";
import { AssignIssueDialog } from "./assign-issue-dialog";
import { imProviderLabel } from "../shared/im-provider-label";
import { AgentIMChannelsSection, isIMBotProvider } from "./im-channel-dialog";
import { findById, findMember } from "../shared/actor-directory";
import { ChatAgentPinButton } from "../shared/chat-agent-pin-button";
import { TeamShell } from "../shared/team-shell";

const sevenDaysMs = 7 * 86_400_000;

export function AgentDetailPage({ id }: { id: string }) {
  useLanguage();
  const workspace = useWorkspace();
  const api = useApi();
  const agent = useQuery(agentQueryOptions(api, workspace.id, id));
  const runtimes = useRuntimes();

  return (
    <TeamShell activeSection="agents">
      <section className="grid grid-cols-1 gap-5 pb-[calc(4rem+var(--shell-launcher-inset,0px))]">
        {!agent.data && (
          <NavigationLink variant="title" className="justify-self-start text-control" href={paths.agents(workspace.slug)}>
            {t("agents")}
          </NavigationLink>
        )}
        <LoadFeedback queries={[agent, runtimes]} />
        {agent.data && !agent.isError && <AgentDetail key={agent.data.id} agent={agent.data} runtimes={runtimes.data?.runtimes} />}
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
  const pinnedAgents = useQuery({ ...chatPinnedAgentsQueryOptions(api, workspace.id), retry: false });
  const isPinnedForChat = Boolean(pinnedAgents.data?.pinnedAgents.some(pin => pin.agentId === agent.id));
  const [pinError, setPinError] = useState<string>();
  const creator = findMember(members.data?.members, agent.createdBy);
  const runtime = findById(runtimes, agent.runtimeId);
  const canManage = canManageAgents(workspace.role);
  const canEdit = canManage || (workspace.role === "member" && agent.visibility === "members" && agent.sharedUserIds !== undefined);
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
  const [dialog, setDialog] = useState<"settings" | "edit" | "archive" | "restore" | "chat" | "assign" | "promptHistory">();
  const [propertiesOpen, setPropertiesOpen] = useState(true);
  const propertiesId = useId();
  const propertiesHeading = useId();
  const [mountedAt] = useState(() => Date.now());
  const close = () => setDialog(undefined);
  const statusMutation = dialog === "archive" ? archive : restore;
  const activeRun = runningRuns.data?.runs[0] ?? claimedRuns.data?.runs[0];
  const dotTone = agent.archivedAt ? "warning" : agentRuntimeStatus(agent, runtime, workload, !!activeRun);
  const statusLabel = {
    warning: "agentStatusArchived", offline: "agentStatusOffline",
    busy: "agentStatusOnlineRunning", online: "agentStatusOnlineIdle",
  } as const;
  const activeRunHref = activeRun && (activeRun.chatId
    ? paths.chat(workspace.slug, activeRun.chatId, { runId: activeRun.id })
    : paths.run(workspace.slug, activeRun.id));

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

  const moreActions = [
    ...(canUseActions && quickChat ? [{
      id: "quick-chat", label: t("quickChatWithAgent"), onSelect: () => quickChat.openDrawer({ agentId: agent.id }),
    }] : []),
    ...(canEdit ? [{
      id: "settings", label: t("agentRuntimeSettings"), onSelect: () => setDialog("settings"),
    }] : []),
    {
      id: "smoke-test", label: t("agentSmokeTestButton"), disabled: !canUseActions || smokeTest.isPending,
      onSelect: () => smokeTest.mutate(agent.id),
    },
    ...(canManage ? [{
      id: "archive", label: t(agent.archivedAt ? "agentRestore" : "agentArchive"),
      onSelect: () => setDialog(agent.archivedAt ? "restore" : "archive"),
    }] : []),
  ];

  return (
    <>
      <header className="flex h-12 items-center justify-between gap-2 border-b border-divider pb-3 sm:gap-3">
        <nav aria-label={t("agentBreadcrumb")} className="flex min-w-0 items-center gap-1.5 sm:gap-2">
          <NavigationLink variant="title" className="shrink-0 text-control text-muted!" href={paths.agents(workspace.slug)}>
            {t("agents")}
          </NavigationLink>
          <span aria-hidden="true" className="text-muted">›</span>
          <Avatar name={agent.name} kind="agent" size="xs" avatar={agent.avatar} seed={agent.id} isChiefOfStaff={agent.isChiefOfStaff} />
          <span aria-current="page" className="truncate text-control font-medium text-ink" title={agent.name}>{agent.name}</span>
          {agent.visibility === "members" && <Badge tone="accent">{t("agentVisibilityMembers")}</Badge>}
          {agent.archivedAt && <Badge tone="neutral">{t("agentArchived")}</Badge>}
        </nav>
        <div className="flex shrink-0 items-center gap-0.5 sm:gap-1">
          {canUseActions && (
            <>
              <IconButton aria-label={t("agentStartChat")} title={t("agentStartChat")} onClick={() => setDialog("chat")}>
                <SpeechIcon />
              </IconButton>
              <ChatAgentPinButton
                agentId={agent.id}
                isPinned={isPinnedForChat}
                size="md"
                onError={setPinError}
              />
            </>
          )}
          {canEdit && (
            <IconButton aria-label={t("agentEdit")} title={t("agentEdit")} onClick={() => setDialog("edit")}>
              <SlidersIcon />
            </IconButton>
          )}
          {canUseActions && (
            <Button size="sm" aria-label={t("agentAssignIssue")} title={t("agentAssignIssue")} onClick={() => setDialog("assign")}
              className="max-sm:size-8 max-sm:px-0">
              <PlusIcon />
              <span className="hidden sm:inline">{t("agentAssignIssue")}</span>
            </Button>
          )}
          <Menu label={t("agentMoreActions")} icon={<MoreHorizontalIcon />} items={moreActions} align="end"
            triggerClassName="size-8 p-0" />
          <IconButton aria-label={t(propertiesOpen ? "agentCollapseProperties" : "agentExpandProperties")}
            title={t(propertiesOpen ? "agentCollapseProperties" : "agentExpandProperties")}
            aria-expanded={propertiesOpen} aria-controls={propertiesId} onClick={() => setPropertiesOpen(value => !value)}>
            <SplitPaneIcon />
          </IconButton>
        </div>
      </header>

      {pinError && <Callout tone="warning" role="alert">{pinError}</Callout>}

      <div className="flex flex-col items-start gap-8 lg:flex-row lg:gap-6">
        <div className="grid w-full min-w-0 flex-1 gap-8">
          <div className="flex min-w-0 items-start gap-3">
            <Avatar name={agent.name} kind="agent" size="lg" avatar={agent.avatar} seed={agent.id} isChiefOfStaff={agent.isChiefOfStaff}
              badge={dotTone && <StatusDot tone={dotTone} pulse={dotTone === "busy"} />} />
            <div className="grid min-w-0 gap-1.5">
              <div className="flex flex-wrap items-center gap-2">
                <h1 className="text-title font-semibold tracking-tight wrap-anywhere">{agent.name}</h1>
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
              {agent.description && <p className="max-w-prose text-[13.5px] whitespace-pre-wrap text-muted wrap-anywhere">{agent.description}</p>}
            </div>
          </div>

          <section className="grid gap-2">
            <h2 className="text-heading font-semibold">{t("agentCurrentActivity")}</h2>
            {activeRun && activeRunHref ? (
              <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-control">
                <RunStatusBadge status={activeRun.status} />
                <NavigationLink href={activeRunHref}>{t("runViewLogs")}</NavigationLink>
                {(activeRun.status === "running" && activeRun.startedAt) && (
                  <span className="text-muted"><RunDuration {...activeRun} /></span>
                )}
              </div>
            ) : runningRuns.isSuccess && claimedRuns.isSuccess && (
              <p className="text-control text-muted">{t("agentCurrentIdle")}</p>
            )}
            {workload?.lastRunStatus && workload.lastRunStatus !== "completed" && (!activeRun || workload.lastRunId !== activeRun.id) && (
              <div data-agent-health={agent.id}>
                <AgentLastRunSummary workload={workload} showRunLink />
              </div>
            )}
            {smokeTest.data && <Callout tone="info" role="status">
              <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
                <span className="font-medium">{t("agentSmokeStarted")}</span>
                <NavigationLink href={paths.chat(workspace.slug, smokeTest.data.chatId)}>{t("agentSmokeOpenChat")}</NavigationLink>
                <NavigationLink href={paths.chat(workspace.slug, smokeTest.data.chatId, { runId: smokeTest.data.runId })}>{t("agentSmokeOpenRun")}</NavigationLink>
              </div>
            </Callout>}
            {smokeTest.isError && <Callout tone="warning" role="alert">{errorMessage(smokeTest.error)}</Callout>}
          </section>

          <div className="[&>section>ul]:border-0 [&>section>ul]:bg-transparent [&>section>ul]:px-0 [&>section>ul]:shadow-none">
            <AgentRecentRuns agentId={agent.id} />
          </div>
          <div className="[&>section]:rounded-none [&>section]:border-0 [&>section]:bg-transparent [&>section]:p-0 [&>section]:shadow-none">
            <AgentIMChannelsSection compact agentId={agent.id} agentName={agent.name} canManage={canManage}
              channels={messagingChannels.data?.channels ?? []} />
          </div>
          {agent.isChiefOfStaff && agent.builtinInstructions && (
            <details className="max-w-prose">
              <summary className="cursor-pointer text-heading font-semibold">{t("agentBuiltinRoleTitle")}</summary>
              <p className="my-2 text-caption text-muted">{t("agentBuiltinRoleHint")}</p>
              <pre className="font-sans text-control whitespace-pre-wrap wrap-anywhere">{agent.builtinInstructions}</pre>
            </details>
          )}
          <section className="grid gap-2">
            <div className="flex items-center justify-between gap-2">
              <h2 className="text-heading font-semibold">{t(agent.isChiefOfStaff ? "agentWorkspaceNotesTitle" : "agentInstructions")}</h2>
              <div className="flex flex-wrap items-center gap-1">
                <Button variant="ghost" size="sm" onClick={() => setDialog("promptHistory")}>
                  {t("agentPromptHistoryTitle")}
                </Button>
                {canManage && (
                  <Button variant="ghost" size="sm" onClick={() => setDialog("edit")}>
                    {t("agentInstructionsEdit")}
                  </Button>
                )}
              </div>
            </div>
            <p className="max-w-prose text-control whitespace-pre-wrap wrap-anywhere">
              {agent.instructions || <span className="text-muted">{t("agentInstructionsEmpty")}</span>}
            </p>
          </section>
          <AgentConversationStartersSection agent={agent} canManage={canManage} />
          <div className="grid gap-8 [&>section]:rounded-none [&>section]:border-0 [&>section]:bg-transparent [&>section]:p-0 [&>section]:shadow-none">
            <AgentSkillsPanel agentId={agent.id} canManage={canManage} runtime={runtime} />
            <AgentMCPPanel agentId={agent.id} canManage={canManage} />
          </div>
        </div>

        <aside id={propertiesId} aria-labelledby={propertiesHeading} hidden={!propertiesOpen}
          className="w-full border-t border-divider pt-4 lg:w-72 lg:shrink-0 lg:self-stretch lg:border-t-0 lg:border-l lg:pt-0 lg:pl-6">
          {propertiesOpen && (
            <div className="grid gap-4">
              <h2 id={propertiesHeading} className="text-heading font-semibold">{t("agentExecutionConfig")}</h2>
              <dl className="grid grid-cols-[4.75rem_minmax(0,1fr)] items-center gap-x-3 gap-y-3 text-control">
                <Detail label={t("agentStatus")} inline>
                  <span className="flex items-center gap-2">
                    {dotTone && <StatusDot tone={dotTone} pulse={dotTone === "busy"} />}
                    {t(dotTone ? statusLabel[dotTone] : "agentHealthUnavailable")}
                  </span>
                </Detail>
                <Detail label={t("agentOwner")} inline>
                  <span className="flex items-center gap-2">
                    <Avatar kind="member" size="xs" name={creatorLabel} avatar={creator?.avatar} seed={creator?.userId ?? agent.createdBy} />
                    <span className="wrap-anywhere">{creatorLabel}</span>
                  </span>
                </Detail>
                <Detail label={t("agentVisibility")} inline>
                  {t(agent.visibility === "private" ? "agentVisibilityPrivate" :
                    agent.visibility === "members" ? "agentVisibilityMembers" :
                    agent.visibility === "workspace" ? "agentVisibilityWorkspace" : "agentVisibilityUnknown")}
                </Detail>
                <Detail label={t("agentRuntimeProperty")} inline>
                  {canManage && canUseActions ? (
                    <AgentRuntimePopover agentId={agent.id} runtimeId={agent.runtimeId} runtime={runtime} runtimes={runtimes ?? []} />
                  ) : runtime ? <AgentRuntimeValue runtime={runtime} />
                    : <AgentRuntime runtimeId={agent.runtimeId} runtimes={runtimes} cli="full" />}
                </Detail>
                <Detail label={t("agentModel")} inline>
                  {canManage ? (
                    <Button variant="ghost" size="sm" className="max-w-full justify-start px-1.5 text-left text-ink"
                      onClick={() => setDialog("edit")}>
                      <span className="truncate" title={agent.model}>{agent.model || t("agentModelDefault")}</span>
                    </Button>
                  ) : agent.model || t("agentModelDefault")}
                </Detail>
              </dl>

              <details className="border-t border-divider pt-3">
                <summary className="cursor-pointer rounded-control text-control font-medium text-muted hover:text-ink">
                  {t("agentAdvancedProperties")}
                </summary>
                <dl className="grid gap-3 pt-3 text-control">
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
                  <Detail label={t("agentRunCount")}>{formatCount(workload?.runCount ?? 0)}</Detail>
                  <Detail label={t("agentLastActive")}>
                    {workload?.lastActiveAt ? (
                      <time dateTime={workload.lastActiveAt} title={formatDateTime(workload.lastActiveAt)}>
                        {formatAgentRelativeTime(workload.lastActiveAt, mountedAt)}
                      </time>
                    ) : t("agentNeverRun")}
                  </Detail>
                </dl>
                {canManage && (
                  <Button variant="ghost" size="sm" className="mt-2" onClick={() => setDialog("edit")}>
                    {t("agentAllSettings")}
                  </Button>
                )}
              </details>
            </div>
          )}
        </aside>
      </div>
      {canUseActions && dialog === "chat" && <NewChatDialog initialAgentId={agent.id} onClose={close} />}
      {canUseActions && dialog === "assign" && <AssignIssueDialog agentId={agent.id} onClose={close} />}
      {canEdit && dialog === "settings" && (
        <AgentSettingsDialog agent={agent} runtimes={runtimes ?? []} canManage={canManage} canEditGeneral={canEdit} onClose={close} />
      )}
      {canEdit && dialog === "edit" && <AgentForm agent={agent} runtimes={runtimes ?? []} onClose={close} />}
      {dialog === "promptHistory" && <AgentPromptHistoryDialog agent={agent} canManage={canManage} onClose={close} />}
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

function Detail({ label, children, inline = false }: { label: string; children: ReactNode; inline?: boolean }) {
  return <div className={inline ? "contents" : "min-w-0"}>
    <dt className="text-caption text-muted">{label}</dt>
    <dd className="min-w-0 wrap-anywhere">{children}</dd>
  </div>;
}

const MAX_CONVERSATION_STARTERS = 6;

function AgentConversationStartersSection({ agent, canManage }: { agent: Agent; canManage: boolean }) {
  const workspace = useWorkspace();
  const api = useApi();
  const updateAgent = useUpdateAgentMutation(api, workspace.id);
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState<AgentConversationStarter[]>([]);
  const [validationError, setValidationError] = useState<string | null>(null);

  const startEditing = () => {
    setDraft(agent.conversationStarters.map(item => ({ ...item })));
    setValidationError(null);
    updateAgent.reset();
    setEditing(true);
  };

  const cancelEditing = () => {
    setEditing(false);
    setValidationError(null);
    updateAgent.reset();
  };

  const handleSave = () => {
    const normalized: AgentConversationStarter[] = [];
    for (const item of draft) {
      const label = item.label.trim();
      const prompt = item.prompt.trim();
      if (!label || !prompt) {
        setValidationError(t("agentConversationStarterInvalid"));
        return;
      }
      normalized.push({ label, prompt });
    }
    setValidationError(null);
    updateAgent.mutate(
      { id: agent.id, input: { conversationStarters: normalized } },
      { onSuccess: () => setEditing(false) },
    );
  };

  return (
    <section className="grid gap-2">
      <div className="flex items-center justify-between gap-2">
        <h2 className="text-heading font-semibold">{t("agentConversationStarters")}</h2>
        {canManage && !editing && (
          <Button variant="ghost" size="sm" onClick={startEditing}>
            {t("agentConversationStartersEdit")}
          </Button>
        )}
      </div>

      {!editing ? (
        agent.conversationStarters.length === 0 ? (
          <p className="max-w-prose text-control text-muted">{t("agentConversationStartersEmpty")}</p>
        ) : (
          <ul className="grid max-w-prose gap-2">
            {agent.conversationStarters.map((starter, index) => (
              <li key={`${index}:${starter.label}`} className="rounded-control border border-divider bg-surface px-3 py-2">
                <div className="text-control font-medium text-ink">{starter.label}</div>
                <p className="mt-0.5 text-caption text-muted whitespace-pre-wrap wrap-anywhere">{starter.prompt}</p>
              </li>
            ))}
          </ul>
        )
      ) : (
        <div className="grid max-w-prose gap-3 rounded-card border border-divider bg-surface p-3">
          <p className="text-caption text-muted">{t("agentConversationStartersHint")}</p>
          {draft.map((starter, index) => (
            <div key={index} className="grid gap-2 rounded-control border border-divider bg-surface-subtle p-2.5">
              <div className="flex items-start justify-between gap-2">
                <div className="flex-1">
                  <Field label={t("agentConversationStarterLabel")}>
                    {control => (
                      <Input
                        {...control}
                        value={starter.label}
                        placeholder={t("agentConversationStarterLabelPlaceholder")}
                        onChange={event => {
                          const value = event.target.value;
                          setDraft(prev => prev.map((item, idx) => idx === index ? { ...item, label: value } : item));
                        }}
                      />
                    )}
                  </Field>
                </div>
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  onClick={() => setDraft(prev => prev.filter((_, idx) => idx !== index))}
                >
                  {t("agentConversationStarterRemove")}
                </Button>
              </div>
              <Field label={t("agentConversationStarterPrompt")}>
                {control => (
                  <Textarea
                    {...control}
                    rows={2}
                    value={starter.prompt}
                    placeholder={t("agentConversationStarterPromptPlaceholder")}
                    onChange={event => {
                      const value = event.target.value;
                      setDraft(prev => prev.map((item, idx) => idx === index ? { ...item, prompt: value } : item));
                    }}
                  />
                )}
              </Field>
            </div>
          ))}
          {validationError && <Callout tone="warning" role="alert">{validationError}</Callout>}
          {updateAgent.isError && <Callout tone="warning" role="alert">{errorMessage(updateAgent.error)}</Callout>}
          <div className="flex flex-wrap items-center justify-between gap-2">
            <Button
              type="button"
              variant="secondary"
              size="sm"
              disabled={draft.length >= MAX_CONVERSATION_STARTERS}
              onClick={() => setDraft(prev => [...prev, { label: "", prompt: "" }])}
            >
              {t("agentConversationStarterAdd")}
            </Button>
            <div className="flex items-center gap-2">
              <Button type="button" variant="ghost" size="sm" onClick={cancelEditing} disabled={updateAgent.isPending}>
                {t("cancel")}
              </Button>
              <Button type="button" size="sm" onClick={handleSave} loading={updateAgent.isPending}>
                {t("save")}
              </Button>
            </div>
          </div>
        </div>
      )}
    </section>
  );
}
