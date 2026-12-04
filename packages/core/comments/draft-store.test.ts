import { expect, test } from "vitest";
import { createMemoryStorage } from "../platform/storage";
import { commentDraftKey, createCommentDraftStore } from "./draft-store";

test("comment draft store persists top-level and reply drafts per member and workspace", () => {
  const storage = createMemoryStorage();
  const store = createCommentDraftStore(storage, { workspaceId: "ws-1", userId: "alice" });
  const topKey = commentDraftKey("issue-1");
  const replyKey = commentDraftKey("issue-1", "comment-9");

  expect(store.getState().getDraft(topKey)).toBe("");
  store.getState().setDraft(topKey, "Investigate staging latency");
  store.getState().setDraft(replyKey, "Confirmed in logs");

  const reloaded = createCommentDraftStore(storage, { workspaceId: "ws-1", userId: "alice" });
  expect(reloaded.getState().getDraft(topKey)).toBe("Investigate staging latency");
  expect(reloaded.getState().getDraft(replyKey)).toBe("Confirmed in logs");

  // Other members and workspaces stay isolated.
  expect(createCommentDraftStore(storage, { workspaceId: "ws-1", userId: "bob" }).getState().getDraft(topKey)).toBe("");
  expect(createCommentDraftStore(storage, { workspaceId: "ws-2", userId: "alice" }).getState().getDraft(topKey)).toBe("");

  reloaded.getState().clearDraft(topKey);
  expect(reloaded.getState().getDraft(topKey)).toBe("");
  expect(createCommentDraftStore(storage, { workspaceId: "ws-1", userId: "alice" }).getState().getDraft(topKey)).toBe("");
  expect(createCommentDraftStore(storage, { workspaceId: "ws-1", userId: "alice" }).getState().getDraft(replyKey)).toBe("Confirmed in logs");
});

test("comment draft store removes empty drafts, tolerates corrupt storage, and evicts oldest entries past capacity", () => {
  const storage = createMemoryStorage();
  storage.setItem("baton:comment-drafts:alice:ws-1", "{bad-json");

  const store = createCommentDraftStore(storage, { workspaceId: "ws-1", userId: "alice" });
  expect(store.getState().drafts).toEqual({});

  const key = commentDraftKey("issue-1");
  store.getState().setDraft(key, "Draft");
  store.getState().setDraft(key, "");
  expect(store.getState().drafts).toEqual({});
  expect(storage.getItem("baton:comment-drafts:alice:ws-1")).toBeNull();

  for (let i = 0; i < 110; i++) {
    store.getState().setDraft(commentDraftKey(`issue-${i}`), `Draft ${i}`);
  }
  const keys = Object.keys(store.getState().drafts);
  expect(keys.length).toBeLessThanOrEqual(100);
  expect(store.getState().getDraft(commentDraftKey("issue-109"))).toBe("Draft 109");
  expect(store.getState().getDraft(commentDraftKey("issue-0"))).toBe("");
});
