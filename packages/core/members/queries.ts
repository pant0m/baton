import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";

export const inviteKeys = {
  public: (token: string) => ["invite", token] as const,
};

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

export function departureImpactQueryOptions(api: ApiClient, wsId: string, userId: string) {
  return queryOptions({
    queryKey: workKeys.departureImpact(wsId, userId),
    queryFn: ({ signal }) => api.getDepartureImpact(userId, { workspaceId: wsId, signal }),
    staleTime: 0,
  });
}

export function guestProjectsQueryOptions(api: ApiClient, wsId: string, userId: string) {
  return queryOptions({
    queryKey: workKeys.guestProjects(wsId, userId),
    queryFn: ({ signal }) => api.getGuestProjects(userId, { workspaceId: wsId, signal }),
  });
}
