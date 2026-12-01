"use client";

import {
  collectMissingParentIds,
  issueQueryOptions,
  resolveTaskFamilyId,
  taskFamilyToneIndex,
  type Issue,
} from "@baton/core";
import { useQueries, useQueryClient, type InfiniteData, type QueryKey } from "@tanstack/react-query";
import { createContext, useContext, useEffect, useMemo, useState, useSyncExternalStore, type ReactNode } from "react";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";

const MAX_ANCESTOR_HOPS = 64;

export function serializeCardSnapshot(item: Issue): string {
  const assignee = item.assignee ? `${item.assignee.type}:${item.assignee.id}` : "";
  const labels = item.labels.map(label => `${label.id}:${label.name}:${label.color}`).join("~");
  return [
    item.id,
    item.revision,
    item.statusKey,
    item.parentId ?? "",
    item.subIssueCount,
    item.subIssueDoneCount,
    item.waitingCount ?? 0,
    item.hasCancelledBlocker ? 1 : 0,
    item.priority,
    item.issueTypeKey ?? "",
    item.ownerId ?? "",
    assignee,
    labels,
    item.title,
  ].join("\u001f");
}

export interface FamilyTonePalette {
  accent: string;
  softBg: string;
  ring: string;
}

const FAMILY_PALETTE: readonly FamilyTonePalette[] = [
  { accent: "#3b82f6", softBg: "rgba(59, 130, 246, 0.10)", ring: "rgba(59, 130, 246, 0.45)" },
  { accent: "#8b5cf6", softBg: "rgba(139, 92, 246, 0.10)", ring: "rgba(139, 92, 246, 0.45)" },
  { accent: "#10b981", softBg: "rgba(16, 185, 129, 0.10)", ring: "rgba(16, 185, 129, 0.45)" },
  { accent: "#f59e0b", softBg: "rgba(245, 158, 11, 0.12)", ring: "rgba(245, 158, 11, 0.48)" },
  { accent: "#ec4899", softBg: "rgba(236, 72, 153, 0.10)", ring: "rgba(236, 72, 153, 0.45)" },
  { accent: "#06b6d4", softBg: "rgba(6, 182, 212, 0.10)", ring: "rgba(6, 182, 212, 0.45)" },
  { accent: "#f97316", softBg: "rgba(249, 115, 22, 0.11)", ring: "rgba(249, 115, 22, 0.45)" },
  { accent: "#6366f1", softBg: "rgba(99, 102, 241, 0.10)", ring: "rgba(99, 102, 241, 0.45)" },
];

export function getFamilyTone(familyId: string): FamilyTonePalette {
  return FAMILY_PALETTE[taskFamilyToneIndex(familyId, FAMILY_PALETTE.length)] ?? FAMILY_PALETTE[0]!;
}

export interface IssueFamilyContextValue {
  knownById: ReadonlyMap<string, Issue>;
  referencedRoots: ReadonlySet<string>;
  hoveredFamilyId: string | null;
  setHoveredFamilyId: (familyId: string | null) => void;
  familyIdFor: (issue: Issue) => string | null;
  directParentFor: (issue: Issue) => Issue | undefined;
}

const IssueFamilyContext = createContext<IssueFamilyContextValue | null>(null);

export function useIssueFamilyContext(): IssueFamilyContextValue | null {
  return useContext(IssueFamilyContext);
}

type IssuePageSlice = { issues: readonly Issue[] };

export function IssueFamilyProvider({
  statusKeys,
  columnQueryKey,
  children,
}: {
  statusKeys: readonly string[];
  columnQueryKey: (statusKey: string) => QueryKey;
  children: ReactNode;
}) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const client = useQueryClient();
  const cache = client.getQueryCache();
  const [hoveredFamilyId, setHoveredFamilyId] = useState<string | null>(null);

  // Primitive string snapshot guarantees referential stability for React's useSyncExternalStore.
  // Only notify on `updated`/`removed` cache events so child `useInfiniteQuery` mounts (`added`/`observerAdded`)
  // never trigger parent state updates mid-render.
  const subscribeCache = useMemo(
    () => (onStoreChange: () => void) =>
      cache.subscribe(event => {
        if (event.type === "updated" || event.type === "removed") {
          onStoreChange();
        }
      }),
    [cache],
  );

  const snapshotKey = useSyncExternalStore(
    subscribeCache,
    () => {
      const parts: string[] = [];
      for (const statusKey of statusKeys) {
        const queryKey = columnQueryKey(statusKey);
        const updatedAt = cache.find({ queryKey, exact: true })?.state.dataUpdatedAt ?? 0;
        const data = client.getQueryData<InfiniteData<IssuePageSlice>>(queryKey);
        if (!data) {
          parts.push(`${statusKey}@${updatedAt}=[]`);
          continue;
        }
        const items: string[] = [];
        for (const page of data.pages) {
          for (const item of page.issues) {
            items.push(serializeCardSnapshot(item));
          }
        }
        parts.push(`${statusKey}@${updatedAt}=[${items.join(",")}]`);
      }
      return parts.join("|");
    },
    () => "",
  );

  const loadedCards = useMemo(() => {
    void snapshotKey;
    const byId = new Map<string, Issue>();
    for (const statusKey of statusKeys) {
      const data = client.getQueryData<InfiniteData<IssuePageSlice>>(columnQueryKey(statusKey));
      if (!data) continue;
      for (const page of data.pages) {
        for (const item of page.issues) {
          byId.set(item.id, item);
        }
      }
    }
    return byId;
  }, [client, columnQueryKey, snapshotKey, statusKeys]);

  // Iteratively resolve missing parent IDs across arbitrary ancestor depths (up to MAX_ANCESTOR_HOPS).
  const [discoveredState, setDiscoveredState] = useState<{ wsId: string; ids: readonly string[] }>({
    wsId,
    ids: [],
  });
  const activeDiscoveredIds = discoveredState.wsId === wsId ? discoveredState.ids : [];

  const firstHopMissing = useMemo(
    () => collectMissingParentIds([...loadedCards.values()], loadedCards),
    [loadedCards],
  );

  const queryParentIds = useMemo(() => {
    const set = new Set<string>(firstHopMissing);
    for (const id of activeDiscoveredIds) {
      if (!loadedCards.has(id)) set.add(id);
    }
    return [...set].sort();
  }, [activeDiscoveredIds, firstHopMissing, loadedCards]);

  const parentQueries = useQueries({
    queries: queryParentIds.map(parentId => issueQueryOptions(api, wsId, parentId)),
  });

  const knownById = useMemo(() => {
    const merged = new Map<string, Issue>(loadedCards);
    for (const q of parentQueries) {
      if (q.data) {
        const existing = merged.get(q.data.id);
        if (!existing || q.data.revision >= existing.revision) {
          merged.set(q.data.id, q.data);
        }
      }
    }
    return merged;
  }, [loadedCards, parentQueries]);

  const newlyMissing = useMemo(() => {
    const requested = new Set(queryParentIds);
    const missing = new Set<string>();
    for (const card of loadedCards.values()) {
      let cursor = card.parentId;
      const visited = new Set<string>([card.id]);
      let hops = 0;
      while (cursor !== null && !visited.has(cursor) && hops < MAX_ANCESTOR_HOPS) {
        visited.add(cursor);
        hops += 1;
        const existing = knownById.get(cursor);
        if (!existing) {
          if (!requested.has(cursor)) missing.add(cursor);
          break;
        }
        cursor = existing.parentId;
      }
    }
    return [...missing].sort();
  }, [knownById, loadedCards, queryParentIds]);

  useEffect(() => {
    if (newlyMissing.length === 0) return;
    setDiscoveredState(prev => {
      const base = prev.wsId === wsId ? prev.ids : [];
      const merged = [...new Set([...base, ...queryParentIds, ...newlyMissing])].sort();
      if (prev.wsId === wsId && merged.length === base.length && merged.every((id, idx) => id === base[idx])) {
        return prev;
      }
      return { wsId, ids: merged };
    });
  }, [newlyMissing, queryParentIds, wsId]);

  const referencedRoots = useMemo(() => {
    const roots = new Set<string>();
    for (const card of knownById.values()) {
      if (card.parentId !== null) {
        const root = resolveTaskFamilyId(card, knownById);
        if (root !== null) roots.add(root);
      }
    }
    return roots;
  }, [knownById]);

  const value = useMemo<IssueFamilyContextValue>(() => ({
    knownById,
    referencedRoots,
    hoveredFamilyId,
    setHoveredFamilyId,
    familyIdFor: (issue: Issue) => resolveTaskFamilyId(issue, knownById, referencedRoots),
    directParentFor: (issue: Issue) => (issue.parentId ? knownById.get(issue.parentId) : undefined),
  }), [hoveredFamilyId, knownById, referencedRoots]);

  return (
    <IssueFamilyContext.Provider value={value}>
      {children}
    </IssueFamilyContext.Provider>
  );
}
