import { AgentSchema, CommentSchema, IssueDetailSchema } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { failure, mountSettings } from "../settings/settings-test-support";
import { activeAgent } from "../test-support";
import { CommentThread } from "./comment-thread";
import { IssueActionsMenu } from "./issue-detail-chrome";
import { issue as makeWireIssue } from "./issue-test-support";

const parsedAgent = AgentSchema.parse(activeAgent);

const member = {
  userId: "12345678-aaaa-4aaa-aaaa-123456789abc",
  name: "Alice",
  email: "a@example.test",
  avatar: "",
  role: "owner",
} as const;

const time = "2026-12-06T01:00:00Z";

const agentCommentWire = {
  id: "c-agent-1",
  issue_id: "iss-1",
  root_id: null,
  reply_to_id: null,
  author: { type: "agent", id: activeAgent.id },
  source_run_id: "run-99",
  body: "Completed port scan and attached findings.",
  is_note: false,
  mentions: [],
  revision: 1,
  deleted: false,
  created_at: time,
  updated_at: time,
};

test("agent comment with source_run_id shows View run trigger for members and hides it for guests or deleted comments", () => {
  const onOpenRunId = vi.fn();
  const memberRender = mountSettings(
    <CommentThread
      issueId="iss-1"
      members={[member]}
      membersReady
      agents={[parsedAgent]}
      apiBase=""
      root={CommentSchema.parse(agentCommentWire)}
      replies={[]}
      onOpenRunId={onOpenRunId}
    />,
    () => failure("unexpected", 500),
  );

  fireEvent.click(screen.getByRole("button", { name: new RegExp(t("commentViewRun")) }));
  expect(onOpenRunId).toHaveBeenCalledWith("run-99");
  memberRender.unmount();

  const guestRender = mountSettings(
    <CommentThread
      issueId="iss-1"
      members={[member]}
      membersReady
      agents={[parsedAgent]}
      apiBase=""
      root={CommentSchema.parse(agentCommentWire)}
      replies={[]}
    />,
    () => failure("unexpected", 500),
    "guest",
  );
  expect(screen.queryByText(t("commentViewRun"))).toBeNull();
  guestRender.unmount();

  const deletedRender = mountSettings(
    <CommentThread
      issueId="iss-1"
      members={[member]}
      membersReady
      agents={[parsedAgent]}
      apiBase=""
      root={CommentSchema.parse({ ...agentCommentWire, deleted: true, body: "" })}
      replies={[]}
      onOpenRunId={onOpenRunId}
    />,
    () => failure("unexpected", 500),
  );
  expect(screen.queryByText(t("commentViewRun"))).toBeNull();
  deletedRender.unmount();
});

test("IssueActionsMenu snoozes via preset, opens custom snooze dialog, and unsnoozes", async () => {
  const issue = IssueDetailSchema.parse(
    makeWireIssue(42, "todo", {
      title: "Triage alert",
      creator: { type: "member", id: member.userId },
    }),
  );
  const notices: string[] = [];
  let unsnoozeCalls = 0;

  const { writes } = mountSettings(
    <IssueActionsMenu
      issue={issue}
      onRename={() => {}}
      onCreateSubtask={() => {}}
      onCopied={(msg) => notices.push(msg)}
      onPinError={() => {}}
      onDeleted={() => {}}
    />,
    (path, method) => {
      if (path === "/api/pins" && method === "GET") return Response.json({ pins: [] });
      if (path === "/api/inbox/count" && method === "GET") {
        return Response.json({ unread_count: 0, next_snooze_wake_at: null });
      }
      if (path === "/api/issues/ACM-42/snooze" && method === "POST") {
        return Response.json({ issue_id: issue.id, snoozed_until: "2026-12-07T09:00:00Z", changed: 1 });
      }
      if (path === "/api/issues/ACM-42/unsnooze" && method === "POST") {
        unsnoozeCalls++;
        return Response.json({
          issue_id: issue.id,
          snoozed_until: null,
          changed: unsnoozeCalls === 1 ? 1 : 0,
        });
      }
      return failure(`unexpected ${method} ${path}`, 500);
    },
  );

  // Preset snooze (1h)
  fireEvent.click(screen.getByRole("button", { name: t("issueMoreActions") }));
  fireEvent.click(await screen.findByRole("menuitem", { name: new RegExp(t("inboxSnooze")) }));
  fireEvent.click(await screen.findByRole("menuitem", { name: t("inboxSnooze1h") }));

  await waitFor(() =>
    expect(writes.some((w) => w.path === "/api/issues/ACM-42/snooze" && w.method === "POST")).toBe(true),
  );
  expect(notices.length).toBe(1);

  // Custom snooze dialog
  fireEvent.click(screen.getByRole("button", { name: t("issueMoreActions") }));
  fireEvent.click(await screen.findByRole("menuitem", { name: new RegExp(t("inboxSnooze")) }));
  fireEvent.click(await screen.findByRole("menuitem", { name: t("inboxSnoozeCustom") }));

  const dialog = await screen.findByRole("dialog", { name: t("inboxSnooze") });
  fireEvent.click(within(dialog).getByRole("button", { name: t("inboxSnoozeConfirm") }));
  await waitFor(() =>
    expect(writes.filter((w) => w.path === "/api/issues/ACM-42/snooze").length).toBe(2),
  );

  // Unsnooze #1 (changed: 1 -> shows notice)
  const noticesBeforeUnsnooze = notices.length;
  fireEvent.click(screen.getByRole("button", { name: t("issueMoreActions") }));
  fireEvent.click(await screen.findByRole("menuitem", { name: new RegExp(t("inboxSnooze")) }));
  fireEvent.click(await screen.findByRole("menuitem", { name: t("inboxUnsnooze") }));
  await waitFor(() =>
    expect(writes.filter((w) => w.path === "/api/issues/ACM-42/unsnooze" && w.method === "POST").length).toBe(1),
  );
  await waitFor(() => expect(notices.length).toBe(noticesBeforeUnsnooze + 1));

  // Unsnooze #2 (changed: 0 -> no-op, does NOT show duplicate "unsnoozed" notice!)
  fireEvent.click(screen.getByRole("button", { name: t("issueMoreActions") }));
  fireEvent.click(await screen.findByRole("menuitem", { name: new RegExp(t("inboxSnooze")) }));
  fireEvent.click(await screen.findByRole("menuitem", { name: t("inboxUnsnooze") }));
  await waitFor(() =>
    expect(writes.filter((w) => w.path === "/api/issues/ACM-42/unsnooze" && w.method === "POST").length).toBe(2),
  );
  expect(notices.length).toBe(noticesBeforeUnsnooze + 1);
});
