import { useMutation, useQueryClient, type QueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys, workPrefixes } from "../workspace/work-keys";
import { cachedIssue, issueLists, issueRefs, refreshIssueChange, writeIssue } from "./cache";
import type { CreateIssueInput, Issue, UpdateIssueInput } from "./schema";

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

export function useCreateIssueMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (input: CreateIssueInput) => api.createIssue(input),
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
        before ? refreshIssueChange(client, wsId, { before, after: issue }) : refreshUpdateWithoutBaseline(client, wsId, id, issue),
        input.descriptionAttachmentIds !== undefined && client.invalidateQueries({
          queryKey: workKeys.issueAttachments(wsId, issue.id), exact: true,
        }),
      ]);
    },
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
      for (const ref of refs) client.removeQueries({ queryKey: workKeys.issue(wsId, ref), exact: true });
      if (!before) {
        await Promise.all([
          client.invalidateQueries({ queryKey: workPrefixes.issues(wsId) }),
          client.invalidateQueries({ queryKey: workPrefixes.issueChildren(wsId) }),
          client.invalidateQueries({ queryKey: workKeys.projects(wsId) }),
          client.invalidateQueries({ queryKey: workPrefixes.projects(wsId) }),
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
      await refreshIssueChange(client, wsId, { before, deletedRef: id });
    },
  });
}
