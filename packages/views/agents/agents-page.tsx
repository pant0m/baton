"use client";

import { agentsQueryOptions, paths, type GenerateAgentDraft } from "@baton/core";
import { Avatar, Badge, BotIcon, Button, EmptyState, SegmentedControl, StatusDot } from "@baton/ui";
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
import { WorkforceHeader } from "./workforce-header";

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
  const runtimeById = new Map(runtimes?.map(runtime => [runtime.id, runtime]));
  const onlineRuntimes = runtimes?.filter(runtime => runtime.online) ?? [];
  const allAgents = agentsQuery.data?.agents;
  const activeCount = allAgents?.filter(agent => !agent.archivedAt).length;
  const archivedCount = allAgents?.filter(agent => Boolean(agent.archivedAt)).length;
  const agents = allAgents?.filter(agent => Boolean(agent.archivedAt) === archived);
  const showGenerationHint = runtimes !== undefined && onlineRuntimes.length === 0;

  return (
    <section className="mx-auto grid max-w-5xl gap-5">
      <WorkforceHeader
        activeTab="agents"
        actions={canManage && (
          <div className="grid justify-items-end gap-2">
            <div className="flex flex-wrap gap-2">
              <Button onClick={() => setDialog({ type: "create" })}>{t("agentCreate")}</Button>
              <Button variant="secondary" disabled={onlineRuntimes.length === 0}
                aria-describedby={showGenerationHint ? generationHint : undefined}
                onClick={() => setDialog({ type: "generate" })}>{t("agentGenerate")}</Button>
            </div>
            {showGenerationHint && <p id={generationHint} className="text-caption text-muted">{t("agentGenerateOfflineHint")}</p>}
          </div>
        )}
      />
      <div className="flex flex-wrap items-center justify-between gap-3">
        <SegmentedControl
          label={t("agentFilter")}
          value={archived ? "archived" : "active"}
          onChange={value => setArchived(value === "archived")}
          options={[
            { value: "active", label: t("agentActive"), count: activeCount },
            { value: "archived", label: t("agentArchived"), count: archivedCount },
          ]}
        />
      </div>
      <LoadFeedback queries={[agentsQuery, runtimesQuery]} />
      {agents?.length === 0 && (
        <EmptyState
          icon={<BotIcon />}
          title={t(archived ? "agentArchivedEmpty" : "agentActiveEmpty")}
          action={!archived && canManage ? <Button onClick={() => setDialog({ type: "create" })}>{t("agentCreate")}</Button> : undefined}
        />
      )}
      {!!agents?.length && (
        <div className="overflow-x-auto rounded-panel border border-divider bg-surface shadow-(--shadow-card)">
          <table className="w-full text-left text-[13.5px]">
            <thead className="border-b border-divider bg-surface-subtle/60 text-caption text-muted">
              <tr>
                {(["agentName", "agentRuntime", "agentModel", "agentConcurrency"] as const).map(key => (
                  <th key={key} scope="col" className="px-4 py-2.5 font-medium whitespace-nowrap">{t(key)}</th>
                ))}
              </tr>
            </thead>
            <tbody className="divide-y divide-divider">
              {agents.map(agent => {
                const boundRuntime = agent.runtimeId ? runtimeById.get(agent.runtimeId) : undefined;
                const dotTone = agent.archivedAt ? "offline" : boundRuntime?.online ? "online" : "offline";
                return (
                  <tr key={agent.id} className="transition-colors hover:bg-surface-subtle/50">
                    <th scope="row" className="min-w-44 px-4 py-2.5 font-medium">
                      <div className="flex items-start gap-3">
                        <Avatar name={agent.name} kind="agent" size="sm" className="mt-0.5"
                          badge={<StatusDot tone={dotTone} />} />
                        <div className="min-w-0">
                          <div className="flex flex-wrap items-center gap-2">
                            <NavigationLink variant="title" className="wrap-anywhere" href={paths.agent(workspace.slug, agent.id)}>{agent.name}</NavigationLink>
                            {agent.archivedAt && <Badge tone="neutral">{t("agentArchived")}</Badge>}
                          </div>
                          {agent.description && <p className="mt-0.5 text-caption font-normal text-muted wrap-anywhere">{agent.description}</p>}
                        </div>
                      </div>
                    </th>
                    <td className="px-4 py-2.5"><AgentRuntime runtimeId={agent.runtimeId} runtimes={runtimes} cli="kind" /></td>
                    <td className="px-4 py-2.5 text-caption text-muted wrap-anywhere">{agent.model || t("agentDefault")}</td>
                    <td className="px-4 py-2.5 tabular-nums">{agent.maxConcurrency}</td>
                  </tr>
                );
              })}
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
