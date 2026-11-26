import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { authKeys } from "./queries";

export function useSendCodeMutation(api: ApiClient) {
  return useMutation({ mutationFn: (email: string) => api.sendCode(email) });
}

export function useVerifyCodeMutation(api: ApiClient) {
  return useMutation({
    mutationFn: ({ email, code }: { email: string; code: string }) => api.verifyCode(email, code),
  });
}

function useMeInvalidatingMutation<TInput>(mutationFn: (input: TInput) => Promise<unknown>) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: () => queryClient.invalidateQueries({ queryKey: authKeys.me }),
  });
}

export function useLogoutMutation(api: ApiClient) {
  return useMeInvalidatingMutation(() => api.logout());
}

export function useUpdateNameMutation(api: ApiClient) {
  return useMeInvalidatingMutation((name: string) => api.updateName(name));
}

export function useCreateWorkspaceMutation(api: ApiClient) {
  return useMeInvalidatingMutation(
    (input: Parameters<ApiClient["createWorkspace"]>[0]) => api.createWorkspace(input),
  );
}
