import { ApiError, type ApiClient } from "@baton/core";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { AuthGuard } from "../shared/auth-guard";
import { click, expectFieldError, fill, me, setup } from "../test-support";
import { OnboardingPage } from "./onboarding-page";

const createIssue = () => vi.fn<ApiClient["createIssue"]>().mockRejectedValue(new Error("no starter issues expected"));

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

test("the prefix field previews the first issue identifier", async () => {
  setup(<AuthGuard><OnboardingPage /></AuthGuard>);
  await fillWorkspace();
  const prefix = screen.getByLabelText(t("issuePrefix"));
  const preview = () => document.getElementById(prefix.getAttribute("aria-describedby") ?? "")?.textContent;
  expect(preview()).toBe(t("issueIdentifierPreview", { identifier: "ACM-1" }));
  fill(t("issuePrefix"), "OPS");
  expect(preview()).toBe(t("issueIdentifierPreview", { identifier: "OPS-1" }));
  fill(t("issuePrefix"), "1x");
  expect(prefix.getAttribute("aria-describedby")).toBeNull();
});

test("success updates the name first when it changed, then navigates to /<slug>", async () => {
  const { api, navigation } = setup(<AuthGuard><OnboardingPage /></AuthGuard>, { api: { createIssue: createIssue() } });
  await fillWorkspace();
  fireEvent.click(screen.getByLabelText(t("starterIssues")));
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

test("starter issues are created in order in the new workspace before landing on the board", async () => {
  const { api, navigation } = setup(<AuthGuard><OnboardingPage /></AuthGuard>, {
    api: { createIssue: vi.fn<ApiClient["createIssue"]>().mockResolvedValue({} as Awaited<ReturnType<ApiClient["createIssue"]>>) },
  });
  await fillWorkspace();
  expect(screen.getByLabelText(t("starterIssues"))).toHaveProperty("checked", true);
  click(t("createWorkspace"));
  await waitFor(() => expect(navigation.replace).toHaveBeenCalledWith("/acme-inc"));
  expect(vi.mocked(api.createIssue).mock.calls).toEqual([
    [{ title: t("starterIssueConnectTitle"), description: t("starterIssueConnectBody") }, { workspaceId: "one" }],
    [{ title: t("starterIssueAgentTitle"), description: t("starterIssueAgentBody") }, { workspaceId: "one" }],
    [{ title: t("starterIssueAssignTitle"), description: t("starterIssueAssignBody") }, { workspaceId: "one" }],
  ]);
  expect(vi.mocked(api.createWorkspace).mock.invocationCallOrder[0])
    .toBeLessThan(vi.mocked(api.createIssue).mock.invocationCallOrder[0]!);
});

test("starter issues are positioned in top-to-bottom reading order when issue records are returned", async () => {
  let seq = 0;
  const create = vi.fn<ApiClient["createIssue"]>().mockImplementation(async () => {
    seq += 1;
    return { id: `starter-${seq}`, identifier: `ACM-${seq}`, statusKey: "todo" } as Awaited<ReturnType<ApiClient["createIssue"]>>;
  });
  const move = vi.fn<ApiClient["moveIssue"]>().mockResolvedValue({} as Awaited<ReturnType<ApiClient["moveIssue"]>>);
  const { navigation } = setup(<AuthGuard><OnboardingPage /></AuthGuard>, {
    api: { createIssue: create, moveIssue: move },
  });
  await fillWorkspace();
  click(t("createWorkspace"));
  await waitFor(() => expect(navigation.replace).toHaveBeenCalledWith("/acme-inc"));
  expect(move.mock.calls).toEqual([
    ["starter-2", { statusKey: "todo", beforeId: "starter-1", afterId: null }, { workspaceId: "one" }],
    ["starter-3", { statusKey: "todo", beforeId: "starter-2", afterId: null }, { workspaceId: "one" }],
  ]);
});

test("a starter issue failure keeps the workspace and offers the board instead of an error", async () => {
  const { api, navigation } = setup(<AuthGuard><OnboardingPage /></AuthGuard>, {
    api: { createIssue: vi.fn<ApiClient["createIssue"]>().mockRejectedValue(new ApiError("private", { status: 500, code: "internal" })) },
  });
  await fillWorkspace();
  click(t("createWorkspace"));
  expect((await screen.findByRole("status")).textContent).toBe(t("starterIssuesFailed"));
  expect(api.createIssue).toHaveBeenCalledOnce();
  expect(navigation.replace).not.toHaveBeenCalled();
  expect(screen.queryByLabelText(t("workspaceName"))).toBeNull();
  click(t("openBoard"));
  expect(navigation.replace).toHaveBeenCalledWith("/acme-inc");
  expect(api.createWorkspace).toHaveBeenCalledOnce();
});
