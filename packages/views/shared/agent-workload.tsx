import { agentWorkloadQueryOptions, cliKindLabel, isWorkspaceGuest, paths, type AgentWorkload, type RunStatus } from "@baton/core";
import { Badge } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { t, useLanguage } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { runFailureReason } from "./run-failure-message";

export function useAgentWorkload(enabled = true) {
  const api = useApi();
  const { id, role } = useWorkspace();
  const query = useQuery({ ...agentWorkloadQueryOptions(api, id), enabled: enabled && !isWorkspaceGuest(role) });
  return new Map(query.data?.agents.map(agent => [agent.agentId, agent]));
}

function workloadLabels(workload?: AgentWorkload) {
  if (!workload) return [];
  return [
    ...(!workload.online ? [{ tone: "warning", label: t("workloadOffline") } as const] : []),
    ...(workload.queued > 0 ? [{ tone: "neutral", label: t("workloadQueued", { count: workload.queued }) } as const] : []),
    ...(workload.running > 0 ? [{ tone: "info", label: t("workloadRunning", { count: workload.running }) } as const] : []),
    ...(workload.lastRunStatus === "failed" ? [{ tone: "danger", label: t("agentHealthRecentFailure") } as const] : []),
  ];
}

export function workloadOptionLabel(name: string, workload?: AgentWorkload) {
  const environment = [workload?.machineName, workload?.cliKind && cliKindLabel(workload.cliKind)].filter(Boolean);
  return [name, ...environment, ...workloadLabels(workload).map(item => item.label)].join(" · ");
}

export function AgentWorkloadBadges({ workload }: { workload?: AgentWorkload }) {
  return workloadLabels(workload).map(({ tone, label }) => <Badge key={tone} tone={tone}>{label}</Badge>);
}

const statusLabels = {
  queued: "runQueued", claimed: "runClaimed", running: "runRunning", completed: "runCompleted",
  failed: "runFailed", cancelled: "runCancelled", unknown: "runUnknown",
} as const satisfies Record<RunStatus, string>;

export function AgentLastRunSummary({ workload, showRunLink = false }: {
  workload?: AgentWorkload;
  showRunLink?: boolean;
}) {
  useLanguage();
  const { slug } = useWorkspace();
  const status = workload?.lastRunStatus;
  if (!status) return null;
  const failure = runFailureReason(workload?.lastRunFailureMessage, workload?.lastRunFailureKind);
  const runHref = workload?.lastRunId
    ? (workload.lastRunChatId
      ? paths.chat(slug, workload.lastRunChatId, { runId: workload.lastRunId })
      : paths.run(slug, workload.lastRunId))
    : undefined;
  return <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-caption">
    <Badge tone={status === "failed" ? "danger" : status === "completed" ? "success" : "neutral"} className="max-w-full">
      <span className="min-w-0 wrap-anywhere">{status === "failed" ? (failure
        ? t("agentHealthLastFailure", { reason: failure }) : t("agentHealthRecentFailure"))
        : status === "completed" ? t("agentHealthLastSuccess") : t("agentHealthLastStatus", { status: t(statusLabels[status]) })}</span>
    </Badge>
    {showRunLink && runHref && <NavigationLink href={runHref}>{t("agentHealthOpenLastRun")}</NavigationLink>}
  </div>;
}

export function AgentDispatchHealthHint({ workload, model, showRunLink = false }: {
  workload?: AgentWorkload;
  model?: string;
  showRunLink?: boolean;
}) {
  const environment = [workload?.machineName, workload?.cliKind && cliKindLabel(workload.cliKind),
    workload?.configuredModel || model].filter(Boolean).join(" · ");
  return <div data-agent-health={workload?.agentId} className="grid min-w-0 gap-1.5 rounded-control border border-divider bg-surface-subtle px-2.5 py-2 text-caption">
    <div className="flex min-w-0 flex-wrap items-center gap-1.5">
      {workload ? <Badge tone={workload.online ? "success" : "warning"}>{t(workload.online ? "runtimeOnline" : "runtimeOffline")}</Badge>
        : <span className="text-muted">{t("agentHealthUnavailable")}</span>}
      {environment && <span className="min-w-0 text-muted wrap-anywhere">{environment}</span>}
    </div>
    <AgentLastRunSummary workload={workload} showRunLink={showRunLink} />
  </div>;
}
