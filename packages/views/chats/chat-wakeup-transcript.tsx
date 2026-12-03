"use client";

import type { Wakeup } from "@baton/core";
import { Badge } from "@baton/ui";
import { t, type MessageKey } from "../i18n";
import { WAKEUP_STATUS_META, wakeupDescription, WakeupTime } from "../shared/wakeup-description";

const firedReasonLabels = new Map<string, MessageKey>([
  ["condition_met", "chatWakeupConditionMet"],
  ["deadline", "chatWakeupDeadlineReached"],
  ["time", "wakeupDescriptionTime"],
  ["manual", "wakeupReasonManual"],
  ["periodic", "wakeupReasonPeriodic"],
]);

export function ChatWakeupPromise({ wakeup }: { wakeup: Wakeup }) {
  const status = WAKEUP_STATUS_META[wakeup.status];
  return (
    <details className="min-w-0 rounded-control border border-divider bg-surface-subtle/40 px-3 py-2 text-caption">
      <summary className="cursor-pointer rounded-control text-ink focus-visible:outline-2 focus-visible:outline-action">
        <span className="wrap-anywhere">{t("chatWakeupPromise", { condition: wakeupDescription(wakeup) })}</span>
        <span className="ms-2 text-muted"><WakeupTime wakeup={wakeup} /></span>
        <span className="ms-2"><Badge tone={status.tone}>{t(status.label)}</Badge></span>
      </summary>
      <p className="mt-1 whitespace-pre-wrap wrap-anywhere text-muted">{wakeup.prompt}</p>
      {wakeup.failureReason && <p className="mt-1 wrap-anywhere text-danger-ink">{wakeup.failureReason}</p>}
    </details>
  );
}

export function ChatWakeupDivider({ body, wakeup }: { body: string; wakeup?: Wakeup }) {
  // Each saved message carries its own reason even after a repeating rule fires again.
  const recordedReason = /^\[Follow-up Wakeup\]\nAwaited: [^\n]*\nFired because: ([a-z_]+)\n/u.exec(body)?.[1];
  const reason = recordedReason ?? (wakeup?.firedReason || (wakeup?.kind === "time" ? "time" : ""));
  return (
    <details className="min-w-0 border-y border-divider py-2 text-caption text-muted">
      <summary className="cursor-pointer rounded-control text-center focus-visible:outline-2 focus-visible:outline-action">
        {t("chatWakeupReturn", { reason: t(firedReasonLabels.get(reason) ?? "wakeupStatusFired") })}
      </summary>
      <p className="mt-2 whitespace-pre-wrap wrap-anywhere">{body}</p>
    </details>
  );
}
