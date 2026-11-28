"use client";

import { useDeleteRuntimeMutation, type Runtime } from "@baton/core";
import { Avatar, Badge, Button, Checkbox, ConfirmDialog, EmptyState, TerminalIcon } from "@baton/ui";
import { useId, useState } from "react";
import { useWorkspaceAgents } from "../agents/actor-options";
import { canManageAgents } from "../agents/agent-display";
import { errorMessage } from "../error-message";
import { format, t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { LoadFeedback } from "../settings/settings-controls";
import { onlineRuntimeIds } from "./connect-commands";
import { ConnectRuntimeDialog } from "./connect-runtime-dialog";
import { RuntimeCLIBadge, RuntimeStatus, RuntimeTimestamp, useRuntimes } from "./runtime-display";
import { RuntimeProvidersInspector } from "./runtime-providers-panel";

export function RuntimesPage() {
  const query = useRuntimes();
  const workspace = useWorkspace();
  const canManage = canManageAgents(workspace.role);
  const [deleting, setDeleting] = useState<Runtime>();
  const runtimes = query.data?.runtimes;
  const [showOffline, setShowOffline] = useState(false);
  const [connectFrom, setConnectFrom] = useState<ReadonlySet<string>>();
  const offlineCount = runtimes?.filter(runtime => !runtime.online).length ?? 0;
  const visible = showOffline ? runtimes : runtimes?.filter(runtime => runtime.online);
  // Only offline runtimes can be deleted, so the action column appears only once one is on screen.
  const showActions = showOffline && canManage && !!visible?.some(runtime => !runtime.online);
  const connectButton = runtimes && <Button onClick={() => setConnectFrom(onlineRuntimeIds(runtimes))}>{t("runtimeConnect")}</Button>;
  // Provider readiness sits beside the table, not in a row, so table rows keep only their row-level actions.
  const [showProviders, setShowProviders] = useState(false);
  const providersId = useId();
  const anyOnline = !!runtimes?.some(runtime => runtime.online);

  return (
    <section className="mx-auto grid max-w-5xl gap-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-title font-semibold tracking-tight">{t("runtimes")}</h1>
        <div className="flex flex-wrap items-center gap-2">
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
          <h2 className="text-[14px] font-semibold text-ink">{t("runtimeProvidersTitle")}</h2>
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
          {!showOffline && <p className="text-caption text-muted">{format(t("runtimeOfflineHidden"), { count: offlineCount })}</p>}
        </div>
      )}
      {visible?.length === 0 && (
        <EmptyState icon={<TerminalIcon />} title={t(runtimes?.length ? "runtimesNoneOnline" : "runtimesEmpty")}
          description={t("runtimesConnectHint")} action={connectButton} />
      )}
      {!!visible?.length && (
        <div className="overflow-x-auto rounded-panel border border-divider bg-surface shadow-(--shadow-card)">
          <table className="w-full text-left text-[13.5px]">
            <thead className="border-b border-divider bg-surface-subtle/60 text-caption text-muted">
              <tr>
                {(["runtimeMachine", "runtimeCli", "agentConcurrency", "runtimeStatus", "runtimeHeartbeat"] as const).map(key => (
                  <th key={key} scope="col" className="px-4 py-2.5 font-medium whitespace-nowrap">{t(key)}</th>
                ))}
                {showActions && <th scope="col" className="px-4 py-2.5"><span className="sr-only">{t("runtimeActions")}</span></th>}
              </tr>
            </thead>
            <tbody className="divide-y divide-divider">
              {visible.map(runtime => (
                <tr key={runtime.id} className="transition-colors hover:bg-surface-subtle/50">
                  <th scope="row" className="px-4 py-2.5 font-medium text-ink">
                    <span className="block wrap-anywhere">{runtime.machineName}</span>
                    <code className="block text-caption font-normal text-muted wrap-anywhere">{runtime.machineId}</code>
                    {runtime.capabilities.localWorktree && (
                      <Badge tone="info" className="mt-1.5">{t("runtimeWorktreeCapable")}</Badge>
                    )}
                  </th>
                  <td className="px-4 py-2.5 whitespace-nowrap"><RuntimeCLIBadge cliKind={runtime.cliKind} version={runtime.cliVersion} /></td>
                  <td className="px-4 py-2.5 tabular-nums">{runtime.maxConcurrency}</td>
                  <td className="px-4 py-2.5 whitespace-nowrap"><RuntimeStatus online={runtime.online} /></td>
                  <td className="px-4 py-2.5 whitespace-nowrap tabular-nums text-muted"><RuntimeTimestamp value={runtime.lastHeartbeatAt} /></td>
                  {showActions && (
                    <td className="px-4 py-2 text-right whitespace-nowrap">
                      {!runtime.online && (
                        <Button variant="ghost" size="sm" className="text-danger-ink! hover:bg-danger-surface!"
                          aria-label={format(t("runtimeDeleteNamed"), { name: runtime.machineName })}
                          onClick={() => setDeleting(runtime)}>{t("runtimeDelete")}</Button>
                      )}
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {canManage && deleting && <DeleteRuntimeDialog runtime={deleting} onClose={() => setDeleting(undefined)} />}
      {connectFrom && <ConnectRuntimeDialog knownOnline={connectFrom} onClose={() => setConnectFrom(undefined)} />}
    </section>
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
      <p>{format(t("runtimeDeleteWarning"), { name: runtime.machineName })}</p>
      <LoadFeedback queries={[agents]} />
      {agents.data && (bound.length ? (
        <div className="grid gap-2">
          <p className="text-muted">{t("runtimeDeleteAffectedAgents")}</p>
          <ul aria-label={t("runtimeDeleteAffectedAgents")}
            className="grid divide-y divide-divider rounded-control border border-divider">
            {bound.map(agent => (
              <li key={agent.id} className="flex min-w-0 items-center gap-2 px-3 py-2">
                <Avatar kind="agent" size="xs" name={agent.name} />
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
