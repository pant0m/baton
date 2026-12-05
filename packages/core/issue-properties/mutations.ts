import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";
import type { CreateIssuePropertyInput, IssuePropertyList, UpdateIssuePropertyInput } from "./schema";

// Issues store values by property ID, so definition changes never touch issue caches.
function useIssuePropertyMutation<TInput, TData>(wsId: string, mutationFn: (input: TInput) => Promise<TData>) {
  const client = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: () => client.invalidateQueries({ queryKey: workKeys.issueProperties(wsId) }),
  });
}

export function useCreateIssuePropertyMutation(api: ApiClient, wsId: string) {
  return useIssuePropertyMutation(wsId, (input: CreateIssuePropertyInput) => api.createIssueProperty(input, { workspaceId: wsId }));
}

export function useUpdateIssuePropertyMutation(api: ApiClient, wsId: string) {
  return useIssuePropertyMutation(wsId, ({ id, input }: { id: string; input: UpdateIssuePropertyInput }) =>
    api.updateIssueProperty(id, input, { workspaceId: wsId }));
}

export function useArchiveIssuePropertyMutation(api: ApiClient, wsId: string) {
  return useIssuePropertyMutation(wsId, (id: string) => api.archiveIssueProperty(id, { workspaceId: wsId }));
}

export function useRestoreIssuePropertyMutation(api: ApiClient, wsId: string) {
  return useIssuePropertyMutation(wsId, (id: string) => api.restoreIssueProperty(id, { workspaceId: wsId }));
}

/** Reorders the active properties, showing the new order until the server confirms or rejects it. */
export function useReorderIssuePropertiesMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  const key = workKeys.issueProperties(wsId);
  return useMutation({
    mutationFn: (ids: readonly string[]) => api.reorderIssueProperties(ids, { workspaceId: wsId }),
    onMutate: async (ids) => {
      await client.cancelQueries({ queryKey: key, exact: true });
      const before = client.getQueryData<IssuePropertyList>(key);
      if (before) {
        const rank = new Map(ids.map((id, index) => [id, index]));
        client.setQueryData<IssuePropertyList>(key, {
          issueProperties: before.issueProperties.map(property => {
            const position = rank.get(property.id);
            return position === undefined ? property : { ...property, position };
          }),
        });
      }
      return before;
    },
    onError: (_error, _ids, before) => {
      if (before) client.setQueryData(key, before);
    },
    onSuccess: list => client.setQueryData(key, list),
    onSettled: () => client.invalidateQueries({ queryKey: key, exact: true }),
  });
}
