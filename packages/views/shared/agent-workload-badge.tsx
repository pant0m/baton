import { Badge } from "@baton/ui";
import { t } from "../i18n";

export function AgentWorkloadBadge({ online, activeRunCount }: { online: boolean; activeRunCount: number }) {
  if (activeRunCount > 0) return <Badge tone="info" className="tabular-nums">{t("workloadWorking", { count: activeRunCount })}</Badge>;
  return <Badge tone={online ? "success" : "neutral"}>{t(online ? "workloadIdle" : "agentStatusOffline")}</Badge>;
}
