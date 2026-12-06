// @vitest-environment node
import { QueryClient } from "@tanstack/react-query";
import { expect, test, vi } from "vitest";
import {
  createApiClient,
  DEFAULT_NOTIFICATION_PREFERENCES,
  fetchNotificationPreferences,
  NotificationPreferencesSchema,
  notificationPreferencesQueryOptions,
  updateNotificationPreferences,
  updateNotificationPreferencesBody,
} from "../index";

const wirePrefs = {
  desktop_enabled: true,
  run_completed: false,
  run_failed: true,
  review_requested: true,
  comment_mentions: false,
  issue_assigned: true,
};

test("NotificationPreferencesSchema maps fields and DEFAULT_NOTIFICATION_PREFERENCES enables all 7 flags", () => {
  expect(DEFAULT_NOTIFICATION_PREFERENCES).toEqual({
    desktopEnabled: true,
    runCompleted: true,
    runFailed: true,
    reviewRequested: true,
    commentMentions: true,
    issueAssigned: true,
    chatReplies: true,
    autoArchive: "done_or_trigger",
  });

  // A server from before the chat replies switch leaves it out, so it stays on.
  expect(NotificationPreferencesSchema.parse(wirePrefs)).toEqual({
    desktopEnabled: true,
    runCompleted: false,
    runFailed: true,
    reviewRequested: true,
    commentMentions: false,
    issueAssigned: true,
    chatReplies: true,
    autoArchive: "done_or_trigger",
  });
  expect(NotificationPreferencesSchema.parse({ ...wirePrefs, chat_replies: false }).chatReplies).toBe(false);
  expect(updateNotificationPreferencesBody({ chatReplies: false })).toEqual({ chat_replies: false });
  expect(NotificationPreferencesSchema.parse({ ...wirePrefs, auto_archive: "never" }).autoArchive).toBe("never");
  expect(NotificationPreferencesSchema.parse({ ...wirePrefs, auto_archive: "later" }).autoArchive).toBe("done_or_trigger");
  expect(updateNotificationPreferencesBody({ autoArchive: "done" })).toEqual({ auto_archive: "done" });

  expect(() => NotificationPreferencesSchema.parse({})).toThrow();
});

test("notification preference API helpers support direct and enveloped responses and partial PATCH", async () => {
  const calls: Array<{ url: string; method: string; headers: Headers; body: unknown }> = [];
  let getCount = 0;
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const headers = new Headers(init?.headers);
    const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    calls.push({ url, method, headers, body });

    if (url.endsWith("/api/me/notification-preferences") && method === "GET") {
      getCount += 1;
      return getCount === 1
        ? Response.json(wirePrefs)
        : Response.json({ notification_preferences: wirePrefs });
    }
    if (url.endsWith("/api/me/notification-preferences") && method === "PATCH") {
      return Response.json({ preferences: { ...wirePrefs, desktop_enabled: false, issue_assigned: false } });
    }
    return Response.json({ error: { code: "not_found", message: "not found" } }, { status: 404 });
  });

  const api = createApiClient({
    baseUrl: "https://baton.test",
    fetch,
    getCsrfToken: () => "csrf-1",
  });

  const direct = await fetchNotificationPreferences(api);
  expect(direct.runCompleted).toBe(false);
  expect(direct.issueAssigned).toBe(true);

  const queryClient = new QueryClient();
  const viaQuery = await queryClient.fetchQuery(notificationPreferencesQueryOptions(api));
  expect(viaQuery).toEqual(direct);

  const updated = await updateNotificationPreferences(api, {
    desktopEnabled: false,
    issueAssigned: false,
  });
  expect(updated).toMatchObject({
    desktopEnabled: false,
    issueAssigned: false,
    runFailed: true,
  });
  expect(calls.at(-1)?.method).toBe("PATCH");
  expect(calls.at(-1)?.headers.get("X-CSRF-Token")).toBe("csrf-1");
  expect(calls.at(-1)?.body).toEqual({
    desktop_enabled: false,
    issue_assigned: false,
  });
});
