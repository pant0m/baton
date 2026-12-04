import { createApiClient, type Me } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { t } from "../i18n";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { AuthGuard } from "../shared/auth-guard";
import { click, me, setup, workspace } from "../test-support";
import { ProfileSettingsPage } from "./profile-settings-page";
import { failure } from "./settings-test-support";

afterEach(() => {
  vi.restoreAllMocks();
});

function stubBrowserTimezone(tz: string) {
  const origResolvedOptions = Intl.DateTimeFormat.prototype.resolvedOptions;
  vi.spyOn(Intl.DateTimeFormat.prototype, "resolvedOptions").mockImplementation(function (this: Intl.DateTimeFormat) {
    return { ...origResolvedOptions.call(this), timeZone: tz };
  });
}

function mountProfile(initialTimezone: string | null = null) {
  let timezone = initialTimezone;
  const writes: { path: string; method: string; body: unknown }[] = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (url, options) => {
    const requestUrl = new URL(String(url));
    const path = requestUrl.pathname;
    const method = options?.method ?? "GET";
    const body: unknown = typeof options?.body === "string" ? JSON.parse(options.body) : undefined;
    if (method !== "GET") writes.push({ path, method, body });
    if (path === "/api/me" && method === "PATCH") {
      const input = (body ?? {}) as { timezone?: string | null };
      if (input.timezone === "Mars/Olympus") {
        return failure("validation", 400, { field: "timezone" });
      }
      if ("timezone" in input) timezone = input.timezone ?? null;
      return Response.json({
        user: { id: me.user.id, email: me.user.email, name: me.user.name, about_me: me.user.aboutMe, avatar: me.user.avatar, timezone },
      });
    }
    if (path === "/api/me") {
      return Response.json({
        user: { id: me.user.id, email: me.user.email, name: me.user.name, about_me: me.user.aboutMe, avatar: me.user.avatar, timezone },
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
    user: { ...me.user, timezone: initialTimezone },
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

test("unset timezone prefills from browser without auto-saving, saves on click, searches IANA list, and clears back to null", async () => {
  stubBrowserTimezone("America/Los_Angeles");
  const { writes } = mountProfile(null);
  expect(await screen.findByRole("heading", { level: 1, name: t("settingsProfile") })).toBeTruthy();

  const tzInput = screen.getByRole("combobox", { name: t("profileTimezone") });
  expect(tzInput).toHaveProperty("value", "America/Los_Angeles");
  // Prefilling must not auto-save.
  expect(writes).toEqual([]);
  // Save timezone is enabled so the member can save the prefilled browser timezone.
  const saveTz = screen.getByRole("button", { name: t("profileTimezoneSave") });
  expect(saveTz).toHaveProperty("disabled", false);

  // Save the prefilled browser timezone.
  fireEvent.click(saveTz);
  await waitFor(() => expect(writes).toEqual([
    { path: "/api/me", method: "PATCH", body: { timezone: "America/Los_Angeles" } },
  ]));
  await waitFor(() => expect(screen.getByRole("button", { name: t("profileTimezoneSave") })).toHaveProperty("disabled", true));

  // Search for Asia/Shanghai and select it from the combobox list.
  fireEvent.change(tzInput, { target: { value: "Shanghai" } });
  const listbox = screen.getByRole("listbox", { name: t("profileTimezoneList") });
  fireEvent.click(within(listbox).getByRole("option", { name: "Asia/Shanghai" }));
  expect(tzInput).toHaveProperty("value", "Asia/Shanghai");
  click(t("profileTimezoneSave"));
  await waitFor(() => expect(writes).toEqual([
    { path: "/api/me", method: "PATCH", body: { timezone: "America/Los_Angeles" } },
    { path: "/api/me", method: "PATCH", body: { timezone: "Asia/Shanghai" } },
  ]));

  // Click Clear and save -> sends timezone: null and stays empty (unset) without snapping back.
  click(t("profileTimezoneClear"));
  expect(tzInput).toHaveProperty("value", "");
  click(t("profileTimezoneSave"));
  await waitFor(() => expect(writes).toEqual([
    { path: "/api/me", method: "PATCH", body: { timezone: "America/Los_Angeles" } },
    { path: "/api/me", method: "PATCH", body: { timezone: "Asia/Shanghai" } },
    { path: "/api/me", method: "PATCH", body: { timezone: null } },
  ]));
  await waitFor(() => expect(screen.getByRole("button", { name: t("profileTimezoneSave") })).toHaveProperty("disabled", true));
  expect(tzInput).toHaveProperty("value", "");
});

test("invalid timezone validation error renders under the timezone field", async () => {
  const { writes } = mountProfile("UTC");
  expect(await screen.findByRole("heading", { level: 1, name: t("settingsProfile") })).toBeTruthy();

  const tzInput = screen.getByRole("combobox", { name: t("profileTimezone") });
  expect(tzInput).toHaveProperty("value", "UTC");
  expect(screen.getByRole("button", { name: t("profileTimezoneSave") })).toHaveProperty("disabled", true);

  fireEvent.change(tzInput, { target: { value: "Mars/Olympus" } });
  click(t("profileTimezoneSave"));
  await waitFor(() => expect(writes).toEqual([
    { path: "/api/me", method: "PATCH", body: { timezone: "Mars/Olympus" } },
  ]));
  expect(await screen.findByText(t("profileTimezoneInvalid"))).toBeTruthy();
});
