import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";

export const inviteKeys = {
  public: (token: string) => ["invite", token] as const,
  personal: ["personal-invites"] as const,
};

export function personalInvitesQueryOptions(api: ApiClient, userId: string) {
  return queryOptions({
    queryKey: [...inviteKeys.personal, userId],
    queryFn: ({ signal }) => api.listPersonalInvites({ signal }),
  });
}

export function membersQueryOptions(api: ApiClient, wsId: string) {
  return queryOptions({
    queryKey: workKeys.members(wsId),
    queryFn: ({ signal }) => api.listMembers({ workspaceId: wsId, signal }),
  });
}

export function workspaceInvitesQueryOptions(api: ApiClient, wsId: string) {
  return queryOptions({
    queryKey: workKeys.invites(wsId),
    queryFn: ({ signal }) => api.listWorkspaceInvites({ workspaceId: wsId, signal }),
  });
}

export function publicInviteQueryOptions(api: ApiClient, token: string) {
  return queryOptions({
    queryKey: inviteKeys.public(token),
    queryFn: ({ signal }) => api.getPublicInvite(token, { signal }),
    retry: false,
  });
}

export function guestProjectsQueryOptions(api: ApiClient, wsId: string, userId: string) {
  return queryOptions({
    queryKey: workKeys.guestProjects(wsId, userId),
    queryFn: ({ signal }) => api.getGuestProjects(userId, { workspaceId: wsId, signal }),
  });
}
