"use client";

import { MAX_WAKEUP_INTERVAL_MINUTES, paths, type UpdateWakeupInput, type Wakeup } from "@baton/core";
import { Badge, Button, Field, Input, Select, Textarea } from "@baton/ui";
import { useState } from "react";
import { t, type MessageKey } from "../i18n";
import { errorMessage, validationField } from "./error-message";
import { NavigationLink } from "../platform/navigation";
import { WAKEUP_STATUS_META, wakeupDescription, WakeupTime } from "./wakeup-description";

export type WakeupPreset = "15m" | "30m" | "1h" | "4h" | "custom";

const compactActionClass = "min-h-6! px-2! py-0! text-dense";

export const WAKEUP_PRESETS: readonly { value: WakeupPreset; minutes?: number; label: MessageKey }[] = [
  { value: "15m", minutes: 15, label: "wakeupDelay15m" },
  { value: "30m", minutes: 30, label: "wakeupDelay30m" },
  { value: "1h", minutes: 60, label: "wakeupDelay1h" },
  { value: "4h", minutes: 240, label: "wakeupDelay4h" },
  { value: "custom", label: "wakeupCustomTime" },
];

export function toDatetimeLocalValue(iso: string): string {
  const dt = new Date(iso);
  if (Number.isNaN(dt.getTime())) return "";
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${dt.getFullYear()}-${pad(dt.getMonth() + 1)}-${pad(dt.getDate())}T${pad(dt.getHours())}:${pad(dt.getMinutes())}`;
}

export function wakeupFailureMessage(reason: string) {
  if (reason === "trigger_member_removed") return t("wakeupCreatorRemoved");
  if (reason === "agent archived") return t("recipientAgentArchived");
  return reason;
}

export function plusThirtyMinutesIso(fireAtIso: string): string {
  const currentMs = Date.parse(fireAtIso);
  const baseMs = Number.isFinite(currentMs) ? Math.max(Date.now(), currentMs) : Date.now();
  return new Date(baseMs + 30 * 60 * 1000).toISOString();
}

export function WakeupItemCard({
  wakeup,
  slug,
  onReschedule30m,
  onUpdate,
  onCancel,
  onDelete,
  onRetry,
  busy,
}: {
  wakeup: Wakeup;
  slug: string;
  onReschedule30m: () => void;
  onUpdate: (input: UpdateWakeupInput) => Promise<void>;
  onCancel: () => void;
  onDelete: () => void;
  onRetry?: () => void;
  busy: boolean;
}) {
  const meta = WAKEUP_STATUS_META[wakeup.status] ?? WAKEUP_STATUS_META.unknown;
  const [editing, setEditing] = useState<"prompt" | "time" | "interval">();
  const [preset, setPreset] = useState("custom");
  const [customLocal, setCustomLocal] = useState(() => toDatetimeLocalValue(wakeup.fireAt));
  const delayMinutes = WAKEUP_PRESETS.find(option => option.value === preset)?.minutes;
  const intervalMinutes = wakeup.condition?.type === "periodic" ? wakeup.condition.intervalMinutes : 0;

  async function saveTime(event: React.FormEvent) {
    event.preventDefault();
    const parsedMs = Date.parse(customLocal);
    if (busy || (delayMinutes === undefined && !Number.isFinite(parsedMs))) return;
    await apply(delayMinutes === undefined ? { fireAt: new Date(parsedMs).toISOString() } : { delayMinutes });
  }

  async function apply(input: UpdateWakeupInput) {
    try {
      await onUpdate(input);
      setEditing(undefined);
    } catch {
      // Keep the editor open while the parent displays the mutation error.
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

      <p className="font-medium text-ink wrap-anywhere">{wakeup.summary || wakeupDescription(wakeup)}</p>
      {wakeup.summary && <p className="text-muted wrap-anywhere">{wakeupDescription(wakeup)}</p>}
      <p className="text-ink line-clamp-2 wrap-anywhere">{wakeup.prompt}</p>

      {(wakeup.lastCheckinNote || wakeup.lastCheckinAt) && (
        <p className="text-muted wrap-anywhere">
          {wakeup.lastCheckinNote
            ? t("wakeupLastCheckin", { note: wakeup.lastCheckinNote })
            : t("wakeupLastCheckinQuiet")}
        </p>
      )}

      {wakeup.failureReason && (
        <p className="text-danger-ink wrap-anywhere">{wakeupFailureMessage(wakeup.failureReason)}</p>
      )}

      {wakeup.firedRunId && (
        <div>
          <NavigationLink href={paths.run(slug, wakeup.firedRunId)}>
            {t("wakeupOpenFiredRun")}
          </NavigationLink>
        </div>
      )}

      {editing === "prompt" && wakeup.status === "pending" ? (
        <WakeupPromptEditor prompt={wakeup.prompt} busy={busy} onSave={prompt => void apply({ prompt })} onCancel={() => setEditing(undefined)} />
      ) : editing === "interval" && wakeup.status === "pending" && intervalMinutes > 0 ? (
        <WakeupIntervalEditor intervalMinutes={intervalMinutes} busy={busy} onCancel={() => setEditing(undefined)}
          onSave={async minutes => {
            await onUpdate({ intervalMinutes: minutes });
            setEditing(undefined);
          }} />
      ) : editing === "time" && wakeup.status === "pending" ? (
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
            <Button variant="ghost" size="sm" disabled={busy} onClick={() => setEditing(undefined)}>
              {t("cancel")}
            </Button>
          </div>
        </form>
      ) : (
        <div className="flex flex-wrap items-center gap-1 pt-0.5">
          {wakeup.status === "pending" ? (
            <>
              <Button variant="secondary" size="sm" disabled={busy} className={compactActionClass} onClick={() => void apply({ wakeNow: true })}>
                {t("issueWakeupNow")}
              </Button>
              <Button variant="ghost" size="sm" disabled={busy} className={compactActionClass} onClick={() => setEditing("prompt")}>
                {t("issueWakeupEditInstruction")}
              </Button>
              {wakeup.kind === "time" && (
                <Button variant="secondary" size="sm" disabled={busy} className={compactActionClass} onClick={onReschedule30m}>
                  {t("wakeupReschedule30m")}
                </Button>
              )}
              <Button
                variant="ghost"
                size="sm"
                disabled={busy}
                className={compactActionClass}
                onClick={() => {
                  setPreset("custom");
                  setCustomLocal(toDatetimeLocalValue(wakeup.fireAt));
                  setEditing("time");
                }}
              >
                {t("wakeupRescheduleCustom")}
              </Button>
              {intervalMinutes > 0 && (
                <Button variant="ghost" size="sm" disabled={busy} className={compactActionClass} onClick={() => setEditing("interval")}>
                  {t("wakeupChangeInterval")}
                </Button>
              )}
              <Button
                variant="ghost"
                size="sm"
                disabled={busy}
                className={`${compactActionClass} text-danger-ink! hover:bg-danger-surface!`}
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

/** Shows its own save errors; the parent leaves interval errors to it. */
function WakeupIntervalEditor({ intervalMinutes, busy, onSave, onCancel }: {
  intervalMinutes: number;
  busy: boolean;
  onSave: (minutes: number) => Promise<void>;
  onCancel: () => void;
}) {
  const [error, setError] = useState<string>();
  return <form className="grid gap-1.5 pt-1" onSubmit={event => {
      event.preventDefault();
      const value = Number(new FormData(event.currentTarget).get("interval"));
      if (busy || !Number.isInteger(value)) return;
      setError(undefined);
      onSave(value).catch((cause: unknown) => {
        // The server reports an interval that overshoots the end time against `fire_at`.
        setError(validationField(cause) === "fire_at" ? t("wakeupIntervalPastEnd") : errorMessage(cause));
      });
    }}>
      <Field label={t("wakeupIntervalMinutes")} error={error} hint={t("wakeupIntervalRange", { max: MAX_WAKEUP_INTERVAL_MINUTES })}>
        {props => <Input {...props} name="interval" type="number" min={1} max={MAX_WAKEUP_INTERVAL_MINUTES} step={1}
          defaultValue={intervalMinutes} disabled={busy} required autoFocus className="w-28!"
          onChange={() => setError(undefined)} />}
      </Field>
      <div className="flex flex-wrap gap-1">
        <Button type="submit" size="sm" loading={busy}>{t("wakeupIntervalSave")}</Button>
        <Button variant="ghost" size="sm" disabled={busy} onClick={onCancel}>{t("cancel")}</Button>
      </div>
    </form>;
}

export function WakeupPromptEditor({ prompt, busy, onSave, onCancel }: {
  prompt: string;
  busy: boolean;
  onSave: (prompt: string) => void;
  onCancel: () => void;
}) {
  return <form className="grid gap-2" onSubmit={event => {
      event.preventDefault();
      const prompt = String(new FormData(event.currentTarget).get("prompt") ?? "").trim();
      if (prompt) onSave(prompt);
    }}>
      <Field label={t("issueWakeupInstruction")}>
        {props => <Textarea {...props} name="prompt" defaultValue={prompt} maxLength={10000} rows={3} required autoFocus />}
      </Field>
      <div className="flex flex-wrap gap-1.5">
        <Button type="submit" size="sm" loading={busy}>{t("save")}</Button>
        <Button variant="ghost" size="sm" disabled={busy} onClick={onCancel}>{t("cancel")}</Button>
      </div>
    </form>;
}
