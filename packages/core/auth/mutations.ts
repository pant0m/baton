import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { authKeys, meQueryOptions } from "./queries";

export function useSendCodeMutation(api: ApiClient) {
  return useMutation({ mutationFn: (email: string) => api.sendCode(email) });
}

export function useVerifyCodeMutation(api: ApiClient) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ email, code }: { email: string; code: string }) => api.verifyCode(email, code),
    onSuccess: async () => {
      const wasActive = queryClient.getQueryCache().find({ queryKey: authKeys.me })?.isActive();
      queryClient.clear();
      await queryClient.invalidateQueries({ queryKey: authKeys.me });
      // Clearing removes the active query, so invalidation alone cannot refetch it.
      if (wasActive) {
        await queryClient.prefetchQuery(meQueryOptions(api));
      }
    },
  });
}

function useMeInvalidatingMutation<TInput, TData>(mutationFn: (input: TInput) => Promise<TData>) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: () => queryClient.invalidateQueries({ queryKey: authKeys.me }),
  });
}

export function useLogoutMutation(api: ApiClient) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () => api.logout(),
    onSuccess: () => queryClient.clear(),
  });
}

export function useUpdateNameMutation(api: ApiClient) {
  return useMeInvalidatingMutation(async (name: string) => (await api.updateName(name)).user);
}

export function useCreateWorkspaceMutation(api: ApiClient) {
  return useMeInvalidatingMutation(
    (input: Parameters<ApiClient["createWorkspace"]>[0]) => api.createWorkspace(input),
  );
}
