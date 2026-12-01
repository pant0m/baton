"use client";

import {
  collectMissingParentIds,
  issueQueryOptions,
  resolveTaskFamilyId,
  taskFamilyToneIndex,
  type Issue,
} from "@baton/core";
import { useQueries, useQueryClient, type InfiniteData, type QueryKey } from "@tanstack/react-query";
import { createContext, useContext, useMemo, useState, useSyncExternalStore, type ReactNode } from "react";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";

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
        const data = client.getQueryData<InfiniteData<IssuePageSlice>>(columnQueryKey(statusKey));
        if (!data) continue;
        for (const page of data.pages) {
          for (const item of page.issues) {
            parts.push(`${item.id}:${item.revision}:${item.statusKey}:${item.parentId ?? ""}:${item.subIssueCount}`);
          }
        }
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

  // Iteratively resolve missing parent IDs (supports 2-level and deeper hierarchies).
  const firstHopMissing = useMemo(
    () => collectMissingParentIds([...loadedCards.values()], loadedCards),
    [loadedCards],
  );
  const firstHopQueries = useQueries({
    queries: firstHopMissing.map(parentId => issueQueryOptions(api, wsId, parentId)),
  });

  const withFirstHop = useMemo(() => {
    const merged = new Map<string, Issue>(loadedCards);
    for (const q of firstHopQueries) {
      if (q.data) merged.set(q.data.id, q.data);
    }
    return merged;
  }, [firstHopQueries, loadedCards]);

  const secondHopMissing = useMemo(
    () => collectMissingParentIds([...loadedCards.values()], withFirstHop),
    [loadedCards, withFirstHop],
  );
  const secondHopQueries = useQueries({
    queries: secondHopMissing.map(parentId => issueQueryOptions(api, wsId, parentId)),
  });

  const knownById = useMemo(() => {
    const merged = new Map<string, Issue>(withFirstHop);
    for (const q of secondHopQueries) {
      if (q.data) merged.set(q.data.id, q.data);
    }
    return merged;
  }, [secondHopQueries, withFirstHop]);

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
