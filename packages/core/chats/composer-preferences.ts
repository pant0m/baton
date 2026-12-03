import { z } from "zod";
import { createJSONStorage, persist } from "zustand/middleware";
import { createStore } from "zustand/vanilla";
import type { StorageAdapter } from "../platform/storage";
import type { ChatBusyAction } from "./schema";

const maxRecentPages = 8;
const pageRefSchema = z.object({ type: z.enum(["issue", "project"]), id: z.string().min(1) });
export type WorkPageRef = z.infer<typeof pageRefSchema>;

const preferencesSchema = z.object({
  visits: z.record(z.string(), z.array(pageRefSchema).max(maxRecentPages)),
  busyModes: z.record(z.string(), z.enum(["steer", "queue"])),
});

type ComposerPreferencesState = z.infer<typeof preferencesSchema> & {
  recordVisit(userId: string, workspaceId: string, page: WorkPageRef): void;
  setBusyMode(userId: string, mode: ChatBusyAction): void;
};

export function createChatComposerPreferencesStore(storage: StorageAdapter) {
  return createStore<ComposerPreferencesState>()(persist(
    (set, get) => ({
      visits: {},
      busyModes: {},
      recordVisit(userId, workspaceId, { type, id }) {
        const key = `${userId}:${workspaceId}`;
        const visits = get().visits[key] ?? [];
        if (visits[0]?.type === type && visits[0].id === id) return;
        const remaining = visits.filter(visit => visit.type !== type || visit.id !== id);
        set(state => ({
          visits: { ...state.visits, [key]: [{ type, id }, ...remaining].slice(0, maxRecentPages) },
        }));
      },
      setBusyMode(userId, mode) {
        set(state => ({ busyModes: { ...state.busyModes, [userId]: mode } }));
      },
    }),
    {
      name: "baton.chat-composer-preferences",
      storage: createJSONStorage(() => storage),
      partialize: ({ visits, busyModes }) => ({ visits, busyModes }),
      merge: (persisted, current) => {
        const parsed = preferencesSchema.safeParse(persisted);
        return parsed.success ? { ...current, ...parsed.data } : current;
      },
    },
  ));
}
