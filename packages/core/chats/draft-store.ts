import { z } from "zod";
import { createStore, type StoreApi } from "zustand/vanilla";
import type { StorageAdapter } from "../platform/storage";

export type DraftRecoveryNotice = "restored" | "merged";
export type MergeDraftResult = "restored" | "merged" | "unchanged";

export interface ChatDraftScope {
  userId: string;
  workspaceId: string;
  chatId: string;
}

export interface ApplyRecoveredDraftResult {
  applied: boolean;
  persisted: boolean;
  outcome: MergeDraftResult;
  error?: unknown;
}

export interface ChatDraftState {
  draft: string;
  issueDrafts: Readonly<Record<string, ChatIssueFields | undefined>>;
  getIssueDraft: (messageId: string) => ChatIssueFields | undefined;
  setIssueDraft: (messageId: string, patch: ChatIssueFields | null) => void;
  recoveredRunIds: readonly string[];
  recoveryNotice: DraftRecoveryNotice | undefined;
  setDraft: (body: string) => void;
  clearDraft: (options?: { purge?: boolean }) => void;
  mergeRecoveredDraft: (recoveredBody: string) => MergeDraftResult;
  applyRecoveredDraftOnce: (runId: string, recoveredBody: string) => ApplyRecoveredDraftResult;
  dismissRecoveryNotice: () => void;
  reset: () => void;
}

export type ChatDraftStore = StoreApi<ChatDraftState>;

const MAX_RECOVERED_RUN_IDS = 50;

const chatIssueFields = z.object({
  dependencies: z.string().optional(),
  title:z.string().optional(), description:z.string().optional(), projectId:z.string().optional(), assignee:z.string().optional(),
  statusKey:z.string().optional(), priority:z.enum(["none","low","medium","high","urgent"]).optional(),
  parent:z.string().optional(), labelIds:z.array(z.string()).optional(),
});
export type ChatIssueFields = z.infer<typeof chatIssueFields>;
const chatIssueDrafts = z.record(z.string(),chatIssueFields);

const persistedChatDraftSchema = z.object({
  draft: z.string(),
  recoveredRunIds: z.array(z.string()).default([]),
  recoveryNotice: z.enum(["restored", "merged"]).optional(),
});

type PersistedChatDraft = z.infer<typeof persistedChatDraftSchema>;

export function chatDraftStorageKey({ userId, workspaceId, chatId }: ChatDraftScope): string {
  return `baton:chat-draft:${userId}:${workspaceId}:${chatId}`;
}

export function mergeDraftText(currentDraft: string, recoveredBody: string): {
  text: string;
  outcome: MergeDraftResult;
} {
  if (recoveredBody.length === 0) {
    return { text: currentDraft, outcome: "unchanged" };
  }
  if (currentDraft.trim().length === 0) {
    return { text: recoveredBody, outcome: "restored" };
  }
  if (currentDraft === recoveredBody) {
    return { text: currentDraft, outcome: "unchanged" };
  }
  return { text: `${recoveredBody}\n\n${currentDraft}`, outcome: "merged" };
}

function readPersistedDraft(storage: StorageAdapter, key: string): PersistedChatDraft {
  try {
    const raw = storage.getItem(key);
    if (!raw) return { draft: "", recoveredRunIds: [] };
    const parsed = persistedChatDraftSchema.safeParse(JSON.parse(raw));
    if (!parsed.success) return { draft: "", recoveredRunIds: [] };
    return {
      draft: parsed.data.draft,
      recoveredRunIds: [...new Set(parsed.data.recoveredRunIds)].slice(-MAX_RECOVERED_RUN_IDS),
      recoveryNotice: parsed.data.recoveryNotice,
    };
  } catch {
    return { draft: "", recoveredRunIds: [] };
  }
}

function writePersistedDraft(storage: StorageAdapter, key: string, payload: PersistedChatDraft): void {
  if (payload.draft === "" && payload.recoveredRunIds.length === 0 && payload.recoveryNotice === undefined) {
    storage.removeItem(key);
    return;
  }
  storage.setItem(key, JSON.stringify({
    draft: payload.draft,
    recoveredRunIds: payload.recoveredRunIds.slice(-MAX_RECOVERED_RUN_IDS),
    ...(payload.recoveryNotice ? { recoveryNotice: payload.recoveryNotice } : {}),
  }));
}

function tryWritePersistedDraft(storage: StorageAdapter, key: string, payload: PersistedChatDraft): void {
  try {
    writePersistedDraft(storage, key, payload);
  } catch {
    // Best-effort for routine typing and cleanup; recovery ACK uses strict writePersistedDraft.
  }
}

export function createChatDraftStore(storage: StorageAdapter, scope: ChatDraftScope): ChatDraftStore {
  const key = chatDraftStorageKey(scope);
  const initial = readPersistedDraft(storage, key);
  const issueKey = key + ":issues";
  const messagePrefix = issueKey + ":";
  const pendingIssueEdits = new Map<string, ChatIssueFields | null>();
  function legacyIssueDrafts(): Record<string, ChatIssueFields> {
    const raw = storage.getItem(issueKey);
    if (raw === null) return {};
    try {
      return chatIssueDrafts.parse(JSON.parse(raw));
    } catch {
      // A damaged old index must not hide drafts already stored under individual message keys.
      return {};
    }
  }
  function readIssueDraft(id: string, fallback?: ChatIssueFields): ChatIssueFields | undefined {
    let value: ChatIssueFields | undefined;
    try {
      const raw = storage.getItem(messagePrefix + id);
      value = raw === null ? legacyIssueDrafts()[id] : chatIssueFields.nullable().parse(JSON.parse(raw)) ?? undefined;
    } catch { value = fallback; }
    const edit = pendingIssueEdits.get(id);
    if (edit === null) return undefined;
    return edit ? { ...value, ...edit } : value;
  }
  function initialIssueDrafts(): Record<string, ChatIssueFields | undefined> {
    try {
      const drafts = legacyIssueDrafts();
      for (const key of storage.keys?.(messagePrefix) ?? []) {
        const id = key.slice(messagePrefix.length);
        const value = readIssueDraft(id);
        if (value) drafts[id] = value;
        else delete drafts[id];
      }
      return drafts;
    } catch { return {}; }
  }
  function purgeIssueDrafts(known: ChatDraftState["issueDrafts"]) {
    const keys = new Set([...Object.keys(known), ...pendingIssueEdits.keys()].map((id) => messagePrefix + id));
    pendingIssueEdits.clear();
    try {
      for (const key of storage.keys?.(messagePrefix) ?? []) keys.add(key);
      storage.removeItem(issueKey);
      for (const key of keys) storage.removeItem(key);
    } catch { /* Best-effort cleanup when browser storage is unavailable. */ }
  }
  // Tracks run IDs merged in memory when durable storage write failed so retries do not duplicate text.
  const inMemoryMergedRunIds = new Set<string>();

  return createStore<ChatDraftState>()((set, get) => ({
    draft: initial.draft,
    issueDrafts: initialIssueDrafts(),
    getIssueDraft(messageId) {
      return readIssueDraft(messageId, get().issueDrafts[messageId]);
    },
    setIssueDraft(messageId, patch) {
      pendingIssueEdits.set(messageId, patch ? { ...pendingIssueEdits.get(messageId), ...patch } : null);
      const drafts = { ...get().issueDrafts };
      // Each message has its own key. An overlapping write to another tab's draft cannot restore this one.
      for (const id of pendingIssueEdits.keys()) {
        const value = readIssueDraft(id, drafts[id]);
        if (value) drafts[id] = value;
        else delete drafts[id];
        try {
          if (value) storage.setItem(messagePrefix + id, JSON.stringify(value));
          else if (storage.getItem(issueKey) !== null) storage.setItem(messagePrefix + id, "null");
          else storage.removeItem(messagePrefix + id);
          pendingIssueEdits.delete(id);
        } catch { /* Retry this unpersisted edit on the next write. */ }
      }
      set({ issueDrafts: drafts });
    },
    recoveredRunIds: initial.recoveredRunIds,
    recoveryNotice: initial.recoveryNotice,

    setDraft(body) {
      const current = get();
      if (current.draft === body) return;
      tryWritePersistedDraft(storage, key, {
        draft: body,
        recoveredRunIds: [...current.recoveredRunIds],
        recoveryNotice: current.recoveryNotice,
      });
      set({ draft: body });
    },

    clearDraft(options) {
      const current = get();
      const purge = options?.purge === true;
      const nextRecoveredRunIds = purge ? [] : [...current.recoveredRunIds];
      if (purge) inMemoryMergedRunIds.clear();
      if (purge) {
        purgeIssueDrafts(current.issueDrafts);
        set({issueDrafts:{}});
        try {
          storage.removeItem(key);
        } catch {
          // Ignore storage errors during chat cleanup.
        }
      } else {
        tryWritePersistedDraft(storage, key, {
          draft: "",
          recoveredRunIds: nextRecoveredRunIds,
          recoveryNotice: undefined,
        });
      }
      if (current.draft === "" && current.recoveryNotice === undefined && (!purge || current.recoveredRunIds.length === 0)) {
        return;
      }
      set({
        draft: "",
        recoveryNotice: undefined,
        ...(purge ? { recoveredRunIds: [] } : {}),
      });
    },

    mergeRecoveredDraft(recoveredBody) {
      const current = get();
      const { text, outcome } = mergeDraftText(current.draft, recoveredBody);
      if (outcome === "unchanged") {
        if (recoveredBody.length > 0 && current.draft === recoveredBody && !current.recoveryNotice) {
          tryWritePersistedDraft(storage, key, {
            draft: current.draft,
            recoveredRunIds: [...current.recoveredRunIds],
            recoveryNotice: "restored",
          });
          set({ recoveryNotice: "restored" });
        }
        return "unchanged";
      }
      tryWritePersistedDraft(storage, key, {
        draft: text,
        recoveredRunIds: [...current.recoveredRunIds],
        recoveryNotice: outcome,
      });
      set({ draft: text, recoveryNotice: outcome });
      return outcome;
    },

    applyRecoveredDraftOnce(runId, recoveredBody) {
      const current = get();
      if (current.recoveredRunIds.includes(runId)) {
        return { applied: false, persisted: true, outcome: "unchanged" };
      }

      const alreadyMergedInMemory = inMemoryMergedRunIds.has(runId);
      const { text, outcome } = alreadyMergedInMemory
        ? { text: current.draft, outcome: "unchanged" as const }
        : mergeDraftText(current.draft, recoveredBody);

      const nextNotice: DraftRecoveryNotice | undefined = outcome === "unchanged"
        ? (recoveredBody.length > 0 && current.draft === recoveredBody && !current.recoveryNotice
          ? "restored"
          : current.recoveryNotice)
        : outcome;
      const nextRecoveredRunIds = [...current.recoveredRunIds, runId].slice(-MAX_RECOVERED_RUN_IDS);

      // Persist synchronously BEFORE caller is allowed to ACK server recovery.
      try {
        writePersistedDraft(storage, key, {
          draft: text,
          recoveredRunIds: nextRecoveredRunIds,
          recoveryNotice: nextNotice,
        });
      } catch (error) {
        inMemoryMergedRunIds.add(runId);
        if (!alreadyMergedInMemory && (text !== current.draft || nextNotice !== current.recoveryNotice)) {
          set({ draft: text, recoveryNotice: nextNotice });
        }
        return { applied: !alreadyMergedInMemory, persisted: false, outcome, error };
      }

      inMemoryMergedRunIds.delete(runId);
      set({
        draft: text,
        recoveredRunIds: nextRecoveredRunIds,
        recoveryNotice: nextNotice,
      });
      return { applied: !alreadyMergedInMemory, persisted: true, outcome };
    },

    dismissRecoveryNotice() {
      const current = get();
      if (!current.recoveryNotice) return;
      tryWritePersistedDraft(storage, key, {
        draft: current.draft,
        recoveredRunIds: [...current.recoveredRunIds],
        recoveryNotice: undefined,
      });
      set({ recoveryNotice: undefined });
    },

    reset() {
      inMemoryMergedRunIds.clear();
      purgeIssueDrafts(get().issueDrafts);
      try {
        storage.removeItem(key);
      } catch {
        // Ignore storage errors during reset.
      }
      set({ draft: "", recoveredRunIds: [], recoveryNotice: undefined, issueDrafts:{} });
    },
  }));
}
