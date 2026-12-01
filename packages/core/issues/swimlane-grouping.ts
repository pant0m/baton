import type { Issue } from "./schema";

export interface IssueFamilyNode {
  id: string;
  parentId: string | null;
  subIssueCount: number;
}

export interface ParentSwimlaneGroup<TIssue extends Issue = Issue> {
  /** Stable DOM/React key (`parent:<rootId>` or `standalone`). */
  id: string;
  kind: "parent" | "standalone";
  /** Root family issue ID (`null` for the standalone lane). */
  familyId: string | null;
  /** Resolved root parent issue when loaded or fetched. */
  parent?: TIssue;
  /** Cards grouped into each visible status column, preserving intra-column ordering. */
  cardsByStatus: Readonly<Record<string, readonly TIssue[]>>;
  /** Total visible cards across all displayed status columns in this swimlane. */
  totalCards: number;
}

/**
 * Walks `parentId` links up through `knownById` (cycle-safe) to resolve the
 * top-level task family root ID.
 *
 * - An issue with `parentId !== null` resolves to its highest known ancestor ID
 *   (or its immediate `parentId` when that parent is not yet in `knownById`).
 * - A root issue (`parentId === null`) resolves to `issue.id` when it has
 *   `subIssueCount > 0` or is referenced as an ancestor by `familyRootIds`;
 *   otherwise `null` (standalone issue).
 */
export function resolveTaskFamilyId(
  issue: IssueFamilyNode,
  knownById: ReadonlyMap<string, IssueFamilyNode>,
  activeFamilyRoots?: ReadonlySet<string>,
): string | null {
  if (issue.parentId === null) {
    if (issue.subIssueCount > 0 || activeFamilyRoots?.has(issue.id)) {
      return issue.id;
    }
    return null;
  }

  let currentId: string = issue.parentId;
  const visited = new Set<string>([issue.id]);
  while (!visited.has(currentId)) {
    visited.add(currentId);
    const parent = knownById.get(currentId);
    if (!parent || parent.parentId === null) {
      return currentId;
    }
    currentId = parent.parentId;
  }
  return currentId;
}

/**
 * Deterministic palette index (`0..paletteSize - 1`) derived from `familyId`
 * via FNV-1a 32-bit hashing so the same task family renders with an identical
 * lineage accent across Board, Swimlane, and List views.
 */
export function taskFamilyToneIndex(familyId: string, paletteSize = 8): number {
  const safeSize = Math.max(1, Math.trunc(paletteSize));
  let hash = 0x811c9dc5;
  for (let i = 0; i < familyId.length; i += 1) {
    hash ^= familyId.charCodeAt(i);
    hash = Math.imul(hash, 0x01000193);
  }
  return (hash >>> 0) % safeSize;
}

/**
 * Collects unique `parentId` values referenced by `cards` (and any already-known
 * intermediate parents in `knownById`) that are not yet present in `knownById`.
 */
export function collectMissingParentIds(
  cards: readonly IssueFamilyNode[],
  knownById: ReadonlyMap<string, IssueFamilyNode>,
): string[] {
  const missing = new Set<string>();
  const inspected = new Set<string>();

  const trace = (node: IssueFamilyNode) => {
    let cursor = node.parentId;
    const path = new Set<string>([node.id]);
    while (cursor !== null && !path.has(cursor)) {
      path.add(cursor);
      if (inspected.has(cursor)) break;
      const existing = knownById.get(cursor);
      if (!existing) {
        missing.add(cursor);
        break;
      }
      inspected.add(cursor);
      cursor = existing.parentId;
    }
  };

  for (const card of cards) {
    trace(card);
  }
  for (const known of knownById.values()) {
    trace(known);
  }

  return [...missing].sort();
}

export interface BuildParentSwimlanesInput<TIssue extends Issue = Issue> {
  statusKeys: readonly string[];
  cardsByStatus: Readonly<Record<string, readonly TIssue[] | undefined>>;
  knownById: ReadonlyMap<string, TIssue>;
}

/**
 * Groups board column cards into horizontal Parent-Task Swimlanes across `statusKeys`.
 *
 * - Every multi-issue family (or parent issue with `subIssueCount > 0`) forms one
 *   horizontal `parent` swimlane spanning all `statusKeys`.
 * - Within each `(swimlane, statusKey)` cell, if the root parent card itself is in
 *   that status column, it appears first followed by its descendants in column order.
 * - Standalone issues (`familyId === null`) are placed in a single `standalone`
 *   swimlane at the bottom when any standalone cards exist (or when the board is empty).
 */
export function buildParentSwimlanes<TIssue extends Issue = Issue>({
  statusKeys,
  cardsByStatus,
  knownById,
}: BuildParentSwimlanesInput<TIssue>): ParentSwimlaneGroup<TIssue>[] {
  const mergedKnown = new Map<string, TIssue>(knownById);
  const allVisibleCards: TIssue[] = [];
  const seenVisibleIds = new Set<string>();

  for (const statusKey of statusKeys) {
    const columnCards = cardsByStatus[statusKey] ?? [];
    for (const card of columnCards) {
      if (!mergedKnown.has(card.id)) {
        mergedKnown.set(card.id, card);
      }
      if (!seenVisibleIds.has(card.id)) {
        seenVisibleIds.add(card.id);
        allVisibleCards.push(card);
      }
    }
  }

  // First pass: identify all root IDs referenced by any descendant so a root card
  // with a stale `subIssueCount === 0` in cache still joins its children's lane.
  const referencedRoots = new Set<string>();
  for (const card of allVisibleCards) {
    if (card.parentId !== null) {
      const rootId = resolveTaskFamilyId(card, mergedKnown);
      if (rootId !== null) referencedRoots.add(rootId);
    }
  }

  const familyOrder: string[] = [];
  const familyBuckets = new Map<string, Map<string, TIssue[]>>();
  const standaloneBuckets = new Map<string, TIssue[]>();
  let standaloneCount = 0;

  const ensureBucket = (map: Map<string, TIssue[]>, statusKey: string): TIssue[] => {
    let list = map.get(statusKey);
    if (!list) {
      list = [];
      map.set(statusKey, list);
    }
    return list;
  };

  for (const statusKey of statusKeys) {
    const columnCards = cardsByStatus[statusKey] ?? [];
    for (const card of columnCards) {
      const familyId = resolveTaskFamilyId(card, mergedKnown, referencedRoots);
      if (familyId === null) {
        ensureBucket(standaloneBuckets, statusKey).push(card);
        standaloneCount += 1;
        continue;
      }
      let statusMap = familyBuckets.get(familyId);
      if (!statusMap) {
        statusMap = new Map<string, TIssue[]>();
        familyBuckets.set(familyId, statusMap);
        familyOrder.push(familyId);
      }
      ensureBucket(statusMap, statusKey).push(card);
    }
  }

  const groups: ParentSwimlaneGroup<TIssue>[] = [];

  for (const familyId of familyOrder) {
    const statusMap = familyBuckets.get(familyId);
    if (!statusMap) continue;
    const record: Record<string, readonly TIssue[]> = {};
    let totalCards = 0;
    for (const statusKey of statusKeys) {
      const raw = statusMap.get(statusKey) ?? [];
      // Place the root parent first in its own status cell when both parent and
      // child sit in the same status column; keep relative column order otherwise.
      const ordered = raw.length > 1
        ? [
          ...raw.filter(item => item.id === familyId),
          ...raw.filter(item => item.id !== familyId),
        ]
        : raw;
      record[statusKey] = ordered;
      totalCards += ordered.length;
    }
    groups.push({
      id: `parent:${familyId}`,
      kind: "parent",
      familyId,
      parent: mergedKnown.get(familyId),
      cardsByStatus: record,
      totalCards,
    });
  }

  if (standaloneCount > 0 || groups.length === 0) {
    const record: Record<string, readonly TIssue[]> = {};
    for (const statusKey of statusKeys) {
      record[statusKey] = standaloneBuckets.get(statusKey) ?? [];
    }
    groups.push({
      id: "standalone",
      kind: "standalone",
      familyId: null,
      cardsByStatus: record,
      totalCards: standaloneCount,
    });
  }

  return groups;
}
