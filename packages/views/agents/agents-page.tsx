"use client";

import { agentsQueryOptions, paths, type GenerateAgentDraft } from "@baton/core";
import {
  Avatar, Badge, BotIcon, Button, DataTable, EmptyState, SegmentedControl, StatusDot, TableBody, TableCell,
  TableHead, TableHeaderCell, TableRow,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useId, useState } from "react";
import { t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useRuntimes } from "../shared/runtime-display";
import { LoadFeedback } from "../shared/load-feedback";
import { AgentRuntime, canManageAgents } from "../shared/agent-display";
import { AgentGuardrailBadges } from "./agent-fields";
import { CreateAgentWizard } from "./create-agent-wizard";
import { GenerateAgentDialog } from "./generate-agent-dialog";
import { WorkforceHeader } from "./workforce-header";
import { TeamShell } from "../shared/team-shell";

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
    <TeamShell activeSection="agents">
      <section className="grid gap-5">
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
        <DataTable>
          <TableHead>
            {(["agentName", "agentRuntime", "agentModel", "agentConcurrency"] as const).map(key => (
              <TableHeaderCell key={key}>{t(key)}</TableHeaderCell>
            ))}
          </TableHead>
          <TableBody>
            {agents.map(agent => {
              const boundRuntime = agent.runtimeId ? runtimeById.get(agent.runtimeId) : undefined;
              const dotTone = agent.archivedAt ? "offline" : boundRuntime?.online ? "online" : "offline";
              return (
                <TableRow key={agent.id}>
                  <TableHeaderCell scope="row" className="min-w-44">
                    <div className="flex items-start gap-3">
                      <Avatar name={agent.name} kind="agent" size="sm" className="mt-0.5"
                        avatar={agent.avatar} seed={agent.id} isChiefOfStaff={agent.isChiefOfStaff}
                        badge={<StatusDot tone={dotTone} />} />
                      <div className="min-w-0">
                        <div className="flex flex-wrap items-center gap-2">
                          <NavigationLink variant="title" className="wrap-anywhere" href={paths.agent(workspace.slug, agent.id)}>{agent.name}</NavigationLink>
                          {agent.archivedAt && <Badge tone="neutral">{t("agentArchived")}</Badge>}
                          <AgentGuardrailBadges agent={agent} />
                        </div>
                        {agent.description && <p className="mt-0.5 text-caption font-normal text-muted wrap-anywhere">{agent.description}</p>}
                      </div>
                    </div>
                  </TableHeaderCell>
                  <TableCell><AgentRuntime runtimeId={agent.runtimeId} runtimes={runtimes} cli="kind" /></TableCell>
                  <TableCell className="text-caption text-muted wrap-anywhere">{agent.model || t("agentDefault")}</TableCell>
                  <TableCell className="tabular-nums">{agent.maxConcurrency}</TableCell>
                </TableRow>
              );
            })}
          </TableBody>
        </DataTable>
      )}
      {canManage && dialog?.type === "generate" && <GenerateAgentDialog runtimes={onlineRuntimes} onClose={close}
        onDraft={(draft, runtimeId) => setDialog({ type: "create", draft, runtimeId })} />}
      {canManage && dialog?.type === "create" && <CreateAgentWizard runtimes={runtimes ?? []} draft={dialog.draft}
        draftRuntimeId={dialog.runtimeId} onClose={close} onOpen={id => push(paths.agent(workspace.slug, id))} />}
      </section>
    </TeamShell>
  );
}
