import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { invalidateWithFreshRead } from "../issues/cache";
import { workKeys } from "../workspace/work-keys";

export function useRotateWorkspaceDekMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workKeys.securityEncryption(wsId), "rotate"],
    mutationFn: () => api.rotateWorkspaceDek({ workspaceId: wsId }),
    onSuccess: async status => {
      const queryKey = workKeys.securityEncryption(wsId);
      await client.cancelQueries({ queryKey, exact: true });
      client.setQueryData(queryKey, status);
      await invalidateWithFreshRead(client, { queryKey, exact: true });
    },
  });
}

export const useRotateDekMutation = useRotateWorkspaceDekMutation;
