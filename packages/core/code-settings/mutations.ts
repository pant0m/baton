import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient, WriteScope } from "../api/client";
import { workKeys } from "../workspace/work-keys";
import type { UpdateWorkspaceCodeSettingsInput } from "./schema";

export function updateWorkspaceCodeSettings(
  client: ApiClient,
  input: UpdateWorkspaceCodeSettingsInput,
  scope?: WriteScope,
) {
  return client.updateWorkspaceCodeSettings(input, scope);
}

export function useUpdateWorkspaceCodeSettingsMutation(api: ApiClient, wsId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: UpdateWorkspaceCodeSettingsInput) =>
      updateWorkspaceCodeSettings(api, input, { workspaceId: wsId }),
    onSuccess: (updated) => {
      const key = workKeys.codeSettings(wsId);
      queryClient.setQueryData(key, updated);
      return queryClient.invalidateQueries({ queryKey: key, exact: true });
    },
  });
}
