import { Button, Callout, Dialog, DialogFooter, DialogForm, Field, Input, type MenuItem } from "@baton/ui";
import { useState } from "react";
import { t, type MessageKey } from "../i18n";
import { toDatetimeLocalValue } from "./wakeup-item-card";

type MenuAction = Extract<MenuItem, { onSelect: unknown }>;

// Matches the server's limit on a snooze time.
const MAX_SNOOZE_MS = 365 * 24 * 60 * 60 * 1000;

export function snoozeTimeError(local: string, now: Date): MessageKey | undefined {
  const at = Date.parse(local);
  if (!local || !Number.isFinite(at)) return "inboxSnoozeTimeRequired";
  if (at <= now.getTime()) return "inboxSnoozeTimePast";
  if (at - now.getTime() > MAX_SNOOZE_MS) return "inboxSnoozeTimeTooFar";
}

function tomorrowMorning(now: Date) {
  const next = new Date(now);
  next.setDate(next.getDate() + 1);
  next.setHours(9, 0, 0, 0);
  return next;
}

export function computeSnoozeUntil(preset: "1h" | "3h" | "tomorrow" | "nextWeek"): string {
  const now = new Date();
  if (preset === "1h") return new Date(now.getTime() + 60 * 60 * 1000).toISOString();
  if (preset === "3h") return new Date(now.getTime() + 3 * 60 * 60 * 1000).toISOString();
  const next = new Date(now);
  next.setDate(next.getDate() + (preset === "tomorrow" ? 1 : 7));
  next.setHours(9, 0, 0, 0);
  return next.toISOString();
}

export function snoozeMenuItems(
  {
    busy,
    onSnooze,
    onPickSnooze,
    onUnsnooze,
  }: {
    busy: boolean;
    onSnooze: (until: string) => void;
    onPickSnooze: () => void;
    onUnsnooze?: () => void;
  },
  prefix = "",
): MenuAction[] {
  return [
    { id: `${prefix}1h`, label: t("inboxSnooze1h"), disabled: busy, onSelect: () => onSnooze(computeSnoozeUntil("1h")) },
    { id: `${prefix}3h`, label: t("inboxSnooze3h"), disabled: busy, onSelect: () => onSnooze(computeSnoozeUntil("3h")) },
    { id: `${prefix}tomorrow`, label: t("inboxSnoozeTomorrow"), disabled: busy, onSelect: () => onSnooze(computeSnoozeUntil("tomorrow")) },
    { id: `${prefix}nextWeek`, label: t("inboxSnoozeNextWeek"), disabled: busy, onSelect: () => onSnooze(computeSnoozeUntil("nextWeek")) },
    { id: `${prefix}custom`, label: t("inboxSnoozeCustom"), disabled: busy, separatorBefore: true, onSelect: onPickSnooze },
    ...(onUnsnooze
      ? [{ id: `${prefix}unsnooze`, label: t("inboxUnsnooze"), disabled: busy, separatorBefore: true, onSelect: onUnsnooze }]
      : []),
  ];
}

export function SnoozeDialog({
  busy,
  error,
  onSnooze,
  onClose,
}: {
  busy: boolean;
  error?: string;
  onSnooze: (until: string) => void;
  onClose: () => void;
}) {
  const [now] = useState(() => new Date());
  const [value, setValue] = useState(() => toDatetimeLocalValue(tomorrowMorning(now).toISOString()));
  const [invalid, setInvalid] = useState<MessageKey>();

  return (
    <Dialog title={t("inboxSnooze")} onClose={onClose} busy={busy}>
      <DialogForm
        noValidate
        onSubmit={(event) => {
          event.preventDefault();
          const reason = snoozeTimeError(value, new Date());
          setInvalid(reason);
          if (!reason) onSnooze(new Date(Date.parse(value)).toISOString());
        }}
      >
        <Field label={t("inboxSnoozeTimeLabel")} error={invalid && t(invalid)}>
          {(control) => (
            <Input
              {...control}
              type="datetime-local"
              value={value}
              disabled={busy}
              min={toDatetimeLocalValue(now.toISOString())}
              max={toDatetimeLocalValue(new Date(now.getTime() + MAX_SNOOZE_MS).toISOString())}
              onChange={(event) => {
                setValue(event.currentTarget.value);
                setInvalid(undefined);
              }}
            />
          )}
        </Field>
        {error && <Callout tone="warning" role="alert">{error}</Callout>}
        <DialogFooter>
          <Button type="submit" loading={busy}>{t("inboxSnoozeConfirm")}</Button>
          <Button variant="ghost" disabled={busy} onClick={onClose}>{t("cancel")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}

export default SnoozeDialog;
