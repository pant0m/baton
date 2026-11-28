import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";
import type { UsageSummaryInput } from "./schema";

export function usageSummaryQueryOptions(api: ApiClient, wsId: string, { range, scope }: UsageSummaryInput) {
  return queryOptions({
    queryKey: workKeys.usageSummary(wsId, range, scope),
    queryFn: ({ signal }) => api.getUsageSummary({ range, scope }, { workspaceId: wsId, signal }),
  });
}
