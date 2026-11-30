"use client";

import {
  agentQueryOptions, membersQueryOptions, paths, useArchiveAgentMutation, useRestoreAgentMutation,
  type Agent, type Runtime,
} from "@baton/core";
import { Avatar, Badge, Button, ConfirmDialog, SpeechIcon, StatusDot } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import { NewChatDialog } from "../chats/new-chat-dialog";
import { useQuickChat } from "../chats/quick-chat-context";
import { errorMessage } from "../shared/error-message";
import { t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { AgentMCPPanel } from "../mcp/agent-mcp-panel";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { RuntimeTimestamp, useRuntimes } from "../shared/runtime-display";
import { LoadFeedback } from "../shared/load-feedback";
import { AgentRuntime, canManageAgents, thinkingLabel } from "../shared/agent-display";
import { AgentGuardrailBadges } from "./agent-fields";
import { AgentForm } from "./agent-form";
import { AgentRecentRuns } from "./agent-recent-runs";
import { AgentSkillsPanel } from "./agent-skills-panel";
import { AssignIssueDialog } from "./assign-issue-dialog";
import { findById, findMember } from "../shared/actor-directory";

export function AgentDetailPage({ id }: { id: string }) {
  const workspace = useWorkspace();
  const api = useApi();
  const agent = useQuery(agentQueryOptions(api, workspace.id, id));
  const runtimes = useRuntimes();

  return (
    <section className="mx-auto grid max-w-5xl gap-5">
      <div className="justify-self-start">
        <NavigationLink variant="title" className="text-caption text-muted! hover:text-ink!" href={paths.agents(workspace.slug)}>{t("agentBackToList")}</NavigationLink>
      </div>
      {!agent.data && <h1 className="text-title font-semibold tracking-tight">{t("agents")}</h1>}
      <LoadFeedback queries={[agent, runtimes]} />
      {agent.data && <AgentDetail key={agent.data.id} agent={agent.data} runtimes={runtimes.data?.runtimes} />}
    </section>
  );
}

function AgentDetail({ agent, runtimes }: { agent: Agent; runtimes?: readonly Runtime[] }) {
  const workspace = useWorkspace();
  const api = useApi();
  const members = useQuery(membersQueryOptions(api, workspace.id));
  const creator = findMember(members.data?.members, agent.createdBy);
  const runtime = findById(runtimes, agent.runtimeId);
  const canManage = canManageAgents(workspace.role);
  const canUseActions = canManage && !agent.archivedAt;
  const quickChat = useQuickChat();
  const archive = useArchiveAgentMutation(api, workspace.id);
  const restore = useRestoreAgentMutation(api, workspace.id);
  const [dialog, setDialog] = useState<"edit" | "archive" | "restore" | "chat" | "assign">();
  const close = () => setDialog(undefined);
  const statusMutation = dialog === "archive" ? archive : restore;
  const dotTone = agent.archivedAt ? "warning" : runtime ? (runtime.online ? "online" : "offline") : undefined;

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
              badge={dotTone ? <StatusDot tone={dotTone} /> : undefined} />
            <div className="flex min-w-0 flex-wrap items-center gap-2">
              <h1 className="text-title font-semibold tracking-tight wrap-anywhere">{agent.name}</h1>
              {agent.archivedAt && <Badge tone="neutral">{t("agentArchived")}</Badge>}
            </div>
          </div>
          {canManage && (
            <div className="flex flex-wrap gap-2">
              <Button variant="secondary" size="sm" onClick={() => setDialog("edit")}>{t("agentEdit")}</Button>
              {(!agent.isChiefOfStaff || agent.archivedAt) && (
                <Button variant="secondary" size="sm" onClick={() => setDialog(agent.archivedAt ? "restore" : "archive")}>
                  {t(agent.archivedAt ? "agentRestore" : "agentArchive")}
                </Button>
              )}
            </div>
          )}
        </div>
        {agent.description && <p className="max-w-prose text-[13.5px] whitespace-pre-wrap text-muted wrap-anywhere">{agent.description}</p>}
        {canUseActions && <div className="flex flex-wrap gap-2">
          <Button onClick={() => setDialog("chat")}>{t("agentStartChat")}</Button>
          {quickChat && (
            <Button variant="secondary" aria-label={t("quickChatWithNamedAgent", { name: agent.name })}
              onClick={() => quickChat.openDrawer({ agentId: agent.id })}>
              <SpeechIcon />
              {t("quickChatWithAgent")}
            </Button>
          )}
          <Button variant="secondary" onClick={() => setDialog("assign")}>{t("agentAssignIssue")}</Button>
        </div>}
      </header>
      <div className="grid items-start gap-5 lg:grid-cols-[minmax(0,1fr)_minmax(0,17rem)]">
        <div className="grid min-w-0 gap-5">
          <AgentRecentRuns agentId={agent.id} />
          <section className="grid gap-3 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)">
            <h2 className="text-heading font-semibold">{t("agentInstructions")}</h2>
            <p className="max-w-prose whitespace-pre-wrap wrap-anywhere">{agent.instructions || t("agentNone")}</p>
          </section>
          <AgentSkillsPanel agentId={agent.id} canManage={canManage} />
          <AgentMCPPanel agentId={agent.id} canManage={canManage} />
        </div>
        <section className="grid gap-4 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)">
          <h2 className="text-heading font-semibold">{t("agentExecutionConfig")}</h2>
          <dl className="grid gap-3">
            <Detail label={t("agentRuntime")}>
              <span className="flex items-start gap-2">
                {runtime && <StatusDot tone={runtime.online ? "online" : "offline"} className="mt-2" />}
                <AgentRuntime runtimeId={agent.runtimeId} runtimes={runtimes} cli="full" />
              </span>
            </Detail>
            <Detail label={t("agentModel")}>{agent.model || t("agentDefault")}</Detail>
            <Detail label={t("agentThinking")}>{thinkingLabel(agent.thinkingLevel)}</Detail>
            <Detail label={t("agentConcurrency")}>{agent.maxConcurrency}</Detail>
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
            <Detail label={t("agentCreator")}>{creator?.name || agent.createdBy || t("agentNone")}</Detail>
            <Detail label={t("agentCreatedAt")}><RuntimeTimestamp value={agent.createdAt} /></Detail>
            <Detail label={t("agentUpdatedAt")}><RuntimeTimestamp value={agent.updatedAt} /></Detail>
            {agent.archivedAt && <Detail label={t("agentArchivedAt")}><RuntimeTimestamp value={agent.archivedAt} /></Detail>}
          </dl>
        </section>
      </div>
      {canUseActions && dialog === "chat" && <NewChatDialog initialAgentId={agent.id} onClose={close} />}
      {canUseActions && dialog === "assign" && <AssignIssueDialog agentId={agent.id} onClose={close} />}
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
