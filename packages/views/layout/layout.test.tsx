import { ApiError, getCurrentWorkspaceId, getCurrentWorkspaceSlug } from "@baton/core";
import { act, screen, waitFor } from "@testing-library/react";
import { useState } from "react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { click, fill, me, setup, workspace } from "../test-support";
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
  expect(screen.queryByText("content")).toBeNull();
  expect(getMe).toHaveBeenCalledTimes(3);
  getMe.mockResolvedValueOnce(me);
  click(t("retry"));
  await screen.findByText("content");
  expect(getMe).toHaveBeenCalledTimes(4);
});

function Draft() {
  const [draft, setDraft] = useState("");
  return <input aria-label="Draft" value={draft} onChange={(event) => setDraft(event.target.value)} />;
}

test.each([500, 401])("auth guard handles a background me refetch returning %s", async (status) => {
  const getMe = vi.fn().mockResolvedValue(me);
  const { client, navigation } = setup(<AuthGuard><Draft /></AuthGuard>, {
    api: { getMe },
    staleTime: 0,
    navigation: { pathname: "/acme-inc" },
  });
  const input = await screen.findByLabelText("Draft");
  fill("Draft", "unfinished");
  getMe.mockRejectedValue(new ApiError("private", { status, code: status === 401 ? "unauthorized" : "internal" }));
  await act(async () => {
    await client.refetchQueries({ queryKey: ["me"] });
    // React Query schedules observer notifications after the refetch resolves.
    await new Promise((resolve) => setTimeout(resolve, 0));
  });
  expect(getMe).toHaveBeenCalledTimes(status === 401 ? 2 : 4);

  if (status === 401) {
    await waitFor(() => expect(navigation.replace).toHaveBeenCalledExactlyOnceWith("/login?next=%2Facme-inc"));
    expect(screen.queryByLabelText("Draft")).toBeNull();
  } else {
    expect(screen.getByLabelText("Draft")).toBe(input);
    expect(input).toHaveProperty("value", "unfinished");
    expect(screen.queryByRole("alert")).toBeNull();
    expect(navigation.replace).not.toHaveBeenCalled();
  }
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
  expect(screen.getByRole("link", { name: t("projects") }).getAttribute("href")).toBe("/acme-inc/projects");
  expect(screen.getAllByRole("link")[0]?.getAttribute("href")).toBe("/acme-inc/issues");
  expect(screen.getByRole("link", { name: t("statuses") }).getAttribute("href")).toBe("/acme-inc/settings/statuses");
  expect(screen.getByRole("link", { name: t("workflows") }).getAttribute("href")).toBe("/acme-inc/settings/workflows");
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
