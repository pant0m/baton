import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { invalidateWithFreshRead } from "../issues/cache";
import { workKeys, workPrefixes } from "../workspace/work-keys";

export function useCancelRunMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.cancelRun(id),
    onSuccess: async ({ id, issueId }) => {
      await Promise.all([
        invalidateWithFreshRead(client, { queryKey: workKeys.run(wsId, id), exact: true }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.issueRuns(wsId) }, {
          shouldRestart: query => query.getObserversCount() > 0 || query.queryKey[3] === issueId,
        }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.runs(wsId) }, {
          shouldRestart: query => query.getObserversCount() > 0,
        }),
      ]);
    },
  });
}
