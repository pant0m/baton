import { useMutation, useQueryClient, type QueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import type { Me } from "../api/schema";
import { authKeys } from "./queries";

export function useSendCodeMutation(api: ApiClient) {
  return useMutation({ mutationFn: (email: string) => api.sendCode(email) });
}

async function resetIdentity(queryClient: QueryClient) {
  // Reset mounted disabled observers before removing their inactive queries.
  const reset = queryClient.resetQueries();
  queryClient.removeQueries({ type: "inactive" });
  // Removed pending moves never reconcile. This is safe because resetIdentity also resets every query.
  // Any other remover must invalidate the board columns.
  queryClient.getMutationCache().clear();
  await reset;
}

export function useVerifyCodeMutation(api: ApiClient) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ email, code }: { email: string; code: string }) => api.verifyCode(email, code),
    onSuccess: () => resetIdentity(queryClient),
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
    onSuccess: () => resetIdentity(queryClient),
  });
}

export function useUpdateNameMutation(api: ApiClient) {
  return useMeInvalidatingMutation(async (name: string) => (await api.updateName(name)).user);
}

export function useCreateWorkspaceMutation(api: ApiClient) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: Parameters<ApiClient["createWorkspace"]>[0]) => api.createWorkspace(input),
    onSuccess: (workspace) => {
      queryClient.setQueryData<Me>(authKeys.me, (me) => me && {
        ...me,
        workspaces: [...me.workspaces.filter(({ id }) => id !== workspace.id), workspace],
      });
      void queryClient.invalidateQueries({ queryKey: authKeys.me });
    },
  });
}

export function useUpdateWorkspaceMutation(api: ApiClient) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: Parameters<ApiClient["updateWorkspace"]>[0]) => api.updateWorkspace(input),
    onSuccess: async (workspace) => {
      queryClient.setQueryData<Me>(authKeys.me, (me) => me && {
        ...me,
        workspaces: me.workspaces.map(item => item.id === workspace.id ? workspace : item),
      });
      await queryClient.invalidateQueries({ queryKey: authKeys.me });
    },
  });
}
