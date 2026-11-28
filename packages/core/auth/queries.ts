import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { ApiError } from "../api/errors";

export const authKeys = {
  me: ["me"] as const,
};

export function shouldRetryRequest(failureCount: number, error: unknown): boolean {
  return failureCount < 2
    && error instanceof ApiError
    && (error.code === "network" || error.status >= 500);
}

export function meQueryOptions(api: ApiClient) {
  return queryOptions({
    queryKey: authKeys.me,
    queryFn: ({ signal }) => api.getMe({ signal }),
    retry: shouldRetryRequest,
  });
}
