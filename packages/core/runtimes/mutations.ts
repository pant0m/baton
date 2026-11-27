import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";

// A forced refresh is a mutation rather than a refetch with different options: TanStack keeps the options of
// the last fetch, so a refresh queryFn could be replayed by later invalidations. Writing the result into the
// same key keeps runtime:changed invalidation working unchanged.
export function useRefreshRuntimeModelsMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (runtimeId: string) => api.listRuntimeModels(runtimeId, { refresh: true }, { workspaceId: wsId }),
    onSuccess: async (data, runtimeId) => {
      const queryKey = workKeys.runtimeModels(wsId, runtimeId);
      await client.cancelQueries({ queryKey, exact: true });
      client.setQueryData(queryKey, data);
    },
  });
}
