import { wakeupRemainingTime, type Wakeup } from "@baton/core";
import { Badge } from "@baton/ui";
import { useEffect, useState } from "react";
import { formatDateTimeShort, t } from "../i18n";
import { WAKEUP_STATUS_META } from "../shared/wakeup-description";

export function chatWakeupReported(wakeup: Wakeup, reportedRunIds: ReadonlySet<string>) {
  return wakeup.status !== "pending" && wakeup.firedRunId !== null && reportedRunIds.has(wakeup.firedRunId);
}

export function ChatWakeupStatus({ wakeup, reported }: { wakeup: Wakeup; reported: boolean }) {
  const meta = WAKEUP_STATUS_META[wakeup.status];
  const label = reported ? "chatWakeupReported" : wakeup.status === "pending" ? "chatWakeupPending" : meta.label;
  return <Badge tone={reported ? "success" : meta.tone}>{t(label)}</Badge>;
}

const unitLabels = {
  days: "chatWakeupDurationDays",
  hours: "chatWakeupDurationHours",
  minutes: "chatWakeupDurationMinutes",
} as const;

export function ChatWakeupTime({ wakeup }: { wakeup: Wakeup }) {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 60_000);
    return () => clearInterval(timer);
  }, []);
  const remaining = wakeupRemainingTime(wakeup.fireAt, now);
  const label = wakeup.kind === "condition" ? "chatWakeupExpiresIn" : "chatWakeupFiresIn";
  const text = remaining.unit === "due" ? t("wakeupRemainingDue") : t(label, {
    duration: remaining.unit === "days" && remaining.count === 1
      ? t("chatWakeupDurationHours", { count: 24 })
      : t(unitLabels[remaining.unit], { count: remaining.count }),
  });
  return <time dateTime={wakeup.fireAt} title={formatDateTimeShort(wakeup.fireAt)} className="text-muted tabular-nums">{text}</time>;
}
