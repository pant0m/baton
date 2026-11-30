import { createApiClient, type Me } from "@baton/core";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { AuthGuard } from "../shared/auth-guard";
import { click, me, setup, workspace } from "../test-support";
import { ProfileSettingsPage } from "./profile-settings-page";
import { failure } from "./settings-test-support";

function mountProfile(initialAvatar = "") {
  let avatar = initialAvatar;
  const writes: { path: string; method: string; body: unknown }[] = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (url, options) => {
    const requestUrl = new URL(String(url));
    const path = requestUrl.pathname;
    const method = options?.method ?? "GET";
    const body: unknown = typeof options?.body === "string" ? JSON.parse(options.body) : undefined;
    if (method !== "GET") writes.push({ path, method, body });
    if (path === "/api/me" && method === "PATCH") {
      const input = (body ?? {}) as { avatar?: string };
      if (input.avatar !== undefined) avatar = input.avatar;
      return Response.json({
        user: { id: me.user.id, email: me.user.email, name: me.user.name, about_me: me.user.aboutMe, avatar },
      });
    }
    if (path === "/api/me") {
      return Response.json({
        user: { id: me.user.id, email: me.user.email, name: me.user.name, about_me: me.user.aboutMe, avatar },
        workspaces: [{ id: workspace.id, name: workspace.name, slug: workspace.slug, issue_prefix: workspace.issuePrefix, role: "owner" }],
      });
    }
    if (path === "/api/sessions" && method === "GET") {
      return Response.json({ sessions: [] });
    }
    return failure("not_found", 404);
  });
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => workspace.id });
  const cachedMe: Me = {
    user: { ...me.user, avatar: initialAvatar },
    workspaces: [{ ...workspace }],
  };
  return {
    writes,
    fetch,
    ...setup(
      <AuthGuard>
        <WorkspaceGuard slug={workspace.slug}>
          <ProfileSettingsPage />
        </WorkspaceGuard>
      </AuthGuard>,
      { api, cachedMe },
    ),
  };
}

test("profile renders the user avatar, selects a cute animal preset, enables save, and submits PATCH /api/me", async () => {
  const { container, writes } = mountProfile();
  expect(await screen.findByRole("heading", { level: 1, name: t("settingsProfile") })).toBeTruthy();

  const headerAvatar = container.querySelector("form [data-avatar-source]");
  expect(headerAvatar?.getAttribute("data-avatar-source")).toBe("preset");
  expect(headerAvatar?.getAttribute("data-avatar-preset")).toMatch(/^preset:animal-/u);
  expect(headerAvatar?.querySelector("svg")).toBeTruthy();
  expect(headerAvatar?.querySelector("img")).toBeNull();

  const save = screen.getByRole("button", { name: t("save") });
  expect(save).toHaveProperty("disabled", true);

  const capybaraButton = screen.getByRole("button", { name: t("avatarPresetAnimalCapybara") });
  expect(capybaraButton.textContent).toBe("水豚");
  fireEvent.click(capybaraButton);

  expect(capybaraButton.getAttribute("aria-pressed")).toBe("true");
  expect(save).toHaveProperty("disabled", false);
  expect(container.querySelector("form [data-avatar-source]")?.getAttribute("data-avatar-preset"))
    .toBe("preset:animal-capybara");

  click(t("save"));
  await waitFor(() => expect(writes).toEqual([
    { path: "/api/me", method: "PATCH", body: { avatar: "preset:animal-capybara" } },
  ]));
  expect(await screen.findByText(t("saved"))).toBeTruthy();
  await waitFor(() => expect(screen.getByRole("button", { name: t("save") })).toHaveProperty("disabled", true));
});

test("profile can reset an explicit avatar back to default and save a pixel preset", async () => {
  const { writes } = mountProfile("preset:animal-capybara");
  expect(await screen.findByRole("heading", { level: 1, name: t("settingsProfile") })).toBeTruthy();

  const save = screen.getByRole("button", { name: t("save") });
  expect(save).toHaveProperty("disabled", true);

  fireEvent.click(screen.getByRole("button", { name: t("avatarResetDefault") }));
  expect(save).toHaveProperty("disabled", false);
  click(t("save"));
  await waitFor(() => expect(writes).toEqual([
    { path: "/api/me", method: "PATCH", body: { avatar: "" } },
  ]));
  await waitFor(() => expect(screen.getByRole("button", { name: t("save") })).toHaveProperty("disabled", true));

  fireEvent.click(screen.getByRole("button", { name: t("avatarStylePixel") }));
  fireEvent.click(screen.getByRole("button", { name: t("avatarPresetPixelPanda") }));
  expect(save).toHaveProperty("disabled", false);
  click(t("save"));
  await waitFor(() => expect(writes).toEqual([
    { path: "/api/me", method: "PATCH", body: { avatar: "" } },
    { path: "/api/me", method: "PATCH", body: { avatar: "preset:pixel-panda" } },
  ]));
});
