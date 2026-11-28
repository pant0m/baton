"use client";

import { Badge, Button, Checkbox, EmptyState, TerminalIcon } from "@baton/ui";
import { useState } from "react";
import { format, t } from "../i18n";
import { LoadFeedback } from "../settings/settings-controls";
import { onlineRuntimeIds } from "./connect-commands";
import { ConnectRuntimeDialog } from "./connect-runtime-dialog";
import { RuntimeStatus, RuntimeTimestamp, useRuntimes } from "./runtime-display";

export function RuntimesPage() {
  const query = useRuntimes();
  const runtimes = query.data?.runtimes;
  const [showOffline, setShowOffline] = useState(false);
  const [connectFrom, setConnectFrom] = useState<ReadonlySet<string>>();
  const offlineCount = runtimes?.filter(runtime => !runtime.online).length ?? 0;
  const visible = showOffline ? runtimes : runtimes?.filter(runtime => runtime.online);
  const connectButton = runtimes && <Button onClick={() => setConnectFrom(onlineRuntimeIds(runtimes))}>{t("runtimeConnect")}</Button>;

  return (
    <section className="mx-auto grid max-w-5xl gap-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-title font-semibold tracking-tight">{t("runtimes")}</h1>
        {visible?.length !== 0 && connectButton}
      </div>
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
          <table className="w-full text-left">
            <thead className="border-b border-divider bg-surface-subtle/60 text-caption text-muted">
              <tr>
                {(["runtimeMachine", "runtimeCli", "agentConcurrency", "runtimeStatus", "runtimeHeartbeat"] as const).map(key => (
                  <th key={key} scope="col" className="px-4 py-3 font-medium whitespace-nowrap">{t(key)}</th>
                ))}
              </tr>
            </thead>
            <tbody className="divide-y divide-divider">
              {visible.map(runtime => (
                <tr key={runtime.id} className="transition-colors hover:bg-surface-subtle/50">
                  <th scope="row" className="px-4 py-3 font-medium">
                    <span className="block wrap-anywhere">{runtime.machineName}</span>
                    <code className="block text-caption font-normal text-muted wrap-anywhere">{runtime.machineId}</code>
                    {runtime.capabilities.localWorktree && (
                      <Badge tone="info" className="mt-1.5">{t("runtimeWorktreeCapable")}</Badge>
                    )}
                  </th>
                  <td className="px-4 py-3 whitespace-nowrap">{runtime.cliKind} {runtime.cliVersion}</td>
                  <td className="px-4 py-3 tabular-nums">{runtime.maxConcurrency}</td>
                  <td className="px-4 py-3 whitespace-nowrap"><RuntimeStatus online={runtime.online} /></td>
                  <td className="px-4 py-3 whitespace-nowrap tabular-nums"><RuntimeTimestamp value={runtime.lastHeartbeatAt} /></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {connectFrom && <ConnectRuntimeDialog knownOnline={connectFrom} onClose={() => setConnectFrom(undefined)} />}
    </section>
  );
}
