import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { notificationKeys } from "./queries";
import type { UpdateNotificationPreferencesInput } from "./schema";

export function updateNotificationPreferences(
  client: ApiClient,
  input: UpdateNotificationPreferencesInput,
) {
  return client.updateNotificationPreferences(input);
}

export function useUpdateNotificationPreferencesMutation(api: ApiClient) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: UpdateNotificationPreferencesInput) =>
      updateNotificationPreferences(api, input),
    onSuccess: (updated) => {
      queryClient.setQueryData(notificationKeys.preferences, updated);
      return queryClient.invalidateQueries({ queryKey: notificationKeys.preferences, exact: true });
    },
  });
}
