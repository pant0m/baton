import { ApiError } from "@baton/core";
import { t, type MessageKey } from "../i18n";

// Codes every feature shares. Feature-specific codes go through `describeError` instead of growing this map.
const messages = new Map<string, MessageKey>([
  ["validation", "errorValidation"],
  ["signup_not_allowed", "errorSignup"],
  ["rate_limited", "errorRateLimited"],
  ["invalid_code", "errorInvalidCode"],
  ["slug_taken", "errorSlugTaken"],
  ["unauthorized", "errorUnauthorized"],
  ["forbidden", "errorForbidden"],
  ["csrf", "errorCsrf"],
  ["misdirected_request", "errorMisdirectedRequest"],
  ["unsupported_media_type", "errorUnsupportedMediaType"],
  ["invalid_response", "errorInvalidResponse"],
  ["request_failed", "errorRequestFailed"],
  ["not_found", "errorNotFound"],
  ["not_supported_yet", "errorNotSupportedYet"],
  ["builtin_status", "errorBuiltinStatus"],
  ["status_in_use", "errorStatusInUse"],
  ["default_workflow", "errorDefaultWorkflow"],
  ["workflow_in_use", "errorWorkflowInUse"],
  ["steps_in_use", "errorStepsInUse"],
  ["duplicate_resource", "errorDuplicateResource"],
  ["status_not_in_workflow", "errorStatusNotInWorkflow"],
  ["stale_revision", "errorStaleRevision"],
  ["revision_conflict", "docRevisionConflictError"],
  ["delivery_running","deliveryPublishing"],
  ["pr_ready_failed","deliveryReadyFailed"],
  ["rpc_timeout","deliveryReadyFailed"],
  ["review_required", "reviewRequiredError"],
  ["review_conflict", "reviewConflictError"],
  ["stale_neighbours", "errorStaleNeighbours"],
  ["parent_cycle", "errorParentCycle"],
  ["dependency_cycle", "errorDependencyCycle"],
  ["dependency_exists", "errorDependencyExists"],
  ["network", "errorNetwork"],
  ["bad_gateway", "errorNetwork"],
  ["gateway_timeout", "errorNetwork"],
  ["comment_deleted", "errorCommentDeleted"],
  ["file_too_large", "errorFileTooLarge"],
  ["already_pinned", "errorAlreadyPinned"],
  ["pin_limit", "errorPinLimit"],
  ["agent_already_archived", "errorAgentAlreadyArchived"],
  ["agent_not_archived", "errorAgentNotArchived"],
  ["project_archived", "errorProjectArchived"],
  ["runtime_offline", "errorRuntimeOffline"],
  ["runtime_online", "errorRuntimeOnline"],
  ["runtime_in_use", "errorRuntimeInUse"],
  ["runtime_not_shared", "errorRuntimeNotShared"],
  ["runtime_worktree_unsupported", "errorRuntimeWorktreeUnsupported"],
  ["runtime_docker_sandbox_unsupported", "errorRuntimeDockerSandboxUnsupported"],
  ["skill_file_exists", "skillFileDuplicate"],
  ["mcp_name_conflict", "errorMCPNameConflict"],
  ["app_connection_not_found", "errorAppConnectionNotFound"],
  ["skill_name_conflict", "errorSkillNameConflict"],
  ["stale_generation", "errorStaleGeneration"],
  ["run_not_startable", "errorRunNotStartable"],
  ["run_already_finished", "errorRunAlreadyFinished"],
  ["run_not_retryable", "errorRunNotRetryable"],
  ["issue_run_already_active", "errorIssueRunAlreadyActive"],
  ["run_already_retried", "errorRunAlreadyRetried"],
  ["agent_unbound", "errorAgentUnbound"],
  ["label_name_taken", "errorLabelNameTaken"],
]);

export function errorMessage(error: unknown): string {
  if (!(error instanceof ApiError)) return t("errorGeneric");
  if (error.field === "blocker" || error.field === "depends_on") return t("errorDependencyBlocker");
  if (error.field === "review_delivery") return t("reviewDeliveryError");
  if (error.field === "reviewer_id") return t("reviewReviewerError");
  if (error.field === "reviews") {
    const issues = /issue numbers ([\d, ]+)$/u.exec(error.message)?.[1];
    if (issues) return t("reviewMigrationError", { issues });
  }
  if (error.code === "rate_limited" && error.retryAfter !== undefined) {
    return t("errorRetryAfter", { seconds: error.retryAfter });
  }
  return t(messages.get(error.code) ?? "errorGeneric");
}

/** Feature-specific messages for API error codes, checked before the shared ones. */
export type ErrorCodeMessages = Readonly<Record<string, MessageKey>>;

/** Describes `cause` with `codes` first and falls back to `errorMessage`. */
export function describeError(cause: unknown, codes: ErrorCodeMessages = {}): string {
  const key = cause instanceof ApiError && Object.hasOwn(codes, cause.code) ? codes[cause.code] : undefined;
  return key ? t(key) : errorMessage(cause);
}

/** A `describeError` bound to one feature's code map, for passing around as an error formatter. */
export function errorDescriber(codes: ErrorCodeMessages): (cause: unknown) => string {
  return (cause) => describeError(cause, codes);
}

/** The request field a validation error points at, so forms can attach the message to that input. */
export function validationField(cause: unknown): string | undefined {
  return cause instanceof ApiError && cause.code === "validation" ? cause.field : undefined;
}
