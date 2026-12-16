import { useMutation, useQueryClient, type QueryClient } from "@tanstack/react-query";
import type { ApiClient, DeleteAccountInput, UpdateMeInput } from "../api/client";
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
    onSuccess: () => Promise.all([
      queryClient.invalidateQueries({ queryKey: authKeys.me }),
      queryClient.invalidateQueries({
        predicate: ({ queryKey }) => queryKey[0] === "ws" && queryKey[2] === "members",
      }),
    ]),
  });
}

export function useLogoutMutation(api: ApiClient) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () => api.logout(),
    onSuccess: () => resetIdentity(queryClient),
  });
}

export function useSendAccountDeletionCodeMutation(api: ApiClient) {
  return useMutation({ mutationFn: (email: string) => api.sendAccountDeletionCode(email) });
}

/** Deletes the signed-in account; on success every cached query of the old identity is reset. */
export function useDeleteAccountMutation(api: ApiClient) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: DeleteAccountInput) => api.deleteAccount(input),
    onSuccess: () => resetIdentity(queryClient),
  });
}

export function useUpdateNameMutation(api: ApiClient) {
  return useMeInvalidatingMutation(async (name: string) => (await api.updateName(name)).user);
}

export function useUpdateMeMutation(api: ApiClient) {
  return useMeInvalidatingMutation(async (input: UpdateMeInput) => (await api.updateMe(input)).user);
}

function useSessionInvalidatingMutation<TInput, TData>(mutationFn: (input: TInput) => Promise<TData>) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: () => queryClient.invalidateQueries({ queryKey: authKeys.sessions }),
  });
}

export function useRevokeSessionMutation(api: ApiClient) {
  return useSessionInvalidatingMutation((id: string) => api.revokeSession(id));
}

export function useRevokeOtherSessionsMutation(api: ApiClient) {
  return useSessionInvalidatingMutation(() => api.revokeOtherSessions());
}

export function useApproveCliRemoteLoginMutation(api: ApiClient) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (code: string) => api.approveCliRemoteLogin(code),
    onSuccess: (result, code) => {
      queryClient.setQueryData(authKeys.cliRemote(code), result);
    },
  });
}

export function useCancelCliRemoteLoginMutation(api: ApiClient) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (code: string) => api.cancelCliRemoteLogin(code),
    onSuccess: (result, code) => {
      queryClient.setQueryData(authKeys.cliRemote(code), result);
    },
  });
}
