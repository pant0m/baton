import { fireEvent, screen, waitFor } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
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
  expect(screen.getAllByRole("switch")).toHaveLength(6);

  fireEvent.click(desktopSwitch);
  await waitFor(() => expect(desktopSwitch.checked).toBe(false));
  expect(screen.getByText(t("saved"))).toBeTruthy();

  const reviewSwitch = screen.getByRole<HTMLInputElement>("switch", { name: t("notifReviewRequestedLabel") });
  fireEvent.click(reviewSwitch);
  await waitFor(() => expect(reviewSwitch.checked).toBe(false));

  expect(writes).toEqual([
    { path: "/api/me/notification-preferences", method: "PATCH", body: { desktop_enabled: false } },
    { path: "/api/me/notification-preferences", method: "PATCH", body: { review_requested: false } },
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
