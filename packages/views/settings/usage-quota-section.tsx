"use client";

import {
  usageBudgetQueryOptions, useUpdateUsageBudgetMutation, type UsageBudget, type UsageBudgetPeriod,
} from "@baton/core";
import {
  Badge, Button, Callout, Dialog, DialogBody, DialogFooter, DialogForm, Field, Input, SegmentedControl, type BadgeTone,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState, type FormEvent, type ReactNode } from "react";
import { canManageAgents } from "../agents/agent-display";
import { errorMessage } from "../error-message";
import { format, t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { RuntimeProvidersInspector } from "../runtimes/runtime-providers-panel";
import { useRuntimes } from "../runtimes/runtime-display";
import { LoadFeedback } from "./settings-controls";

export type QuotaLevel = "ok" | "near" | "over";
type QuotaStatus = QuotaLevel | "unset";

const nearRatio = 0.8;

const periodLabels: Record<UsageBudgetPeriod, string> = {
  "7d": t("usageQuotaPeriod7d"),
  "30d": t("usageQuotaPeriod30d"),
};
const periodOptions = (["7d", "30d"] as const).map(value => ({ value, label: periodLabels[value] }));

const statusBadges: Record<QuotaStatus, { tone: BadgeTone; label: string }> = {
  ok: { tone: "success", label: t("usageQuotaStatusOk") },
  near: { tone: "warning", label: t("usageQuotaStatusNear") },
  over: { tone: "danger", label: t("usageQuotaStatusOver") },
  unset: { tone: "neutral", label: t("usageQuotaStatusUnset") },
};

const barColors: Record<QuotaLevel, string> = { ok: "bg-action", near: "bg-warning-ink", over: "bg-danger-ink" };

const numberFormat = new Intl.NumberFormat("zh-CN");
const usdFormat = new Intl.NumberFormat("en-US", {
  style: "currency", currency: "USD", minimumFractionDigits: 2, maximumFractionDigits: 4,
});
const formatTokens = (value: number) => numberFormat.format(value);
const formatUsd = (value: number) => usdFormat.format(value);

/** A zero limit counts as already reached so it never reads as unlimited headroom. */
export function quotaRatio(used: number, limit: number) {
  return limit > 0 ? used / limit : 1;
}

export function quotaLevel(ratio: number): QuotaLevel {
  if (ratio >= 1) return "over";
  return ratio >= nearRatio ? "near" : "ok";
}

function budgetStatus(budget: UsageBudget): QuotaStatus {
  const ratios = [
    budget.tokenLimit === null ? undefined : quotaRatio(budget.current.totalTokens, budget.tokenLimit),
    budget.costUsdLimit === null ? undefined : quotaRatio(budget.current.costUsd ?? 0, budget.costUsdLimit),
  ].filter(ratio => ratio !== undefined);
  if (!budget.configured || !ratios.length) return "unset";
  return quotaLevel(Math.max(...ratios));
}

export function UsageQuotaSection() {
  const runtimes = useRuntimes();
  return (
    <div className="grid gap-4 lg:grid-cols-2">
      <UsageBudgetCard />
      <QuotaCard title={t("runtimeProvidersTitle")}>
        {runtimes.data
          ? <RuntimeProvidersInspector runtimes={runtimes.data.runtimes} compact />
          : <LoadFeedback queries={[runtimes]} />}
      </QuotaCard>
    </div>
  );
}

function QuotaCard({ title, badges, actions, children }: {
  title: string; badges?: ReactNode; actions?: ReactNode; children: ReactNode;
}) {
  return (
    <section aria-label={title}
      className="grid min-w-0 content-start gap-3.5 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)">
      <div className="flex items-start justify-between gap-3">
        <div className="flex min-w-0 flex-wrap items-center gap-2 pt-0.5">
          <h2 className="text-[14px] font-semibold text-ink">{title}</h2>
          {badges}
        </div>
        {actions && <div className="shrink-0">{actions}</div>}
      </div>
      {children}
    </section>
  );
}

function UsageBudgetCard() {
  const api = useApi();
  const workspace = useWorkspace();
  const canManage = canManageAgents(workspace.role);
  const query = useQuery(usageBudgetQueryOptions(api, workspace.id));
  const [editing, setEditing] = useState(false);
  const budget = query.data;
  const status = budget ? budgetStatus(budget) : undefined;
  const hasLimits = budget?.configured === true && (budget.tokenLimit !== null || budget.costUsdLimit !== null);

  return (
    <QuotaCard title={t("usageQuotaTitle")}
      badges={budget && status && <>
        <Badge tone="neutral">{periodLabels[budget.period]}</Badge>
        <Badge tone={statusBadges[status].tone}>{statusBadges[status].label}</Badge>
      </>}
      actions={canManage && budget && (
        <Button variant="secondary" size="sm" onClick={() => setEditing(true)}>
          {t(hasLimits ? "usageQuotaEdit" : "usageQuotaSetup")}
        </Button>
      )}>
      <p className="text-caption text-muted">{t("usageQuotaIntro")}</p>
      <LoadFeedback queries={[query]} />
      {budget && (hasLimits ? <BudgetMeters budget={budget} /> : <p className="text-[13px] text-muted">{t("usageQuotaEmpty")}</p>)}
      {editing && budget && (
        <BudgetDialog budget={budget} title={t(hasLimits ? "usageQuotaEdit" : "usageQuotaSetup")} onClose={() => setEditing(false)} />
      )}
    </QuotaCard>
  );
}

function BudgetMeters({ budget }: { budget: UsageBudget }) {
  const { current } = budget;
  const costNote = current.costTotalRows > 0 && current.costReportedRows === 0 ? t("usageQuotaCostNone")
    : current.costReportedRows < current.costTotalRows ? t("usageQuotaCostPartial")
      : undefined;
  return (
    <div className="grid gap-3.5">
      {budget.tokenLimit !== null && (
        <QuotaMeter label={t("usageQuotaTokens")} used={current.totalTokens} limit={budget.tokenLimit} format={formatTokens} />
      )}
      {budget.costUsdLimit !== null && (
        <QuotaMeter label={t("usageQuotaCost")} used={current.costUsd ?? 0} limit={budget.costUsdLimit} format={formatUsd}
          note={costNote} />
      )}
    </div>
  );
}

function QuotaMeter({ label, used, limit, format: formatValue, note }: {
  label: string; used: number; limit: number; format: (value: number) => string; note?: string;
}) {
  const ratio = quotaRatio(used, limit);
  const level = quotaLevel(ratio);
  const percent = Math.round(ratio * 100);
  const usedText = format(t("usageQuotaUsed"), { used: formatValue(used), limit: formatValue(limit) });
  const balance = used > limit
    ? format(t("usageQuotaOver"), { over: formatValue(used - limit) })
    : format(t("usageQuotaRemaining"), { remaining: formatValue(limit - used) });
  return (
    <div className="grid gap-1.5">
      <div className="flex flex-wrap items-baseline justify-between gap-x-3">
        <span className="text-[13px] font-medium text-ink">{label}</span>
        <span className={`text-caption font-medium tabular-nums ${
          level === "over" ? "text-danger-ink" : level === "near" ? "text-warning-ink" : "text-muted"}`}>
          {format(t("usageQuotaPercent"), { percent })}
        </span>
      </div>
      <div role="progressbar" aria-label={label} aria-valuemin={0} aria-valuemax={100}
        aria-valuenow={Math.min(percent, 100)} aria-valuetext={`${usedText} · ${format(t("usageQuotaPercent"), { percent })}`}
        data-level={level}
        className="h-2 overflow-hidden rounded-full bg-surface-subtle">
        <div className={`h-full rounded-full transition-[width] ${barColors[level]}`}
          style={{ width: `${Math.min(ratio, 1) * 100}%` }} />
      </div>
      <div className="flex flex-wrap justify-between gap-x-3 text-caption text-muted tabular-nums">
        <span>{usedText}</span>
        <span className={level === "over" ? "text-danger-ink" : ""}>{balance}</span>
      </div>
      {note && <p className="text-caption text-muted">{note}</p>}
    </div>
  );
}

type LimitParse = { value: number | null; invalid: boolean };

/** Empty means unlimited; separators people type into big numbers are ignored. */
export function parseLimit(raw: string, integer: boolean): LimitParse {
  const text = raw.replace(/[\s,_]/gu, "");
  if (!text) return { value: null, invalid: false };
  const pattern = integer ? /^\d+$/u : /^(?:\d+(?:\.\d*)?|\.\d+)$/u;
  const value = Number(text);
  if (!pattern.test(text) || !Number.isFinite(value) || value <= 0 || (integer && !Number.isSafeInteger(value))) {
    return { value: null, invalid: true };
  }
  return { value, invalid: false };
}

function BudgetDialog({ budget, title, onClose }: { budget: UsageBudget; title: string; onClose: () => void }) {
  const api = useApi();
  const workspace = useWorkspace();
  const save = useUpdateUsageBudgetMutation(api, workspace.id);
  const [period, setPeriod] = useState<UsageBudgetPeriod>(budget.period);
  const [tokens, setTokens] = useState(budget.tokenLimit === null ? "" : String(budget.tokenLimit));
  const [cost, setCost] = useState(budget.costUsdLimit === null ? "" : String(budget.costUsdLimit));
  const [submitted, setSubmitted] = useState(false);
  const tokenLimit = parseLimit(tokens, true);
  const costLimit = parseLimit(cost, false);

  function submit(event: FormEvent) {
    event.preventDefault();
    setSubmitted(true);
    if (tokenLimit.invalid || costLimit.invalid) return;
    save.mutate({ period, tokenLimit: tokenLimit.value, costUsdLimit: costLimit.value }, { onSuccess: onClose });
  }

  return (
    <Dialog title={title} onClose={onClose} busy={save.isPending}>
      <DialogForm noValidate onSubmit={submit}>
        <DialogBody>
          <div className="grid gap-4">
            <p className="text-caption text-muted">{t("usageQuotaIntro")}</p>
            <div className="grid justify-items-start gap-1.5">
              <span className="font-medium">{t("usageQuotaFormPeriod")}</span>
              <SegmentedControl mode="radiogroup" label={t("usageQuotaFormPeriod")} options={periodOptions}
                value={period} onChange={setPeriod} />
            </div>
            <Field label={t("usageQuotaFormTokens")}
              error={submitted && tokenLimit.invalid ? t("usageQuotaFormTokensInteger") : undefined}>
              {control => <Input {...control} inputMode="numeric" autoComplete="off" placeholder="5000000"
                value={tokens} onChange={event => setTokens(event.target.value)} />}
            </Field>
            <Field label={t("usageQuotaFormCost")}
              error={submitted && costLimit.invalid ? t("usageQuotaFormInvalid") : undefined}>
              {control => <Input {...control} inputMode="decimal" autoComplete="off" placeholder="50"
                value={cost} onChange={event => setCost(event.target.value)} />}
            </Field>
            {save.isError && <Callout role="alert" tone="warning">{errorMessage(save.error)}</Callout>}
          </div>
        </DialogBody>
        <DialogFooter>
          <Button type="submit" loading={save.isPending}>{t("usageQuotaSave")}</Button>
          <Button variant="ghost" disabled={save.isPending || (!tokens && !cost)}
            onClick={() => { setTokens(""); setCost(""); }}>{t("usageQuotaClear")}</Button>
          <Button variant="ghost" className="ml-auto" disabled={save.isPending} onClick={onClose}>{t("cancel")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}
