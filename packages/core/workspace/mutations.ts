import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import type { Me } from "../api/schema";
import { authKeys } from "../auth/queries";
import { workspaceKey } from "./work-keys";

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

export function useDeleteWorkspaceMutation(api: ApiClient, workspaceId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (confirmSlug: string) => api.deleteWorkspace(confirmSlug, { workspaceId }),
    onSuccess: async () => {
      await queryClient.cancelQueries({ queryKey: authKeys.me, exact: true });
      queryClient.setQueryData<Me>(authKeys.me, (me) => me && {
        ...me,
        workspaces: me.workspaces.filter(({ id }) => id !== workspaceId),
      });
      queryClient.removeQueries({ queryKey: workspaceKey(workspaceId) });
      void queryClient.invalidateQueries({ queryKey: authKeys.me, exact: true });
    },
  });
}
