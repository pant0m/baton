import { queryOptions, useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";
import type { UsageBudgetUpdateInput, UsageSummaryInput } from "./schema";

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

export function issueUsageQueryOptions(api: ApiClient, wsId: string, issueRef: string) {
  return queryOptions({
    queryKey: workKeys.issueUsage(wsId, issueRef),
    queryFn: ({ signal }) => api.getIssueUsage(issueRef, { workspaceId: wsId, signal }),
  });
}
