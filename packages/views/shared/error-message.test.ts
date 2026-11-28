import { ApiError } from "@baton/core";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { describeError, errorDescriber, errorMessage, validationField } from "./error-message";

const apiError = (code: string, field?: string) => new ApiError("server detail", { status: 400, code, field });

test("feature codes win over the shared messages and unknown codes fall back", () => {
  const describe = errorDescriber({ chat_archived: "chatErrorArchived", not_found: "chatNotFound" });
  expect(describe(apiError("chat_archived"))).toBe(t("chatErrorArchived"));
  expect(describe(apiError("not_found"))).toBe(t("chatNotFound"));
  expect(describe(apiError("forbidden"))).toBe(errorMessage(apiError("forbidden")));
  expect(describe(new Error("boom"))).toBe(t("errorGeneric"));
});

test("inherited object keys are not treated as error codes", () => {
  expect(describeError(apiError("constructor"))).toBe(t("errorGeneric"));
  expect(describeError(apiError("toString"), { chat_archived: "chatErrorArchived" })).toBe(t("errorGeneric"));
});

test("validation errors expose the offending field", () => {
  expect(validationField(apiError("validation", "name"))).toBe("name");
  expect(validationField(apiError("validation_error", "members"))).toBe("members");
  expect(validationField(apiError("validation"))).toBeUndefined();
  expect(validationField(apiError("slug_taken", "slug"))).toBeUndefined();
  expect(validationField(new Error("boom"))).toBeUndefined();
});
