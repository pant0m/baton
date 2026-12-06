import { fireEvent, screen, waitFor } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { DesktopBridgeProvider, type DesktopBridge, type DesktopState } from "../platform/desktop-bridge";
import { NotificationsSettingsPage } from "./notifications-settings-page";
import { failure, mountSettings } from "./settings-test-support";

test("NotificationsSettingsPage loads preferences, toggles switches, and shows saved feedback", async () => {
  let prefs = {
    desktop_enabled: true,
    run_completed: true,
    run_failed: true,
    review_requested: true,
    comment_mentions: true,
    issue_assigned: true,
  };

  const { writes } = mountSettings(<NotificationsSettingsPage />, (path, method, body) => {
    if (path === "/api/me/notification-preferences" && method === "GET") {
      return Response.json({ preferences: prefs });
    }
    if (path === "/api/me/notification-preferences" && method === "PATCH") {
      prefs = { ...prefs, ...(body as typeof prefs) };
      return Response.json({ preferences: prefs });
    }
    return failure("not_found", 404);
  });

  const desktopSwitch = await screen.findByRole<HTMLInputElement>("switch", { name: t("notifDesktopEnabledLabel") });
  expect(desktopSwitch.checked).toBe(true);
  expect(screen.getAllByRole("switch")).toHaveLength(7);
  // A server from before the chat replies switch reports nothing for it, so it shows as on.
  expect(screen.getByRole<HTMLInputElement>("switch", { name: t("notifChatRepliesLabel") }).checked).toBe(true);

  fireEvent.click(desktopSwitch);
  await waitFor(() => expect(desktopSwitch.checked).toBe(false));
  expect(screen.getByText(t("saved"))).toBeTruthy();

  const reviewSwitch = screen.getByRole<HTMLInputElement>("switch", { name: t("notifReviewRequestedLabel") });
  fireEvent.click(reviewSwitch);
  await waitFor(() => expect(reviewSwitch.checked).toBe(false));

  const chatSwitch = screen.getByRole<HTMLInputElement>("switch", { name: t("notifChatRepliesLabel") });
  fireEvent.click(chatSwitch);
  await waitFor(() => expect(chatSwitch.checked).toBe(false));

  expect(writes).toEqual([
    { path: "/api/me/notification-preferences", method: "PATCH", body: { desktop_enabled: false } },
    { path: "/api/me/notification-preferences", method: "PATCH", body: { review_requested: false } },
    { path: "/api/me/notification-preferences", method: "PATCH", body: { chat_replies: false } },
  ]);
});

test("NotificationsSettingsPage surfaces update errors cleanly", async () => {
  mountSettings(<NotificationsSettingsPage />, (path, method) => {
    if (path === "/api/me/notification-preferences" && method === "GET") {
      return Response.json({
        preferences: {
          desktop_enabled: true,
          run_completed: true,
          run_failed: true,
          review_requested: true,
          comment_mentions: true,
          issue_assigned: true,
        },
      });
    }
    return failure("network", 503);
  });

  const runCompletedSwitch = await screen.findByRole<HTMLInputElement>("switch", { name: t("notifRunCompletedLabel") });
  fireEvent.click(runCompletedSwitch);
  expect(await screen.findByRole("alert")).toHaveProperty("textContent", t("errorNetwork"));
});

test("NotificationsSettingsPage detects desktop dual-switch mismatch, supports 1-click sync, and auto-syncs master toggle", async () => {
  let prefs = {
    desktop_enabled: true,
    run_completed: true,
    run_failed: true,
    review_requested: true,
    comment_mentions: true,
    issue_assigned: true,
  };
  let desktopState: DesktopState = {
    platform: "darwin",
    arch: "arm64",
    serverUrl: "https://baton.test",
    autoUpdateApp: true,
    launchAtLogin: false,
    notificationsEnabled: false,
    update: { status: "idle", currentVersion: "0.7.0", latestVersion: null, downloadPercent: null, checkedAt: null, error: null },
    daemon: {
      enabled: true, status: "running", pid: 1234, machineName: "Mac", browseRoot: "/tmp",
      maxConcurrency: 4, workspaceId: "one", binaryPath: "/usr/local/bin/baton", error: null, logs: [],
    },
  };
  const listeners = new Set<(state: DesktopState) => void>();
  const updateConfig = vi.fn<DesktopBridge["updateConfig"]>(async patch => {
    desktopState = { ...desktopState, ...patch };
    for (const listener of listeners) listener(desktopState);
    return desktopState;
  });
  const bridge: DesktopBridge = {
    getState: async () => desktopState,
    subscribe: listener => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    updateConfig,
    pickDirectory: async () => null,
    openPath: async () => undefined,
    restartDaemon: async () => desktopState,
    checkForUpdates: async () => desktopState,
    downloadUpdate: async () => desktopState,
    quitAndInstallUpdate: async () => undefined,
    notify: async () => true,
  };

  mountSettings(
    <DesktopBridgeProvider bridge={bridge}>
      <NotificationsSettingsPage />
    </DesktopBridgeProvider>,
    (path, method, body) => {
      if (path === "/api/me/notification-preferences" && method === "GET") {
        return Response.json({ preferences: prefs });
      }
      if (path === "/api/me/notification-preferences" && method === "PATCH") {
        prefs = { ...prefs, ...(body as typeof prefs) };
        return Response.json({ preferences: prefs });
      }
      return failure("not_found", 404);
    },
  );

  expect(await screen.findByText(t("notifDesktopSyncOffWarning"))).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: t("notifDesktopSyncAction") }));
  await waitFor(() => expect(updateConfig).toHaveBeenCalledWith({ notificationsEnabled: true }));
  await waitFor(() => expect(screen.queryByText(t("notifDesktopSyncOffWarning"))).toBeNull());

  // Toggling account desktopEnabled auto-syncs the desktop client switch too.
  const desktopSwitch = screen.getByRole<HTMLInputElement>("switch", { name: t("notifDesktopEnabledLabel") });
  fireEvent.click(desktopSwitch);
  await waitFor(() => expect(updateConfig).toHaveBeenLastCalledWith({ notificationsEnabled: false }));
});
