import { ApiError } from "@baton/core";
import { t } from "./i18n";

const messages = new Map<string, Parameters<typeof t>[0]>([
  ["validation", "errorValidation"],
  ["signup_not_allowed", "errorSignup"],
  ["rate_limited", "errorRateLimited"],
  ["invalid_code", "errorInvalidCode"],
  ["slug_taken", "errorSlugTaken"],
  ["unauthorized", "errorUnauthorized"],
  ["forbidden", "errorForbidden"],
  ["csrf", "errorCsrf"],
  ["unsupported_media_type", "errorUnsupportedMediaType"],
  ["invalid_response", "errorInvalidResponse"],
  ["request_failed", "errorRequestFailed"],
  ["network", "errorNetwork"],
]);

export function errorMessage(error: unknown): string {
  if (!(error instanceof ApiError)) return t("errorGeneric");
  if (error.code === "rate_limited" && error.retryAfter !== undefined) {
    return t("errorRetryAfter").replace("{seconds}", String(error.retryAfter));
  }
  return t(messages.get(error.code) ?? "errorGeneric");
}
