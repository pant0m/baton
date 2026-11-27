"use client";

import {
  agentQueryOptions, membersQueryOptions, paths, useArchiveAgentMutation, useRestoreAgentMutation,
  type Agent, type Runtime,
} from "@baton/core";
import { Badge, Button, ConfirmDialog } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import { errorMessage } from "../error-message";
import { format, t } from "../i18n";
import { tCollab } from "../i18n/zh-collab";
import { useWorkspace } from "../layout/workspace-guard";
import { AgentMCPPanel } from "../mcp/agent-mcp-panel";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { RuntimeTimestamp, useRuntimes } from "../runtimes/runtime-display";
import { LoadFeedback } from "../settings/settings-controls";
import { AgentRuntime, canManageAgents, thinkingLabel } from "./agent-display";
import { AgentForm } from "./agent-form";
import { AgentSkillsPanel } from "./agent-skills-panel";

export function AgentDetailPage({ id }: { id: string }) {
  const workspace = useWorkspace();
  const api = useApi();
  const agent = useQuery(agentQueryOptions(api, workspace.id, id));
  const runtimes = useRuntimes();

  return (
    <section className="mx-auto grid max-w-5xl gap-6">
      <div className="justify-self-start">
        <NavigationLink href={paths.agents(workspace.slug)}>{t("agentBackToList")}</NavigationLink>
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
  const creator = members.data?.members.find(member => member.userId === agent.createdBy);
  const canManage = canManageAgents(workspace.role);
  const archive = useArchiveAgentMutation(api, workspace.id);
  const restore = useRestoreAgentMutation(api, workspace.id);
  const [dialog, setDialog] = useState<"edit" | "archive" | "restore">();
  const close = () => setDialog(undefined);
  const statusMutation = dialog === "archive" ? archive : restore;

  function closeConfirmation() {
    statusMutation.reset();
    close();
  }

  return (
    <>
      <header className="grid gap-3">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="flex flex-wrap items-center gap-2">
            <h1 className="text-title font-semibold tracking-tight wrap-anywhere">{agent.name}</h1>
            {agent.archivedAt && <Badge>{t("agentArchived")}</Badge>}
          </div>
          {canManage && (
            <div className="flex flex-wrap gap-2">
              <Button variant="ghost" onClick={() => setDialog("edit")}>{t("agentEdit")}</Button>
              <Button variant="ghost" onClick={() => setDialog(agent.archivedAt ? "restore" : "archive")}>
                {t(agent.archivedAt ? "agentRestore" : "agentArchive")}
              </Button>
            </div>
          )}
        </div>
        {agent.description && <p className="max-w-prose whitespace-pre-wrap wrap-anywhere">{agent.description}</p>}
        <dl className="flex flex-wrap gap-x-8 gap-y-3">
          <Detail label={t("agentRuntime")}><AgentRuntime runtimeId={agent.runtimeId} runtimes={runtimes} /></Detail>
          <Detail label={t("agentModel")}>{agent.model || t("agentDefault")}</Detail>
          <Detail label={t("agentThinking")}>{thinkingLabel(agent.thinkingLevel)}</Detail>
          <Detail label={t("agentConcurrency")}>{agent.maxConcurrency}</Detail>
        </dl>
      </header>
      <section className="grid gap-3 rounded-panel border border-divider bg-surface p-4">
        <h2 className="text-heading font-semibold">{t("agentInstructions")}</h2>
        <p className="max-w-prose whitespace-pre-wrap wrap-anywhere">{agent.instructions || t("agentNone")}</p>
      </section>
      <section className="grid gap-4 rounded-panel border border-divider bg-surface p-4">
        <h2 className="text-heading font-semibold">{t("agentExecutionConfig")}</h2>
        <dl className="grid gap-4">
          <Detail label={t("agentCustomArgs")}>
            {agent.customArgs.length ? <ol className="list-decimal space-y-1 pl-5">
              {agent.customArgs.map((arg, index) => <li key={index}><code className="whitespace-pre-wrap">{arg}</code></li>)}
            </ol> : t("agentNone")}
          </Detail>
          <Detail label={format(t("agentEnvCount"), { count: agent.envVarKeys.length })}>
            {agent.envVarKeys.length ? <ul className="flex flex-wrap gap-2">
              {agent.envVarKeys.map(key => <li key={key}><Badge><code>{key}</code></Badge></li>)}
            </ul> : t("agentNone")}
          </Detail>
        </dl>
      </section>
      <dl className="flex flex-wrap gap-x-8 gap-y-3">
        <Detail label={tCollab("agentCreator")}>{creator?.name || agent.createdBy || t("agentNone")}</Detail>
        <Detail label={t("agentCreatedAt")}><RuntimeTimestamp value={agent.createdAt} /></Detail>
        <Detail label={t("agentUpdatedAt")}><RuntimeTimestamp value={agent.updatedAt} /></Detail>
        {agent.archivedAt && <Detail label={t("agentArchivedAt")}><RuntimeTimestamp value={agent.archivedAt} /></Detail>}
      </dl>
      <AgentSkillsPanel agentId={agent.id} canManage={canManage} />
      <AgentMCPPanel agentId={agent.id} canManage={canManage} />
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
