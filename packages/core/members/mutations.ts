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
        invalidateWithFreshRead(client, { queryKey: authKeys.me }),
        invalidateWithFreshRead(client, { queryKey: inviteKeys.personal }),
        client.invalidateQueries({ queryKey: inviteKeys.public(token), exact: true }),
      ]);
    },
  });
}

export function useDeclineInviteMutation(api: ApiClient) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (token: string) => api.declineInvite(token),
    onSettled: (_data, _error, token) => Promise.all([
      invalidateWithFreshRead(client, { queryKey: inviteKeys.public(token), exact: true }),
      invalidateWithFreshRead(client, { queryKey: inviteKeys.personal }),
    ]),
  });
}

export function useAcceptPersonalInviteMutation(api: ApiClient) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.acceptPersonalInvite(id),
    onSuccess: () => invalidateWithFreshRead(client, { queryKey: authKeys.me }),
    onSettled: () => invalidateWithFreshRead(client, { queryKey: inviteKeys.personal }),
  });
}

export function useDeclinePersonalInviteMutation(api: ApiClient) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.declinePersonalInvite(id),
    onSettled: () => invalidateWithFreshRead(client, { queryKey: inviteKeys.personal }),
  });
}

export function useUpdateMemberRoleMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ userId, role }: UpdateMemberRoleInput) => api.updateMemberRole(userId, role, { workspaceId: wsId }),
    onSuccess: async () => {
      await Promise.all([
        invalidateWithFreshRead(client, { queryKey: workKeys.members(wsId) }),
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
        invalidateWithFreshRead(client, { queryKey: workKeys.members(wsId) }),
        client.invalidateQueries({ queryKey: authKeys.me }),
      ]);
    },
  });
}

/** Revokes every session and personal token of the member's account; membership is unchanged. */
export function useSignOutMemberMutation(api: ApiClient, wsId: string) {
  return useMutation({
    mutationFn: (userId: string) => api.signOutMember(userId, { workspaceId: wsId }),
  });
}

export function useSetGuestProjectsMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ userId, projectIds }: SetGuestProjectsInput) => api.setGuestProjects(userId, projectIds, { workspaceId: wsId }),
    onSuccess: async (result, { userId }) => {
      client.setQueryData(workKeys.guestProjects(wsId, userId), result);
      await invalidateWithFreshRead(client, { queryKey: workKeys.members(wsId) });
    },
  });
}
