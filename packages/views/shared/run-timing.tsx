import type { Run, RunStatus } from "@baton/core";
import { useEffect, useState } from "react";
import { t } from "../i18n";

export function isActiveRun(status: RunStatus) {
  return status === "queued" || status === "claimed" || status === "running";
}

export function formatRunDuration(milliseconds: number) {
  if (milliseconds < 1_000) return t("runMilliseconds", { value: Math.round(milliseconds) });
  if (milliseconds < 60_000) {
    return t("runSeconds", { value: Number((milliseconds / 1_000).toFixed(1)) });
  }
  const seconds = Math.floor(milliseconds / 1_000);
  return t("runMinutesSeconds", { minutes: Math.floor(seconds / 60), seconds: seconds % 60 });
}

export function formatStepDuration(milliseconds: number) {
  const clamped = Math.max(0, milliseconds);
  if (clamped < 100) return "<0.1s";
  if (clamped < 60_000) return `${(clamped / 1_000).toFixed(1)}s`;
  const totalSeconds = Math.floor(clamped / 1_000);
  const minutes = Math.floor(totalSeconds / 60);
  const seconds = totalSeconds % 60;
  return `${minutes}m ${String(seconds).padStart(2, "0")}s`;
}

export function RunDuration({ startedAt, finishedAt, status, live: forceLive }: Pick<Run, "startedAt" | "finishedAt" | "status"> & { live?: boolean }) {
  const live = (forceLive || status === "running") && Boolean(startedAt) && !finishedAt;
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!live) return;
    setNow(Date.now());
    const timer = setInterval(() => setNow(Date.now()), 1_000);
    return () => clearInterval(timer);
  }, [live]);

  if (!startedAt || (!live && !finishedAt)) return <span className="tabular-nums">{t("runUnknown")}</span>;
  const end = finishedAt ? Date.parse(finishedAt) : now;
  const duration = end - Date.parse(startedAt);
  const text = Number.isFinite(duration) ? formatRunDuration(Math.max(0, duration)) : t("runUnknown");
  return <span className="tabular-nums">{text}</span>;
}
