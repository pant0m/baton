import { queryOptions, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { invalidateWithFreshRead } from "../issues/cache";
import { workKeys, workPrefixes } from "../workspace/work-keys";
import type { UpsertModelPricingInput, UsageBudgetUpdateInput, UsageSummaryInput } from "./schema";

export function usageSummaryQueryOptions(api: ApiClient, wsId: string, { range, scope }: UsageSummaryInput) {
  return queryOptions({
    queryKey: workKeys.usageSummary(wsId, range, scope),
    queryFn: ({ signal }) => api.getUsageSummary({ range, scope }, { workspaceId: wsId, signal }),
  });
}

export function usageBudgetQueryOptions(api: ApiClient, wsId: string) {
  return queryOptions({
    queryKey: workKeys.usageBudget(wsId),
    queryFn: ({ signal }) => api.getUsageBudget({ workspaceId: wsId, signal }),
  });
}

// The response already carries the recomputed consumption, so it is written straight into the cache; the
// invalidation then re-reads it in case runs landed between the write and the response.
export function useUpdateUsageBudgetMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (input: UsageBudgetUpdateInput) => api.updateUsageBudget(input, { workspaceId: wsId }),
    onSuccess: async data => {
      const queryKey = workKeys.usageBudget(wsId);
      await client.cancelQueries({ queryKey, exact: true });
      client.setQueryData(queryKey, data);
      await client.invalidateQueries({ queryKey, exact: true });
    },
  });
}

export function issueUsageQueryOptions(
  api: ApiClient,
  wsId: string,
  issueRef: string,
  options?: { includeDescendants?: boolean },
) {
  const includeDescendants = options?.includeDescendants === true;
  return queryOptions({
    queryKey: workKeys.issueUsage(wsId, issueRef, includeDescendants),
    queryFn: ({ signal }) => api.getIssueUsage(issueRef, {
      workspaceId: wsId,
      signal,
      ...(includeDescendants ? { includeDescendants: true } : {}),
    }),
  });
}

export function modelPricingQueryOptions(api: ApiClient, wsId: string) {
  return queryOptions({
    queryKey: workKeys.modelPricing(wsId),
    queryFn: ({ signal }) => api.listModelPricing({ workspaceId: wsId, signal }),
  });
}

export function useModelPricing(api: ApiClient, wsId: string, options?: { enabled?: boolean }) {
  return useQuery({
    ...modelPricingQueryOptions(api, wsId),
    ...(options?.enabled !== undefined ? { enabled: options.enabled } : {}),
  });
}

export function useUpsertModelPricingMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workKeys.modelPricing(wsId), "upsert"],
    mutationFn: (input: UpsertModelPricingInput) => api.upsertModelPricing(input, { workspaceId: wsId }),
    onSuccess: async () => {
      await Promise.all([
        invalidateWithFreshRead(client, { queryKey: workKeys.modelPricing(wsId), exact: true }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.usage(wsId) }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.dashboard(wsId) }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.runtimeMetrics(wsId) }),
      ]);
    },
  });
}

export function useDeleteModelPricingMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workKeys.modelPricing(wsId), "delete"],
    mutationFn: (id: string) => api.deleteModelPricing(id, { workspaceId: wsId }),
    onSuccess: async () => {
      await Promise.all([
        invalidateWithFreshRead(client, { queryKey: workKeys.modelPricing(wsId), exact: true }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.usage(wsId) }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.dashboard(wsId) }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.runtimeMetrics(wsId) }),
      ]);
    },
  });
}
