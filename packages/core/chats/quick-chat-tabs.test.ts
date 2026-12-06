import { expect, test } from "vitest";
import { createMemoryStorage } from "../platform/storage";
import { createQuickChatTabsStore, selectQuickChatTabs, type QuickChatTabChat, type QuickChatTabRecord } from "./quick-chat-tabs";

const t0 = "2026-12-06T01:00:00Z";
const t1 = "2026-12-06T02:00:00Z";

function chat(id: string, overrides: Partial<QuickChatTabChat> = {}): QuickChatTabChat {
  return { id, updatedAt: t0, running: false, unread: false, archivedAt: null, ...overrides };
}

const ids = (chats: readonly { id: string }[]) => chats.map(item => item.id);

test("shows opened chats in the order they were first opened, then replying or unread chats in list order", () => {
  const chats = [
    chat("idle"),
    chat("unread", { unread: true }),
    chat("opened-b"),
    chat("running", { running: true }),
    chat("opened-a", { running: true }),
    chat("archived", { unread: true, archivedAt: t0 }),
  ];
  const result = selectQuickChatTabs({ chats, record: { opened: ["opened-a", "gone", "opened-b"], closed: [] } });
  expect(ids(result.visible)).toEqual(["opened-a", "opened-b", "unread", "running"]);
  expect(result.overflow).toEqual([]);
  expect(result.revived).toEqual([]);
});

test("moves tabs past the capacity into the overflow but keeps the drawer's chat visible", () => {
  const chats = ["a", "b", "c", "d"].map(id => chat(id));
  const record = { opened: ["a", "b", "c", "d"], closed: [] };
  expect(ids(selectQuickChatTabs({ chats, record, capacity: 2 }).visible)).toEqual(["a", "b"]);
  const withActive = selectQuickChatTabs({ chats, record, capacity: 2, activeChatId: "d" });
  expect(ids(withActive.visible)).toEqual(["a", "d"]);
  expect(ids(withActive.overflow)).toEqual(["b", "c"]);
  const none = selectQuickChatTabs({ chats, record, capacity: 0, activeChatId: "d" });
  expect(ids(none.visible)).toEqual([]);
  expect(ids(none.overflow)).toEqual(["a", "b", "c", "d"]);
});

test("a closed tab stays hidden until the chat replies, gains an unread reply or is updated", () => {
  const closed = { chatId: "x", updatedAt: t0, running: false, unread: true };
  const record: QuickChatTabRecord = { opened: [], closed: [closed] };
  const hidden = selectQuickChatTabs({ chats: [chat("x", { unread: true })], record });
  expect(hidden.visible).toEqual([]);
  expect(hidden.revived).toEqual([]);

  // Reading the chat elsewhere is not news, so the tab stays closed.
  expect(selectQuickChatTabs({ chats: [chat("x")], record }).revived).toEqual([]);

  for (const changed of [chat("x", { unread: true, running: true }), chat("x", { updatedAt: t1 })]) {
    const result = selectQuickChatTabs({ chats: [changed], record });
    expect(result.revived).toEqual(["x"]);
    expect(ids(result.visible)).toEqual(["x"]);
  }

  const closedWhileRunning: QuickChatTabRecord = { opened: [], closed: [{ chatId: "x", updatedAt: t0, running: true, unread: true }] };
  expect(selectQuickChatTabs({ chats: [chat("x", { unread: true })], record: closedWhileRunning }).revived).toEqual(["x"]);
});

test("persists opened and closed tabs per user and workspace, and reopening clears a closed tab", () => {
  const storage = createMemoryStorage();
  const store = createQuickChatTabsStore(storage);
  const { recordOpened, closeTab, restoreTabs } = store.getState();
  recordOpened("alice", "ws-a", "a");
  recordOpened("alice", "ws-a", "b");
  recordOpened("alice", "ws-a", "a");
  recordOpened("alice", "ws-b", "other");
  closeTab("alice", "ws-a", chat("b", { unread: true }));
  closeTab("alice", "ws-a", chat("c", { running: true }));

  let restored = createQuickChatTabsStore(storage).getState();
  expect(restored.records["alice:ws-a"]).toEqual({
    opened: ["a"],
    closed: [
      { chatId: "b", updatedAt: t0, running: false, unread: true },
      { chatId: "c", updatedAt: t0, running: true, unread: false },
    ],
  });
  expect(restored.records["alice:ws-b"]).toEqual({ opened: ["other"], closed: [] });
  expect(restored.records["bob:ws-a"]).toBeUndefined();

  recordOpened("alice", "ws-a", "b");
  restoreTabs("alice", "ws-a", ["c"]);
  restored = createQuickChatTabsStore(storage).getState();
  // A tab that came back stays until it is closed again.
  expect(restored.records["alice:ws-a"]).toEqual({ opened: ["a", "b", "c"], closed: [] });
});

test("keeps the most recent twenty opened chats and fifty closed tabs", () => {
  const storage = createMemoryStorage();
  const { recordOpened, closeTab } = createQuickChatTabsStore(storage).getState();
  for (let index = 1; index <= 25; index++) recordOpened("alice", "ws-a", `o${index}`);
  for (let index = 1; index <= 55; index++) closeTab("alice", "ws-a", chat(`c${index}`));
  const record = createQuickChatTabsStore(storage).getState().records["alice:ws-a"]!;
  expect(record.opened).toEqual(Array.from({ length: 20 }, (_, index) => `o${index + 6}`));
  expect(record.closed).toHaveLength(50);
  expect(record.closed[0]?.chatId).toBe("c6");
});

test("ignores a malformed saved record", () => {
  const storage = createMemoryStorage();
  storage.setItem("baton.quick-chat-tabs", JSON.stringify({ state: { records: { "alice:ws-a": { opened: "a" } } }, version: 0 }));
  expect(createQuickChatTabsStore(storage).getState().records).toEqual({});
});
