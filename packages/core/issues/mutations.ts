import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";
import { cachedIssue, issueLists, issueRefs, refreshIssueChange, writeIssue } from "./cache";
import type { CreateIssueInput, UpdateIssueInput } from "./schema";

export { useMoveIssueMutation } from "./move";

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
    onSuccess: async (issue, { id }, before) => {
      for (const ref of new Set([id, ...issueRefs(issue)])) {
        await client.cancelQueries({ queryKey: workKeys.issue(wsId, ref), exact: true });
      }
      writeIssue(client, wsId, issue, id);
      await refreshIssueChange(client, wsId, { before, after: issue, unknownBefore: !before });
    },
  });
}

export function useDeleteIssueMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.deleteIssue(id),
    onMutate: id => cachedIssue(client, wsId, id),
    onSuccess: async (_, id, before) => {
      const refs = new Set(before ? [id, ...issueRefs(before)] : [id]);
      for (const ref of refs) {
        client.removeQueries({ queryKey: workKeys.issue(wsId, ref), exact: true });
        client.removeQueries({ queryKey: workKeys.issueChildren(wsId, ref), exact: true });
      }
      for (const { key, data } of issueLists(client, wsId)) {
        if (data.pages.some(page => page.issues.some(issue => issueRefs(issue).some(ref => refs.has(ref))))) {
          client.setQueryData(key, {
            ...data, pages: data.pages.map(page => ({
              ...page, issues: page.issues.filter(issue => !issueRefs(issue).some(ref => refs.has(ref))),
            })),
          });
        }
      }
      await refreshIssueChange(client, wsId, { before, deletedRef: id, unknownBefore: !before });
    },
  });
}
