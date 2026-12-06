"use client";

import {
  agentWorkloadQueryOptions, cliKindLabel, membersQueryOptions, useDeleteRuntimeMutation,
  useRuntimeMetrics, useRuntimeProfiles, type Runtime, type RuntimeProfile,
} from "@baton/core";
import {
  Avatar, Badge, Button, Checkbox, ConfirmDialog, DataTable, EmptyState, Menu, MonitorIcon, MoreHorizontalIcon, StatusDot,
  TableBody, TableCell, TableHead, TableHeaderCell, TableRow, TerminalIcon,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { Fragment, useId, useMemo, useState } from "react";
import { findMember } from "../shared/actor-directory";
import { useWorkspaceAgents } from "../shared/actor-options";
import { canManageAgents } from "../shared/agent-display";
import { errorMessage } from "../shared/error-message";
import { t, useLanguage } from "../i18n";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { useDesktopBridge, useDesktopState } from "../platform/desktop-bridge";
import { useWorkspace } from "../platform/workspace-guard";
import { LoadFeedback } from "../shared/load-feedback";
import { CLILogo } from "../shared/cli-logo";
import { cliKindTone, RuntimeCLIBadge, RuntimeStatus, RuntimeTimestamp, sortMachineRuntimes, useRuntimes } from "../shared/runtime-display";
import { TeamShell } from "../shared/team-shell";
import { onlineRuntimeIds } from "./connect-commands";
import { ActivityHeatmap } from "./activity-heatmap";
import { ConnectRuntimeDialog } from "./connect-runtime-dialog";
import { RenameMachineDialog, RuntimeSharingBadge, RuntimeSharingDialog } from "./machine-sharing";
import { ModelPricingDialog } from "./model-pricing-dialog";
import { RateLimitSection } from "./rate-limit-section";
import { RuntimeProfilesPanel } from "./runtime-profiles-panel";
import { RuntimeProvidersInspector } from "./runtime-providers-panel";

export interface MachineGroup {
  key: string;
  machineId: string;
  machineName: string;
  reportedMachineName: string;
  ownerUserId: string;
  sharingMode: Runtime["sharingMode"];
  sharedUserIds: readonly string[];
  runtimes: readonly Runtime[];
  online: boolean;
  latestHeartbeatAt: string;
  capabilities: {
    localWorktree: boolean;
    dockerSandbox: boolean;
  };
}

function compareHeartbeat(a: string, b: string): number {
  const ta = Date.parse(a);
  const tb = Date.parse(b);
  if (!Number.isNaN(ta) && !Number.isNaN(tb) && ta !== tb) return ta - tb;
  return a.localeCompare(b);
}

export function groupRuntimesByMachine(runtimes: readonly Runtime[]): MachineGroup[] {
  const buckets = new Map<string, Runtime[]>();
  const order: string[] = [];
  for (const runtime of runtimes) {
    const key = runtime.machineId || `${runtime.machineName}:${runtime.ownerUserId}`;
    let list = buckets.get(key);
    if (!list) {
      list = [];
      buckets.set(key, list);
      order.push(key);
    }
    list.push(runtime);
  }

  const groups: MachineGroup[] = order.map(key => {
    const items = sortMachineRuntimes(buckets.get(key) ?? []);
    const first = items[0]!;
    let latestHeartbeatAt = first.lastHeartbeatAt;
    for (const item of items) {
      if (compareHeartbeat(item.lastHeartbeatAt, latestHeartbeatAt) > 0) {
        latestHeartbeatAt = item.lastHeartbeatAt;
      }
    }
    return {
      key,
      machineId: first.machineId,
      machineName: first.machineName,
      reportedMachineName: first.reportedMachineName,
      ownerUserId: first.ownerUserId,
      sharingMode: first.sharingMode,
      sharedUserIds: first.sharedUserIds,
      runtimes: items,
      online: items.some(item => item.online),
      latestHeartbeatAt,
      capabilities: {
        localWorktree: items.some(item => item.capabilities.localWorktree),
        dockerSandbox: items.some(item => item.capabilities.dockerSandbox),
      },
    };
  });

  // Show online machines first while keeping insertion order within each group.
  const online = groups.filter(group => group.online);
  const offline = groups.filter(group => !group.online);
  return [...online, ...offline];
}

function ChevronRightIcon({ expanded }: { expanded: boolean }) {
  return (
    <svg
      aria-hidden="true"
      viewBox="0 0 16 16"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
      className={`size-3.5 shrink-0 transition-transform ${expanded ? "rotate-90" : ""}`}
    >
      <path d="m6 4 4 4-4 4" />
    </svg>
  );
}

const maxStackedClis = 4;

function RuntimeHeartbeat({ value }: { value: string }) {
  return Date.parse(value) <= 0 ? <span>{t("runtimeDisconnectedOnDeparture")}</span> : <RuntimeTimestamp value={value} />;
}

export function RuntimesPage() {
  useLanguage();
  const api = useApi();
  const query = useRuntimes();
  const workspace = useWorkspace();
  const desktopBridge = useDesktopBridge();
  const desktopState = useDesktopState(desktopBridge);
  const agentsQuery = useWorkspaceAgents();
  const membersQuery = useQuery({ ...membersQueryOptions(api, workspace.id), retry: false });
  const workloadQuery = useQuery({
    ...agentWorkloadQueryOptions(api, workspace.id),
    retry: false,
    refetchInterval: 30_000,
  });

  const canManage = canManageAgents(workspace.role);
  const { me } = useAuth();
  // The machine's owner and workspace admins rename it and choose who may use it.
  const canManageMachine = (machine: MachineGroup) => canManage || machine.ownerUserId === me.user.id;
  const profilesQuery = useRuntimeProfiles(api, workspace.id);
  const profiles = profilesQuery.data?.profiles;
  const [deleting, setDeleting] = useState<Runtime>();
  const [renaming, setRenaming] = useState<Runtime>();
  const [sharing, setSharing] = useState<Runtime>();
  const runtimes = query.data?.runtimes;
  const [showOffline, setShowOffline] = useState(false);
  const [connectFrom, setConnectFrom] = useState<ReadonlySet<string>>();
  const [toggledMachines, setToggledMachines] = useState<Readonly<Record<string, boolean>>>({});
  const offlineCount = runtimes?.filter(runtime => !runtime.online).length ?? 0;
  const visible = useMemo(
    () => (showOffline ? runtimes : runtimes?.filter(runtime => runtime.online)),
    [runtimes, showOffline],
  );
  const machines = useMemo(() => (visible ? groupRuntimesByMachine(visible) : undefined), [visible]);

  const activeAgents = useMemo(
    () => (agentsQuery.data?.agents ?? []).filter(agent => !agent.archivedAt),
    [agentsQuery.data?.agents],
  );
  const workloadByAgentId = useMemo(
    () => new Map((workloadQuery.data?.agents ?? []).map(item => [item.agentId, item])),
    [workloadQuery.data?.agents],
  );

  const localMachineName = desktopState?.daemon.machineName?.trim() || "";
  // The actions column holds the machine menu and, for admins, the delete button of a single-runtime offline machine.
  const showActions = !!machines?.some(canManageMachine);
  const columnCount = showActions ? 6 : 5;
  const connectButton = runtimes && <Button onClick={() => setConnectFrom(onlineRuntimeIds(runtimes))}>{t("runtimeConnect")}</Button>;
  // Provider readiness sits beside the table, not in a row, so table rows keep only their row-level actions.
  const [showProviders, setShowProviders] = useState(false);
  const [showModelPricing, setShowModelPricing] = useState(false);
  const providersId = useId();
  const baseDetailId = useId();
  const anyOnline = !!runtimes?.some(runtime => runtime.online);

  function toggleMachine(key: string, currentExpanded: boolean) {
    setToggledMachines(prev => ({ ...prev, [key]: !currentExpanded }));
  }

  return (
    <TeamShell activeSection="runtimes">
      <section className="grid gap-6">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <h1 className="text-title font-semibold tracking-tight">{t("runtimes")}</h1>
          <div className="flex flex-wrap items-center gap-2">
            {canManage && (
              <Button variant="secondary" onClick={() => setShowModelPricing(true)}>
                {t("modelPricingButton")}
              </Button>
            )}
            {anyOnline && (
              <Button variant="secondary" aria-expanded={showProviders} aria-controls={showProviders ? providersId : undefined}
                onClick={() => setShowProviders(open => !open)}>
                {t(showProviders ? "runtimeProvidersHide" : "runtimeProvidersShow")}
              </Button>
            )}
            {visible?.length !== 0 && connectButton}
          </div>
        </div>
        {anyOnline && showProviders && runtimes && (
          <section id={providersId} aria-label={t("runtimeProvidersTitle")}
            className="grid gap-3.5 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)">
            <h2 className="text-body font-semibold text-ink">{t("runtimeProvidersTitle")}</h2>
            <RuntimeProvidersInspector runtimes={runtimes} />
          </section>
        )}
        <LoadFeedback queries={[query]} />
        {offlineCount > 0 && (
          <div className="flex flex-wrap items-center gap-x-4 gap-y-1">
            <label className="flex items-center gap-2">
              <Checkbox checked={showOffline} onChange={event => setShowOffline(event.target.checked)} />
              {t("runtimeShowOffline")}
            </label>
            {!showOffline && <p className="text-caption text-muted">{t("runtimeOfflineHidden", { count: offlineCount })}</p>}
          </div>
        )}
        {visible?.length === 0 && (
          <EmptyState icon={<TerminalIcon />} title={t(runtimes?.length ? "runtimesNoneOnline" : "runtimesEmpty")}
            description={t("runtimesConnectHint")} action={connectButton} />
        )}
        {!!machines?.length && (
          <DataTable>
            <TableHead>
              <TableHeaderCell>{t("runtimeMachine")}</TableHeaderCell>
              <TableHeaderCell>{t("runtimeCli")}</TableHeaderCell>
              <TableHeaderCell align="end">{t("agents")}</TableHeaderCell>
              <TableHeaderCell>{t("runtimeLoad")}</TableHeaderCell>
              <TableHeaderCell>{t("runtimeStatus")}</TableHeaderCell>
              {showActions && <TableHeaderCell align="end"><span className="sr-only">{t("runtimeActions")}</span></TableHeaderCell>}
            </TableHead>
            <TableBody>
              {machines.map((machine, index) => {
                const autoExpand = showOffline && machine.runtimes.length > 1 && machine.runtimes.some(item => !item.online);
                const isExpanded = toggledMachines[machine.key] ?? autoExpand;
                const detailId = `${baseDetailId}-${index}`;
                // The desktop app knows the name its daemon reports, which a rename does not change.
                const isThisMachine = localMachineName !== "" && localMachineName === machine.reportedMachineName;
                const managesMachine = canManageMachine(machine);
                const owner = findMember(membersQuery.data?.members, machine.ownerUserId);
                const machineRuntimeIds = new Set(machine.runtimes.map(item => item.id));
                const boundAgents = activeAgents.filter(agent => agent.runtimeId !== null && machineRuntimeIds.has(agent.runtimeId));
                const runningCount = boundAgents.reduce(
                  (total, agent) => total + (workloadByAgentId.get(agent.id)?.running ?? 0),
                  0,
                );
                const visibleClis = machine.runtimes.slice(0, maxStackedClis);
                const overflowClis = machine.runtimes.slice(maxStackedClis);
                const overflowCliCount = overflowClis.length;
                const singleRuntime = machine.runtimes.length === 1 ? machine.runtimes[0]! : undefined;
                const singleOfflineRuntime = singleRuntime && !singleRuntime.online ? singleRuntime : undefined;

                return (
                  <Fragment key={machine.key}>
                    <TableRow
                      className="cursor-pointer"
                      onClick={event => {
                        if (event.target instanceof Element && event.target.closest("button, a, input, select, textarea, label")) return;
                        toggleMachine(machine.key, isExpanded);
                      }}
                    >
                      <TableHeaderCell scope="row" className="min-w-52">
                        <div className="flex items-start gap-2">
                          <button
                            type="button"
                            aria-expanded={isExpanded}
                            aria-controls={detailId}
                            aria-label={t(isExpanded ? "runtimeCollapseMachine" : "runtimeExpandMachine", { name: machine.machineName })}
                            onClick={() => toggleMachine(machine.key, isExpanded)}
                            className="mt-0.5 inline-flex size-5 shrink-0 cursor-pointer items-center justify-center rounded text-muted transition-colors hover:bg-surface-subtle hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action"
                          >
                            <ChevronRightIcon expanded={isExpanded} />
                          </button>
                          <div className="grid min-w-0 gap-1">
                            <div className="flex flex-wrap items-center gap-2">
                              <span className="text-muted"><MonitorIcon /></span>
                              <span className="font-medium text-ink wrap-anywhere">{machine.machineName}</span>
                              {isThisMachine && <Badge tone="accent">{t("runtimeThisMachine")}</Badge>}
                            </div>
                            <div className="flex flex-wrap items-center gap-2">
                              {owner && (
                                <span className="inline-flex items-center gap-1.5 text-caption font-normal text-muted">
                                  <Avatar kind="member" size="xs" name={owner.name} avatar={owner.avatar} seed={owner.userId} />
                                  <span className="truncate">{owner.name}</span>
                                </span>
                              )}
                              <RuntimeSharingBadge mode={machine.sharingMode}
                                memberCount={managesMachine ? machine.sharedUserIds.length : undefined} />
                              {machine.capabilities.localWorktree && (
                                <Badge tone="info">{t("runtimeWorktreeCapable")}</Badge>
                              )}
                              {machine.capabilities.dockerSandbox && (
                                <Badge tone="info">{t("runtimeDockerSandboxCapable")}</Badge>
                              )}
                            </div>
                          </div>
                        </div>
                      </TableHeaderCell>
                      <TableCell>
                        {singleRuntime ? (
                          (() => {
                            const raw = singleRuntime.cliVersion
                              ? `${singleRuntime.cliKind} ${singleRuntime.cliVersion}`
                              : singleRuntime.cliKind;
                            const label = cliKindLabel(singleRuntime.cliKind, profiles);
                            const tooltip = singleRuntime.cliVersion ? `${label} ${singleRuntime.cliVersion}` : label;
                            return (
                              <span className="inline-flex items-center gap-2 whitespace-nowrap" title={tooltip}>
                                <span aria-hidden="true" className="inline-flex items-center gap-1.5">
                                  <span className="inline-flex size-6 shrink-0 items-center justify-center rounded-md border border-divider bg-surface-subtle/60 shadow-2xs">
                                    <CLILogo cli={singleRuntime.cliKind} size="sm" />
                                  </span>
                                  <Badge tone={cliKindTone(singleRuntime.cliKind, profiles)}>{label}</Badge>
                                  {singleRuntime.cliVersion && (
                                    <span className="font-mono text-caption text-muted">{singleRuntime.cliVersion}</span>
                                  )}
                                </span>
                                <span className="sr-only">{raw}</span>
                              </span>
                            );
                          })()
                        ) : (
                          <div className="flex flex-wrap items-center gap-1.5">
                            {visibleClis.map(item => {
                              const label = cliKindLabel(item.cliKind, profiles);
                              const tooltip = item.cliVersion ? `${label} ${item.cliVersion}` : label;
                              return (
                                <span
                                  key={item.id}
                                  title={tooltip}
                                  className={`inline-flex size-6 shrink-0 items-center justify-center rounded-md border border-divider bg-surface-subtle/60 shadow-2xs transition-colors hover:border-border-strong ${
                                    item.online ? "" : "opacity-55"
                                  }`}
                                >
                                  <CLILogo cli={item.cliKind} size="sm" />
                                  <span className="sr-only">{label}</span>
                                </span>
                              );
                            })}
                            {overflowCliCount > 0 && (
                              <span
                                title={overflowClis
                                  .map(item => item.cliVersion ? `${cliKindLabel(item.cliKind, profiles)} ${item.cliVersion}` : cliKindLabel(item.cliKind, profiles))
                                  .join(", ")}
                                className="inline-flex h-6 min-w-6 shrink-0 items-center justify-center rounded-md border border-divider bg-surface-subtle px-1.5 text-[11px] font-medium text-muted tabular-nums"
                              >
                                {t("runtimeCliOverflow", { count: overflowCliCount })}
                              </span>
                            )}
                          </div>
                        )}
                      </TableCell>
                      <TableCell numeric>{boundAgents.length}</TableCell>
                      <TableCell className="whitespace-nowrap">
                        {!machine.online ? (
                          <span className="text-muted">—</span>
                        ) : runningCount > 0 ? (
                          <Badge tone="info">
                            <StatusDot tone="busy" pulse />
                            {t("runtimeLoadRunning", { count: runningCount })}
                          </Badge>
                        ) : (
                          <span className="text-caption text-muted">{t("runtimeLoadIdle")}</span>
                        )}
                      </TableCell>
                      <TableCell className="whitespace-nowrap">
                        <div className="grid justify-items-start gap-0.5">
                          <RuntimeStatus online={machine.online} />
                          <span className="text-caption text-muted tabular-nums">
                            <RuntimeHeartbeat value={machine.latestHeartbeatAt} />
                          </span>
                        </div>
                      </TableCell>
                      {showActions && (
                        <TableCell align="end" className="whitespace-nowrap">
                          <div className="flex items-center justify-end gap-1">
                            {canManage && singleOfflineRuntime && (
                              <Button
                                variant="ghost"
                                size="sm"
                                className="text-danger-ink! hover:bg-danger-surface!"
                                aria-label={t("runtimeDeleteNamed", { name: singleOfflineRuntime.machineName })}
                                onClick={() => setDeleting(singleOfflineRuntime)}
                              >
                                {t("runtimeDelete")}
                              </Button>
                            )}
                            {managesMachine && (
                              <Menu
                                label={t("runtimeMachineActionsNamed", { name: machine.machineName })}
                                icon={<MoreHorizontalIcon />}
                                triggerClassName="size-7! px-0! text-muted hover:text-ink"
                                panelClassName="end-0 w-44"
                                items={[
                                  { id: "rename", label: t("runtimeRenameMachine"), onSelect: () => setRenaming(machine.runtimes[0]) },
                                  { id: "sharing", label: t("runtimeSharingSettings"), onSelect: () => setSharing(machine.runtimes[0]) },
                                ]}
                              />
                            )}
                          </div>
                        </TableCell>
                      )}
                    </TableRow>
                    {isExpanded && (
                      <TableRow id={detailId} className="hover:bg-transparent">
                        <TableCell colSpan={columnCount} className="bg-surface-subtle/40 p-0!">
                          <div
                            role="region"
                            aria-label={t("runtimeMachineCliList", { name: machine.machineName })}
                            className="grid gap-2 px-4 py-3 pl-11"
                          >
                            {machine.machineId && (
                              <code className="text-caption text-muted wrap-anywhere">{machine.machineId}</code>
                            )}
                            <ul className="divide-y divide-divider/70 rounded-control border border-divider bg-surface">
                              {machine.runtimes.map(item => (
                                <li
                                  key={item.id}
                                  className="flex flex-wrap items-center gap-x-4 gap-y-2 px-3 py-2 text-caption"
                                >
                                  <RuntimeCLIBadge cliKind={item.cliKind} version={item.cliVersion} profiles={profiles} />
                                  <span className="text-muted tabular-nums">
                                    {t("agentConcurrency")}: {item.maxConcurrency}
                                  </span>
                                  <RuntimeStatus online={item.online} />
                                  <span className="text-muted tabular-nums">
                                    {t("runtimeHeartbeat")}: <RuntimeHeartbeat value={item.lastHeartbeatAt} />
                                  </span>
                                  {canManage && !item.online && machine.runtimes.length > 1 && (
                                    <Button
                                      variant="ghost"
                                      size="sm"
                                      className="ml-auto text-danger-ink! hover:bg-danger-surface!"
                                      aria-label={t("runtimeDeleteCliNamed", {
                                        name: item.machineName,
                                        cli: cliKindLabel(item.cliKind),
                                      })}
                                      onClick={() => setDeleting(item)}
                                    >
                                      {t("runtimeDelete")}
                                    </Button>
                                  )}
                                </li>
                              ))}
                            </ul>
                            {machine.runtimes[0] && (
                              <MachineExpandedMetrics
                                firstRuntimeId={machine.runtimes[0].id}
                                runtimes={machine.runtimes}
                                profiles={profiles}
                                canManage={canManage}
                              />
                            )}
                          </div>
                        </TableCell>
                      </TableRow>
                    )}
                  </Fragment>
                );
              })}
            </TableBody>
          </DataTable>
        )}
        {canManage && deleting && <DeleteRuntimeDialog runtime={deleting} onClose={() => setDeleting(undefined)} />}
        {renaming && <RenameMachineDialog machine={renaming} onClose={() => setRenaming(undefined)} />}
        {sharing && <RuntimeSharingDialog machine={sharing} onClose={() => setSharing(undefined)} />}
        {canManage && showModelPricing && <ModelPricingDialog onClose={() => setShowModelPricing(false)} />}
        {connectFrom && <ConnectRuntimeDialog knownOnline={connectFrom} onClose={() => setConnectFrom(undefined)} />}
        <RuntimeProfilesPanel runtimes={runtimes ?? []} canManage={canManage} />
      </section>
    </TeamShell>
  );
}

function MachineExpandedMetrics({
  firstRuntimeId,
  runtimes,
  profiles,
  canManage,
}: {
  firstRuntimeId: string;
  runtimes: readonly Runtime[];
  profiles?: readonly RuntimeProfile[];
  canManage: boolean;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const metricsQuery = useRuntimeMetrics(api, workspace.id, firstRuntimeId, { days: 182, scope: "machine" });
  const daily = metricsQuery.data?.daily ?? [];
  const rateLimits = metricsQuery.data?.rateLimits ?? [];

  return (
    <div className="grid gap-2.5 pt-1">
      <ActivityHeatmap daily={daily} />
      <RateLimitSection
        runtimes={runtimes}
        profiles={profiles}
        rateLimits={rateLimits}
        canManage={canManage}
      />
    </div>
  );
}

function DeleteRuntimeDialog({ runtime, onClose }: { runtime: Runtime; onClose: () => void }) {
  const api = useApi();
  const workspace = useWorkspace();
  const remove = useDeleteRuntimeMutation(api, workspace.id);
  const agents = useWorkspaceAgents();
  const bound = agents.data?.agents.filter(agent => agent.runtimeId === runtime.id) ?? [];
  return (
    <ConfirmDialog title={t("runtimeConfirmDelete")} cancelLabel={t("cancel")} pending={remove.isPending}
      error={remove.isError ? errorMessage(remove.error) : undefined}
      onClose={onClose} onConfirm={() => remove.mutate(runtime.id, { onSuccess: onClose })}>
      <p>{t("runtimeDeleteWarning", { name: runtime.machineName })}</p>
      <LoadFeedback queries={[agents]} />
      {agents.data && (bound.length ? (
        <div className="grid gap-2">
          <p className="text-muted">{t("runtimeDeleteAffectedAgents")}</p>
          <ul aria-label={t("runtimeDeleteAffectedAgents")}
            className="grid divide-y divide-divider rounded-control border border-divider">
            {bound.map(agent => (
              <li key={agent.id} className="flex min-w-0 items-center gap-2 px-3 py-2">
                <Avatar kind="agent" size="xs" name={agent.name} avatar={agent.avatar} seed={agent.id} isChiefOfStaff={agent.isChiefOfStaff} />
                <span className="min-w-0 font-medium wrap-anywhere">{agent.name}</span>
                {agent.archivedAt && <Badge tone="neutral">{t("agentArchived")}</Badge>}
              </li>
            ))}
          </ul>
        </div>
      ) : <p className="text-muted">{t("runtimeDeleteNoAgents")}</p>)}
      <p className="text-caption text-muted">{t("runtimeDeleteRestartNote")}</p>
    </ConfirmDialog>
  );
}
