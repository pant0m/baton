"use client";

import {
  runtimeProvidersQueryOptions, useRefreshRuntimeProvidersMutation,
  type Runtime, type RuntimeProviderAuthType, type RuntimeProviderReadiness, type RuntimeProviderStatus,
} from "@baton/core";
import { Badge, Button, Callout, Field, Select, type BadgeTone } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { errorMessage } from "../error-message";
import { format, t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { LoadFeedback } from "../settings/settings-controls";
import { RuntimeTimestamp } from "./runtime-display";

const readiness: Record<RuntimeProviderReadiness, { tone: BadgeTone; label: Parameters<typeof t>[0] }> = {
  ready: { tone: "success", label: "runtimeProviderReady" },
  not_ready: { tone: "warning", label: "runtimeProviderNotReady" },
  invalid: { tone: "danger", label: "runtimeProviderInvalid" },
  unknown: { tone: "neutral", label: "runtimeProviderUnknown" },
};

const authLabels: Record<Exclude<RuntimeProviderAuthType, "unknown">, Parameters<typeof t>[0]> = {
  oauth: "runtimeProviderAuthOauth",
  api_key: "runtimeProviderAuthApiKey",
  env: "runtimeProviderAuthEnv",
};

const reasonLabels: Partial<Record<string, Parameters<typeof t>[0]>> = {
  credentials_not_configured: "runtimeProviderReasonNotConfigured",
  expired: "runtimeProviderReasonExpired",
  token_expired: "runtimeProviderReasonExpired",
  provider_not_found: "runtimeProviderReasonNotFound",
};

/** Known machine reasons read as copy; anything else is the runtime's own wording. */
export function providerReason(reason: string) {
  const key = reasonLabels[reason];
  return key ? t(key) : reason;
}

export function RuntimeProvidersPanel({ runtimeId, compact = false }: { runtimeId: string; compact?: boolean }) {
  const api = useApi();
  const workspace = useWorkspace();
  const query = useQuery(runtimeProvidersQueryOptions(api, workspace.id, runtimeId));
  const refresh = useRefreshRuntimeProvidersMutation(api, workspace.id);
  const refreshing = refresh.isPending && refresh.variables === runtimeId;
  const refreshError = refresh.isError && refresh.variables === runtimeId ? refresh.error : undefined;
  const data = query.data;

  return (
    <div className="grid min-w-0 gap-3">
      <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1">
        <div className="grid min-w-0 gap-0.5 text-caption text-muted">
          {data?.defaultModel && (
            <p className="min-w-0 wrap-anywhere">
              {t("runtimeProviderDefaultModel")}{" "}
              <code className="font-medium text-ink">{data.defaultModel}</code>
            </p>
          )}
          {data?.checkedAt && (
            <p className="tabular-nums">{t("runtimeProvidersCheckedAt")} <RuntimeTimestamp value={data.checkedAt} /></p>
          )}
        </div>
        <Button variant="ghost" className="shrink-0 px-3" loading={refreshing} disabled={query.isPending}
          onClick={() => refresh.mutate(runtimeId)}>
          {t(refreshing ? "runtimeProvidersRefreshing" : "runtimeProvidersRefresh")}
        </Button>
      </div>
      {refreshError !== undefined && <Callout role="alert" tone="warning">{errorMessage(refreshError)}</Callout>}
      {query.isPending
        ? <p role="status" className="text-muted">{t("runtimeProvidersLoading")}</p>
        : <LoadFeedback queries={[query]} />}
      {data && (data.providers.length
        ? (
          <ul aria-label={t("runtimeProvidersList")}
            className="grid divide-y divide-divider rounded-control border border-divider">
            {data.providers.map(provider => (
              <ProviderRow key={provider.provider} provider={provider} compact={compact} />
            ))}
          </ul>
        )
        : <p className="text-muted">{t("runtimeProvidersEmpty")}</p>)}
    </div>
  );
}

function ProviderRow({ provider, compact }: { provider: RuntimeProviderStatus; compact: boolean }) {
  const status = readiness[provider.status];
  const auth = provider.authType && provider.authType !== "unknown" ? t(authLabels[provider.authType]) : undefined;
  const reason = provider.reason && providerReason(provider.reason);
  return (
    <li className={`grid min-w-0 gap-1 ${compact ? "px-3 py-2" : "px-4 py-3"}`}>
      <div className="flex min-w-0 flex-wrap items-center gap-2">
        <span className="min-w-0 font-medium wrap-anywhere">{provider.provider}</span>
        {auth && <Badge tone="neutral">{auth}</Badge>}
        <Badge tone={status.tone} className="ml-auto">{t(status.label)}</Badge>
      </div>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-caption text-muted">
        <span className="tabular-nums">{format(t("runtimeProviderModelCount"), { count: provider.modelCount })}</span>
        {provider.expiresAt && (
          <span className="tabular-nums">{t("runtimeProviderExpiresAt")} <RuntimeTimestamp value={provider.expiresAt} /></span>
        )}
        {reason && <span className={provider.status === "ready" ? "" : "text-warning-ink"}>{reason}</span>}
      </div>
    </li>
  );
}

/** Picks one online runtime (when there are several) and shows its provider readiness with the probe's limits. */
export function RuntimeProvidersInspector({ runtimes, compact = false }: {
  runtimes: readonly Runtime[];
  compact?: boolean;
}) {
  const online = runtimes.filter(runtime => runtime.online);
  const [selected, setSelected] = useState<string>();
  const current = online.find(runtime => runtime.id === selected) ?? online[0];
  if (!current) return <p className="text-muted">{t("runtimeProvidersNoOnline")}</p>;
  return (
    <div className="grid min-w-0 gap-3">
      {online.length > 1 && (
        <Field label={t("runtimeProvidersSelect")}>
          {control => (
            <Select {...control} value={current.id} onChange={event => setSelected(event.target.value)}>
              {online.map(runtime => (
                <option key={runtime.id} value={runtime.id}>{runtime.machineName} · {runtime.cliKind}</option>
              ))}
            </Select>
          )}
        </Field>
      )}
      <RuntimeProvidersPanel key={current.id} runtimeId={current.id} compact={compact} />
      <p className="text-caption text-muted">{t("runtimeProvidersNote")}</p>
    </div>
  );
}
