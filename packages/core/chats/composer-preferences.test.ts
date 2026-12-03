import { expect, test } from "vitest";
import { createMemoryStorage } from "../platform/storage";
import { createChatComposerPreferencesStore } from "./composer-preferences";

test("persists only the eight most recent distinct page references per user and workspace", () => {
  const storage = createMemoryStorage();
  const { recordVisit } = createChatComposerPreferencesStore(storage).getState();
  for (let index = 1; index <= 9; index++) {
    const issue = { type: "issue" as const, id: String(index), title: "A server title" };
    recordVisit("alice", "ws-a", issue);
  }
  recordVisit("alice", "ws-a", { type: "issue", id: "3" });
  recordVisit("alice", "ws-a", { type: "project", id: "3" });
  recordVisit("alice", "ws-b", { type: "project", id: "other" });

  const restored = createChatComposerPreferencesStore(storage).getState();
  expect(restored.visits["alice:ws-a"]).toEqual([
    { type: "project", id: "3" },
    ...["3", "9", "8", "7", "6", "5", "4"].map(id => ({ type: "issue", id })),
  ]);
  expect(restored.visits["alice:ws-b"]).toEqual([{ type: "project", id: "other" }]);
  expect(restored.visits["bob:ws-a"]).toBeUndefined();
  for (const key of storage.keys?.("") ?? []) {
    expect(storage.getItem(key)).not.toContain("A server title");
  }
});

test("restores each user's last explicit busy destination", () => {
  const storage = createMemoryStorage();
  const store = createChatComposerPreferencesStore(storage);
  store.getState().setBusyMode("alice", "queue");
  store.getState().setBusyMode("bob", "steer");

  const restored = createChatComposerPreferencesStore(storage).getState();
  expect(restored.busyModes).toEqual({ alice: "queue", bob: "steer" });
});
