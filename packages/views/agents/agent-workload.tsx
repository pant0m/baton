import { agentWorkloadQueryOptions, type AgentWorkload } from "@baton/core";
import { Badge } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { format, t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";

export function useAgentWorkload(enabled = true) {
  const api = useApi();
  const { id } = useWorkspace();
  const query = useQuery({ ...agentWorkloadQueryOptions(api, id), enabled });
  return new Map(query.data?.agents.map(agent => [agent.agentId, agent]));
}

function workloadLabels(workload?: AgentWorkload) {
  if (!workload) return [];
  return [
    ...(!workload.online ? [{ tone: "warning", label: t("workloadOffline") } as const] : []),
    ...(workload.queued > 0 ? [{ tone: "neutral", label: format(t("workloadQueued"), { count: workload.queued }) } as const] : []),
    ...(workload.running > 0 ? [{ tone: "info", label: format(t("workloadRunning"), { count: workload.running }) } as const] : []),
  ];
}

export function workloadOptionLabel(name: string, workload?: AgentWorkload) {
  return [name, ...workloadLabels(workload).map(item => item.label)].join(" · ");
}

export function AgentWorkloadBadges({ workload }: { workload?: AgentWorkload }) {
  return workloadLabels(workload).map(({ tone, label }) => <Badge key={tone} tone={tone}>{label}</Badge>);
}
