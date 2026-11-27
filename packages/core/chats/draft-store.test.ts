import { describe, expect, test, vi } from "vitest";
import { createMemoryStorage, type StorageAdapter } from "../platform/storage";
import { chatDraftStorageKey, createChatDraftStore, mergeDraftText } from "./draft-store";

const scope = { userId: "alice", workspaceId: "ws-1", chatId: "chat-1" };

describe("chatDraftStore", () => {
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
