import { Button, Callout, Dialog, DialogFooter, DialogForm, Field, Input } from "@baton/ui";
import { useState } from "react";
import { t, type MessageKey } from "../i18n";
import { toDatetimeLocalValue } from "../shared/wakeup-item-card";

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

export default function InboxSnoozeDialog({ busy, error, onSnooze, onClose }: {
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
      <DialogForm noValidate onSubmit={event => {
        event.preventDefault();
        const reason = snoozeTimeError(value, new Date());
        setInvalid(reason);
        if (!reason) onSnooze(new Date(Date.parse(value)).toISOString());
      }}>
        <Field label={t("inboxSnoozeTimeLabel")} error={invalid && t(invalid)}>
          {control => <Input {...control} type="datetime-local" value={value} disabled={busy}
            min={toDatetimeLocalValue(now.toISOString())}
            max={toDatetimeLocalValue(new Date(now.getTime() + MAX_SNOOZE_MS).toISOString())}
            onChange={event => {
              setValue(event.currentTarget.value);
              setInvalid(undefined);
            }} />}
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
