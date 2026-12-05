"use client";

import { agentsQueryOptions, paths, useEnableChiefOfStaffMutation, type AgentBuilderDraft } from "@baton/core";
import {
  Avatar, Badge, BotIcon, Button, Callout, DataTable, EmptyState, SegmentedControl, StatusDot, TableBody, TableCell,
  TableHead, TableHeaderCell, TableRow,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useId, useState } from "react";
import { formatCount, formatDateTime, t, useLanguage } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { RuntimeCLIBadge, RuntimeStatus, useRuntimes } from "../shared/runtime-display";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { canManageAgents } from "../shared/agent-display";
import { useAgentWorkload } from "../shared/agent-workload";
import { useAgentBuilderStorage } from "./agent-builder-storage";
import { AgentGuardrailBadges } from "./agent-fields";
import { formatAgentRelativeTime } from "./agent-relative-time";
import { CreateAgentWizard } from "./create-agent-wizard";
import { GenerateAgentDialog } from "./generate-agent-dialog";
import { WorkforceHeader } from "./workforce-header";
import { TeamShell } from "../shared/team-shell";

type DialogState =
  | { type: "generate" }
  | { type: "create"; draft?: AgentBuilderDraft; runtimeId?: string; skillIds?: string[] };

export function AgentsPage() {
  useLanguage();
  const workspace = useWorkspace();
  const api = useApi();
  const { push } = useNavigation();
  const agentsQuery = useQuery(agentsQueryOptions(api, workspace.id, { includeArchived: true }));
  const enableChief = useEnableChiefOfStaffMutation(api, workspace.id);
  const runtimesQuery = useRuntimes();
  const workloadByAgentId = useAgentWorkload();
  const [archived, setArchived] = useState(false);
  const [dialog, setDialog] = useState<DialogState>();
  const builderStorage = useAgentBuilderStorage();
  const [mountedAt] = useState(() => Date.now());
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
      {canManage && allAgents && !allAgents.some(agent => agent.isChiefOfStaff && !agent.archivedAt) && (
        <div className="grid gap-2">
          <Callout>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <p>{t("agentChiefInactive")}</p>
              <Button size="sm" variant="secondary" loading={enableChief.isPending} onClick={() => enableChief.mutate()}>
                {t("agentEnableChief")}
              </Button>
            </div>
          </Callout>
          {enableChief.isError && <Callout tone="warning" role="alert">{errorMessage(enableChief.error)}</Callout>}
        </div>
      )}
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
            <TableHeaderCell>{t("agentName")}</TableHeaderCell>
            <TableHeaderCell>{t("agentRuntime")}</TableHeaderCell>
            <TableHeaderCell>{t("agentModel")}</TableHeaderCell>
            <TableHeaderCell className="hidden md:table-cell">{t("agentLastActive")}</TableHeaderCell>
            <TableHeaderCell align="end" className="hidden sm:table-cell">{t("agentRunCount")}</TableHeaderCell>
            <TableHeaderCell align="end" className="hidden xl:table-cell">{t("agentConcurrency")}</TableHeaderCell>
            <TableHeaderCell>{t("agentStatus")}</TableHeaderCell>
          </TableHead>
          <TableBody>
            {agents.map(agent => {
              const boundRuntime = agent.runtimeId ? runtimeById.get(agent.runtimeId) : undefined;
              const workload = workloadByAgentId.get(agent.id);
              const isBusy = Boolean(boundRuntime?.online && (workload?.running ?? 0) > 0);
              const dotTone = agent.archivedAt
                ? "offline"
                : boundRuntime?.online
                  ? (isBusy ? "busy" : "online")
                  : "offline";
              const runCount = workload?.runCount ?? 0;
              const lastActiveAt = workload?.lastActiveAt ?? null;

              return (
                <TableRow key={agent.id}>
                  <TableHeaderCell scope="row" className="min-w-44">
                    <div className="flex items-start gap-3">
                      <Avatar name={agent.name} kind="agent" size="sm" className="mt-0.5"
                        avatar={agent.avatar} seed={agent.id} isChiefOfStaff={agent.isChiefOfStaff}
                        badge={<StatusDot tone={dotTone} pulse={dotTone === "busy"} />} />
                      <div className="min-w-0">
                        <div className="flex flex-wrap items-center gap-2">
                          <NavigationLink variant="title" className="wrap-anywhere" href={paths.agent(workspace.slug, agent.id)}>{agent.name}</NavigationLink>
                          {agent.visibility === "members" && <Badge tone="accent">{t("agentVisibilityMembers")}</Badge>}
                          {agent.archivedAt && <Badge tone="neutral">{t("agentArchived")}</Badge>}
                          <AgentGuardrailBadges agent={agent} />
                        </div>
                        {agent.description && <p className="mt-0.5 text-caption font-normal text-muted wrap-anywhere">{agent.description}</p>}
                      </div>
                    </div>
                  </TableHeaderCell>
                  <TableCell>
                    {!agent.runtimeId ? (
                      <span className="text-caption text-muted">{t("agentNoRuntime")}</span>
                    ) : runtimes === undefined ? (
                      <code className="text-caption wrap-anywhere">{agent.runtimeId}</code>
                    ) : !boundRuntime ? (
                      <span className="text-caption text-muted">{t("agentRuntimeUnavailable")}</span>
                    ) : (
                      <div className="flex flex-wrap items-center gap-2">
                        <RuntimeCLIBadge cliKind={boundRuntime.cliKind} />
                        <span className="text-caption text-muted wrap-anywhere">{boundRuntime.machineName}</span>
                      </div>
                    )}
                  </TableCell>
                  <TableCell className="max-w-44">
                    {agent.model ? (
                      <span
                        title={agent.model}
                        className="inline-flex max-w-full items-center rounded-md border border-divider bg-surface-subtle/60 px-2 py-0.5 font-mono text-dense text-ink"
                      >
                        <span className="truncate">{agent.model}</span>
                      </span>
                    ) : (
                      <span className="inline-flex items-center whitespace-nowrap rounded-md border border-divider/70 bg-surface-subtle/30 px-2 py-0.5 font-mono text-dense text-muted">
                        {t("agentModelDefault")}
                      </span>
                    )}
                  </TableCell>
                  <TableCell className="hidden whitespace-nowrap text-caption text-muted tabular-nums md:table-cell">
                    {lastActiveAt ? (
                      <time dateTime={lastActiveAt} title={formatDateTime(lastActiveAt)}>
                        {formatAgentRelativeTime(lastActiveAt, mountedAt)}
                      </time>
                    ) : (
                      <span>{t("agentNeverRun")}</span>
                    )}
                  </TableCell>
                  <TableCell numeric className="hidden text-caption text-ink sm:table-cell">
                    {t("agentRunCountValue", { count: formatCount(runCount) })}
                  </TableCell>
                  <TableCell numeric className="hidden text-caption text-muted xl:table-cell">
                    {agent.maxConcurrency}
                  </TableCell>
                  <TableCell className="whitespace-nowrap">
                    {runtimes === undefined ? (
                      <span className="text-muted">—</span>
                    ) : isBusy ? (
                      <Badge tone="info">
                        <StatusDot tone="busy" pulse />
                        {t("agentStatusOnlineRunning")}
                      </Badge>
                    ) : (
                      <RuntimeStatus online={Boolean(boundRuntime?.online)} />
                    )}
                  </TableCell>
                </TableRow>
              );
            })}
          </TableBody>
        </DataTable>
      )}
      {canManage && dialog?.type === "generate" && <GenerateAgentDialog runtimes={onlineRuntimes} onClose={close}
        onCreated={agent => { close(); push(paths.agent(workspace.slug, agent.id)); }}
        onMoreSettings={({ draft, runtimeId, skillIds }) => setDialog({ type: "create", draft, runtimeId, skillIds })} />}
      {canManage && dialog?.type === "create" && <CreateAgentWizard runtimes={runtimes ?? []} draft={dialog.draft}
        draftRuntimeId={dialog.runtimeId} initialSkillIds={dialog.skillIds}
        onCreated={dialog.draft ? builderStorage.clear : undefined}
        onClose={close} onOpen={id => push(paths.agent(workspace.slug, id))} />}
      </section>
    </TeamShell>
  );
}
