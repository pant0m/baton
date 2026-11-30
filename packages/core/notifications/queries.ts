import { queryOptions } from "@tanstack/react-query";
import type { ApiClient, RequestScope } from "../api/client";
import { shouldRetryRequest } from "../auth/queries";

export const notificationKeys = {
  preferences: ["notification-preferences"] as const,
};

export function fetchNotificationPreferences(client: ApiClient, scope?: RequestScope) {
  return client.getNotificationPreferences(scope);
}

export function notificationPreferencesQueryOptions(client: ApiClient) {
  return queryOptions({
    queryKey: notificationKeys.preferences,
    queryFn: ({ signal }) => fetchNotificationPreferences(client, { signal }),
    retry: shouldRetryRequest,
  });
}
