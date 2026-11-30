import { formatDateTimeShort, t } from "../i18n";

const MINUTE_MS = 60_000;
const HOUR_MS = 3_600_000;
const DAY_MS = 86_400_000;

/** Formats an ISO timestamp as a concise zh-CN relative time, falling back to `从未运行` when absent. */
export function formatAgentRelativeTime(iso: string | null | undefined, nowMs = Date.now()): string {
  if (!iso) return t("agentNeverRun");
  const parsed = Date.parse(iso);
  if (Number.isNaN(parsed)) return t("agentNeverRun");
  const diffMs = Math.max(0, nowMs - parsed);
  if (diffMs < MINUTE_MS) return t("agentActiveJustNow");
  if (diffMs < HOUR_MS) return t("agentActiveMinutesAgo", { count: Math.floor(diffMs / MINUTE_MS) });
  if (diffMs < DAY_MS) return t("agentActiveHoursAgo", { count: Math.floor(diffMs / HOUR_MS) });
  const days = Math.floor(diffMs / DAY_MS);
  if (days < 30) return t("agentActiveDaysAgo", { count: days });
  return formatDateTimeShort(iso);
}
