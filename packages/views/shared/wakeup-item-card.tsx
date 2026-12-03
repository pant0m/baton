"use client";

import { describeWakeup, paths, type UpdateWakeupInput, type Wakeup, type WakeupStatus } from "@baton/core";
import { Badge, Button, Input, Select, type BadgeTone } from "@baton/ui";
import { useState } from "react";
import { formatDateTimeShort, t, type MessageKey } from "../i18n";
import { NavigationLink } from "../platform/navigation";
import { statusKeyLabel } from "./status-label";

export type WakeupPreset = "15m" | "30m" | "1h" | "4h" | "custom";

export const WAKEUP_PRESETS: readonly { value: WakeupPreset; minutes?: number; label: MessageKey }[] = [
  { value: "15m", minutes: 15, label: "wakeupDelay15m" },
  { value: "30m", minutes: 30, label: "wakeupDelay30m" },
  { value: "1h", minutes: 60, label: "wakeupDelay1h" },
  { value: "4h", minutes: 240, label: "wakeupDelay4h" },
  { value: "custom", label: "wakeupCustomTime" },
];

export const WAKEUP_STATUS_META: Record<WakeupStatus, { label: MessageKey; tone: BadgeTone }> = {
  pending: { label: "wakeupStatusPending", tone: "info" },
  fired: { label: "wakeupStatusFired", tone: "success" },
  cancelled: { label: "wakeupStatusCancelled", tone: "neutral" },
  failed: { label: "wakeupStatusFailed", tone: "danger" },
  unknown: { label: "wakeupStatusUnknown", tone: "neutral" },
};

function toDatetimeLocalValue(iso: string): string {
  const dt = new Date(iso);
  if (Number.isNaN(dt.getTime())) return "";
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${dt.getFullYear()}-${pad(dt.getMonth() + 1)}-${pad(dt.getDate())}T${pad(dt.getHours())}:${pad(dt.getMinutes())}`;
}

export function plusThirtyMinutesIso(fireAtIso: string): string {
  const currentMs = Date.parse(fireAtIso);
  const baseMs = Number.isFinite(currentMs) ? Math.max(Date.now(), currentMs) : Date.now();
  return new Date(baseMs + 30 * 60 * 1000).toISOString();
}

const prStateLabels = new Map<string, MessageKey>([
  ["open", "wakeupPROpen"], ["draft", "wakeupPRDraft"], ["merged", "wakeupPRMerged"], ["closed", "wakeupPRClosed"],
]);

export function wakeupDescription(wakeup: Wakeup) {
  const description = describeWakeup(wakeup);
  const issue = description.values?.issue || t("wakeupDescriptionUnnamedIssue");
  switch (description.key) {
    case "wakeupDescriptionIssueStatus": {
      const statuses = description.values.statuses.map(key => t("wakeupStatusName", { name: statusKeyLabel(key) }));
      return statuses.length
        ? t(description.key, { issue, statuses: statuses.join(t("wakeupConditionOr")) })
        : t("wakeupDescriptionAnyStatus", { issue });
    }
    case "wakeupDescriptionPullRequest": {
      const states = description.values.states.map(state => {
        const label = prStateLabels.get(state);
        return label ? t(label) : state;
      });
      return states.length
        ? t(description.key, { issue, states: states.join(t("wakeupConditionOr")) })
        : t("wakeupDescriptionAnyPR", { issue });
    }
    case "wakeupDescriptionChildren":
    case "wakeupDescriptionComment":
      return t(description.key, { issue });
    case "wakeupDescriptionCondition":
    case "wakeupDescriptionRun":
    case "wakeupDescriptionTime":
      return t(description.key);
  }
}

export function wakeupTimeLabel(wakeup: Wakeup) {
  const time = formatDateTimeShort(wakeup.fireAt);
  return wakeup.kind === "condition" ? t("wakeupDeadline", { time }) : time;
}

export function WakeupTime({ wakeup }: { wakeup: Wakeup }) {
  return <time dateTime={wakeup.fireAt} className="tabular-nums">{wakeupTimeLabel(wakeup)}</time>;
}

export function WakeupItemCard({
  wakeup,
  slug,
  onReschedule30m,
  onReschedule,
  onCancel,
  onDelete,
  onRetry,
  busy,
}: {
  wakeup: Wakeup;
  slug: string;
  onReschedule30m: () => void;
  onReschedule: (time: Pick<UpdateWakeupInput, "fireAt" | "delayMinutes">) => Promise<void>;
  onCancel: () => void;
  onDelete: () => void;
  onRetry?: () => void;
  busy: boolean;
}) {
  const meta = WAKEUP_STATUS_META[wakeup.status] ?? WAKEUP_STATUS_META.unknown;
  const [editingTime, setEditingTime] = useState(false);
  const [preset, setPreset] = useState("custom");
  const [customLocal, setCustomLocal] = useState(() => toDatetimeLocalValue(wakeup.fireAt));
  const delayMinutes = WAKEUP_PRESETS.find(option => option.value === preset)?.minutes;

  async function saveTime(event: React.FormEvent) {
    event.preventDefault();
    const parsedMs = Date.parse(customLocal);
    if (busy || (delayMinutes === undefined && !Number.isFinite(parsedMs))) return;
    try {
      await onReschedule(delayMinutes === undefined ? { fireAt: new Date(parsedMs).toISOString() } : { delayMinutes });
      setEditingTime(false);
    } catch {
      // The parent renders the mutation error.
    }
  }

  return (
    <li
      data-wakeup-id={wakeup.id}
      className="grid gap-1.5 rounded-control border border-divider/80 bg-surface-subtle/40 p-2.5 text-caption"
    >
      <div className="flex flex-wrap items-center justify-between gap-1.5">
        <Badge tone={meta.tone}>{t(meta.label)}</Badge>
        <span className="text-muted">
          <WakeupTime wakeup={wakeup} />
        </span>
      </div>

      <p className="font-medium text-ink wrap-anywhere">{wakeupDescription(wakeup)}</p>
      <p className="text-ink line-clamp-2 wrap-anywhere">{wakeup.prompt}</p>

      {wakeup.failureReason && (
        <p className="text-danger-ink wrap-anywhere">{wakeup.failureReason}</p>
      )}

      {wakeup.firedRunId && (
        <div>
          <NavigationLink href={paths.run(slug, wakeup.firedRunId)}>
            {t("wakeupOpenFiredRun")}
          </NavigationLink>
        </div>
      )}

      {editingTime && wakeup.status === "pending" ? (
        <form onSubmit={event => void saveTime(event)} className="grid gap-1.5 pt-1">
          <Select
            aria-label={t("wakeupRescheduleMode")}
            value={preset}
            disabled={busy}
            onChange={event => setPreset(event.currentTarget.value)}
          >
            {WAKEUP_PRESETS.map(option => (
              <option key={option.value} value={option.value}>{t(option.label)}</option>
            ))}
          </Select>
          {delayMinutes === undefined && (
            <Input
              type="datetime-local"
              aria-label={t("wakeupCustomTimeLabel")}
              value={customLocal}
              disabled={busy}
              onChange={event => setCustomLocal(event.currentTarget.value)}
            />
          )}
          <div className="flex flex-wrap gap-1">
            <Button type="submit" size="sm" loading={busy} disabled={delayMinutes === undefined && !customLocal}>
              {t("wakeupRescheduleSave")}
            </Button>
            <Button variant="ghost" size="sm" disabled={busy} onClick={() => setEditingTime(false)}>
              {t("cancel")}
            </Button>
          </div>
        </form>
      ) : (
        <div className="flex flex-wrap items-center gap-1 pt-0.5">
          {wakeup.status === "pending" ? (
            <>
              <Button variant="secondary" size="sm" disabled={busy} className="min-h-6 px-2 text-dense" onClick={onReschedule30m}>
                {t("wakeupReschedule30m")}
              </Button>
              <Button
                variant="ghost"
                size="sm"
                disabled={busy}
                className="min-h-6 px-2 text-dense"
                onClick={() => {
                  setPreset("custom");
                  setCustomLocal(toDatetimeLocalValue(wakeup.fireAt));
                  setEditingTime(true);
                }}
              >
                {t("wakeupRescheduleCustom")}
              </Button>
              <Button
                variant="ghost"
                size="sm"
                disabled={busy}
                className="min-h-6 px-2 text-dense text-danger-ink! hover:bg-danger-surface!"
                onClick={onCancel}
              >
                {t("wakeupCancel")}
              </Button>
            </>
          ) : wakeup.status !== "unknown" && (
            <>
              {wakeup.status === "failed" && onRetry && (
                <Button variant="secondary" size="sm" disabled={busy} onClick={onRetry}>
                  {t("wakeupRetry")}
                </Button>
              )}
              <Button
                variant="ghost"
                size="sm"
                disabled={busy}
                className="min-h-6 px-2 text-dense"
                onClick={onDelete}
              >
                {t("wakeupDelete")}
              </Button>
            </>
          )}
        </div>
      )}
    </li>
  );
}
