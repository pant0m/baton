import { queryOptions, useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";

export const tokenKeys = {
  all: ["tokens"] as const,
};

export function tokensQueryOptions(api: ApiClient) {
  return queryOptions({
    queryKey: tokenKeys.all,
    queryFn: ({ signal }) => api.listTokens({ signal }),
  });
}

function useTokenInvalidatingMutation<TInput, TData>(mutationFn: (input: TInput) => Promise<TData>) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: () => queryClient.invalidateQueries({ queryKey: tokenKeys.all }),
  });
}

export function useRevokeTokenMutation(api: ApiClient) {
  return useTokenInvalidatingMutation((id: string) => api.revokeToken(id));
}
