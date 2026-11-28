import { ApiError } from "@baton/core";
import { format, t } from "./i18n";

const messages = new Map<string, Parameters<typeof t>[0]>([
  ["validation", "errorValidation"],
  ["validation_error", "errorValidation"],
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
  ["review_required", "reviewRequiredError"],
  ["review_conflict", "reviewConflictError"],
  ["stale_neighbours", "errorStaleNeighbours"],
  ["parent_cycle", "errorParentCycle"],
  ["dependency_cycle", "errorDependencyCycle"],
  ["dependency_exists", "errorDependencyExists"],
  ["network", "errorNetwork"],
  ["comment_deleted", "errorCommentDeleted"],
  ["file_too_large", "errorFileTooLarge"],
  ["already_pinned", "errorAlreadyPinned"],
  ["pin_limit", "errorPinLimit"],
  ["agent_already_archived", "errorAgentAlreadyArchived"],
  ["agent_not_archived", "errorAgentNotArchived"],
  ["runtime_offline", "errorRuntimeOffline"],
  ["runtime_online", "errorRuntimeOnline"],
  ["runtime_in_use", "errorRuntimeInUse"],
  ["runtime_worktree_unsupported", "errorRuntimeWorktreeUnsupported"],
  ["skill_file_exists", "skillFileDuplicate"],
  ["mcp_name_conflict", "errorMCPNameConflict"],
  ["skill_name_conflict", "errorSkillNameConflict"],
  ["stale_generation", "errorStaleGeneration"],
  ["run_not_startable", "errorRunNotStartable"],
  ["run_already_finished", "errorRunAlreadyFinished"],
  ["label_name_taken", "errorLabelNameTaken"],
]);

export function errorMessage(error: unknown): string {
  if (!(error instanceof ApiError)) return t("errorGeneric");
  if (error.field === "blocker" || error.field === "depends_on") return t("errorDependencyBlocker");
  if (error.field === "review_delivery") return t("reviewDeliveryError");
  if (error.field === "reviewer_id") return t("reviewReviewerError");
  if (error.field === "reviews") {
    const issues = /issue numbers ([\d, ]+)$/u.exec(error.message)?.[1];
    if (issues) return format(t("reviewMigrationError"), { issues });
  }
  if (error.code === "rate_limited" && error.retryAfter !== undefined) {
    return format(t("errorRetryAfter"), { seconds: error.retryAfter });
  }
  return t(messages.get(error.code) ?? "errorGeneric");
}
