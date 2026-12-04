import { z } from "zod";
import { createStore, type StoreApi } from "zustand/vanilla";
import type { StorageAdapter } from "../platform/storage";

export interface CommentDraftScope {
  userId: string;
  workspaceId: string;
}

export interface CommentDraftState {
  drafts: Readonly<Record<string, string>>;
  getDraft: (key: string) => string;
  setDraft: (key: string, body: string) => void;
  clearDraft: (key: string) => void;
}

export type CommentDraftStore = StoreApi<CommentDraftState>;

const MAX_COMMENT_DRAFTS = 100;
const persistedDraftsSchema = z.record(z.string(), z.string());

export function commentDraftStorageKey({ userId, workspaceId }: CommentDraftScope): string {
  return `baton:comment-drafts:${userId}:${workspaceId}`;
}

export function commentDraftKey(issueId: string, replyToId?: string): string {
  return replyToId ? `reply:${issueId}:${replyToId}` : `new:${issueId}`;
}

function readDrafts(storage: StorageAdapter, key: string): Record<string, string> {
  try {
    const raw = storage.getItem(key);
    if (!raw) return {};
    const parsed = persistedDraftsSchema.safeParse(JSON.parse(raw));
    if (!parsed.success) return {};
    const entries = Object.entries(parsed.data).filter(([, value]) => value.length > 0);
    return Object.fromEntries(entries.slice(-MAX_COMMENT_DRAFTS));
  } catch {
    return {};
  }
}

function writeDrafts(storage: StorageAdapter, key: string, drafts: Readonly<Record<string, string>>): void {
  try {
    const entries = Object.entries(drafts);
    if (entries.length === 0) {
      storage.removeItem(key);
      return;
    }
    storage.setItem(key, JSON.stringify(drafts));
  } catch {
    // Best-effort persistence when browser storage is unavailable or full.
  }
}

function withEntry(
  current: Readonly<Record<string, string>>,
  draftKey: string,
  body: string,
): Record<string, string> {
  const entries = Object.entries(current).filter(([k]) => k !== draftKey);
  if (body.length > 0) entries.push([draftKey, body]);
  return Object.fromEntries(entries.slice(-MAX_COMMENT_DRAFTS));
}

export function createCommentDraftStore(
  storage: StorageAdapter,
  scope: CommentDraftScope,
): CommentDraftStore {
  const storageKey = commentDraftStorageKey(scope);
  return createStore<CommentDraftState>()((set, get) => ({
    drafts: readDrafts(storage, storageKey),
    getDraft(key) {
      const { drafts } = get();
      return Object.hasOwn(drafts, key) ? (drafts[key] ?? "") : "";
    },
    setDraft(key, body) {
      const current = get().drafts;
      const existing = Object.hasOwn(current, key) ? current[key] : undefined;
      if ((body.length === 0 && existing === undefined) || existing === body) return;
      const next = withEntry(current, key, body);
      writeDrafts(storage, storageKey, next);
      set({ drafts: next });
    },
    clearDraft(key) {
      const current = get().drafts;
      if (!Object.hasOwn(current, key)) return;
      const next = withEntry(current, key, "");
      writeDrafts(storage, storageKey, next);
      set({ drafts: next });
    },
  }));
}
