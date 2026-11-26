import { ApiError, getCurrentWorkspaceId, getCurrentWorkspaceSlug } from "@baton/core";
import { screen, waitFor } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { click, me, setup, workspace } from "../test-support";
import { AppShell } from "./app-shell";
import { AuthGuard } from "./auth-guard";
import { RootRedirect } from "./root-redirect";
import { WorkspaceGuard } from "./workspace-guard";

test("auth guard redirects to /login with next when me returns 401", async () => {
  const { navigation } = setup(<AuthGuard>content</AuthGuard>, {
    api: { getMe: vi.fn().mockRejectedValue(new ApiError("private", { status: 401, code: "unauthorized" })) },
    navigation: { pathname: "/cli-auth", search: "?port=5000&state=aaaaaaaaaaaaaaaa" },
  });
  await waitFor(() => expect(navigation.replace)
    .toHaveBeenCalledWith("/login?next=%2Fcli-auth%3Fport%3D5000%26state%3Daaaaaaaaaaaaaaaa"));
  expect(screen.queryByText("content")).toBeNull();
});

test("auth guard shows retry on a 500 and retries on click", async () => {
  const getMe = vi.fn().mockRejectedValue(new ApiError("private", { status: 500, code: "internal" }));
  setup(<AuthGuard>content</AuthGuard>, { api: { getMe } });
  await screen.findByRole("alert");
  expect(getMe).toHaveBeenCalledTimes(3);
  getMe.mockResolvedValueOnce(me);
  click(t("retry"));
  await screen.findByText("content");
  expect(getMe).toHaveBeenCalledTimes(4);
});

test("root redirect goes to /onboarding when there are no workspaces", async () => {
  const { navigation } = setup(<AuthGuard><RootRedirect /></AuthGuard>, { cachedMe: { ...me, workspaces: [] } });
  await waitFor(() => expect(navigation.replace).toHaveBeenCalledWith("/onboarding"));
});

test.each([
  ["saved", "/saved"],
  ["unknown", "/acme-inc"],
])("root redirect resolves the last visited workspace %s", async (lastSlug, destination) => {
  const saved = { ...workspace, id: "two", slug: "saved" };
  const { navigation } = setup(<AuthGuard><RootRedirect /></AuthGuard>, {
    cachedMe: { ...me, workspaces: [workspace, saved] }, lastSlug,
  });
  await waitFor(() => expect(navigation.replace).toHaveBeenCalledWith(destination));
});

test("workspace guard sets and clears the current workspace", async () => {
  const { unmount, store } = setup(
    <AuthGuard><WorkspaceGuard slug={workspace.slug}>content</WorkspaceGuard></AuthGuard>, { cachedMe: me });
  await screen.findByText("content");
  expect(getCurrentWorkspaceId()).toBe(workspace.id);
  expect(getCurrentWorkspaceSlug()).toBe(workspace.slug);
  expect(store.getState().slug).toBe(workspace.slug);
  unmount();
  expect(getCurrentWorkspaceId()).toBeNull();
  expect(getCurrentWorkspaceSlug()).toBeNull();
});

test("workspace guard shows not-found for an unknown slug", async () => {
  setup(<AuthGuard><WorkspaceGuard slug="unknown">content</WorkspaceGuard></AuthGuard>, { cachedMe: me });
  await screen.findByText(t("workspaceNotFound"));
  expect(screen.getByRole("link", { name: t("backHome") }).getAttribute("href")).toBe("/");
  expect(screen.queryByText("content")).toBeNull();
});

test("shell shows workspace and user names; logout calls the api and navigates to /login", async () => {
  const { api, navigation } = setup(
    <AuthGuard><WorkspaceGuard slug={workspace.slug}><AppShell>content</AppShell></WorkspaceGuard></AuthGuard>,
    { cachedMe: me },
  );
  expect(await screen.findByText(workspace.name)).toBeTruthy();
  expect(screen.getByText(me.user.name)).toBeTruthy();
  expect(screen.getByRole("link", { name: t("tokens") }).getAttribute("href")).toBe("/acme-inc/settings/tokens");
  expect(screen.getByText("content")).toBeTruthy();
  click(t("logout"));
  await waitFor(() => expect(navigation.replace).toHaveBeenCalledWith("/login"));
  expect(api.logout).toHaveBeenCalledTimes(1);
});

test("logging out of a guarded workspace redirects directly to login after me resets", async () => {
  const { navigation } = setup(
    <AuthGuard><WorkspaceGuard slug={workspace.slug}><AppShell>content</AppShell></WorkspaceGuard></AuthGuard>,
    {
      cachedMe: me,
      navigation: { pathname: "/acme-inc" },
      api: { getMe: vi.fn().mockRejectedValue(new ApiError("private", { status: 401, code: "unauthorized" })) },
    },
  );
  await screen.findByText("content");
  click(t("logout"));
  await screen.findByRole("status");
  await waitFor(() => expect(navigation.replace).toHaveBeenCalledWith("/login"));
  expect(navigation.replace).toHaveBeenCalledExactlyOnceWith("/login");
});
