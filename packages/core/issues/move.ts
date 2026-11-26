import { matchQuery, useMutation, useQueryClient, type QueryClient, type QueryFilters, type QueryKey } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys, workPrefixes } from "../workspace/work-keys";
import { cachedIssue, issueChangeFilters, issueLists, issueRefs, listFilters, matchesIssue, writeIssue, type CachedIssues } from "./cache";
import type { Issue, IssueListFilters, MoveIssueInput } from "./schema";

function columnStatus(filters: IssueListFilters) {
  if (filters.sort !== "position") return undefined;
  if (typeof filters.statusKey === "string") return filters.statusKey;
  if (filters.statusKey?.length === 1) return filters.statusKey[0];
}

function contains(data: CachedIssues, id: string) {
  return data.pages.some(page => page.issues.some(card => card.id === id));
}

function placeIssue(data: CachedIssues, issue: Issue, input: MoveIssueInput, insert: boolean) {
  const pages = data.pages.map(page => ({
    ...page, issues: page.issues.filter(card => card.id !== issue.id),
  }));
  if (!insert) return { data: { ...data, pages }, placed: true };

  const beforePage = pages.findIndex(page => page.issues.some(card => card.id === input.beforeId));
  const afterPage = pages.findIndex(page => page.issues.some(card => card.id === input.afterId));
  const top = input.beforeId === null && input.afterId === null;
  const page = pages[top ? 0 : beforePage >= 0 ? beforePage : afterPage];
  if (!page) return { data: { ...data, pages }, placed: false };

  const index = top ? 0 : beforePage >= 0
    ? page.issues.findIndex(card => card.id === input.beforeId) + 1
    : page.issues.findIndex(card => card.id === input.afterId);
  page.issues.splice(index, 0, issue);
  return { data: { ...data, pages }, placed: true };
}

type MoveVariables = { id: string; input: MoveIssueInput };

type Move = {
  id: string;
  before?: Issue;
  optimistic?: Issue;
  snapshots: { key: QueryKey; before: CachedIssues; cancelled: boolean }[];
};

type MoveBatch = {
  pending: Set<Move>;
  invalidations: QueryFilters[];
};

const moveBatches = new WeakMap<QueryClient, Map<string, MoveBatch>>();

function workspaceBatches(client: QueryClient) {
  const existing = moveBatches.get(client);
  if (existing) return existing;
  const batches = new Map<string, MoveBatch>();
  moveBatches.set(client, batches);
  return batches;
}

function columnLists(client: QueryClient, wsId: string) {
  return issueLists(client, wsId).filter(({ filters }) => columnStatus(filters) !== undefined);
}

export function useMoveIssueMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  const batches = workspaceBatches(client);
  const listPrefix = workPrefixes.issues(wsId);
  return useMutation({
    scope: { id: JSON.stringify(listPrefix) },
    // Each drag supplies its visible anchors in input, shared by onMutate and the queued request.
    mutationFn: ({ id, input }: MoveVariables) => api.moveIssue(id, input),
    onMutate: ({ id, input }) => {
      const batch = batches.get(wsId) ?? { pending: new Set<Move>(), invalidations: [] };
      batches.set(wsId, batch);
      const previous = [...batch.pending].reverse().find(move =>
        move.optimistic && issueRefs(move.optimistic).includes(id),
      );
      const onBoard = columnLists(client, wsId).flatMap(({ data }) => data.pages.flatMap(page => page.issues))
        .find(issue => issueRefs(issue).includes(id));
      const before = previous ? previous.before : onBoard ?? cachedIssue(client, wsId, id);
      const move: Move = { id, before, snapshots: [] };
      batch.pending.add(move);

      const boardIssue = previous?.optimistic ?? onBoard;
      if (boardIssue) {
        const optimistic = { ...boardIssue, statusKey: input.statusKey };
        move.optimistic = optimistic;
        for (const { key, data, filters } of columnLists(client, wsId)) {
          const insert = matchesIssue(optimistic, filters);
          if (!insert && !contains(data, optimistic.id)) continue;
          const cancelled = client.getQueryState(key)?.fetchStatus !== "idle";
          // Cancellation reverts query state synchronously. Take the snapshot after that revert.
          void client.cancelQueries({ queryKey: key, exact: true });
          const snapshot = client.getQueryData<CachedIssues>(key) ?? data;
          move.snapshots.push({ key, before: snapshot, cancelled });
          client.setQueryData(key, placeIssue(snapshot, optimistic, input, insert).data);
        }
      }
      return { batch, move };
    },
    onSuccess: ({ rebalanced, ...issue }, { id, input }, { batch, move }) => {
      const overlapping = batch.pending.size > 1;
      const refs = issueRefs(issue);
      const successors = [...batch.pending].filter(other => other !== move && refs.includes(other.id));
      for (const successor of successors) successor.before = issue;
      const refreshedColumns = new Set<string>();
      const snapshotKeys = new Set(move.snapshots.map(snapshot => snapshot.key));
      for (const { key, data, filters } of columnLists(client, wsId)) {
        const insert = matchesIssue(issue, filters);
        const needsRebalance = rebalanced && columnStatus(filters) === issue.statusKey;
        const hadIssue = contains(data, issue.id);
        if (!insert && !hadIssue && !snapshotKeys.has(key) && !needsRebalance) continue;

        if (!move.optimistic || overlapping) {
          if (overlapping && hadIssue && !successors.length) {
            client.setQueryData(key, {
              ...data, pages: data.pages.map(page => ({
                ...page, issues: page.issues.map(card =>
                  card.id === issue.id ? { ...issue, position: card.position } : card,
                ),
              })),
            });
          }
          batch.invalidations.push({ queryKey: key, exact: true });
          continue;
        }

        const patch = placeIssue(data, rebalanced ? { ...issue, position: move.optimistic.position } : issue, input, insert);
        client.setQueryData(key, patch.data);
        // Refetch if the old cursor refers to the card or no longer ends at the page's last card.
        const original = move.snapshots.find(snapshot => snapshot.key === key)?.before;
        const crossedCursor = [...(original ?? data).pages, ...patch.data.pages]
          .some(page => page.nextCursor !== null && page.issues.at(-1)?.id === issue.id);
        if (!patch.placed || crossedCursor || needsRebalance) batch.invalidations.push({ queryKey: key, exact: true });
        const query = client.getQueryCache().find({ queryKey: key, exact: true });
        if (query) refreshedColumns.add(query.queryHash);
      }
      // Include target queries whose first page has not been cached yet.
      batch.invalidations.push({
        queryKey: listPrefix,
        predicate: ({ queryKey, state }) => state.data === undefined &&
          columnStatus(listFilters(queryKey)) === issue.statusKey &&
          (rebalanced || matchesIssue(issue, listFilters(queryKey))),
      });

      for (const ref of new Set([id, ...refs])) {
        void client.cancelQueries({ queryKey: workKeys.issue(wsId, ref), exact: true });
      }
      writeIssue(client, wsId, issue, id);
      batch.invalidations.push(...issueChangeFilters(client, wsId, {
        before: move.before, after: issue, refreshedColumns,
        refreshRelations: move.before?.statusKey !== issue.statusKey,
      }));
    },
    onError: (_, __, context) => {
      if (!context) return;
      const { batch, move } = context;
      const rollback = batch.pending.size === 1;
      for (const { key, before, cancelled } of move.snapshots) {
        if (rollback) client.setQueryData(key, before);
        if (!rollback || cancelled) batch.invalidations.push({ queryKey: key, exact: true });
      }
    },
    onSettled: (_, __, ___, context) => {
      if (!context) return;
      const { batch, move } = context;
      batch.pending.delete(move);
      if (batch.pending.size) return;
      batches.delete(wsId);
      if (batch.invalidations.length) {
        void client.invalidateQueries({ predicate: query => batch.invalidations.some(filters => matchQuery(filters, query)) });
      }
    },
  });
}
