import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";

export const authKeys = {
  me: ["me"] as const,
};

export function meQueryOptions(api: ApiClient) {
  return queryOptions({
    queryKey: authKeys.me,
    queryFn: () => api.getMe(),
  });
}
