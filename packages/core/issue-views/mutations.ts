import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workPrefixes } from "../workspace/work-keys";
import type { CreateSavedIssueViewInput, UpdateSavedIssueViewInput } from "./schema";

function useSavedIssueViewMutation<TInput, TData>(wsId: string, mutationFn: (input: TInput) => Promise<TData>) {
  const client = useQueryClient();
  return useMutation({
    mutationFn,
    // The refreshed lists are awaited so callers can select the written view as soon as the mutation resolves.
    onSuccess: () => client.invalidateQueries({ queryKey: workPrefixes.issueViews(wsId) }),
  });
}

export function useCreateSavedIssueViewMutation(api: ApiClient, wsId: string) {
  return useSavedIssueViewMutation(wsId, (input: CreateSavedIssueViewInput) => api.createIssueView(input));
}

export function useUpdateSavedIssueViewMutation(api: ApiClient, wsId: string) {
  return useSavedIssueViewMutation(wsId, ({ id, input }: { id: string; input: UpdateSavedIssueViewInput }) =>
    api.updateIssueView(id, input));
}

export function useDeleteSavedIssueViewMutation(api: ApiClient, wsId: string) {
  return useSavedIssueViewMutation(wsId, (id: string) => api.deleteIssueView(id));
}
