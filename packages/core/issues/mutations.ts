import { useMutation, useQueryClient, type QueryClient, type QueryFilters } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeyEntityId, workKeys, workPrefixes } from "../workspace/work-keys";
import { cachedIssue, invalidateWithFreshRead, issueLists, issueRefs, refreshIssueChange, removeUnobservedQueries, writeIssue } from "./cache";
import type { BatchIssuesInput, CreateIssueInput, DelegateIssueCreationInput, Issue, IssueDetail, UpdateIssueInput } from "./schema";
import type { CreateIssueSummonInput } from "./summons-schema";
import type { IssuePropertyWriteValue } from "../issue-properties/schema";

export { useMoveIssueMutation } from "./move";

async function refreshUpdateWithoutBaseline(client: QueryClient, wsId: string, id: string, issue: Issue) {
  const queries = [
    client.invalidateQueries({ queryKey: workKeys.issue(wsId, id), exact: true }),
    client.invalidateQueries({ queryKey: workPrefixes.issues(wsId) }),
  ];
  if (issue.projectId) {
    queries.push(
      client.invalidateQueries({ queryKey: workKeys.project(wsId, issue.projectId), exact: true }),
      client.invalidateQueries({ queryKey: workKeys.projects(wsId), exact: true }),
    );
  }
  if (issue.parentId) {
    const parent = cachedIssue(client, wsId, issue.parentId);
    queries.push(client.invalidateQueries({ queryKey: workKeys.issueChildren(wsId, issue.parentId), exact: true }));
    for (const ref of new Set([issue.parentId, ...(parent ? issueRefs(parent) : [])])) {
      queries.push(client.invalidateQueries({ queryKey: workKeys.issue(wsId, ref), exact: true }));
    }
  }
  await Promise.all(queries);
}

export function useCreateIssueMutation(api: ApiClient, wsId: string, source?: string | { chatId: string; messageId: string; replaceDeletedIssueId?: string }) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (input: CreateIssueInput) => {
      if (typeof source === "string") return api.confirmMessageDraft(source, input, { workspaceId: wsId });
      if (source) return api.publishChatIssue(source.chatId, source.messageId, input, source.replaceDeletedIssueId);
      return api.createIssue(input);
    },
    onSuccess: async (issue) => {
      writeIssue(client, wsId, issue);
      await refreshIssueChange(client, wsId, { after: issue });
    },
  });
}

export function useUpdateIssueMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ id, input }: { id: string; input: UpdateIssueInput }) => api.updateIssue(id, input),
    onMutate: ({ id }) => cachedIssue(client, wsId, id),
    onSuccess: async (issue, { id, input }, before) => {
      for (const ref of new Set([id, ...issueRefs(issue)])) {
        await client.cancelQueries({ queryKey: workKeys.issue(wsId, ref), exact: true });
      }
      writeIssue(client, wsId, issue, id);
      await Promise.all([
        input.title !== undefined && before?.title !== issue.title &&
          invalidateWithFreshRead(client, { queryKey: workKeys.pins(wsId), exact: true }),
        before ? refreshIssueChange(client, wsId, { before, after: issue }) : refreshUpdateWithoutBaseline(client, wsId, id, issue),
        input.descriptionAttachmentIds !== undefined && client.invalidateQueries({
          queryKey: workKeys.issueAttachments(wsId, issue.id), exact: true,
        }),
      ]);
    },
  });
}

/** Writes one issue property value; null clears it. Other properties of the issue are left as they are. */
export function useSetIssuePropertyValueMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ issueId, propertyId, value }: { issueId: string; propertyId: string; value: IssuePropertyWriteValue }) =>
      api.setIssuePropertyValue(issueId, propertyId, value, { workspaceId: wsId }),
    onMutate: ({ issueId }) => cachedIssue(client, wsId, issueId),
    onSuccess: async (issue, { issueId }, before) => {
      for (const ref of new Set([issueId, ...issueRefs(issue)])) {
        await client.cancelQueries({ queryKey: workKeys.issue(wsId, ref), exact: true });
      }
      writeIssue(client, wsId, issue, issueId);
      await refreshIssueChange(client, wsId, { before, after: issue, refreshRelations: false });
    },
  });
}

export function useStartDeferredIssueMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.startDeferredIssue(id, { workspaceId: wsId }),
    onSuccess: async (issue) => {
      const before = cachedIssue(client, wsId, issue.id);
      for (const ref of issueRefs(issue)) {
        await client.cancelQueries({ queryKey: workKeys.issue(wsId, ref), exact: true });
      }
      writeIssue(client, wsId, issue);
      await Promise.all([
        refreshIssueChange(client, wsId, { before, after: issue }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.issueRuns(wsId) }),
        invalidateWithFreshRead(client, { queryKey: workKeys.issueUsage(wsId, issue.id), exact: true }),
      ]);
    },
  });
}

export function useDelegateIssueCreationMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (input: DelegateIssueCreationInput) => api.delegateIssueCreation(input, { workspaceId: wsId }),
    onSuccess: () => invalidateWithFreshRead(client, { queryKey: workPrefixes.chats(wsId) }),
  });
}

export function useDeleteIssueMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.deleteIssue(id),
    onMutate: id => cachedIssue(client, wsId, id),
    onSuccess: async (_, id, before) => {
      const issue = before ?? cachedIssue(client, wsId, id);
      const refs = new Set([id, ...(issue ? issueRefs(issue) : [])]);
      const detail: QueryFilters = {
        queryKey: workPrefixes.issue(wsId),
        predicate: ({ queryKey }) => refs.has(workKeyEntityId(queryKey) ?? ""),
      };
      removeUnobservedQueries(client, detail);
      await client.cancelQueries({ ...detail, type: "inactive" });
      const refresh = [
        invalidateWithFreshRead(client, detail, { shouldRestart: query => query.isActive() }),
        invalidateWithFreshRead(client, { queryKey: workKeys.pins(wsId), exact: true }),
      ];
      if (!before) {
        await Promise.all([
          ...refresh,
          client.invalidateQueries({ queryKey: workPrefixes.issues(wsId) }),
          client.invalidateQueries({ queryKey: workPrefixes.issueChildren(wsId) }),
          client.invalidateQueries({ queryKey: workKeys.projects(wsId) }),
          client.invalidateQueries({ queryKey: workPrefixes.project(wsId) }),
        ]);
        return;
      }
      for (const ref of refs) client.removeQueries({ queryKey: workKeys.issueChildren(wsId, ref), exact: true });
      for (const { key, data } of issueLists(client, wsId)) {
        if (data.pages.some(page => page.issues.some(issue => issueRefs(issue).some(ref => refs.has(ref))))) {
          client.setQueryData(key, {
            ...data, pages: data.pages.map(page => ({
              ...page, issues: page.issues.filter(issue => !issueRefs(issue).some(ref => refs.has(ref))),
            })),
          });
        }
      }
      await Promise.all([...refresh, refreshIssueChange(client, wsId, { before, deletedRef: id })]);
    },
  });
}

export function useIssueDependencyMutation(api: ApiClient, wsId: string, issueId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (change: { blocker: string } | { removeId: string } | { blocks: string } | { unblock: string }) => {
      if ("blocks" in change) return api.addIssueDependency(change.blocks, issueId);
      if ("unblock" in change) return api.removeIssueDependency(change.unblock, issueId);
      if ("blocker" in change) return api.addIssueDependency(issueId, change.blocker);
      return api.removeIssueDependency(issueId, change.removeId);
    },
    onSuccess: async () => {
      await Promise.all([
        workPrefixes.issueDependencies(wsId), workPrefixes.issues(wsId), workPrefixes.issue(wsId),
        workPrefixes.issueChildren(wsId), workPrefixes.issueSubtaskGraph(wsId), workPrefixes.squadActiveGraph(wsId),
        workPrefixes.activities(wsId), workPrefixes.issueRuns(wsId),
      ].map(queryKey => invalidateWithFreshRead(client, { queryKey })));
    },
  });
}

export type SummonIssueVariables =
  | { issueId: string; input: CreateIssueSummonInput }
  | { issueRef: string; input: CreateIssueSummonInput }
  | ({ issueId: string } & CreateIssueSummonInput);

export function useSummonIssueMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (variables: SummonIssueVariables) => {
      const issueRef = "issueId" in variables ? variables.issueId : variables.issueRef;
      const input = "input" in variables ? variables.input : { target: variables.target, prompt: variables.prompt };
      return api.summonIssueCollaborator(issueRef, input, { workspaceId: wsId });
    },
    onSuccess: async (summon, variables) => {
      const issueRef = "issueId" in variables ? variables.issueId : variables.issueRef;
      await Promise.all([
        client.invalidateQueries({ queryKey: workPrefixes.issueSummons(wsId) }),
        client.invalidateQueries({ queryKey: workKeys.activities(wsId, summon.issueId), exact: true }),
        ...(issueRef !== summon.issueId
          ? [client.invalidateQueries({ queryKey: workKeys.activities(wsId, issueRef), exact: true })]
          : []),
        client.invalidateQueries({ queryKey: workPrefixes.chats(wsId) }),
      ]);
    },
  });
}

export function useBatchIssuesMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (input: BatchIssuesInput) => api.batchIssues(input, { workspaceId: wsId }),
    onSuccess: async () => {
      await Promise.all([
        invalidateWithFreshRead(client, { queryKey: workPrefixes.issues(wsId) }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.issue(wsId) }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.issueChildren(wsId) }),
        invalidateWithFreshRead(client, { queryKey: workKeys.projects(wsId) }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.project(wsId) }),
        invalidateWithFreshRead(client, { queryKey: workKeys.pins(wsId), exact: true }),
      ]);
    },
  });
}

export function useMarkIssueDuplicateMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ id, duplicateOf }: { id: string; duplicateOf: string | null }) =>
      api.markIssueDuplicate(id, duplicateOf, { workspaceId: wsId }),
    onMutate: ({ id }) => cachedIssue(client, wsId, id),
    onSuccess: async (issue, { id }, before) => {
      writeIssue(client, wsId, issue, id);
      const affectedCanonicals = new Set<string>();
      for (const canonRef of [before?.duplicateOfId, before?.duplicateOfIdentifier, issue.duplicateOfId, issue.duplicateOfIdentifier]) {
        if (canonRef) affectedCanonicals.add(canonRef);
      }
      for (const canonId of [before?.duplicateOfId, issue.duplicateOfId]) {
        if (canonId) {
          const cachedCanon = cachedIssue(client, wsId, canonId);
          if (cachedCanon) {
            for (const ref of issueRefs(cachedCanon)) affectedCanonicals.add(ref);
          }
        }
      }
      await Promise.all([
        before ? refreshIssueChange(client, wsId, { before, after: issue }) : refreshUpdateWithoutBaseline(client, wsId, id, issue),
        ...Array.from(affectedCanonicals, ref => client.invalidateQueries({ queryKey: workKeys.issue(wsId, ref), exact: true })),
        client.invalidateQueries({ queryKey: workKeys.activities(wsId, issue.id), exact: true }),
      ]);
    },
  });
}

export function useToggleIssueReactionMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ id, emoji, remove }: { id: string; emoji: string; remove?: boolean }) =>
      remove
        ? api.removeIssueReaction(id, emoji, { workspaceId: wsId })
        : api.toggleIssueReaction(id, emoji, { workspaceId: wsId }),
    onSuccess: async ({ reactions }, { id }) => {
      const current = cachedIssue(client, wsId, id);
      const refs = new Set([id, ...(current ? issueRefs(current) : [])]);
      for (const ref of refs) {
        client.setQueryData<IssueDetail>(workKeys.issue(wsId, ref), prev =>
          prev ? { ...prev, reactions } : prev);
      }
      await Promise.all(
        Array.from(refs, ref => client.invalidateQueries({ queryKey: workKeys.issue(wsId, ref), exact: true })),
      );
    },
  });
}

export function useSetIssueSubscribedMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ id, subscribed }: { id: string; subscribed: boolean }) =>
      api.setIssueSubscribed(id, subscribed, { workspaceId: wsId }),
    onSuccess: async ({ subscribed, subscriberIds, subscribedByAgent }, { id }) => {
      const current = cachedIssue(client, wsId, id);
      const refs = new Set([id, ...(current ? issueRefs(current) : [])]);
      for (const ref of refs) {
        client.setQueryData<IssueDetail>(workKeys.issue(wsId, ref), prev =>
          prev ? { ...prev, subscribed, subscriberIds, subscribedByAgent } : prev);
      }
      await Promise.all([
        ...Array.from(refs, ref => client.invalidateQueries({ queryKey: workKeys.issue(wsId, ref), exact: true })),
        client.invalidateQueries({ queryKey: workPrefixes.issues(wsId) }),
        client.invalidateQueries({ queryKey: workPrefixes.inbox(wsId) }),
      ]);
    },
  });
}

export function useManageIssueSubscriberMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ id, userId, subscribed }: { id: string; userId: string; subscribed: boolean; currentUserId?: string }) =>
      subscribed
        ? api.addIssueSubscriber(id, userId, { workspaceId: wsId })
        : api.removeIssueSubscriber(id, userId, { workspaceId: wsId }),
    onSuccess: async ({ userId, subscribed, subscriberIds }, { id, currentUserId }) => {
      const current = cachedIssue(client, wsId, id);
      const refs = new Set([id, ...(current ? issueRefs(current) : [])]);
      for (const ref of refs) {
        client.setQueryData<IssueDetail>(workKeys.issue(wsId, ref), prev => {
          if (!prev) return prev;
          const isSelf = currentUserId !== undefined && currentUserId === userId;
          return {
            ...prev,
            subscriberIds,
            ...(isSelf ? { subscribed } : {}),
          };
        });
      }
      await Promise.all([
        ...Array.from(refs, ref => client.invalidateQueries({ queryKey: workKeys.issue(wsId, ref), exact: true })),
        client.invalidateQueries({ queryKey: workPrefixes.issues(wsId) }),
        client.invalidateQueries({ queryKey: workPrefixes.inbox(wsId) }),
      ]);
    },
  });
}

export function useMarkIssueReadMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.markIssueRead(id, { workspaceId: wsId }),
    onSuccess: async ({ issueId }, id) => {
      const current = cachedIssue(client, wsId, issueId || id);
      const refs = new Set([id, issueId, ...(current ? issueRefs(current) : [])].filter(Boolean));
      for (const ref of refs) {
        client.setQueryData<IssueDetail>(workKeys.issue(wsId, ref), prev =>
          prev ? { ...prev, unread: false } : prev);
      }
      for (const { key, data } of issueLists(client, wsId)) {
        if (data.pages.some(page => page.issues.some(item => (refs.has(item.id) || refs.has(item.identifier)) && item.unread))) {
          client.setQueryData(key, {
            ...data,
            pages: data.pages.map(page => ({
              ...page,
              issues: page.issues.map(item =>
                refs.has(item.id) || refs.has(item.identifier) ? { ...item, unread: false } : item),
            })),
          });
        }
      }
    },
  });
}
