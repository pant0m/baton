"use client";

import {
  cliKindLabel, RUNTIME_RATE_LIMIT_WINDOW_KINDS, useUpsertRuntimeRateLimitsMutation,
  type Runtime, type RuntimeProfile, type RuntimeRateLimit, type RuntimeRateLimitWindowInput,
} from "@baton/core";
import {
  Badge, Button, Callout, Dialog, DialogBody, DialogFooter, DialogForm, Field, Input, Select,
} from "@baton/ui";
import { useState, type FormEvent } from "react";
import { formatDateTimeShort, t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";

export function rateLimitWindowLabel(windowKind: string): string {
  switch (windowKind) {
    case "5h": return t("runtimeRateLimitWindow5h");
    case "7d": return t("runtimeRateLimitWindow7d");
    case "daily": return t("runtimeRateLimitWindowDaily");
    case "requests": return t("runtimeRateLimitWindowRequests");
    default: return windowKind;
  }
}

interface DraftWindowRow {
  key: string;
  windowKind: string;
  utilizationPct: string;
  resetsAt: string;
  detail: string;
}

function toDatetimeLocalValue(iso: string | null): string {
  if (!iso) return "";
  const parsed = new Date(iso);
  if (Number.isNaN(parsed.getTime())) return "";
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${parsed.getFullYear()}-${pad(parsed.getMonth() + 1)}-${pad(parsed.getDate())}T${pad(parsed.getHours())}:${pad(parsed.getMinutes())}`;
}

function normalizeResetIso(raw: string): string | null {
  const trimmed = raw.trim();
  if (!trimmed) return null;
  const parsed = new Date(trimmed);
  if (Number.isNaN(parsed.getTime())) return null;
  return parsed.toISOString();
}

export function RateLimitSection({
  runtimes,
  profiles,
  rateLimits,
  canManage,
}: {
  runtimes: readonly Runtime[];
  profiles?: readonly RuntimeProfile[];
  rateLimits: readonly RuntimeRateLimit[];
  canManage: boolean;
}) {
  const [dialogOpen, setDialogOpen] = useState(false);

  return (
    <section
      aria-label={t("runtimeRateLimitTitle")}
      className="grid gap-3 rounded-control border border-divider bg-surface p-3.5"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="text-caption font-semibold text-ink">{t("runtimeRateLimitTitle")}</h3>
        {canManage && runtimes.length > 0 && (
          <Button variant="secondary" size="sm" onClick={() => setDialogOpen(true)}>
            {t("runtimeRateLimitConfigure")}
          </Button>
        )}
      </div>

      {rateLimits.length === 0 ? (
        <p className="text-caption text-muted">{t("runtimeRateLimitEmpty")}</p>
      ) : (
        <div className="grid gap-2.5 sm:grid-cols-2">
          {rateLimits.map(limit => {
            const pct = Math.max(0, Math.min(100, limit.utilizationPct));
            const isCritical = limit.utilizationPct >= 95;
            const isWarning = !isCritical && limit.utilizationPct >= 80;
            const barClass = isCritical
              ? "bg-danger-ink"
              : isWarning
                ? "bg-warning-ink"
                : "bg-chart";
            const runtime = runtimes.find(item => item.id === limit.runtimeId);
            const cliLabel = runtime ? cliKindLabel(runtime.cliKind, profiles) : null;

            return (
              <div
                key={`${limit.runtimeId}:${limit.windowKind}:${limit.id}`}
                data-rate-limit-severity={isCritical ? "danger" : isWarning ? "warning" : "normal"}
                className="grid gap-1.5 rounded-control border border-divider/80 bg-surface-subtle/35 p-3"
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="text-caption font-semibold text-ink">
                      {rateLimitWindowLabel(limit.windowKind)}
                    </span>
                    {cliLabel && <Badge tone="neutral">{cliLabel}</Badge>}
                    {isCritical && <Badge tone="danger">{t("runtimeRateLimitCritical")}</Badge>}
                    {isWarning && <Badge tone="warning">{t("runtimeRateLimitNear")}</Badge>}
                  </div>
                  <span className="text-caption font-semibold text-ink tabular-nums">
                    {limit.utilizationPct.toFixed(limit.utilizationPct % 1 === 0 ? 0 : 1)}%
                  </span>
                </div>

                <div
                  role="progressbar"
                  aria-valuenow={Math.round(pct)}
                  aria-valuemin={0}
                  aria-valuemax={100}
                  aria-label={rateLimitWindowLabel(limit.windowKind)}
                  className="h-1.5 w-full overflow-hidden rounded-full bg-surface-subtle"
                >
                  <div
                    className={`h-full w-full origin-left rounded-full transition-transform duration-(--duration-sheet) ease-(--ease-out-quart) motion-reduce:transition-none ${barClass}`}
                    style={{ transform: `scaleX(${pct > 0 ? Math.max(0.02, Math.min(1, pct / 100)) : 0})` }}
                  />
                </div>

                <div className="flex flex-wrap items-center justify-between gap-2 text-dense text-muted">
                  <span>
                    {limit.resetsAt
                      ? t("runtimeRateLimitResetsAt", { time: formatDateTimeShort(limit.resetsAt) })
                      : t("runtimeRateLimitNoReset")}
                  </span>
                  {limit.detail && <span className="truncate">{limit.detail}</span>}
                </div>
              </div>
            );
          })}
        </div>
      )}

      {dialogOpen && runtimes.length > 0 && (
        <ConfigureRateLimitDialog
          runtimes={runtimes}
          profiles={profiles}
          existingLimits={rateLimits}
          onClose={() => setDialogOpen(false)}
        />
      )}
    </section>
  );
}

function rowsForRuntime(runtimeId: string, existingLimits: readonly RuntimeRateLimit[]): DraftWindowRow[] {
  const matching = existingLimits.filter(item => item.runtimeId === runtimeId);
  if (matching.length === 0) {
    return [
      {
        key: "row-0",
        windowKind: "5h",
        utilizationPct: "80",
        resetsAt: "",
        detail: "",
      },
    ];
  }
  return matching.map((item, idx) => ({
    key: `row-${idx}-${item.windowKind}`,
    windowKind: item.windowKind,
    utilizationPct: String(item.utilizationPct),
    resetsAt: toDatetimeLocalValue(item.resetsAt),
    detail: item.detail,
  }));
}

function ConfigureRateLimitDialog({
  runtimes,
  profiles,
  existingLimits,
  onClose,
}: {
  runtimes: readonly Runtime[];
  profiles?: readonly RuntimeProfile[];
  existingLimits: readonly RuntimeRateLimit[];
  onClose: () => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const upsert = useUpsertRuntimeRateLimitsMutation(api, workspace.id);

  const initialRuntimeId = runtimes[0]!.id;
  const [runtimeId, setRuntimeId] = useState(initialRuntimeId);
  const [rows, setRows] = useState<DraftWindowRow[]>(() => rowsForRuntime(initialRuntimeId, existingLimits));
  const [validationError, setValidationError] = useState<string | null>(null);

  function handleChangeRuntime(nextRuntimeId: string) {
    setRuntimeId(nextRuntimeId);
    setRows(rowsForRuntime(nextRuntimeId, existingLimits));
    setValidationError(null);
  }

  function addRow() {
    setRows(current => [
      ...current,
      {
        key: `row-${Date.now()}-${current.length}`,
        windowKind: "7d",
        utilizationPct: "50",
        resetsAt: "",
        detail: "",
      },
    ]);
  }

  function updateRow(index: number, patch: Partial<DraftWindowRow>) {
    setRows(current => current.map((row, idx) => (idx === index ? { ...row, ...patch } : row)));
  }

  function removeRow(index: number) {
    setRows(current => current.filter((_, idx) => idx !== index));
  }

  function handleClearAll() {
    setValidationError(null);
    upsert.mutate({ runtimeId, windows: [] }, { onSuccess: onClose });
  }

  function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const windows: RuntimeRateLimitWindowInput[] = [];
    for (const row of rows) {
      const pct = Number(row.utilizationPct.trim());
      if (row.utilizationPct.trim() === "" || !Number.isFinite(pct) || pct < 0 || pct > 100) {
        setValidationError(t("runtimeRateLimitInvalidPct"));
        return;
      }
      windows.push({
        windowKind: row.windowKind,
        utilizationPct: pct,
        resetsAt: normalizeResetIso(row.resetsAt),
        detail: row.detail.trim(),
      });
    }
    setValidationError(null);
    upsert.mutate({ runtimeId, windows }, { onSuccess: onClose });
  }

  return (
    <Dialog title={t("runtimeRateLimitDialogTitle")} size="lg" busy={upsert.isPending} onClose={onClose}>
      <DialogForm onSubmit={handleSubmit}>
        <DialogBody>
          <div className="grid gap-3.5">
            {validationError && <Callout tone="warning" role="alert">{validationError}</Callout>}
            {upsert.isError && <Callout tone="warning" role="alert">{errorMessage(upsert.error)}</Callout>}

            {runtimes.length > 1 && (
              <Field label={t("runtimeRateLimitTargetRuntime")}>
                {props => (
                  <Select {...props} value={runtimeId} onChange={event => handleChangeRuntime(event.target.value)}>
                    {runtimes.map(rt => (
                      <option key={rt.id} value={rt.id}>
                        {cliKindLabel(rt.cliKind, profiles)} ({rt.machineName})
                      </option>
                    ))}
                  </Select>
                )}
              </Field>
            )}

            <div className="grid gap-3">
              {rows.map((row, idx) => (
                <div
                  key={row.key}
                  className="grid gap-2.5 rounded-control border border-divider bg-surface-subtle/40 p-3 sm:grid-cols-2"
                >
                  <Field label={t("runtimeRateLimitWindowKindLabel")}>
                    {props => (
                      <Select
                        {...props}
                        value={row.windowKind}
                        onChange={event => updateRow(idx, { windowKind: event.target.value })}
                      >
                        {RUNTIME_RATE_LIMIT_WINDOW_KINDS.map(kind => (
                          <option key={kind} value={kind}>{rateLimitWindowLabel(kind)}</option>
                        ))}
                      </Select>
                    )}
                  </Field>

                  <Field label={t("runtimeRateLimitUtilizationLabel")}>
                    {props => (
                      <Input
                        {...props}
                        type="number"
                        min="0"
                        max="100"
                        step="any"
                        value={row.utilizationPct}
                        onChange={event => updateRow(idx, { utilizationPct: event.target.value })}
                      />
                    )}
                  </Field>

                  <Field label={t("runtimeRateLimitResetInputLabel")}>
                    {props => (
                      <Input
                        {...props}
                        type="datetime-local"
                        value={row.resetsAt}
                        onChange={event => updateRow(idx, { resetsAt: event.target.value })}
                      />
                    )}
                  </Field>

                  <Field label={t("runtimeRateLimitDetailLabel")}>
                    {props => (
                      <Input
                        {...props}
                        value={row.detail}
                        onChange={event => updateRow(idx, { detail: event.target.value })}
                      />
                    )}
                  </Field>

                  <div className="flex justify-end sm:col-span-2">
                    <Button variant="ghost" size="sm" onClick={() => removeRow(idx)}>
                      {t("runtimeRateLimitRemoveWindow")}
                    </Button>
                  </div>
                </div>
              ))}
            </div>

            <div className="flex flex-wrap items-center justify-between gap-2">
              <Button variant="secondary" size="sm" onClick={addRow}>
                {t("runtimeRateLimitAddWindow")}
              </Button>
              <Button variant="ghost" size="sm" onClick={handleClearAll} disabled={upsert.isPending}>
                {t("runtimeRateLimitClearAll")}
              </Button>
            </div>
          </div>
        </DialogBody>
        <DialogFooter>
          <Button type="submit" loading={upsert.isPending}>{t("save")}</Button>
          <Button variant="secondary" onClick={onClose} disabled={upsert.isPending}>{t("cancel")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}
