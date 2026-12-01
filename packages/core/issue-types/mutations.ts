import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient, WriteScope } from "../api/client";
import { workKeys, workPrefixes } from "../workspace/work-keys";
import type { CreateIssueTypeInput, UpdateIssueTypeInput } from "./schema";

export function createIssueType(client: ApiClient, input: CreateIssueTypeInput, scope?: WriteScope) {
  return client.createIssueType(input, scope);
}

export function updateIssueType(client: ApiClient, id: string, input: UpdateIssueTypeInput, scope?: WriteScope) {
  return client.updateIssueType(id, input, scope);
}

export function deleteIssueType(client: ApiClient, id: string, scope?: WriteScope) {
  return client.deleteIssueType(id, scope);
}

function useIssueTypeMutation<TInput, TData>(
  wsId: string,
  mutationFn: (input: TInput) => Promise<TData>,
  touchesIssues: boolean,
) {
  const client = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: async () => {
      await Promise.all([
        client.invalidateQueries({ queryKey: workKeys.issueTypes(wsId), exact: true }),
        ...(touchesIssues
          ? [
              client.invalidateQueries({ queryKey: workPrefixes.issues(wsId) }),
              client.invalidateQueries({ queryKey: workPrefixes.issue(wsId) }),
              client.invalidateQueries({ queryKey: workPrefixes.issueChildren(wsId) }),
            ]
          : []),
      ]);
    },
  });
}

export function useCreateIssueTypeMutation(api: ApiClient, wsId: string) {
  return useIssueTypeMutation(wsId, (input: CreateIssueTypeInput) => createIssueType(api, input, { workspaceId: wsId }), false);
}

export function useUpdateIssueTypeMutation(api: ApiClient, wsId: string) {
  return useIssueTypeMutation(
    wsId,
    ({ id, input }: { id: string; input: UpdateIssueTypeInput }) => updateIssueType(api, id, input, { workspaceId: wsId }),
    true,
  );
}

export function useDeleteIssueTypeMutation(api: ApiClient, wsId: string) {
  return useIssueTypeMutation(wsId, (id: string) => deleteIssueType(api, id, { workspaceId: wsId }), true);
}
