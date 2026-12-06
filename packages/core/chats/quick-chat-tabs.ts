import { z } from "zod";
import { createJSONStorage, persist } from "zustand/middleware";
import { createStore } from "zustand/vanilla";
import type { StorageAdapter } from "../platform/storage";

const maxOpened = 20;
const maxClosed = 50;

/** The chat list fields that decide whether a chat gets a tab in the bottom bar. */
export interface QuickChatTabChat {
  id: string;
  updatedAt: string;
  running: boolean;
  unread: boolean;
  archivedAt: string | null;
}

const closedTabSchema = z.object({
  chatId: z.string().min(1),
  updatedAt: z.string(),
  running: z.boolean(),
  unread: z.boolean(),
});
export type QuickChatClosedTab = z.infer<typeof closedTabSchema>;

const recordSchema = z.object({
  opened: z.array(z.string().min(1)).max(maxOpened),
  closed: z.array(closedTabSchema).max(maxClosed),
});
export type QuickChatTabRecord = z.infer<typeof recordSchema>;

const persistedSchema = z.object({ records: z.record(z.string(), recordSchema) });

function isNews(chat: QuickChatTabChat, closed: QuickChatClosedTab) {
  if (Date.parse(chat.updatedAt) > Date.parse(closed.updatedAt)) return true;
  const changed = chat.running !== closed.running || chat.unread !== closed.unread;
  // A chat read elsewhere also changes, but only a reply in progress or a new unread one brings the tab back.
  return changed && (chat.running || chat.unread);
}

export function selectQuickChatTabs<T extends QuickChatTabChat>({ chats, record, activeChatId, capacity }: {
  chats: readonly T[];
  record: QuickChatTabRecord;
  activeChatId?: string;
  /** Tabs that fit beside the bar's buttons; leave undefined before the bar is measured. */
  capacity?: number;
}): { visible: T[]; overflow: T[]; revived: string[] } {
  const live = new Map(chats.filter(chat => chat.archivedAt === null).map(chat => [chat.id, chat]));
  const revived: string[] = [];
  const hidden = new Set<string>();
  for (const closed of record.closed) {
    const chat = live.get(closed.chatId);
    if (!chat) continue;
    if (isNews(chat, closed)) revived.push(chat.id);
    else hidden.add(chat.id);
  }
  const ordered: T[] = [];
  const seen = new Set<string>();
  const add = (chat: T | undefined) => {
    if (!chat || seen.has(chat.id) || hidden.has(chat.id)) return;
    seen.add(chat.id);
    ordered.push(chat);
  };
  for (const id of record.opened) add(live.get(id));
  for (const chat of live.values()) if (chat.running || chat.unread || revived.includes(chat.id)) add(chat);

  if (capacity === undefined || ordered.length <= capacity) return { visible: ordered, overflow: [], revived };
  const visible = ordered.slice(0, capacity);
  const overflow = ordered.slice(capacity);
  const activeIndex = overflow.findIndex(chat => chat.id === activeChatId);
  if (capacity > 0 && activeIndex >= 0) {
    const [active] = overflow.splice(activeIndex, 1);
    const displaced = visible.pop();
    visible.push(active!);
    overflow.unshift(displaced!);
  }
  return { visible, overflow, revived };
}

type QuickChatTabsState = z.infer<typeof persistedSchema> & {
  recordOpened(userId: string, workspaceId: string, chatId: string): void;
  closeTab(userId: string, workspaceId: string, chat: QuickChatTabChat): void;
  restoreTabs(userId: string, workspaceId: string, chatIds: readonly string[]): void;
};

const emptyRecord: QuickChatTabRecord = { opened: [], closed: [] };

/** Which quick chats the member opened in the drawer and which tabs they closed, kept on this device only. */
export function createQuickChatTabsStore(storage: StorageAdapter) {
  return createStore<QuickChatTabsState>()(persist(
    (set, get) => {
      function update(userId: string, workspaceId: string, change: (record: QuickChatTabRecord) => QuickChatTabRecord) {
        const key = `${userId}:${workspaceId}`;
        const current = get().records[key] ?? emptyRecord;
        const next = change(current);
        if (next !== current) set(state => ({ records: { ...state.records, [key]: next } }));
      }
      return {
        records: {},
        recordOpened(userId, workspaceId, chatId) {
          update(userId, workspaceId, record => {
            const wasClosed = record.closed.some(closed => closed.chatId === chatId);
            if (record.opened.includes(chatId) && !wasClosed) return record;
            return {
              opened: record.opened.includes(chatId) ? record.opened : [...record.opened, chatId].slice(-maxOpened),
              closed: record.closed.filter(closed => closed.chatId !== chatId),
            };
          });
        },
        closeTab(userId, workspaceId, { id, updatedAt, running, unread }) {
          update(userId, workspaceId, record => ({
            opened: record.opened.filter(chatId => chatId !== id),
            closed: [...record.closed.filter(closed => closed.chatId !== id), { chatId: id, updatedAt, running, unread }]
              .slice(-maxClosed),
          }));
        },
        restoreTabs(userId, workspaceId, chatIds) {
          update(userId, workspaceId, record => {
            const restored = record.closed.filter(closed => chatIds.includes(closed.chatId)).map(closed => closed.chatId);
            if (!restored.length) return record;
            return {
              opened: [...record.opened.filter(chatId => !restored.includes(chatId)), ...restored].slice(-maxOpened),
              closed: record.closed.filter(closed => !restored.includes(closed.chatId)),
            };
          });
        },
      };
    },
    {
      name: "baton.quick-chat-tabs",
      storage: createJSONStorage(() => storage),
      partialize: ({ records }) => ({ records }),
      merge: (persisted, current) => {
        const parsed = persistedSchema.safeParse(persisted);
        return parsed.success ? { ...current, ...parsed.data } : current;
      },
    },
  ));
}
