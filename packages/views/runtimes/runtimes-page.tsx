"use client";

import { runtimesQueryOptions } from "@baton/core";
import { useQuery } from "@tanstack/react-query";
import { format, t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { LoadFeedback } from "../settings/settings-controls";
import { RuntimeStatus, RuntimeTimestamp } from "./runtime-display";

const startCommand = "baton daemon start";

export function RuntimesPage() {
  const workspace = useWorkspace();
  const api = useApi();
  const query = useQuery(runtimesQueryOptions(api, workspace.id));
  const runtimes = query.data?.runtimes;

  return (
    <section className="mx-auto grid max-w-5xl gap-6">
      <h1 className="text-title font-semibold tracking-tight">{t("runtimes")}</h1>
      <LoadFeedback queries={[query]} />
      {runtimes?.length === 0 && (
        <div className="grid gap-2 rounded-panel border border-divider bg-surface p-6">
          <h2 className="text-heading font-medium">{t("runtimesEmpty")}</h2>
          <p className="text-muted">{format(t("runtimesStartHint"), { command: startCommand })}</p>
        </div>
      )}
      {!!runtimes?.length && (
        <div className="overflow-x-auto rounded-panel border border-divider bg-surface">
          <table className="w-full text-left">
            <thead className="border-b border-divider text-caption text-muted">
              <tr>
                {(["runtimeMachine", "runtimeCli", "agentConcurrency", "runtimeStatus", "runtimeHeartbeat"] as const).map(key => (
                  <th key={key} scope="col" className="px-4 py-3 font-medium whitespace-nowrap">{t(key)}</th>
                ))}
              </tr>
            </thead>
            <tbody className="divide-y divide-divider">
              {runtimes.map(runtime => (
                <tr key={runtime.id}>
                  <th scope="row" className="px-4 py-3 font-medium">
                    <span className="block wrap-anywhere">{runtime.machineName}</span>
                    <code className="block text-caption font-normal text-muted wrap-anywhere">{runtime.machineId}</code>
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
    </section>
  );
}
