import { paths, useCancelRunMutation, type Run, type RunStatus, type RunWaitReason } from "@baton/core";
import { Badge, Button, Callout, StatusDot, type BadgeTone } from "@baton/ui";
import { useEffect, useState } from "react";
import { errorMessage } from "../error-message";
import { format, t } from "../i18n";
import { tCollab } from "../i18n/zh-collab";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";

const statusLabels = {
  queued: "runQueued", claimed: "runClaimed", running: "runRunning", completed: "runCompleted",
  failed: "runFailed", cancelled: "runCancelled", unknown: "runUnknown",
} as const;

export function isActiveRun(status: RunStatus) {
  return status === "queued" || status === "claimed" || status === "running";
}

export const runStatusTones = {
  queued: "neutral", claimed: "info", running: "info", completed: "success",
  failed: "danger", cancelled: "warning", unknown: "neutral",
} as const satisfies Record<RunStatus, BadgeTone>;

export function RunStatusBadge({ status }: { status: RunStatus }) {
  const busy = status === "running" || status === "claimed";
  return (
    <Badge tone={runStatusTones[status]}>
      {busy && <StatusDot tone="busy" pulse />}
      {t(statusLabels[status])}
    </Badge>
  );
}

const waitLabels = {
  runtime_offline: "runWaitRuntimeOffline",
  agent_at_capacity: "runWaitAgentCapacity",
  runtime_at_capacity: "runWaitRuntimeCapacity",
  working_directory: "runWaitDirectory",
  prerequisites: "runWaitPrerequisites",
} as const;

export function runWaitLabel(reason?: RunWaitReason, issue?: string) {
  if (!reason || reason === "unknown") return null;
  if (reason === "working_directory" && issue) return format(t("runWaitDirectoryIssue"), { issue });
  return t(waitLabels[reason]);
}

export function RunWaitReasonText({ waitReason, waitIssueIdentifier }: Pick<Run, "waitReason" | "waitIssueIdentifier">) {
  const label = runWaitLabel(waitReason, waitIssueIdentifier);
  return label && <span className="text-caption text-muted wrap-anywhere">{label}</span>;
}

export function runTriggerLabel(kind: string) {
  switch (kind) {
    case "assign": return tCollab("runTriggerAssign");
    case "dependency": return tCollab("runTriggerDependency");
    case "workflow": return tCollab("runTriggerWorkflow");
    case "mention": return tCollab("runTriggerMention");
    case "reply": return tCollab("runTriggerReply");
    case "squad_dispatch": return tCollab("runTriggerSquadDispatch");
    case "squad_handoff": return tCollab("runTriggerSquadHandoff");
    case "squad_escalation": return tCollab("runTriggerSquadEscalation");
    case "chat": return tCollab("runTriggerChat");
    case "retry": return tCollab("runTriggerRetry");
    case "restart": return tCollab("runTriggerRestart");
    case "followup": return tCollab("runTriggerFollowup");
    default: return tCollab("runTriggerUnknown");
  }
}

export function runFailureKind(kind: string) {
  switch (kind) {
    case "transient": return tCollab("runFailureTransient");
    case "permanent": return tCollab("runFailurePermanent");
    default: return kind;
  }
}

export function runFailureMessage(message: string) {
  switch (message) {
    case "run failed (transient error)": return tCollab("runFailedTransient");
    case "run failed (permanent error)": return tCollab("runFailedPermanent");
    case "run failed (runtime heartbeat expired)": return tCollab("runFailedHeartbeat");
    case "run failed (runtime generation replaced)": return tCollab("runFailedGenerationReplaced");
    case "run failed (runtime does not support local worktree mode)": return tCollab("runFailedWorktreeUnsupported");
    case "run failed (local directory is not a git repository)": return tCollab("runFailedWorktreeNotGitRepo");
    case "run failed (git repository has no commits)": return tCollab("runFailedWorktreeNoCommits");
    case "run failed (untracked files exceed worktree replay limit)": return tCollab("runFailedWorktreeUntrackedLimit");
    case "run failed (could not replay uncommitted local changes)": return tCollab("runFailedWorktreeReplayFailed");
    case "run failed (unresolved merge conflicts remain; worktree preserved on disk)": return tCollab("runFailedWorktreeUnresolvedConflict");
    case "run failed (worktree could not be finalized; changes preserved on disk)": return tCollab("runFailedWorktreeDeliveryRefused");
    case "run failed": return tCollab("runFailed");
    default: return message;
  }
}

export function formatRunDuration(milliseconds: number) {
  if (milliseconds < 1_000) return format(t("runMilliseconds"), { value: Math.round(milliseconds) });
  if (milliseconds < 60_000) {
    return format(t("runSeconds"), { value: Number((milliseconds / 1_000).toFixed(1)) });
  }
  const seconds = Math.floor(milliseconds / 1_000);
  return format(t("runMinutesSeconds"), { minutes: Math.floor(seconds / 60), seconds: seconds % 60 });
}

export function RunDuration({ startedAt, finishedAt, status }: Pick<Run, "startedAt" | "finishedAt" | "status">) {
  const live = status === "running" && Boolean(startedAt) && !finishedAt;
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!live) return;
    setNow(Date.now());
    const timer = setInterval(() => setNow(Date.now()), 1_000);
    return () => clearInterval(timer);
  }, [live]);

  if (!startedAt || (!live && !finishedAt)) return t("runUnknown");
  const end = finishedAt ? Date.parse(finishedAt) : now;
  const duration = end - Date.parse(startedAt);
  return Number.isFinite(duration) ? formatRunDuration(Math.max(0, duration)) : t("runUnknown");
}

export function formatRunCost(costUsd: number | null) {
  return costUsd === null ? t("runUnknown") : `$${costUsd.toFixed(4)}`;
}

const usageNumberFormat = new Intl.NumberFormat("zh-CN");

export function formatUsageCount(value: number) {
  return usageNumberFormat.format(value);
}

export function formatReportedCost(costUsd: number | null, partial: boolean) {
  const cost = formatRunCost(costUsd);
  return costUsd !== null && partial ? format(t("runUsagePartialCost"), { cost }) : cost;
}

export function RunLogsLink({ slug, id }: { slug: string; id: string }) {
  return <NavigationLink href={paths.run(slug, id)}>{t("runViewLogs")}</NavigationLink>;
}

export function RunStopButton({ run }: { run: Run }) {
  const api = useApi();
  const { id } = useWorkspace();
  const stop = useCancelRunMutation(api, id);
  if (run.workspaceId !== id || !isActiveRun(run.status)) return null;
  return <div className="grid justify-items-start gap-2">
    <Button variant="ghost" loading={stop.isPending} onClick={() => stop.mutate(run.id)}>{t("runStop")}</Button>
    {stop.isError && <Callout tone="warning" role="alert">{errorMessage(stop.error)}</Callout>}
  </div>;
}
