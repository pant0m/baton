// @vitest-environment node
import { expect, test, vi } from "vitest";
import { COMMENT_PIN_LIMIT, CommentSchema, createApiClient, pinnedComments } from "../index";

const time = "2026-12-04T01:00:00Z";
const later = "2026-12-04T02:00:00Z";
const wire = {
  id: "c-1", issue_id: "issue-1", root_id: null, reply_to_id: null, author: { type: "member", id: "user-1" },
  body: "Decision", is_note: false, mentions: [], revision: 1, deleted: false, created_at: time, updated_at: time,
};

test("CommentSchema reads the pin and treats a server without pins as unpinned", () => {
  expect(CommentSchema.parse(wire)).toMatchObject({ pinnedAt: null, pinnedBy: null });
  expect(CommentSchema.parse({ ...wire, pinned_at: later, pinned_by: { type: "agent", id: "agent-1" } }))
    .toMatchObject({ pinnedAt: later, pinnedBy: { type: "agent", id: "agent-1" } });
});

test("pinnedComments keeps live pins in timeline order", () => {
  const comment = (id: string, extra: Record<string, unknown> = {}) => CommentSchema.parse({ ...wire, id, ...extra });
  const pins = pinnedComments([
    comment("first", { pinned_at: later, pinned_by: wire.author }),
    comment("plain"),
    comment("deleted", { deleted: true, pinned_at: later, pinned_by: wire.author }),
    comment("second", { pinned_at: time, pinned_by: wire.author }),
  ]);
  expect(pins.map(item => item.id)).toEqual(["first", "second"]);
  expect(COMMENT_PIN_LIMIT).toBe(3);
});

test("pinComment sends the pin state to the comment's pin route", async () => {
  const calls: { url: string; method?: string; body?: string }[] = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    calls.push({ url: String(input), method: init?.method, body: typeof init?.body === "string" ? init.body : undefined });
    return Response.json({ ...wire, pinned_at: later, pinned_by: wire.author });
  });
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => "ws-1" });
  const pinned = await api.pinComment("BAT-1", "c-1", true);
  expect(pinned.pinnedAt).toBe(later);
  expect(calls).toEqual([{ url: "https://baton.test/api/issues/BAT-1/comments/c-1/pin", method: "PATCH", body: JSON.stringify({ pinned: true }) }]);
});
