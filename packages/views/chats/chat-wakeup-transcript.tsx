"use client";

import type { Wakeup } from "@baton/core";
import { ArrowDownIcon } from "@baton/ui";
import { t, type MessageKey } from "../i18n";
import { wakeupDescription } from "../shared/wakeup-description";
import { ChatWakeupStatus, ChatWakeupTime } from "./chat-wakeup-status";

const firedReasonLabels = new Map<string, MessageKey>([
  ["condition_met", "chatWakeupConditionMet"],
  ["deadline", "chatWakeupDeadlineReached"],
  ["time", "wakeupDescriptionTime"],
  ["manual", "wakeupReasonManual"],
  ["periodic", "wakeupReasonPeriodic"],
]);

export function ChatWakeupPromise({ wakeup, reported }: { wakeup: Wakeup; reported: boolean }) {
  const condition = wakeupDescription(wakeup);
  return (
    <details className="group min-w-0 rounded-control border border-divider bg-surface-subtle/40 px-3 py-2 text-caption">
      <summary className="flex cursor-pointer list-none flex-wrap items-center gap-x-2.5 gap-y-1 rounded-control text-ink focus-visible:outline-2 focus-visible:outline-action [&::-webkit-details-marker]:hidden">
        <span className="min-w-0 flex-1 basis-48 wrap-anywhere font-medium">{wakeup.summary || condition}</span>
        <ChatWakeupStatus wakeup={wakeup} reported={reported} />
        {wakeup.status === "pending" && <ChatWakeupTime wakeup={wakeup} />}
        <span aria-hidden="true" className="inline-flex text-muted transition-transform duration-(--duration-micro) ease-(--ease-out-quart) group-open:rotate-180 motion-reduce:transition-none"><ArrowDownIcon /></span>
      </summary>
      {wakeup.summary && <p className="mt-2 wrap-anywhere text-muted">{condition}</p>}
      <p className="mt-2 whitespace-pre-wrap wrap-anywhere text-muted">{wakeup.prompt}</p>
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
