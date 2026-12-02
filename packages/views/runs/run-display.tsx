import { paths, useCancelRunMutation, useRetryRunMutation, type Run, type RunStatus, type RunWaitReason } from "@baton/core";
import { Badge, Button, Callout, StatusDot, type BadgeTone } from "@baton/ui";
import { useEffect, useState } from "react";
import { errorMessage } from "../shared/error-message";
import { formatDateTime, t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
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
  if (reason === "working_directory" && issue) return t("runWaitDirectoryIssue", { issue });
  return t(waitLabels[reason]);
}

export function RunWaitReasonText({ waitReason, waitIssueIdentifier }: Pick<Run, "waitReason" | "waitIssueIdentifier">) {
  const label = runWaitLabel(waitReason, waitIssueIdentifier);
  return label && <span className="text-caption text-muted wrap-anywhere">{label}</span>;
}

export function runTriggerLabel(kind: string) {
  switch (kind) {
    case "assign": return t("runTriggerAssign");
    case "dependency": return t("runTriggerDependency");
    case "workflow": return t("runTriggerWorkflow");
    case "mention": return t("runTriggerMention");
    case "reply": return t("runTriggerReply");
    case "squad_dispatch": return t("runTriggerSquadDispatch");
    case "squad_handoff": return t("runTriggerSquadHandoff");
    case "squad_escalation": return t("runTriggerSquadEscalation");
    case "squad_parallel": return t("runTriggerSquadParallel");
    case "squad_synthesis": return t("runTriggerSquadSynthesis");
    case "squad_review": return t("runTriggerSquadReview");
    case "ci_fix": return t("runTriggerCiFix");
    case "chat": return t("runTriggerChat");
    case "retry": return t("runTriggerRetry");
    case "failover": return t("runTriggerFailover");
    case "restart": return t("runTriggerRestart");
    case "followup": return t("runTriggerFollowup");
    case "children_completed": return t("runTriggerChildrenCompleted");
    case "wakeup": return t("runTriggerWakeup");
    case "peer_ask": return t("runTriggerPeerAsk");
    case "peer_reply": return t("runTriggerPeerReply");
    case "checkpoint_continue": return t("runTriggerCheckpointContinue");
    default: return t("runTriggerUnknown");
  }
}

export function runFailureKind(kind: string) {
  switch (kind) {
    case "transient": return t("runFailureTransient");
    case "permanent": return t("runFailurePermanent");
    default: return kind;
  }
}

export function runFailureMessage(message: string) {
  switch (message) {
    case "run failed (transient error)": return t("runFailedTransient");
    case "run failed (permanent error)": return t("runFailedPermanent");
    case "run failed (runtime heartbeat expired)": return t("runFailedHeartbeat");
    case "run failed (runtime generation replaced)": return t("runFailedGenerationReplaced");
    case "run failed (runtime does not support local worktree mode)": return t("runFailedWorktreeUnsupported");
    case "run failed (runtime does not support docker worktree sandbox)": return t("runFailedDockerWorktreeUnsupported");
    case "run failed (local directory is not a git repository)": return t("runFailedWorktreeNotGitRepo");
    case "run failed (git repository has no commits)": return t("runFailedWorktreeNoCommits");
    case "run failed (untracked files exceed worktree replay limit)": return t("runFailedWorktreeUntrackedLimit");
    case "run failed (could not replay uncommitted local changes)": return t("runFailedWorktreeReplayFailed");
    case "run failed (the task branch is checked out elsewhere; switch that checkout to another branch and retry)": return t("runFailedTaskBranchCheckedOut");
    case "run failed (unresolved merge conflicts remain; worktree preserved on disk)": return t("runFailedWorktreeUnresolvedConflict");
    case "run failed (worktree could not be finalized; changes preserved on disk)": return t("runFailedWorktreeDeliveryRefused");
    case "run failed (single-run budget exceeded)": return t("runFailedSingleRunBudget");
    case "run failed (doom-loop detected: repeated tool calls)": return t("runFailedDoomLoop");
    case "run failed (potential secret detected in diff; push blocked)": return t("runFailedSecretDetected");
    case "run failed (upstream request rate or concurrency limit reached)": return t("runFailedRateLimited");
    case "run failed (CLI authentication failed or expired)": return t("runFailedAuth");
    case "run failed (upstream model quota or billing limit reached)": return t("runFailedQuota");
    case "run failed (local directory is outside the daemon browse root, unavailable, or changed)": return t("runFailedInvalidPath");
    case "run failed (local directory belongs to another machine)": return t("runFailedMachineMismatch");
    case "run failed (repository URL or ref is not allowed)": return t("runFailedInvalidRepository");
    case "run failed (existing issue worktree does not match the selected repository)": return t("runFailedIncompatibleWorktree");
    case "run failed (repository ref does not identify a commit)": return t("runFailedInvalidRef");
    case "run failed": return t("runEventFailed");
    default: return message;
  }
}

export function isHttpUrl(url: string | null | undefined): url is string {
  if (!url) return false;
  try {
    const parsed = new URL(url);
    return parsed.protocol === "https:" || parsed.protocol === "http:";
  } catch {
    return false;
  }
}

export function RunPrLink({ url }: { url: string | null | undefined }) {
  if (!isHttpUrl(url)) return null;
  return (
    <a
      href={url}
      target="_blank"
      rel="noopener noreferrer"
      className="inline-flex items-center gap-1 rounded-full bg-info-surface px-2.5 py-0.5 text-dense font-medium text-info-ink transition-colors hover:underline"
    >
      <span>{t("runViewDraftPr")}</span>
      <span aria-hidden="true">↗</span>
    </a>
  );
}

export function formatRunDuration(milliseconds: number) {
  if (milliseconds < 1_000) return t("runMilliseconds", { value: Math.round(milliseconds) });
  if (milliseconds < 60_000) {
    return t("runSeconds", { value: Number((milliseconds / 1_000).toFixed(1)) });
  }
  const seconds = Math.floor(milliseconds / 1_000);
  return t("runMinutesSeconds", { minutes: Math.floor(seconds / 60), seconds: seconds % 60 });
}

export function formatCompactDuration(milliseconds: number) {
  const clamped = Math.max(0, milliseconds);
  if (clamped === 0) return "0s";
  if (clamped < 100) return "<0.1s";
  if (clamped < 60_000) return `${Number((clamped / 1_000).toFixed(1))}s`;
  const totalSeconds = Math.floor(clamped / 1_000);
  const minutes = Math.floor(totalSeconds / 60);
  const seconds = totalSeconds % 60;
  return `${minutes}m ${String(seconds).padStart(2, "0")}s`;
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

export function formatRunOffset(offsetMs: number) {
  const totalSeconds = Math.max(0, Math.floor(offsetMs / 1_000));
  const minutes = Math.floor(totalSeconds / 60);
  const seconds = totalSeconds % 60;
  return `+${String(minutes).padStart(2, "0")}:${String(seconds).padStart(2, "0")}`;
}

function formatClockTime(value: string) {
  const date = new Date(value);
  if (!Number.isFinite(date.getTime())) return value;
  const pad = (part: number) => String(part).padStart(2, "0");
  return `${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}`;
}

export function formatRunTimeWindow(
  startedAt: string | null | undefined,
  finishedAt: string | null | undefined,
  createdAt?: string | null,
): { label: string; title: string } | null {
  const start = startedAt ?? createdAt ?? null;
  if (!start || !Number.isFinite(Date.parse(start))) return null;
  if (finishedAt && Number.isFinite(Date.parse(finishedAt))) {
    return {
      label: `${formatClockTime(start)} → ${formatClockTime(finishedAt)}`,
      title: `${formatDateTime(start)} → ${formatDateTime(finishedAt)}`,
    };
  }
  return {
    label: `${formatClockTime(start)} → …`,
    title: formatDateTime(start),
  };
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

export function formatReportedCost(costUsd: number | null, partial: boolean) {
  const cost = formatRunCost(costUsd);
  return costUsd !== null && partial ? t("runUsagePartialCost", { cost }) : cost;
}

export function RunLogsLink({ slug, id }: { slug: string; id: string }) {
  return <NavigationLink href={paths.run(slug, id)}>{t("runViewLogs")}</NavigationLink>;
}

export function isRetryableRun(run: Pick<Run, "scope" | "status">) {
  return run.scope === "issue" && (run.status === "failed" || run.status === "cancelled");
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

export function RunRetryButton({ run, onRetried }: { run: Run; onRetried?: (retried: Run) => void }) {
  const api = useApi();
  const { id } = useWorkspace();
  const retry = useRetryRunMutation(api, id);
  if (run.workspaceId !== id || !isRetryableRun(run)) return null;
  return <div className="grid justify-items-start gap-2">
    <Button
      variant="secondary"
      size="sm"
      loading={retry.isPending}
      onClick={() => retry.mutate(run.id, { onSuccess: retried => onRetried?.(retried) })}
    >
      {t("runRetry")}
    </Button>
    {retry.isError && <Callout tone="warning" role="alert">{errorMessage(retry.error)}</Callout>}
  </div>;
}
