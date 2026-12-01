import { expect, test } from "vitest";
import { createMemoryStorage } from "../platform/storage";
import {
  ASSIGNEE_PICKS_STORAGE_KEY,
  MAX_ASSIGNEE_PICKS_PER_SCOPE,
  MAX_ASSIGNEE_PICK_SCOPES,
  createAssigneePicksStore,
  rankAssigneePicks,
} from "./assignee-picks-store";

test("rankAssigneePicks deduplicates by type:id, sorting by frequency desc then most-recent pick desc", () => {
  expect(
    rankAssigneePicks([
      { type: "member", id: "alice" },
      { type: "agent", id: "alice" },
      { type: "member", id: "bob" },
      { type: "member", id: "alice" },
      { type: "squad", id: "platform" },
      { type: "member", id: "bob" },
    ]),
  ).toEqual([
    // bob and member:alice both have frequency 2; bob's latest pick (index 5) is newer than alice's (index 3)
    { type: "member", id: "bob" },
    { type: "member", id: "alice" },
    // platform (index 4) and agent:alice (index 1) both have frequency 1; platform is newer
    { type: "squad", id: "platform" },
    { type: "agent", id: "alice" },
  ]);
});

test("persists picks per user:workspace scope under baton.assignee-picks and ignores empty strings", () => {
  const storage = createMemoryStorage();
  const store = createAssigneePicksStore(storage);

  store.getState().recordPick("", "ws-1", { type: "member", id: "alice" });
  store.getState().recordPick("user-1", "   ", { type: "member", id: "alice" });
  store.getState().recordPick("user-1", "ws-1", { type: "agent", id: "  " });
  expect(store.getState().scopes).toEqual({});

  store.getState().recordPick("user-1", "ws-1", { type: "member", id: "alice" });
  store.getState().recordPick("user-1", "ws-1", { type: "agent", id: "bot-1" });
  store.getState().recordPick("user-1", "ws-1", { type: "member", id: "alice" });
  store.getState().recordPick("user-2", "ws-1", { type: "squad", id: "core" });
  store.getState().recordPick("user-1", "ws-2", { type: "member", id: "bob" });

  expect(storage.getItem(ASSIGNEE_PICKS_STORAGE_KEY)).toBeTruthy();
  expect(store.getState().getRankedPicks("user-1", "ws-1")).toEqual([
    { type: "member", id: "alice" },
    { type: "agent", id: "bot-1" },
  ]);
  expect(store.getState().getRankedPicks("user-2", "ws-1")).toEqual([{ type: "squad", id: "core" }]);
  expect(store.getState().getRankedPicks("user-1", "ws-2")).toEqual([{ type: "member", id: "bob" }]);

  const restored = createAssigneePicksStore(storage);
  expect(restored.getState().getRankedPicks("user-1", "ws-1")).toEqual([
    { type: "member", id: "alice" },
    { type: "agent", id: "bot-1" },
  ]);
});

test("caps each scope at 100 FIFO picks and evicts oldest scopes beyond 20 LRU entries", () => {
  const storage = createMemoryStorage();
  const store = createAssigneePicksStore(storage);

  // Record 5 picks of "early", then 100 picks of "recent-i" -> all 5 "early" picks fall out of the 100-item FIFO window.
  for (let i = 0; i < 5; i += 1) {
    store.getState().recordPick("u1", "ws-fifo", { type: "member", id: "early" });
  }
  for (let i = 0; i < MAX_ASSIGNEE_PICKS_PER_SCOPE; i += 1) {
    store.getState().recordPick("u1", "ws-fifo", { type: "agent", id: `bot-${i}` });
  }
  expect(store.getState().getPicks("u1", "ws-fifo")).toHaveLength(MAX_ASSIGNEE_PICKS_PER_SCOPE);
  expect(store.getState().getRankedPicks("u1", "ws-fifo").some(p => p.id === "early")).toBe(false);
  expect(store.getState().getRankedPicks("u1", "ws-fifo")[0]).toEqual({ type: "agent", id: "bot-99" });

  // Fill up to 20 total scopes ("u1:ws-fifo" + 19 more scopes: ws-1 .. ws-19).
  for (let i = 1; i < MAX_ASSIGNEE_PICK_SCOPES; i += 1) {
    store.getState().recordPick("u1", `ws-${i}`, { type: "member", id: `m-${i}` });
  }
  expect(Object.keys(store.getState().scopes)).toHaveLength(MAX_ASSIGNEE_PICK_SCOPES);

  // Touch "u1:ws-fifo" so "u1:ws-1" becomes the least-recently-used scope.
  store.getState().recordPick("u1", "ws-fifo", { type: "squad", id: "squad-alpha" });

  // Add a 21st scope -> "u1:ws-1" is evicted while "u1:ws-fifo" and "u1:ws-extra" remain.
  store.getState().recordPick("u1", "ws-extra", { type: "member", id: "newest" });
  expect(Object.keys(store.getState().scopes)).toHaveLength(MAX_ASSIGNEE_PICK_SCOPES);
  expect(store.getState().getPicks("u1", "ws-1")).toEqual([]);
  expect(store.getState().getPicks("u1", "ws-fifo").at(-1)).toEqual({ type: "squad", id: "squad-alpha" });
  expect(store.getState().getRankedPicks("u1", "ws-extra")).toEqual([{ type: "member", id: "newest" }]);
});

test("tolerates malformed or corrupted storage payloads without throwing", () => {
  const storage = createMemoryStorage();
  storage.setItem(
    ASSIGNEE_PICKS_STORAGE_KEY,
    JSON.stringify({
      state: {
        scopes: {
          "u1:ws1": [
            { type: "member", id: "alice" },
            { type: "invalid", id: "nope" },
            { type: "agent", id: "" },
          ],
          badScopeWithoutColon: [{ type: "member", id: "bob" }],
        },
      },
      version: 0,
    }),
  );
  const store = createAssigneePicksStore(storage);
  expect(store.getState().getRankedPicks("u1", "ws1")).toEqual([{ type: "member", id: "alice" }]);
  expect(Object.keys(store.getState().scopes)).toEqual(["u1:ws1"]);
});
