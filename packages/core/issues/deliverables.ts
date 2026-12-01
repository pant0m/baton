import { queryOptions, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys, workPrefixes } from "../workspace/work-keys";
import { invalidateWithFreshRead } from "./cache";
import type {
  CreateIssueDeliverableInput,
  CreateIssueDeliverableVersionInput,
} from "./deliverables-schema";

export * from "./deliverables-schema";

export function issueDeliverablesQueryOptions(api: ApiClient, wsId: string, issueId: string) {
  return queryOptions({
    queryKey: workKeys.issueDeliverables(wsId, issueId),
    queryFn: ({ signal }) => api.listIssueDeliverables(issueId, { workspaceId: wsId, signal }),
  });
}

export function useIssueDeliverables(
  api: ApiClient,
  wsId: string,
  issueId: string,
  options?: { enabled?: boolean },
) {
  return useQuery({
    ...issueDeliverablesQueryOptions(api, wsId, issueId),
    ...(options?.enabled !== undefined ? { enabled: options.enabled } : {}),
  });
}

export function useCreateIssueDeliverableMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workPrefixes.issueDeliverables(wsId), "create"],
    mutationFn: ({ issueId, input }: { issueId: string; input: CreateIssueDeliverableInput }) =>
      api.createIssueDeliverable(issueId, input, { workspaceId: wsId }),
    onSuccess: async (_, { issueId }) => {
      await Promise.all([
        invalidateWithFreshRead(client, { queryKey: workKeys.issueDeliverables(wsId, issueId), exact: true }),
        invalidateWithFreshRead(client, { queryKey: workKeys.activities(wsId, issueId), exact: true }),
      ]);
    },
  });
}

export function useCreateIssueDeliverableVersionMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workPrefixes.issueDeliverables(wsId), "version"],
    mutationFn: ({
      issueId,
      deliverableId,
      input,
    }: {
      issueId: string;
      deliverableId: string;
      input: CreateIssueDeliverableVersionInput;
    }) => api.createIssueDeliverableVersion(issueId, deliverableId, input, { workspaceId: wsId }),
    onSuccess: async (_, { issueId }) => {
      await Promise.all([
        invalidateWithFreshRead(client, { queryKey: workKeys.issueDeliverables(wsId, issueId), exact: true }),
        invalidateWithFreshRead(client, { queryKey: workKeys.activities(wsId, issueId), exact: true }),
      ]);
    },
  });
}

export function useDeleteIssueDeliverableMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workPrefixes.issueDeliverables(wsId), "delete"],
    mutationFn: ({ issueId, deliverableId }: { issueId: string; deliverableId: string }) =>
      api.deleteIssueDeliverable(issueId, deliverableId, { workspaceId: wsId }),
    onSuccess: async (_, { issueId }) => {
      await Promise.all([
        invalidateWithFreshRead(client, { queryKey: workKeys.issueDeliverables(wsId, issueId), exact: true }),
        invalidateWithFreshRead(client, { queryKey: workKeys.activities(wsId, issueId), exact: true }),
      ]);
    },
  });
}
