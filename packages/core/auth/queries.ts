import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { ApiError } from "../api/errors";

export const authKeys = {
  me: ["me"] as const,
};

export function meQueryOptions(api: ApiClient) {
  return queryOptions({
    queryKey: authKeys.me,
    queryFn: () => api.getMe(),
    retry: (failureCount, error) => failureCount < 2
      && error instanceof ApiError
      && (error.code === "network" || error.status >= 500),
  });
}
