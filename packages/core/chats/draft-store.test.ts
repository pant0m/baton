import { describe, expect, test, vi } from "vitest";
import { createMemoryStorage, type StorageAdapter } from "../platform/storage";
import { chatDraftStorageKey, createChatDraftStore, mergeDraftText } from "./draft-store";

const scope = { userId: "alice", workspaceId: "ws-1", chatId: "chat-1" };

describe("chatDraftStore", () => {
  test("publication edits survive switching surfaces, stay private and are purged with their chat", () => {
    const storage=createMemoryStorage();
    const drawer=createChatDraftStore(storage,scope);
    drawer.getState().setIssueDraft("message", {title:"edited",description:"public excerpt",projectId:"alpha",assignee:"member:alice"});
    const full=createChatDraftStore(storage,scope);
    expect(full.getState().issueDrafts.message).toEqual(drawer.getState().issueDrafts.message);
    expect(createChatDraftStore(storage,{...scope,userId:"other"}).getState().issueDrafts.message).toBeUndefined();
    full.getState().clearDraft({purge:true});
    expect(createChatDraftStore(storage,scope).getState().issueDrafts).toEqual({});
  });
  test("a stale tab cannot restore a published draft when editing another message", () => {
    const storage = createMemoryStorage();
    const first = createChatDraftStore(storage, scope);
    first.getState().setIssueDraft("published", { title: "Published title" });
    const second = createChatDraftStore(storage, scope);
    first.getState().setIssueDraft("published", null);
    expect(second.getState().getIssueDraft("published")).toBeUndefined();
    second.getState().setIssueDraft("other", { title: "Second message" });
    first.getState().setIssueDraft("other", { description: "Edited in the first tab" });
    expect(second.getState().getIssueDraft("other")).toEqual({ title: "Second message", description: "Edited in the first tab" });
    expect(createChatDraftStore(storage, scope).getState().issueDrafts.published).toBeUndefined();
  });

  test("unpersisted fields survive a storage error and merge with subsequent edits from another tab", () => {
    const shared = createMemoryStorage();
    let full = true;
    const tab = createChatDraftStore({ ...shared, setItem(key, value) {
      if (full) throw new Error("quota");
      shared.setItem(key, value);
    } }, scope);
    tab.getState().setIssueDraft("one", { title: "Unsaved title" });
    expect(tab.getState().getIssueDraft("one")?.title).toBe("Unsaved title");
    const other = createChatDraftStore(shared, scope);
    other.getState().setIssueDraft("one", { description: "Shared description" });
    full = false;
    tab.getState().setIssueDraft("two", { title: "Another draft" });
    expect(other.getState().getIssueDraft("one")).toEqual({ title: "Unsaved title", description: "Shared description" });
  });

  test("overlapping writes to different messages cannot reinstate a legacy draft deleted in another tab", () => {
    const shared = createMemoryStorage();
    const legacyKey = chatDraftStorageKey(scope) + ":issues";
    shared.setItem(legacyKey, JSON.stringify({ published: { title: "Old-format draft" } }));
    const publisher = createChatDraftStore(shared, scope);
    let interleave = true;
    const editor = createChatDraftStore({ ...shared, setItem(key, value) {
      if (interleave) {
        interleave = false;
        publisher.getState().setIssueDraft("published", null);
      }
      shared.setItem(key, value);
    } }, scope);
    expect(editor.getState().getIssueDraft("published")?.title).toBe("Old-format draft");
    editor.getState().setIssueDraft("next", { title: "Fresh draft" });
    const restored = createChatDraftStore(shared, scope);
    expect(restored.getState().issueDrafts).toEqual({ next: { title: "Fresh draft" } });
    publisher.getState().clearDraft({ purge: true });
    expect(shared.keys?.(legacyKey)).toEqual([]);
  });

  test("clearing a draft with a damaged legacy index survives reload and later recovery of the index", () => {
    const storage = createMemoryStorage();
    const legacyKey = chatDraftStorageKey(scope) + ":issues";
    const writer = createChatDraftStore(storage, scope);
    writer.getState().setIssueDraft("published", { title: "Old report" });
    writer.getState().setIssueDraft("next", { title: "Next draft" });
    storage.setItem(legacyKey, "{broken");
    const editor = createChatDraftStore(storage, scope);
    expect(editor.getState().issueDrafts.next?.title).toBe("Next draft");
    editor.getState().setIssueDraft("published", null);
    storage.setItem(legacyKey, JSON.stringify({ published: { title: "Restored old backup" } }));
    const reloaded = createChatDraftStore(storage, scope);
    expect(reloaded.getState().getIssueDraft("published")).toBeUndefined();
    expect(reloaded.getState().getIssueDraft("next")).toEqual({ title: "Next draft" });
  });

  test("mergeDraftText sets draft when empty, merges when non-empty, and avoids duplicates", () => {
    expect(mergeDraftText("", "初始问题")).toEqual({ text: "初始问题", outcome: "restored" });
    expect(mergeDraftText("我刚写的新草稿", "被停止的旧消息")).toEqual({
      text: "被停止的旧消息\n\n我刚写的新草稿",
      outcome: "merged",
    });
    expect(mergeDraftText("初始问题", "初始问题")).toEqual({ text: "初始问题", outcome: "unchanged" });
    expect(mergeDraftText("已有草稿", "")).toEqual({ text: "已有草稿", outcome: "unchanged" });
  });

  test("persists merged draft and recovered runId synchronously under owner/workspace/chat key and survives fresh store reload", () => {
    const storage = createMemoryStorage();
    const store = createChatDraftStore(storage, scope);

    store.getState().setDraft("我新补充的想法");
    const result = store.getState().applyRecoveredDraftOnce("run-stop", "原始未开始的问题");

    expect(result).toEqual({ applied: true, persisted: true, outcome: "merged" });
    const key = chatDraftStorageKey(scope);
    expect(key).toBe("baton:chat-draft:alice:ws-1:chat-1");
    expect(JSON.parse(storage.getItem(key) ?? "{}")).toEqual({
      draft: "原始未开始的问题\n\n我新补充的想法",
      recoveredRunIds: ["run-stop"],
      recoveryNotice: "merged",
    });

    // Simulate full page reload after server ACK cleared pending_draft_recovery.
    const reloaded = createChatDraftStore(storage, scope);
    expect(reloaded.getState().draft).toBe("原始未开始的问题\n\n我新补充的想法");
    expect(reloaded.getState().recoveredRunIds).toEqual(["run-stop"]);
    expect(reloaded.getState().recoveryNotice).toBe("merged");

    // Re-applying the same runId after reload is a no-op and never duplicates text.
    expect(reloaded.getState().applyRecoveredDraftOnce("run-stop", "原始未开始的问题")).toEqual({
      applied: false,
      persisted: true,
      outcome: "unchanged",
    });
    expect(reloaded.getState().draft).toBe("原始未开始的问题\n\n我新补充的想法");

    // Different owner, workspace, or chat never reads this entry.
    expect(createChatDraftStore(storage, { ...scope, userId: "bob" }).getState().draft).toBe("");
    expect(createChatDraftStore(storage, { ...scope, workspaceId: "ws-2" }).getState().draft).toBe("");
    expect(createChatDraftStore(storage, { ...scope, chatId: "chat-2" }).getState().draft).toBe("");
  });

  test("reports persisted=false without marking runId persisted when storage throws", () => {
    const failingStorage: StorageAdapter = {
      getItem: () => null,
      setItem: vi.fn(() => { throw new Error("QuotaExceededError"); }),
      removeItem: vi.fn(),
    };
    const store = createChatDraftStore(failingStorage, scope);
    store.getState().setDraft("新草稿");

    const first = store.getState().applyRecoveredDraftOnce("run-fail", "旧消息");
    expect(first.persisted).toBe(false);
    expect(first.applied).toBe(true);
    expect(first.outcome).toBe("merged");
    expect(store.getState().draft).toBe("旧消息\n\n新草稿");
    expect(store.getState().recoveredRunIds).toEqual([]);

    // Retrying while still failing does not double-merge the same runId in memory.
    const second = store.getState().applyRecoveredDraftOnce("run-fail", "旧消息");
    expect(second.persisted).toBe(false);
    expect(second.applied).toBe(false);
    expect(store.getState().draft).toBe("旧消息\n\n新草稿");
  });

  test("clearDraft with purge removes storage entry completely", () => {
    const storage = createMemoryStorage();
    const store = createChatDraftStore(storage, scope);
    store.getState().applyRecoveredDraftOnce("run-1", "保留内容");
    expect(storage.getItem(chatDraftStorageKey(scope))).not.toBeNull();

    store.getState().clearDraft({ purge: true });
    expect(storage.getItem(chatDraftStorageKey(scope))).toBeNull();
    expect(createChatDraftStore(storage, scope).getState().draft).toBe("");
  });
});
