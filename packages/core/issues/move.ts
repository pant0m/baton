import { useMutation, useQueryClient, type QueryKey } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys, workPrefixes } from "../workspace/work-keys";
import { cachedIssue, issueLists, matchesIssue, refreshIssueChange, writeIssue, type CachedIssues } from "./cache";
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

export function useMoveIssueMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    // TanStack queues mutationFn for the scope, including the optimistic patch and rollback.
    scope: { id: JSON.stringify(workPrefixes.issues(wsId)) },
    mutationFn: async ({ id, input }: { id: string; input: MoveIssueInput }) => {
      const before = cachedIssue(client, wsId, id);
      const snapshots: { key: QueryKey; before: CachedIssues; optimistic: CachedIssues | undefined }[] = [];
      const columns = (issue: Issue) => issueLists(client, wsId).filter(({ key, filters, data }) =>
        columnStatus(filters) !== undefined &&
        (matchesIssue(issue, filters) || contains(data, issue.id) || snapshots.some(snapshot => snapshot.key === key)),
      );
      if (before) {
        const optimistic = { ...before, statusKey: input.statusKey };
        await Promise.all(columns(optimistic).map(({ key }) => client.cancelQueries({ queryKey: key, exact: true })));
        for (const { key, data, filters } of columns(optimistic)) {
          const patch = placeIssue(data, optimistic, input, matchesIssue(optimistic, filters));
          snapshots.push({ key, before: data, optimistic: client.setQueryData<CachedIssues>(key, patch.data) });
        }
      }

      let result;
      try {
        result = await api.moveIssue(id, input);
      } catch (error) {
        for (const snapshot of snapshots) {
          if (client.getQueryData(snapshot.key) === snapshot.optimistic) {
            client.setQueryData(snapshot.key, snapshot.before);
          } else {
            void client.invalidateQueries({ queryKey: snapshot.key, exact: true });
          }
        }
        throw error;
      }

      const { rebalanced, ...issue } = result;
      const refreshed = new Set<string>();
      const invalidations: Promise<void>[] = [];
      // Rebalancing changes positions across all cached views of the destination column.
      for (const { key, data, filters } of issueLists(client, wsId)) {
        const status = columnStatus(filters);
        if (status === undefined) continue;
        const insert = matchesIssue(issue, filters);
        const original = snapshots.find(snapshot => snapshot.key === key)?.before;
        const needsRebalance = rebalanced && status === issue.statusKey;
        if (!insert && !original && !contains(data, issue.id) && !needsRebalance) continue;
        const patch = placeIssue(data, issue, input, insert);
        client.setQueryData(key, patch.data);
        // Refetch if the old cursor refers to the card or no longer ends at the page's last card.
        const crossedCursor = [...(original ?? data).pages, ...patch.data.pages]
          .some(page => page.nextCursor !== null && page.issues.at(-1)?.id === issue.id);
        if (!patch.placed || crossedCursor || needsRebalance) {
          invalidations.push(client.invalidateQueries({ queryKey: key, exact: true }));
        }
        const query = client.getQueryCache().find({ queryKey: key, exact: true });
        if (query) refreshed.add(query.queryHash);
      }
      for (const ref of new Set([id, issue.id, issue.identifier])) {
        await client.cancelQueries({ queryKey: workKeys.issue(wsId, ref), exact: true });
      }
      writeIssue(client, wsId, issue, id);
      await Promise.all([
        ...invalidations,
        refreshIssueChange(client, wsId, { before, after: issue, refreshedColumns: refreshed }),
      ]);
      return result;
    },
  });
}
