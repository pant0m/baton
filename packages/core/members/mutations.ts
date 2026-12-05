import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import type { Me } from "../api/schema";
import { authKeys } from "../auth/queries";
import { invalidateWithFreshRead } from "../issues/cache";
import { forgetWorkspaceMembership } from "../workspace/invalidation";
import { workKeys } from "../workspace/work-keys";
import { inviteKeys } from "./queries";
import type { CreateWorkspaceInviteInput, SetGuestProjectsInput, UpdateMemberRoleInput } from "./schema";

export function useCreateWorkspaceInviteMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (input: CreateWorkspaceInviteInput) => api.createWorkspaceInvite(input, { workspaceId: wsId }),
    onSuccess: async () => {
      await invalidateWithFreshRead(client, { queryKey: workKeys.invites(wsId), exact: true });
    },
  });
}

export function useRevokeWorkspaceInviteMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.revokeWorkspaceInvite(id, { workspaceId: wsId }),
    onSuccess: async () => {
      await invalidateWithFreshRead(client, { queryKey: workKeys.invites(wsId), exact: true });
    },
  });
}

export function useAcceptInviteMutation(api: ApiClient) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (token: string) => api.acceptInvite(token),
    onSuccess: async (_workspace, token) => {
      await Promise.all([
        client.invalidateQueries({ queryKey: authKeys.me }),
        client.invalidateQueries({ queryKey: inviteKeys.public(token), exact: true }),
      ]);
    },
  });
}

export function useUpdateMemberRoleMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ userId, role }: UpdateMemberRoleInput) => api.updateMemberRole(userId, role, { workspaceId: wsId }),
    onSuccess: async () => {
      await Promise.all([
        invalidateWithFreshRead(client, { queryKey: workKeys.members(wsId), exact: true }),
        client.invalidateQueries({ queryKey: authKeys.me }),
      ]);
    },
  });
}

export function useRemoveMemberMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (userId: string) => api.removeMember(userId, { workspaceId: wsId }),
    onSuccess: async (_, userId) => {
      if (client.getQueryData<Me>(authKeys.me)?.user.id === userId) {
        return forgetWorkspaceMembership(client, wsId);
      }
      await Promise.all([
        invalidateWithFreshRead(client, { queryKey: workKeys.members(wsId), exact: true }),
        client.invalidateQueries({ queryKey: authKeys.me }),
      ]);
    },
  });
}

export function useSetGuestProjectsMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ userId, projectIds }: SetGuestProjectsInput) => api.setGuestProjects(userId, projectIds, { workspaceId: wsId }),
    onSuccess: async (result, { userId }) => {
      client.setQueryData(workKeys.guestProjects(wsId, userId), result);
      await invalidateWithFreshRead(client, { queryKey: workKeys.members(wsId), exact: true });
    },
  });
}
