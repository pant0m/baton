import { CommentSchema } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { failure, mountSettings } from "../settings/settings-test-support";
import { CommentThread } from "./comment-thread";
import { PinnedComments } from "./pinned-comments";

const member = { userId: "12345678-aaaa-4aaa-aaaa-123456789abc", name: "Alice", email: "a@example.test", avatar: "", role: "owner" } as const;
const time = "2026-12-04T01:00:00Z";
const wire = {
  id: "plain", issue_id: "issue", root_id: null, reply_to_id: null, author: { type: "member", id: member.userId },
  body: "Later note", is_note: false, mentions: [], revision: 1, deleted: false, created_at: time, updated_at: time,
};
const pinnedWire = { ...wire, id: "pinned", body: "**Decision**: ship it", pinned_at: time, pinned_by: wire.author };
const thread = (comment: typeof wire, pinnedCount?: number) => <CommentThread issueId="issue" members={[member]} membersReady
  apiBase="" root={CommentSchema.parse(comment)} replies={[]} pinnedCount={pinnedCount} />;

function article(text: string) {
  const found = screen.getByText(text).closest("article");
  if (!found) throw Error(`no comment with ${text}`);
  return found;
}

test("a pinned comment is marked, can be unpinned, and the pin is unavailable at the limit", async () => {
  const { writes } = mountSettings(<>{thread(pinnedWire, 3)}{thread(wire, 3)}</>, (path, method, body) => {
    if (path === "/api/issues/issue/comments/pinned/pin" && method === "PATCH") {
      return Response.json({ ...pinnedWire, pinned_at: null, pinned_by: null, ...(body as object) });
    }
    return failure("unexpected", 500);
  });
  const pinned = article("Decision");
  expect(within(pinned).getByText(t("commentPinnedBadge")).closest("[title]")?.getAttribute("title"))
    .toBe(t("commentPinnedBy", { name: member.name }));
  expect(within(article("Later note")).queryByText(t("commentPinnedBadge"))).toBeNull();

  fireEvent.click(within(article("Later note")).getByRole("button", { name: t("commentMoreActions") }));
  const limited = await screen.findByRole("menuitem", { name: new RegExp(t("commentActionPin")) });
  expect(limited).toHaveProperty("disabled", true);
  expect(within(limited).getByText(t("commentPinLimitReached", { limit: 3 }))).toBeTruthy();
  fireEvent.keyDown(limited, { key: "Escape" });

  fireEvent.click(within(pinned).getByRole("button", { name: t("commentMoreActions") }));
  fireEvent.click(await screen.findByRole("menuitem", { name: t("commentActionUnpin") }));
  await waitFor(() => expect(writes).toEqual([{ path: "/api/issues/issue/comments/pinned/pin", method: "PATCH", body: { pinned: false } }]));
});

test("a pin refused at the limit explains why", async () => {
  mountSettings(thread(wire, 2), () => failure("pinned_comment_limit", 409));
  fireEvent.click(screen.getByRole("button", { name: t("commentMoreActions") }));
  fireEvent.click(await screen.findByRole("menuitem", { name: t("commentActionPin") }));
  expect((await screen.findByRole("alert")).textContent).toBe(t("commentPinLimitError"));
});

test("pinned comments link to their place in the timeline", () => {
  mountSettings(<PinnedComments comments={[CommentSchema.parse(pinnedWire)]} members={[member]} membersReady />, () => failure("unexpected", 500));
  const list = screen.getByRole("region", { name: t("commentPinnedHeading") });
  const link = within(list).getByRole("link");
  expect(link.getAttribute("href")).toBe("#comment-pinned");
  expect(link.textContent).toContain(member.name);
  expect(link.textContent).toContain("Decision: ship it");
});
