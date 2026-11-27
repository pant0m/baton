"use client";

import { agentsQueryOptions, paths, type GenerateAgentDraft } from "@baton/core";
import { Badge, Button } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useId, useState } from "react";
import { t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useRuntimes } from "../runtimes/runtime-display";
import { LoadFeedback } from "../settings/settings-controls";
import { AgentRuntime, canManageAgents } from "./agent-display";
import { CreateAgentWizard } from "./create-agent-wizard";
import { GenerateAgentDialog } from "./generate-agent-dialog";

type DialogState = { type: "generate" } | { type: "create"; draft?: GenerateAgentDraft; runtimeId?: string };

export function AgentsPage() {
  const workspace = useWorkspace();
  const api = useApi();
  const { push } = useNavigation();
  const agentsQuery = useQuery(agentsQueryOptions(api, workspace.id, { includeArchived: true }));
  const runtimesQuery = useRuntimes();
  const [archived, setArchived] = useState(false);
  const [dialog, setDialog] = useState<DialogState>();
  const generationHint = useId();
  const close = () => setDialog(undefined);
  const canManage = canManageAgents(workspace.role);
  const runtimes = runtimesQuery.data?.runtimes;
  const onlineRuntimes = runtimes?.filter(runtime => runtime.online) ?? [];
  const agents = agentsQuery.data?.agents.filter(agent => Boolean(agent.archivedAt) === archived);
  const showGenerationHint = runtimes !== undefined && onlineRuntimes.length === 0;

  return (
    <section className="mx-auto grid max-w-5xl gap-6">
      <header className="flex flex-wrap items-start justify-between gap-4">
        <h1 className="text-title font-semibold tracking-tight">{t("agents")}</h1>
        {canManage && (
          <div className="grid gap-2">
            <div className="flex flex-wrap gap-2">
              <Button onClick={() => setDialog({ type: "create" })}>{t("agentCreate")}</Button>
              <Button variant="ghost" disabled={onlineRuntimes.length === 0}
                aria-describedby={showGenerationHint ? generationHint : undefined}
                onClick={() => setDialog({ type: "generate" })}>{t("agentGenerate")}</Button>
            </div>
            {showGenerationHint && <p id={generationHint} className="text-caption text-muted">{t("agentGenerateOfflineHint")}</p>}
          </div>
        )}
      </header>
      <div role="group" aria-label={t("agentFilter")} className="flex flex-wrap gap-2">
        <Button variant={archived ? "ghost" : "primary"} aria-pressed={!archived}
          onClick={() => setArchived(false)}>{t("agentActive")}</Button>
        <Button variant={archived ? "primary" : "ghost"} aria-pressed={archived}
          onClick={() => setArchived(true)}>{t("agentArchived")}</Button>
      </div>
      <LoadFeedback queries={[agentsQuery, runtimesQuery]} />
      {agents?.length === 0 && <p className="rounded-panel border border-divider bg-surface p-6 text-muted">
        {t(archived ? "agentArchivedEmpty" : "agentActiveEmpty")}
      </p>}
      {!!agents?.length && (
        <div className="overflow-x-auto rounded-panel border border-divider bg-surface">
          <table className="w-full text-left">
            <thead className="border-b border-divider text-caption text-muted">
              <tr>
                {(["agentName", "agentRuntime", "agentModel", "agentConcurrency"] as const).map(key => (
                  <th key={key} scope="col" className="px-4 py-3 font-medium whitespace-nowrap">{t(key)}</th>
                ))}
              </tr>
            </thead>
            <tbody className="divide-y divide-divider">
              {agents.map(agent => (
                <tr key={agent.id}>
                  <th scope="row" className="min-w-40 px-4 py-3 font-medium">
                    <div className="flex flex-wrap items-center gap-2">
                      <NavigationLink className="wrap-anywhere" href={paths.agent(workspace.slug, agent.id)}>{agent.name}</NavigationLink>
                      {agent.archivedAt && <Badge>{t("agentArchived")}</Badge>}
                    </div>
                    {agent.description && <p className="mt-1 text-caption font-normal text-muted wrap-anywhere">{agent.description}</p>}
                  </th>
                  <td className="px-4 py-3"><AgentRuntime runtimeId={agent.runtimeId} runtimes={runtimes} /></td>
                  <td className="px-4 py-3 wrap-anywhere">{agent.model || t("agentDefault")}</td>
                  <td className="px-4 py-3 tabular-nums">{agent.maxConcurrency}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {canManage && dialog?.type === "generate" && <GenerateAgentDialog runtimes={onlineRuntimes} onClose={close}
        onDraft={(draft, runtimeId) => setDialog({ type: "create", draft, runtimeId })} />}
      {canManage && dialog?.type === "create" && <CreateAgentWizard runtimes={runtimes ?? []} draft={dialog.draft}
        draftRuntimeId={dialog.runtimeId} onClose={close} onOpen={id => push(paths.agent(workspace.slug, id))} />}
    </section>
  );
}
