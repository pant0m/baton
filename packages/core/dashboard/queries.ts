import { queryOptions, useQuery } from "@tanstack/react-query";
import type { ApiClient, RequestScope } from "../api/client";
import { workKeys } from "../workspace/work-keys";
import type { DashboardRange, DashboardSummaryInput } from "./schema";

export function fetchDashboardSummary(api: ApiClient, input: DashboardSummaryInput = {}, scope?: RequestScope) {
  return api.getDashboardSummary(input, scope);
}

export function dashboardSummaryQueryOptions(api: ApiClient, wsId: string, input: DashboardSummaryInput = {}) {
  const range: DashboardRange = input.range ?? "30d";
  const projectId = input.projectId || null;
  return queryOptions({
    queryKey: workKeys.dashboardSummary(wsId, range, projectId),
    queryFn: ({ signal }) =>
      api.getDashboardSummary({ range, projectId: projectId ?? undefined }, { workspaceId: wsId, signal }),
  });
}

export function useDashboardSummary(
  api: ApiClient,
  wsId: string,
  input: DashboardSummaryInput = {},
  options?: { enabled?: boolean },
) {
  return useQuery({
    ...dashboardSummaryQueryOptions(api, wsId, input),
    ...(options?.enabled !== undefined ? { enabled: options.enabled } : {}),
  });
}
