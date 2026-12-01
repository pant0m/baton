import { createJSONStorage, persist } from "zustand/middleware";
import { z } from "zod";
import { createStore } from "zustand/vanilla";
import { ACTOR_KINDS, encodeActorKey, type ActorKind } from "../actors/index";
import type { StorageAdapter } from "../platform/storage";

export const ASSIGNEE_PICKS_STORAGE_KEY = "baton.assignee-picks";
export const MAX_ASSIGNEE_PICK_SCOPES = 20;
export const MAX_ASSIGNEE_PICKS_PER_SCOPE = 100;

export type AssigneePick = {
  type: ActorKind;
  id: string;
};

export type AssigneePicksState = {
  scopes: Readonly<Record<string, readonly AssigneePick[]>>;
  recordPick(userId: string, workspaceId: string, pick: AssigneePick): void;
  getPicks(userId: string, workspaceId: string): readonly AssigneePick[];
  getRankedPicks(userId: string, workspaceId: string): AssigneePick[];
};

const EMPTY_PICKS: readonly AssigneePick[] = [];

const storedPickSchema = z.object({
  type: z.enum(ACTOR_KINDS),
  id: z.string(),
});

export function assigneePickScopeKey(userId: string, workspaceId: string): string {
  return `${userId.trim()}:${workspaceId.trim()}`;
}

function isValidPickType(value: string): value is ActorKind {
  return (ACTOR_KINDS as readonly string[]).includes(value);
}

/**
 * Deduplicates chronological assignee picks by `${type}:${id}`, sorting by total pick frequency
 * descending and breaking ties by most-recent pick descending.
 */
export function rankAssigneePicks(picks: readonly AssigneePick[]): AssigneePick[] {
  const stats = new Map<string, { pick: AssigneePick; count: number; lastIndex: number }>();
  picks.forEach((raw, index) => {
    const id = raw.id.trim();
    if (!id || !isValidPickType(raw.type)) return;
    const key = encodeActorKey(raw.type, id);
    const existing = stats.get(key);
    if (existing) {
      existing.count += 1;
      existing.lastIndex = index;
    } else {
      stats.set(key, { pick: { type: raw.type, id }, count: 1, lastIndex: index });
    }
  });
  return [...stats.values()]
    .sort((left, right) => right.count - left.count || right.lastIndex - left.lastIndex)
    .map(entry => entry.pick);
}

function sanitizeStoredScopes(raw: unknown): Record<string, readonly AssigneePick[]> {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return {};
  const entries: [string, readonly AssigneePick[]][] = [];
  for (const [scopeKey, value] of Object.entries(raw)) {
    if (!scopeKey || scopeKey === "__proto__" || scopeKey === "constructor" || scopeKey === "prototype") continue;
    const sepIndex = scopeKey.indexOf(":");
    if (sepIndex <= 0 || sepIndex >= scopeKey.length - 1) continue;
    if (!Array.isArray(value)) continue;
    const validPicks: AssigneePick[] = [];
    for (const candidate of value) {
      const parsed = storedPickSchema.safeParse(candidate);
      if (!parsed.success) continue;
      const trimmedId = parsed.data.id.trim();
      if (!trimmedId) continue;
      validPicks.push({ type: parsed.data.type, id: trimmedId });
    }
    if (validPicks.length > 0) {
      entries.push([scopeKey, validPicks.slice(-MAX_ASSIGNEE_PICKS_PER_SCOPE)]);
    }
  }
  return Object.fromEntries(entries.slice(-MAX_ASSIGNEE_PICK_SCOPES));
}

export function createAssigneePicksStore(storage: StorageAdapter) {
  return createStore<AssigneePicksState>()(
    persist(
      (set, get) => ({
        scopes: {},
        recordPick: (userId, workspaceId, pick) => {
          const uid = userId.trim();
          const wsId = workspaceId.trim();
          const pickId = pick.id.trim();
          if (!uid || !wsId || !pickId || !isValidPickType(pick.type)) return;
          const scopeKey = `${uid}:${wsId}`;
          const normalized: AssigneePick = { type: pick.type, id: pickId };
          set(state => {
            const existingPicks = Object.hasOwn(state.scopes, scopeKey) ? (state.scopes[scopeKey] ?? EMPTY_PICKS) : EMPTY_PICKS;
            const nextPicks = [...existingPicks, normalized].slice(-MAX_ASSIGNEE_PICKS_PER_SCOPE);
            const entries = Object.entries(state.scopes).filter(([key]) => key !== scopeKey);
            entries.push([scopeKey, nextPicks]);
            const bounded = entries.slice(-MAX_ASSIGNEE_PICK_SCOPES);
            return { scopes: Object.fromEntries(bounded) };
          });
        },
        getPicks: (userId, workspaceId) => {
          const uid = userId.trim();
          const wsId = workspaceId.trim();
          if (!uid || !wsId) return EMPTY_PICKS;
          const scopeKey = `${uid}:${wsId}`;
          const { scopes } = get();
          return Object.hasOwn(scopes, scopeKey) ? (scopes[scopeKey] ?? EMPTY_PICKS) : EMPTY_PICKS;
        },
        getRankedPicks: (userId, workspaceId) => rankAssigneePicks(get().getPicks(userId, workspaceId)),
      }),
      {
        name: ASSIGNEE_PICKS_STORAGE_KEY,
        storage: createJSONStorage(() => storage),
        partialize: ({ scopes }) => ({ scopes }),
        merge: (stored, current) => {
          if (!stored || typeof stored !== "object") return current;
          const rawScopes = (stored as { scopes?: unknown }).scopes;
          return {
            ...current,
            scopes: sanitizeStoredScopes(rawScopes),
          };
        },
      },
    ),
  );
}
