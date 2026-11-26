import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { authKeys } from "./queries";

export function useSendCodeMutation(api: ApiClient) {
  return useMutation({ mutationFn: (email: string) => api.sendCode(email) });
}

export function useVerifyCodeMutation(api: ApiClient) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ email, code }: { email: string; code: string }) => api.verifyCode(email, code),
    onSuccess: async () => {
      queryClient.removeQueries({ type: "inactive" });
      await queryClient.resetQueries();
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
    onSuccess: async () => {
      queryClient.removeQueries({ type: "inactive" });
      await queryClient.resetQueries();
    },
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
