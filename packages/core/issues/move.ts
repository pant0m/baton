import { matchQuery, useMutation, useQueryClient, type Mutation, type QueryClient, type QueryFilters, type QueryKey } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys, workPrefixes } from "../workspace/work-keys";
import { cachedIssue, invalidateWithFreshRead, issueChangeFilters, issueLists, issueRefs, listFilters, matchesIssue, type CachedIssues } from "./cache";
import type { Issue, IssueDetail, MoveIssueInput } from "./schema";

function columnStatus(filters: ReturnType<typeof listFilters>) {
  if (filters.sort === undefined && filters.statusKey.length === 1) return filters.statusKey[0];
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
  mutation: Mutation | undefined;
  before?: Issue;
  optimistic?: Issue;
  snapshots: { key: QueryKey; before: CachedIssues; written: CachedIssues | undefined }[];
};

const moveDetails = new WeakMap<Mutation, Move>();
const pendingInvalidations = new WeakMap<QueryClient, Map<string, QueryFilters[]>>();

function workspaceInvalidations(client: QueryClient) {
  const existing = pendingInvalidations.get(client);
  if (existing) return existing;
  const workspaces = new Map<string, QueryFilters[]>();
  pendingInvalidations.set(client, workspaces);
  return workspaces;
}

function moveKey(wsId: string) {
  return [...workPrefixes.issues(wsId), "move"] as const;
}

function invalidationsForWorkspace(client: QueryClient, wsId: string) {
  const workspaces = workspaceInvalidations(client);
  const existing = workspaces.get(wsId);
  if (existing) return existing;
  const invalidations: QueryFilters[] = [];
  workspaces.set(wsId, invalidations);
  return invalidations;
}

export function deferIssueListInvalidation(client: QueryClient, wsId: string, filters: QueryFilters): boolean {
  if (client.isMutating({ mutationKey: moveKey(wsId), exact: true }) === 0) return false;
  invalidationsForWorkspace(client, wsId).push(filters);
  return true;
}

function columnLists(client: QueryClient, wsId: string) {
  return issueLists(client, wsId).filter(({ filters }) => columnStatus(filters) !== undefined);
}

/**
 * At drop time, pass beforeId and afterId from slotNeighbours on the column as displayed,
 * including earlier optimistic moves. The hook uses these anchors without recomputing them.
 */
export function useMoveIssueMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  const cache = client.getMutationCache();
  const workspaces = workspaceInvalidations(client);
  const listPrefix = workPrefixes.issues(wsId);
  // Removed pending moves never reconcile. Only resetIdentity removes them and resets every query.
  // Any other remover must invalidate the board columns.
  const mutationKey = moveKey(wsId);
  const filter = { mutationKey, exact: true };
  const pendingMoves = () => cache.findAll({ ...filter, status: "pending" });
  const activeMutation = (variables: MoveVariables, move: Move | undefined) => pendingMoves().find(entry =>
    move ? entry === move.mutation : entry.state.variables === variables && entry.state.context === undefined,
  );
  const hasOtherMoves = (current: Mutation) => client.isMutating({
    ...filter, predicate: mutation => mutation !== current,
  }) > 0;
  return useMutation({
    mutationKey,
    scope: { id: JSON.stringify(listPrefix) },
    mutationFn: ({ id, input }: MoveVariables) => api.moveIssue(id, input),
    onMutate: (variables) => {
      const { id, input } = variables;
      const pending = pendingMoves();
      const mutation = pending.find(entry => entry.state.variables === variables && !moveDetails.has(entry));
      const previous = pending.reverse().map(entry => moveDetails.get(entry)).find(move =>
        move?.optimistic && issueRefs(move.optimistic).includes(id),
      );
      const onBoard = columnLists(client, wsId).flatMap(({ data }) => data.pages.flatMap(page => page.issues))
        .find(issue => issueRefs(issue).includes(id));
      const before = previous ? previous.before : onBoard ?? cachedIssue(client, wsId, id);
      const move: Move = { id, mutation, before, snapshots: [] };
      // TanStack stores onMutate's return on the next microtask. A second drag can arrive first.
      if (mutation) moveDetails.set(mutation, move);

      const boardIssue = previous?.optimistic ?? onBoard;
      if (boardIssue) {
        const optimistic = { ...boardIssue, statusKey: input.statusKey };
        move.optimistic = optimistic;
        for (const { key, data, filters } of columnLists(client, wsId)) {
          const insert = matchesIssue(optimistic, filters);
          if (!insert && !contains(data, optimistic.id)) continue;
          if (client.getQueryState(key)?.fetchStatus !== "idle") {
            invalidationsForWorkspace(client, wsId).push({ queryKey: key, exact: true });
            // Cancellation reverts query state synchronously.
            void client.cancelQueries({ queryKey: key, exact: true });
          }
          const before = client.getQueryData<CachedIssues>(key) ?? data;
          const written = client.setQueryData<CachedIssues>(key, placeIssue(before, optimistic, input, insert).data);
          move.snapshots.push({ key, before, written });
        }
      }
      return move;
    },
    onSuccess: ({ rebalanced, ...issue }, { id, input }, move) => {
      const pending = pendingMoves();
      if (!move?.mutation || !pending.includes(move.mutation)) return;
      const invalidations = invalidationsForWorkspace(client, wsId);
      const overlapping = hasOtherMoves(move.mutation);
      const refs = issueRefs(issue);
      const successors = pending.filter(entry => entry !== move.mutation)
        .flatMap(entry => {
          const other = moveDetails.get(entry);
          return other && refs.includes(other.id) ? [other] : [];
        });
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
          invalidations.push({ queryKey: key, exact: true });
          continue;
        }

        const patch = placeIssue(data, rebalanced ? { ...issue, position: move.optimistic.position } : issue, input, insert);
        client.setQueryData(key, patch.data);
        // Refetch if the old cursor refers to the card or no longer ends at the page's last card.
        const original = move.snapshots.find(snapshot => snapshot.key === key)?.before;
        const crossedCursor = [...(original ?? data).pages, ...patch.data.pages]
          .some(page => page.nextCursor !== null && page.issues.at(-1)?.id === issue.id);
        if (!patch.placed || crossedCursor || needsRebalance) invalidations.push({ queryKey: key, exact: true });
        const query = client.getQueryCache().find({ queryKey: key, exact: true });
        if (query) refreshedColumns.add(query.queryHash);
      }
      // Include target queries whose first page has not been cached yet.
      invalidations.push({
        queryKey: listPrefix,
        predicate: ({ queryKey, state }) => state.data === undefined &&
          columnStatus(listFilters(queryKey)) === issue.statusKey &&
          (rebalanced || matchesIssue(issue, listFilters(queryKey))),
      });

      const detailKeys = [...new Set([id, ...refs])].map(ref => workKeys.issue(wsId, ref));
      const detail = detailKeys.map(key => client.getQueryData<IssueDetail>(key))
        .filter(entry => Array.isArray(entry?.attachments))
        .reduce<IssueDetail | undefined>((latest, entry) =>
          entry && (!latest || entry.revision > latest.revision) ? entry : latest, undefined);
      if (detail && detail.revision === issue.revision) {
        for (const queryKey of detailKeys) {
          const alias = client.getQueryData<IssueDetail>(queryKey);
          if (alias && alias.revision !== issue.revision) continue;
          client.setQueryData(queryKey, {
            ...issue,
            attachments: alias?.attachments ?? detail.attachments,
            reactions: alias?.reactions ?? detail.reactions ?? [],
            duplicates: alias?.duplicates ?? detail.duplicates ?? [],
            doneChecks: alias?.doneChecks ?? detail.doneChecks ?? [],
          });
        }
      }
      // Attachment changes can leave the issue revision unchanged.
      for (const queryKey of detailKeys) void invalidateWithFreshRead(client, { queryKey, exact: true });
      invalidations.push(...issueChangeFilters(client, wsId, {
        before: move.before, after: issue, refreshedColumns,
        refreshRelations: move.before?.statusKey !== issue.statusKey,
      }));
    },
    onError: (_, variables, context) => {
      const current = activeMutation(variables, context);
      if (!current) return;
      const move = moveDetails.get(current);
      const { input } = variables;
      const invalidations = invalidationsForWorkspace(client, wsId);
      const rollback = !hasOtherMoves(current);
      for (const { key, before, written } of move?.snapshots ?? []) {
        if (rollback && written && client.getQueryData(key) === written) client.setQueryData(key, before);
        invalidations.push({ queryKey: key, exact: true });
      }
      // The source or target can be observed without having received an optimistic patch.
      const before = move?.before;
      const target = before && { ...before, statusKey: input.statusKey };
      invalidations.push({
        queryKey: listPrefix,
        predicate: ({ queryKey }) => {
          const filters = listFilters(queryKey);
          const status = columnStatus(filters);
          return (status === input.statusKey && (!target || matchesIssue(target, filters))) ||
            (!!before && status === before.statusKey && matchesIssue(before, filters));
        },
      });
    },
    onSettled: (_, __, variables, move) => {
      const current = activeMutation(variables, move);
      if (!current) return;
      moveDetails.delete(current);
      if (hasOtherMoves(current)) return;
      const invalidations = workspaces.get(wsId);
      workspaces.delete(wsId);
      if (invalidations?.length) {
        void invalidateWithFreshRead(client, { predicate: query => invalidations.some(filters => matchQuery(filters, query)) });
      }
    },
  });
}
