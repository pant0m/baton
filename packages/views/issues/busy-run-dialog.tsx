import type { BusyActionChoice, BusyActionInput, BusyRunConflict } from "@baton/core";
import { Button, Callout, Dialog } from "@baton/ui";
import { useId, useState } from "react";
import { t } from "../i18n";
import { RunStatusBadge } from "../runs/run-display";

const actions = [
  ["steer", "busyRunSteer"],
  ["queue", "busyRunQueue"],
  ["restart", "busyRunRestart"],
  ["ignore", "busyRunIgnore"],
] as const;

function initialChoices(conflict: BusyRunConflict, hasAttachments: boolean): Partial<Record<string, BusyActionChoice>> {
  const defaults: Partial<Record<string, BusyActionChoice>> = {};
  for (const recipient of conflict.busy_recipients) {
    const canSteer = recipient.status === "running" && recipient.steerable;
    defaults[recipient.agent_id] = canSteer && !hasAttachments ? "steer" : "queue";
  }
  return defaults;
}

export function BusyRunDialog({ conflict, hasAttachments, pending, error, onConfirm, onClose }: {
  conflict: BusyRunConflict;
  hasAttachments: boolean;
  pending: boolean;
  error?: string;
  onConfirm: (actions: Record<string, BusyActionInput>) => void;
  onClose: () => void;
}) {
  const id = useId();
  const [choices, setChoices] = useState<Partial<Record<string, BusyActionChoice>>>(() =>
    initialChoices(conflict, hasAttachments));
  const recipients = conflict.busy_recipients;
  const complete = recipients.every(recipient => choices[recipient.agent_id]);

  return <Dialog title={t("busyRunTitle")} busy={pending} onClose={onClose}>
    <form className="grid gap-4" onSubmit={event => {
      event.preventDefault();
      if (!complete || pending) return;
      const busyActions: Record<string, BusyActionInput> = {};
      for (const recipient of recipients) {
        const action = choices[recipient.agent_id];
        if (!action) return;
        busyActions[recipient.agent_id] = action === "steer" || action === "restart"
          ? { action, target_run_id: recipient.run_id } : { action };
      }
      onConfirm(busyActions);
    }}>
      {conflict.code !== "busy_runs_require_action" && <Callout tone="warning" role="alert">
        {t(conflict.code === "busy_run_state_changed" ? "busyRunChanged" : "busyRunSteerRejected")}
      </Callout>}
      <p className="text-muted">{t(recipients.length ? "busyRunDescription" : "busyRunNoRecipients")}</p>
      {recipients.map(recipient => {
        const canSteer = recipient.status === "running" && recipient.steerable;
        const help = `${id}-${recipient.agent_id}`;
        return <fieldset key={recipient.agent_id} disabled={pending}
          className="grid min-w-0 gap-2 rounded-control border border-divider px-3 pb-3" aria-describedby={help}>
          <legend className="px-1 font-medium wrap-anywhere">{recipient.agent_name}</legend>
          <div className="flex flex-wrap items-center gap-2">
            <RunStatusBadge status={recipient.status} />
            <p id={help} className="text-caption text-muted">
              {t(canSteer ? "busyRunSteerable"
                : recipient.engine_steerable ? "busyRunNotSteerable" : "busyRunEngineNotSteerable")}
              {hasAttachments && <> {t("busyRunWithAttachments")}</>}
            </p>
          </div>
          {actions.map(([action, label]) => <label key={action}
            className="flex min-h-8 items-center gap-2 has-disabled:text-muted">
            <input type="radio" className="size-4 shrink-0 accent-action" name={recipient.agent_id} value={action}
              disabled={action === "steer" && (!canSteer || hasAttachments)} checked={choices[recipient.agent_id] === action}
              onChange={() => setChoices(previous => ({ ...previous, [recipient.agent_id]: action }))} />
            {t(label)}
          </label>)}
        </fieldset>;
      })}
      {error && <Callout tone="warning" role="alert">{error}</Callout>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" loading={pending} disabled={!complete}>{t("busyRunConfirm")}</Button>
        <Button variant="ghost" disabled={pending} onClick={onClose}>{t("cancel")}</Button>
      </div>
    </form>
  </Dialog>;
}
