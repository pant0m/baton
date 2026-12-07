import { t } from "../i18n";

// The server fills these from its own records: the model, thinking level, CLI and machine of a run
// that failed the model check.
const modelUnavailableOn = /^run failed \(model "([^"]+)" is not available in (.+?) on (.+)\)$/u;
const thinkingUnsupportedOn = /^run failed \(thinking level "([^"]+)" is not available for model "([^"]+)" in (.+?) on (.+)\)$/u;

export function runFailureMessage(message: string) {
  const model = modelUnavailableOn.exec(message);
  if (model) return t("runFailedModelUnavailableOn", { model: model[1]!, cli: model[2]!, machine: model[3]! });
  const thinking = thinkingUnsupportedOn.exec(message);
  if (thinking) return t("runFailedThinkingLevelUnsupportedOn", { level: thinking[1]!, model: thinking[2]!, cli: thinking[3]!, machine: thinking[4]! });
  switch (message) {
    case "runtime_owner_removed": return t("runRuntimeOwnerRemoved");
    case "agent_access_revoked": return t("runAgentAccessRevoked");
    case "agent_archived": return t("recipientAgentArchived");
    case "trigger_member_removed": return t("runTriggerMemberRemoved");
    case "Issue was closed before the run started": return t("runCancelledIssueClosed");
    case "Issue was reassigned before the run started": return t("runCancelledIssueReassigned");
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
    case "run failed (Git LFS objects were not uploaded)": return t("runFailedShipLFS");
    case "run failed (Git delivery did not complete)": return t("runFailedShip");
    case "run failed (potential secret detected in diff; push blocked)": return t("runFailedSecretDetected");
    case "run failed (upstream request rate or concurrency limit reached)": return t("runFailedRateLimited");
    case "run failed (CLI authentication failed or expired)": return t("runFailedAuth");
    case "run failed (upstream model quota or billing limit reached)": return t("runFailedQuota");
    case "run failed (the model is not available in the runtime's CLI)": return t("runFailedModelUnavailable");
    case "run failed (the thinking level is not available for the model)": return t("runFailedThinkingLevelUnsupported");
    case "run failed (the model did not respond in time; check the model name and the provider, then retry)": return t("runFailedModelUnresponsive");
    case "run failed (the conversation no longer fits the model's context window)": return t("runFailedContextExhausted");
    case "run failed (the model provider refused the content)": return t("runFailedContentFiltered");
    case "run failed (local directory is outside the daemon browse root, unavailable, or changed)": return t("runFailedInvalidPath");
    case "run failed (local directory belongs to another machine)": return t("runFailedMachineMismatch");
    case "run failed (repository LFS checkout failed)": return t("runFailedRepositoryLFS");
    case "run failed (repository access requires a token)": return t("runFailedRepositoryAuth");
    case "run failed (repository URL or ref is not allowed)": return t("runFailedInvalidRepository");
    case "run failed (existing issue worktree does not match the selected repository)": return t("runFailedIncompatibleWorktree");
    case "run failed (repository ref does not identify a commit)": return t("runFailedInvalidRef");
    case "run failed (verification checks failed)": return t("runFailedVerificationChecks");
    case "run failed (code changed but no check command (the project's or the issue's) checked it)": return t("runFailedVerificationMissing");
    case "run failed (the same verification failure happened twice)": return t("runFailedVerificationRepeated");
    case "run failed (target runtime offline)": return t("runFailedTargetOffline");
    case "run failed": return t("runEventFailed");
    default: return message;
  }
}

/**
 * Splits an inbox failure body into the failure reason and the check details the server appends on the
 * following lines, so only the reason goes through the failure texts.
 */
export function runFailureBody(body: string) {
  const [reason = "", ...details] = body.split("\n");
  return { reason: runFailureMessage(reason), details: details.join("\n").trim() };
}

export function runFailureKind(kind: string) {
  switch (kind) {
    case "cancelled": return "";
    case "transient": return t("runFailureTransient");
    case "permanent": return t("runFailurePermanent");
    default: return kind;
  }
}

export function runFailureReason(message?: string, kind?: string) {
  if (!message || message === "run failed") return runFailureKind(kind ?? "");
  const localized = runFailureMessage(message);
  const failedPrefix = t("runEventFailed");
  for (const sep of ["：", ": "]) {
    const prefix = `${failedPrefix}${sep}`;
    if (localized.startsWith(prefix)) return localized.slice(prefix.length);
  }
  return localized;
}
