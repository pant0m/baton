import {
  cliKindLabel,
  fallbackRouteErrors,
  type AgentFallbackRoute,
  type AgentFallbackRouteInput,
  type KnownFallbackRouteError,
  type Runtime,
  type ThinkingLevel,
} from "@baton/core";
import { Badge, Button, Callout, Checkbox, Field, Input, Select, StatusDot } from "@baton/ui";
import type { FormEvent } from "react";
import { t, type MessageKey } from "../i18n";
import { findById } from "../shared/actor-directory";
import { thinkingLabels, thinkingLevels } from "../shared/agent-display";
import { CLILogo } from "../shared/cli-logo";
import { RuntimeStatus, runtimeStatusLabel } from "../shared/runtime-display";

const MAX_FALLBACK_ROUTES = 3;

const FALLBACK_ERROR_LABELS: Record<KnownFallbackRouteError, MessageKey> = {
  quota_exceeded: "agentFailoverErrorQuotaExceeded",
  auth_failed: "agentFailoverErrorAuthFailed",
  transient: "agentFailoverErrorTransient",
  runtime_offline: "agentFailoverErrorRuntimeOffline",
  heartbeat_expired: "agentFailoverErrorHeartbeatExpired",
  model_unavailable: "agentFailoverErrorModelUnavailable",
  thinking_level_unsupported: "agentFailoverErrorThinkingLevelUnsupported",
};

const DEFAULT_FALLBACK_ERRORS: readonly KnownFallbackRouteError[] = [
  "quota_exceeded",
  "runtime_offline",
  "transient",
];

export interface FailoverRouteDraft {
  id: number;
  runtimeId: string;
  model: string;
  thinkingLevel: string;
  onErrors: KnownFallbackRouteError[];
}

export function isKnownFallbackError(code: string): code is KnownFallbackRouteError {
  return (fallbackRouteErrors as readonly string[]).includes(code);
}

export function toFailoverDrafts(routes: readonly AgentFallbackRoute[], nextRowId: () => number): FailoverRouteDraft[] {
  return routes.slice(0, MAX_FALLBACK_ROUTES).map(route => ({
    id: nextRowId(),
    runtimeId: route.runtimeId,
    model: route.model,
    thinkingLevel: route.thinkingLevel,
    onErrors: route.onErrors.filter(isKnownFallbackError),
  }));
}

export function normalizeFailoverComparable(
  routes: readonly Pick<FailoverRouteDraft, "runtimeId" | "model" | "thinkingLevel" | "onErrors">[],
) {
  return JSON.stringify(routes.map(route => ({
    runtimeId: route.runtimeId,
    model: route.model,
    thinkingLevel: route.thinkingLevel,
    onErrors: [...route.onErrors],
  })));
}

function hasControlChar(value: string): boolean {
  for (const ch of value) {
    const code = ch.codePointAt(0) ?? 0;
    if (code <= 0x1f || (code >= 0x7f && code <= 0x9f)) return true;
  }
  return false;
}

export function validateFailoverDrafts(
  rows: readonly FailoverRouteDraft[],
  primaryRuntimeId: string,
  primaryModel: string,
): { routes: AgentFallbackRouteInput[] } | { error: string } {
  const seen = new Set<string>();
  const trimmedPrimaryModel = primaryModel.trim();
  const routes: AgentFallbackRouteInput[] = [];
  for (let i = 0; i < rows.length; i++) {
    const row = rows[i]!;
    const hopIndex = i + 1;
    if (!row.runtimeId) {
      return { error: t("agentFailoverValidationRuntimeRequired", { index: hopIndex }) };
    }
    const model = row.model.trim();
    if ([...model].length > 128 || hasControlChar(model)) {
      return { error: t("agentFailoverValidationModelTooLong", { index: hopIndex }) };
    }
    if (row.onErrors.length === 0) {
      return { error: t("agentFailoverValidationErrorsRequired", { index: hopIndex }) };
    }
    const effectiveModel = model || trimmedPrimaryModel;
    if (primaryRuntimeId && row.runtimeId === primaryRuntimeId && effectiveModel === trimmedPrimaryModel) {
      return { error: t("agentFailoverValidationDupPrimary", { index: hopIndex }) };
    }
    const key = `${row.runtimeId}\0${effectiveModel}`;
    if (seen.has(key)) {
      return { error: t("agentFailoverValidationDupHop", { index: hopIndex }) };
    }
    seen.add(key);
    const thinkingLevel: ThinkingLevel = thinkingLevels.find(level => level === row.thinkingLevel) ?? "";
    routes.push({
      runtimeId: row.runtimeId,
      model,
      thinkingLevel,
      onErrors: [...row.onErrors],
    });
  }
  return { routes };
}

export function FailoverSettingsSection({
  primaryRuntimeId,
  primaryModel,
  rows,
  runtimes,
  canManage,
  pending,
  error,
  savedNotice,
  nextRowId,
  onChange,
  onSubmit,
}: {
  primaryRuntimeId: string;
  primaryModel: string;
  rows: readonly FailoverRouteDraft[];
  runtimes: readonly Runtime[];
  canManage: boolean;
  pending: boolean;
  error?: string;
  savedNotice: boolean;
  nextRowId: () => number;
  onChange: (next: FailoverRouteDraft[]) => void;
  onSubmit: (event: FormEvent) => void;
}) {
  const primaryRuntime = findById(runtimes, primaryRuntimeId);

  function addHop() {
    if (rows.length >= MAX_FALLBACK_ROUTES) return;
    const usedIds = new Set([primaryRuntimeId, ...rows.map(row => row.runtimeId)].filter(Boolean));
    const suggestedRuntime = runtimes.find(runtime => runtime.online && !usedIds.has(runtime.id))
      ?? runtimes.find(runtime => !usedIds.has(runtime.id))
      ?? runtimes.find(runtime => runtime.online);
    onChange([
      ...rows,
      {
        id: nextRowId(),
        runtimeId: suggestedRuntime?.id ?? "",
        model: "",
        thinkingLevel: "",
        onErrors: [...DEFAULT_FALLBACK_ERRORS],
      },
    ]);
  }

  function updateHop(id: number, patch: Partial<Omit<FailoverRouteDraft, "id">>) {
    onChange(rows.map(row => (row.id === id ? { ...row, ...patch } : row)));
  }

  function toggleError(id: number, code: KnownFallbackRouteError, checked: boolean) {
    onChange(rows.map(row => {
      if (row.id !== id) return row;
      const nextErrors = checked
        ? (row.onErrors.includes(code) ? row.onErrors : [...row.onErrors, code])
        : row.onErrors.filter(item => item !== code);
      return { ...row, onErrors: nextErrors };
    }));
  }

  function moveHop(index: number, delta: -1 | 1) {
    const target = index + delta;
    if (target < 0 || target >= rows.length) return;
    const next = [...rows];
    const [moved] = next.splice(index, 1);
    next.splice(target, 0, moved!);
    onChange(next);
  }

  function removeHop(id: number) {
    onChange(rows.filter(row => row.id !== id));
  }

  return (
    <form className="grid max-w-3xl gap-5" onSubmit={onSubmit}>
      <div className="grid gap-1">
        <h3 className="text-body font-semibold text-ink">{t("agentFailoverHeading")}</h3>
        <p className="text-caption text-muted">{t("agentFailoverIntro")}</p>
      </div>

      {/* Visual failover chain preview */}
      <div
        aria-label={t("agentFailoverChainLabel")}
        className="flex flex-wrap items-center gap-2 rounded-panel border border-divider bg-surface-subtle/40 p-3"
      >
        <div className="flex min-w-0 items-center gap-2 rounded-control border border-action/40 bg-surface px-2.5 py-1.5 shadow-2xs">
          <Badge tone="info">{t("agentFailoverPrimaryRoute")}</Badge>
          <span className="inline-flex min-w-0 items-center gap-1.5 text-caption">
            {primaryRuntime && <StatusDot tone={primaryRuntime.online ? "online" : "offline"} />}
            <span className="truncate font-medium text-ink">
              {primaryRuntime
                ? `${primaryRuntime.machineName} · ${cliKindLabel(primaryRuntime.cliKind)}`
                : t("agentNoRuntime")}
            </span>
          </span>
          <span className="rounded bg-surface-subtle px-1.5 py-0.5 font-mono text-dense text-muted">
            {primaryModel || t("agentFailoverModelDefaultChip")}
          </span>
        </div>

        {rows.map((row, index) => {
          const hopRuntime = findById(runtimes, row.runtimeId);
          return (
            <div key={row.id} className="flex items-center gap-2">
              <span aria-hidden="true" className="text-caption font-semibold text-muted">→</span>
              <div className="flex min-w-0 items-center gap-2 rounded-control border border-divider bg-surface px-2.5 py-1.5">
                <Badge tone="neutral">{t("agentFailoverHopLabel", { index: index + 1 })}</Badge>
                <span className="inline-flex min-w-0 items-center gap-1.5 text-caption">
                  {hopRuntime && <StatusDot tone={hopRuntime.online ? "online" : "offline"} />}
                  <span className="truncate font-medium text-ink">
                    {hopRuntime
                      ? `${hopRuntime.machineName} · ${cliKindLabel(hopRuntime.cliKind)}`
                      : t("agentFailoverRuntimePlaceholder")}
                  </span>
                </span>
                <span className="rounded bg-surface-subtle px-1.5 py-0.5 font-mono text-dense text-muted">
                  {row.model.trim() || t("agentFailoverModelDefaultChip")}
                </span>
              </div>
            </div>
          );
        })}
      </div>

      <fieldset disabled={pending || !canManage} className="grid min-w-0 gap-3.5">
        {rows.length === 0 ? (
          <p className="rounded-control border border-dashed border-divider px-4 py-5 text-center text-caption text-muted">
            {t("agentFailoverEmpty")}
          </p>
        ) : (
          rows.map((row, index) => {
            const hopNumber = index + 1;
            const selectedRuntime = findById(runtimes, row.runtimeId);
            return (
              <div
                key={row.id}
                data-failover-hop={hopNumber}
                className="grid gap-3.5 rounded-panel border border-divider bg-surface p-4 shadow-2xs"
              >
                <div className="flex flex-wrap items-center justify-between gap-2 border-b border-divider/80 pb-2.5">
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge tone="info">{t("agentFailoverHopLabel", { index: hopNumber })}</Badge>
                    {selectedRuntime && (
                      <span className="inline-flex items-center gap-1.5 text-caption text-ink">
                        <CLILogo cli={selectedRuntime.cliKind} size="xs" />
                        <span className="font-medium">{selectedRuntime.machineName}</span>
                        <span className="text-muted">· {cliKindLabel(selectedRuntime.cliKind)}</span>
                        <RuntimeStatus online={selectedRuntime.online} />
                      </span>
                    )}
                  </div>
                  {canManage && (
                    <div className="flex items-center gap-1">
                      <Button
                        variant="ghost"
                        size="sm"
                        disabled={index === 0}
                        aria-label={t("agentFailoverMoveUp", { index: hopNumber })}
                        onClick={() => moveHop(index, -1)}
                      >
                        {t("agentFailoverMoveUpShort")}
                      </Button>
                      <Button
                        variant="ghost"
                        size="sm"
                        disabled={index === rows.length - 1}
                        aria-label={t("agentFailoverMoveDown", { index: hopNumber })}
                        onClick={() => moveHop(index, 1)}
                      >
                        {t("agentFailoverMoveDownShort")}
                      </Button>
                      <Button
                        variant="ghost"
                        size="sm"
                        className="text-danger-ink! hover:bg-danger-surface!"
                        aria-label={t("agentFailoverRemoveHop", { index: hopNumber })}
                        onClick={() => removeHop(row.id)}
                      >
                        {t("remove")}
                      </Button>
                    </div>
                  )}
                </div>

                <Field label={t("agentFailoverRuntime")}>
                  {control => (
                    <Select
                      {...control}
                      value={row.runtimeId}
                      onChange={event => updateHop(row.id, { runtimeId: event.target.value })}
                    >
                      <option value="">{t("agentFailoverRuntimePlaceholder")}</option>
                      {row.runtimeId && !runtimes.some(runtime => runtime.id === row.runtimeId) && (
                        <option value={row.runtimeId}>{t("agentRuntimeUnavailable")}</option>
                      )}
                      {runtimes.map(runtime => (
                        <option key={runtime.id} value={runtime.id}>
                          {t("agentRuntimeOptionCli", {
                            name: runtime.machineName,
                            cli: cliKindLabel(runtime.cliKind),
                            version: runtime.cliVersion,
                            status: runtimeStatusLabel(runtime.online),
                          })}
                        </option>
                      ))}
                    </Select>
                  )}
                </Field>

                <div className="grid gap-3 sm:grid-cols-2">
                  <Field label={t("agentFailoverModel")}>
                    {control => (
                      <Input
                        {...control}
                        value={row.model}
                        spellCheck={false}
                        placeholder={t("agentFailoverModelPlaceholder")}
                        onChange={event => updateHop(row.id, { model: event.target.value })}
                      />
                    )}
                  </Field>
                  <Field label={t("agentFailoverThinking")}>
                    {control => (
                      <Select
                        {...control}
                        value={row.thinkingLevel}
                        onChange={event => updateHop(row.id, { thinkingLevel: event.target.value })}
                      >
                        {row.thinkingLevel === "unknown" && (
                          <option value="unknown">{t("agentThinkingUnknown")}</option>
                        )}
                        {thinkingLevels.map(level => (
                          <option key={level} value={level}>{t(thinkingLabels[level])}</option>
                        ))}
                      </Select>
                    )}
                  </Field>
                </div>

                <div className="grid gap-1.5">
                  <span className="text-caption font-medium text-ink">{t("agentFailoverTriggers")}</span>
                  <div className="flex flex-wrap gap-2">
                    {fallbackRouteErrors.map(code => {
                      const checked = row.onErrors.includes(code);
                      return (
                        <label
                          key={code}
                          className={`inline-flex cursor-pointer items-center gap-1.5 rounded-control border px-2.5 py-1 text-caption transition-colors ${
                            checked
                              ? "border-action/50 bg-info-surface/60 text-ink"
                              : "border-divider bg-canvas text-muted hover:text-ink"
                          }`}
                        >
                          <Checkbox
                            checked={checked}
                            onChange={event => toggleError(row.id, code, event.target.checked)}
                          />
                          <span>{t(FALLBACK_ERROR_LABELS[code])}</span>
                        </label>
                      );
                    })}
                  </div>
                  <p className="text-dense text-muted">{t("agentFailoverTriggersHint")}</p>
                </div>
              </div>
            );
          })
        )}

        {canManage && (
          <div className="flex flex-wrap items-center gap-3">
            <Button
              variant="secondary"
              size="sm"
              disabled={rows.length >= MAX_FALLBACK_ROUTES}
              onClick={addHop}
            >
              {t("agentFailoverAddHop")}
            </Button>
            {rows.length >= MAX_FALLBACK_ROUTES && (
              <span className="text-caption text-muted">{t("agentFailoverMaxReached")}</span>
            )}
          </div>
        )}
      </fieldset>

      {error && <Callout tone="warning" role="alert">{error}</Callout>}

      {canManage && (
        <div className="flex flex-wrap items-center gap-3 border-t border-divider pt-4">
          <Button type="submit" loading={pending}>{t("save")}</Button>
          {savedNotice && (
            <span role="status" className="text-caption font-medium text-success-ink">
              {t("agentSettingsSaved")}
            </span>
          )}
        </div>
      )}
    </form>
  );
}
