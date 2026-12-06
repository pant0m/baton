import assert from "node:assert/strict";
import { describe, it } from "node:test";
import type { NotificationPreferences } from "@baton/core";
import {
  commentMentionsUser,
  createNotificationTrackerState,
  normalizeCommentExcerpt,
  processRealtimeNotificationMessage,
  resolveNotificationToggleSync,
  type DesktopNotificationCopy,
  type DesktopNotificationPayload,
  type NotificationIssueInfo,
  type NotificationReviewRound,
  type NotificationRuntimeAdapter,
} from "./realtime-notifications.ts";

const allEnabled: NotificationPreferences = {
  desktopEnabled: true,
  runCompleted: true,
  runFailed: true,
  reviewRequested: true,
  commentMentions: true,
  issueAssigned: true,
  chatReplies: true,
  autoArchive: "done_or_trigger",
};

const testCopy: DesktopNotificationCopy = {
  chatRunCompletedTitle: () => "chat-completed",
  chatRunCompletedBody: (title) => title || "chat-completed-fallback",
  chatRunFailedTitle: () => "chat-failed",
  chatRunFailedBody: (title) => title || "chat-failed-fallback",
  issueRunCompletedTitle: (id) => `run-completed:${id}`,
  issueRunCompletedBody: (title) => title || "run-completed-fallback",
  issueRunFailedTitle: (id) => `run-failed:${id}`,
  issueRunFailedBody: (title) => title || "run-failed-fallback",
  reviewGateTitle: (id) => `review:${id}`,
  reviewGateBody: (title) => title,
  issueAssignedTitle: (id) => (id ? `assigned:${id}` : "assigned"),
  issueAssignedBody: (title) => title,
  commentMentionTitle: (id, isMentioned) =>
    `${isMentioned ? "mention" : "reply"}:${id}`,
  commentMentionBody: (excerpt, fallback) => excerpt || fallback,
};

function createHarness(overrides: Partial<NotificationRuntimeAdapter> = {}) {
  const notifications: DesktopNotificationPayload[] = [];
  const state = createNotificationTrackerState();
  const baseAdapter: NotificationRuntimeAdapter = {
    notificationsEnabled: true,
    preferences: { ...allEnabled },
    workspaceId: "ws-1",
    workspaceSlug: "acme",
    currentUserId: "user-me",
    currentUserName: "Alice",
    currentPathname: "/acme/issues",
    now: () => Date.parse("2026-11-30T12:00:10Z"),
    isWindowUnfocused: () => false,
    buildChatRoute: (slug, chatId) => `/${slug}/chats/${encodeURIComponent(chatId)}`,
    buildIssueRoute: (slug, ref) => `/${slug}/issues/${encodeURIComponent(ref)}`,
    fetchChatTitle: async () => "Architecture Chat",
    fetchIssueInfo: async (): Promise<NotificationIssueInfo | null> => ({
      identifier: "ACM-42",
      title: "Fix notification preferences",
      assigneeType: "member",
      assigneeId: "user-other",
    }),
    fetchLatestReview: async (): Promise<NotificationReviewRound | null> => null,
    notify: async (payload) => {
      notifications.push(payload);
      return true;
    },
    copy: testCopy,
    ...overrides,
  };
  return { adapter: baseAdapter, state, notifications };
}

function frame(type: string, payload: Record<string, unknown>, actor?: { type: string; id: string }) {
  return JSON.stringify({
    type,
    workspace_id: "ws-1",
    payload,
    ...(actor ? { actor } : {}),
  });
}

describe("Desktop realtime notification preferences and routing", () => {
  it("suppresses all OS notifications when bridge toggle or prefs.desktopEnabled is false", async () => {
    const bridgeDisabled = createHarness({ notificationsEnabled: false });
    await processRealtimeNotificationMessage(
      bridgeDisabled.adapter,
      bridgeDisabled.state,
      frame("run:changed", { id: "run-1", status: "completed", scope: "issue", issue_id: "iss-1" }),
    );
    assert.equal(bridgeDisabled.notifications.length, 0);

    const prefsDisabled = createHarness({
      preferences: { ...allEnabled, desktopEnabled: false },
    });
    await processRealtimeNotificationMessage(
      prefsDisabled.adapter,
      prefsDisabled.state,
      frame("run:changed", { id: "run-2", status: "failed", scope: "issue", issue_id: "iss-1" }),
    );
    await processRealtimeNotificationMessage(
      prefsDisabled.adapter,
      prefsDisabled.state,
      frame(
        "comment:created",
        {
          id: "c-1",
          issue_id: "iss-1",
          author: { type: "agent", id: "agent-1" },
          body: "Done @Alice",
          mentions: [{ type: "member", id: "user-me" }],
        },
        { type: "agent", id: "agent-1" },
      ),
    );
    assert.equal(prefsDisabled.notifications.length, 0);
  });

  it("suppresses completed chat notifications for silent wakeup check-ins while keeping failures visible", async () => {
    const h = createHarness();
    await processRealtimeNotificationMessage(
      h.adapter,
      h.state,
      frame("run:changed", { id: "run-silent-ok", status: "completed", scope: "chat", chat_id: "chat-1", silent: true }),
    );
    assert.equal(h.notifications.length, 0);

    await processRealtimeNotificationMessage(
      h.adapter,
      h.state,
      frame("run:changed", { id: "run-silent-fail", status: "failed", scope: "chat", chat_id: "chat-1", silent: true }),
    );
    assert.deepEqual(h.notifications, [
      {
        title: "chat-failed",
        body: "Architecture Chat",
        route: "/acme/chats/chat-1",
      },
    ]);
  });

  it("gates run:changed completed/succeeded and failed notifications individually", async () => {
    const onlyFailed = createHarness({
      preferences: { ...allEnabled, runCompleted: false, runFailed: true },
    });
    await processRealtimeNotificationMessage(
      onlyFailed.adapter,
      onlyFailed.state,
      frame("run:changed", { id: "run-1", status: "completed", scope: "issue", issue_id: "iss-1" }),
    );
    await processRealtimeNotificationMessage(
      onlyFailed.adapter,
      onlyFailed.state,
      frame("run:changed", { id: "run-2", status: "succeeded", scope: "issue", issue_id: "iss-1" }),
    );
    assert.equal(onlyFailed.notifications.length, 0);

    await processRealtimeNotificationMessage(
      onlyFailed.adapter,
      onlyFailed.state,
      frame("run:changed", { id: "run-3", status: "failed", scope: "issue", issue_id: "iss-1" }),
    );
    assert.deepEqual(onlyFailed.notifications, [
      {
        title: "run-failed:ACM-42",
        body: "Fix notification preferences",
        route: "/acme/issues/ACM-42",
      },
    ]);

    const onlyCompleted = createHarness({
      preferences: { ...allEnabled, runCompleted: true, runFailed: false },
    });
    await processRealtimeNotificationMessage(
      onlyCompleted.adapter,
      onlyCompleted.state,
      frame("run:changed", { id: "run-4", status: "failed", scope: "issue", issue_id: "iss-1" }),
    );
    await processRealtimeNotificationMessage(
      onlyCompleted.adapter,
      onlyCompleted.state,
      frame("run:changed", { id: "run-5", status: "succeeded", scope: "issue", issue_id: "iss-1" }),
    );
    assert.deepEqual(onlyCompleted.notifications, [
      {
        title: "run-completed:ACM-42",
        body: "Fix notification preferences",
        route: "/acme/issues/ACM-42",
      },
    ]);
  });

  it("gates chat replies with their own switch instead of the issue run switches", async () => {
    const runsOff = createHarness({
      preferences: { ...allEnabled, runCompleted: false, runFailed: false },
    });
    await processRealtimeNotificationMessage(
      runsOff.adapter,
      runsOff.state,
      frame("run:changed", { id: "chat-run-1", status: "completed", scope: "chat", chat_id: "chat-1" }),
    );
    await processRealtimeNotificationMessage(
      runsOff.adapter,
      runsOff.state,
      frame("run:changed", { id: "chat-run-2", status: "failed", scope: "chat", chat_id: "chat-1" }),
    );
    assert.deepEqual(runsOff.notifications.map(n => n.title), ["chat-completed", "chat-failed"]);

    const repliesOff = createHarness({
      preferences: { ...allEnabled, chatReplies: false },
    });
    for (const [id, status] of [["chat-run-3", "completed"], ["chat-run-4", "failed"]]) {
      await processRealtimeNotificationMessage(
        repliesOff.adapter,
        repliesOff.state,
        frame("run:changed", { id, status, scope: "chat", chat_id: "chat-1" }),
      );
    }
    await processRealtimeNotificationMessage(
      repliesOff.adapter,
      repliesOff.state,
      frame("run:changed", { id: "issue-run-1", status: "completed", scope: "issue", issue_id: "iss-1" }),
    );
    assert.deepEqual(repliesOff.notifications.map(n => n.title), ["run-completed:ACM-42"]);
  });

  it("gates review gate notifications with reviewRequested and avoids double-notifying issueAssigned", async () => {
    const pendingReview: NotificationReviewRound = {
      id: "rev-1",
      state: "pending",
      statusKey: "in_review",
      invalidatedAt: null,
      submittedAt: "2026-11-30T12:00:00Z",
      reviewerId: "user-me",
      submittedBy: { type: "agent", id: "agent-1" },
    };

    const reviewDisabled = createHarness({
      preferences: { ...allEnabled, reviewRequested: false, issueAssigned: false },
      fetchLatestReview: async () => pendingReview,
    });
    await processRealtimeNotificationMessage(
      reviewDisabled.adapter,
      reviewDisabled.state,
      frame(
        "issue:updated",
        {
          id: "iss-1",
          identifier: "ACM-42",
          title: "Ready for review",
          project_id: "proj-1",
          status_key: "in_review",
          assignee: { type: "member", id: "user-me" },
        },
        { type: "agent", id: "agent-1" },
      ),
    );
    assert.equal(reviewDisabled.notifications.length, 0);

    const reviewEnabled = createHarness({
      fetchLatestReview: async () => pendingReview,
    });
    await processRealtimeNotificationMessage(
      reviewEnabled.adapter,
      reviewEnabled.state,
      frame(
        "issue:updated",
        {
          id: "iss-1",
          identifier: "ACM-42",
          title: "Ready for review",
          project_id: "proj-1",
          status_key: "in_review",
          assignee: { type: "member", id: "user-me" },
        },
        { type: "agent", id: "agent-1" },
      ),
    );
    assert.deepEqual(reviewEnabled.notifications, [
      {
        title: "review:ACM-42",
        body: "Ready for review",
        route: "/acme/issues/ACM-42",
      },
    ]);
  });

  it("notifies on issue assignment transitions to current user and respects prefs.issueAssigned and self-actions", async () => {
    const h = createHarness();
    // Initial snapshot: assigned to someone else.
    await processRealtimeNotificationMessage(
      h.adapter,
      h.state,
      frame(
        "issue:updated",
        {
          id: "iss-1",
          identifier: "ACM-7",
          title: "Wire WeChat QR",
          status_key: "todo",
          assignee: { type: "member", id: "user-other" },
          updated_at: "2026-11-30T12:00:01Z",
        },
        { type: "member", id: "user-other" },
      ),
    );
    assert.equal(h.notifications.length, 0);

    // Reassigned to current user by another member -> notifies.
    await processRealtimeNotificationMessage(
      h.adapter,
      h.state,
      frame(
        "issue:updated",
        {
          id: "iss-1",
          identifier: "ACM-7",
          title: "Wire WeChat QR",
          status_key: "todo",
          assignee: { type: "member", id: "user-me" },
          updated_at: "2026-11-30T12:00:02Z",
        },
        { type: "member", id: "user-other" },
      ),
    );
    assert.deepEqual(h.notifications, [
      {
        title: "assigned:ACM-7",
        body: "Wire WeChat QR",
        route: "/acme/issues/ACM-7",
      },
    ]);

    // Subsequent non-assignee update while still assigned to me -> does NOT re-notify.
    await processRealtimeNotificationMessage(
      h.adapter,
      h.state,
      frame(
        "issue:updated",
        {
          id: "iss-1",
          identifier: "ACM-7",
          title: "Wire WeChat QR (edited)",
          status_key: "in_progress",
          assignee: { type: "member", id: "user-me" },
          updated_at: "2026-11-30T12:00:03Z",
        },
        { type: "member", id: "user-other" },
      ),
    );
    assert.equal(h.notifications.length, 1);

    // Self-assignment -> suppressed even when unfocused.
    const selfAssign = createHarness({ isWindowUnfocused: () => true });
    await processRealtimeNotificationMessage(
      selfAssign.adapter,
      selfAssign.state,
      frame(
        "issue:updated",
        {
          id: "iss-2",
          identifier: "ACM-8",
          title: "Self task",
          status_key: "todo",
          assignee: { type: "member", id: "user-me" },
        },
        { type: "member", id: "user-me" },
      ),
    );
    assert.equal(selfAssign.notifications.length, 0);

    // Prefs disabled -> suppressed.
    const disabled = createHarness({
      preferences: { ...allEnabled, issueAssigned: false },
    });
    await processRealtimeNotificationMessage(
      disabled.adapter,
      disabled.state,
      frame(
        "issue:updated",
        {
          id: "iss-3",
          identifier: "ACM-9",
          title: "Muted assign",
          status_key: "todo",
          assignee: { type: "member", id: "user-me" },
        },
        { type: "member", id: "user-other" },
      ),
    );
    assert.equal(disabled.notifications.length, 0);
  });

  it("notifies on comment:created for mentions or assigned issues, skips self-comments, and respects prefs.commentMentions", async () => {
    const h = createHarness();

    // Agent comment mentioning current user via structured mentions + markdown link.
    await processRealtimeNotificationMessage(
      h.adapter,
      h.state,
      frame(
        "comment:created",
        {
          id: "c-1",
          issue_id: "iss-1",
          author: { type: "agent", id: "agent-1" },
          body: "Hi [@Alice](mention://member/user-me) please check\n\nthis PR!",
          mentions: [{ type: "member", id: "user-me" }],
        },
        { type: "agent", id: "agent-1" },
      ),
    );
    assert.deepEqual(h.notifications, [
      {
        title: "mention:ACM-42",
        body: "Hi @Alice please check this PR!",
        route: "/acme/issues/ACM-42",
      },
    ]);

    // Self comment -> suppressed even if unfocused.
    const unfocused = createHarness({ isWindowUnfocused: () => true });
    await processRealtimeNotificationMessage(
      unfocused.adapter,
      unfocused.state,
      frame(
        "comment:created",
        {
          id: "c-2",
          issue_id: "iss-1",
          author: { type: "member", id: "user-me" },
          body: "Talking to @Alice",
          mentions: [{ type: "member", id: "user-me" }],
        },
        { type: "member", id: "user-me" },
      ),
    );
    assert.equal(unfocused.notifications.length, 0);

    // Comment without mention on issue assigned to current user -> notifies.
    const assigned = createHarness({
      fetchIssueInfo: async () => ({
        identifier: "ACM-99",
        title: "Assigned task",
        assigneeType: "member",
        assigneeId: "user-me",
      }),
    });
    await processRealtimeNotificationMessage(
      assigned.adapter,
      assigned.state,
      frame(
        "comment:created",
        {
          id: "c-3",
          issue_id: "iss-99",
          author: { type: "member", id: "user-other" },
          body: "Left a status update.",
          mentions: [],
        },
        { type: "member", id: "user-other" },
      ),
    );
    assert.deepEqual(assigned.notifications, [
      {
        title: "reply:ACM-99",
        body: "Left a status update.",
        route: "/acme/issues/ACM-99",
      },
    ]);

    // Comment without mention on issue assigned to someone else -> suppressed.
    await processRealtimeNotificationMessage(
      h.adapter,
      h.state,
      frame(
        "comment:created",
        {
          id: "c-4",
          issue_id: "iss-1",
          author: { type: "member", id: "user-other" },
          body: "Unrelated comment",
          mentions: [],
        },
        { type: "member", id: "user-other" },
      ),
    );
    assert.equal(h.notifications.length, 1);

    // commentMentions pref disabled -> suppressed.
    const muted = createHarness({
      preferences: { ...allEnabled, commentMentions: false },
    });
    await processRealtimeNotificationMessage(
      muted.adapter,
      muted.state,
      frame(
        "comment:created",
        {
          id: "c-5",
          issue_id: "iss-1",
          author: { type: "member", id: "user-other" },
          body: "@Alice ping",
          mentioned_user_ids: ["user-me"],
        },
        { type: "member", id: "user-other" },
      ),
    );
    assert.equal(muted.notifications.length, 0);
  });

  it("uses router currentPathname to suppress notifications for the already-open issue while focused", async () => {
    const viewingIssue = createHarness({
      currentPathname: "/acme/issues/ACM-42/",
      isWindowUnfocused: () => false,
    });
    await processRealtimeNotificationMessage(
      viewingIssue.adapter,
      viewingIssue.state,
      frame(
        "comment:created",
        {
          id: "c-open",
          issue_id: "iss-1",
          author: { type: "agent", id: "agent-1" },
          body: "@Alice look here",
          mentions: [{ type: "member", id: "user-me" }],
        },
        { type: "agent", id: "agent-1" },
      ),
    );
    assert.equal(viewingIssue.notifications.length, 0);

    // Same route, but window is unfocused -> delivers notification!
    const unfocusedSameIssue = createHarness({
      currentPathname: "/acme/issues/ACM-42",
      isWindowUnfocused: () => true,
    });
    await processRealtimeNotificationMessage(
      unfocusedSameIssue.adapter,
      unfocusedSameIssue.state,
      frame(
        "comment:created",
        {
          id: "c-open-bg",
          issue_id: "iss-1",
          author: { type: "agent", id: "agent-1" },
          body: "@Alice background update",
          mentions: [{ type: "member", id: "user-me" }],
        },
        { type: "agent", id: "agent-1" },
      ),
    );
    assert.equal(unfocusedSameIssue.notifications.length, 1);
  });

  it("detects mentions cleanly and formats excerpts", () => {
    assert.equal(commentMentionsUser({}, "Hey @Alice, take a look", "u-1", "Alice"), true);
    assert.equal(commentMentionsUser({}, "email test@Alice.com", "u-1", "Alice"), false);
    assert.equal(commentMentionsUser({}, "Hey @AliceSmith", "u-1", "Alice"), false);
    assert.equal(commentMentionsUser({ mentioned_user_ids: ["u-1"] }, "plain text", "u-1", "Alice"), true);
    assert.equal(
      normalizeCommentExcerpt("[@Alice](mention://member/u-1)   checked [spec](https://example.test)"),
      "@Alice checked spec",
    );
  });

  it("refreshes inbox on inbox:changed even when desktop notifications are muted", async () => {
    let refreshes = 0;
    const muted = createHarness({
      notificationsEnabled: false,
      preferences: { ...allEnabled, desktopEnabled: false },
      onInboxChanged: () => {
        refreshes += 1;
      },
    });

    await processRealtimeNotificationMessage(
      muted.adapter,
      muted.state,
      JSON.stringify({ type: "inbox:changed", workspace_id: "ws-other", payload: {} }),
    );
    assert.equal(refreshes, 0);

    await processRealtimeNotificationMessage(
      muted.adapter,
      muted.state,
      frame("inbox:changed", {}),
    );
    assert.equal(refreshes, 1);
    assert.equal(muted.notifications.length, 0);
  });

  it("resolves two-way desktop notification toggle sync without loops", () => {
    assert.deepEqual(
      resolveNotificationToggleSync(
        { bridgeEnabled: null, serverEnabled: null },
        { bridgeEnabled: true, serverEnabled: null },
      ),
      { kind: "none" },
    );
    assert.deepEqual(
      resolveNotificationToggleSync(
        { bridgeEnabled: true, serverEnabled: true },
        { bridgeEnabled: true, serverEnabled: true },
      ),
      { kind: "none" },
    );
    // Initial hydration mismatch aligns bridge to persisted server preference regardless of arrival order.
    assert.deepEqual(
      resolveNotificationToggleSync(
        { bridgeEnabled: true, serverEnabled: null },
        { bridgeEnabled: true, serverEnabled: false },
      ),
      { kind: "update_bridge", enabled: false },
    );
    assert.deepEqual(
      resolveNotificationToggleSync(
        { bridgeEnabled: null, serverEnabled: false },
        { bridgeEnabled: true, serverEnabled: false },
      ),
      { kind: "update_bridge", enabled: false },
    );
    // Server preference toggled -> sync bridge.
    assert.deepEqual(
      resolveNotificationToggleSync(
        { bridgeEnabled: true, serverEnabled: true },
        { bridgeEnabled: true, serverEnabled: false },
      ),
      { kind: "update_bridge", enabled: false },
    );
    // Desktop bridge toggle changed -> sync server preference.
    assert.deepEqual(
      resolveNotificationToggleSync(
        { bridgeEnabled: true, serverEnabled: true },
        { bridgeEnabled: false, serverEnabled: true },
      ),
      { kind: "update_server", enabled: false },
    );
  });
});
