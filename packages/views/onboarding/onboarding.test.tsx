import { ApiError } from "@baton/core";
import { screen, waitFor } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { AuthGuard } from "../layout/auth-guard";
import { click, expectFieldError, fill, me, setup } from "../test-support";
import { OnboardingPage } from "./onboarding-page";

async function fillWorkspace() {
  expect(await screen.findByLabelText(t("personalName"))).toHaveProperty("value", me.user.name);
  fill(t("workspaceName"), "Acme Inc");
}

test("slug and prefix follow the name until edited", async () => {
  setup(<AuthGuard><OnboardingPage /></AuthGuard>);
  await fillWorkspace();
  const slug = screen.getByLabelText(t("slug"));
  const prefix = screen.getByLabelText(t("issuePrefix"));
  expect(slug).toHaveProperty("value", "acme-inc");
  expect(prefix).toHaveProperty("value", "ACM");
  fill(t("slug"), "beta");
  expect(prefix).toHaveProperty("value", "BET");
  fill(t("slug"), "acme");
  expect(prefix).toHaveProperty("value", "ACM");
  fill(t("issuePrefix"), "XY");
  fill(t("workspaceName"), "Beta");
  expect(slug).toHaveProperty("value", "acme");
  expect(prefix).toHaveProperty("value", "XY");
});

test("a Chinese name leaves the slug empty and asks for one", async () => {
  setup(<AuthGuard><OnboardingPage /></AuthGuard>);
  await fillWorkspace();
  fill(t("workspaceName"), t("workspaceName"));
  expect(screen.getByLabelText(t("slug"))).toHaveProperty("value", "");
  expect(screen.getByText(t("slugEnglish"))).toBeTruthy();
});

test("an invalid slug is rejected locally without calling the api", async () => {
  const { api } = setup(<AuthGuard><OnboardingPage /></AuthGuard>);
  await fillWorkspace();
  fill(t("slug"), "not_valid");
  click(t("createWorkspace"));
  expectFieldError(t("slug"), t("slugInvalid"));
  expect(api.createWorkspace).not.toHaveBeenCalled();
});

test.each([
  [409, "slug_taken", undefined, "slug", "errorSlugTaken"],
  [400, "validation", "name", "workspaceName", "errorValidation"],
  [400, "validation", "issue_prefix", "issuePrefix", "errorValidation"],
] as const)("%s %s shows the message under the relevant field", async (status, code, field, label, message) => {
  setup(<AuthGuard><OnboardingPage /></AuthGuard>, {
    api: { createWorkspace: vi.fn().mockRejectedValue(new ApiError("private", { status, code, field })) },
  });
  await fillWorkspace();
  click(t("createWorkspace"));
  await screen.findByText(t(message));
  expectFieldError(t(label), t(message));
});

test("success updates the name first when it changed, then navigates to /<slug>", async () => {
  const { api, navigation } = setup(<AuthGuard><OnboardingPage /></AuthGuard>);
  await fillWorkspace();
  fill(t("personalName"), "Alice Doe");
  click(t("createWorkspace"));
  await waitFor(() => expect(navigation.replace).toHaveBeenCalledWith("/acme-inc"));
  expect(api.updateName).toHaveBeenCalledWith("Alice Doe");
  const button = screen.getByRole("button", { name: t("createWorkspace") });
  expect(button).toHaveProperty("disabled", true);
  expect(button.getAttribute("aria-busy")).toBe("true");
  click(t("createWorkspace"));
  expect(api.createWorkspace).toHaveBeenCalledExactlyOnceWith({ name: "Acme Inc", slug: "acme-inc", issuePrefix: "ACM" });
  expect(vi.mocked(api.updateName).mock.invocationCallOrder[0])
    .toBeLessThan(vi.mocked(api.createWorkspace).mock.invocationCallOrder[0]!);
});
