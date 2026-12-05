import { queryOptions, useQuery } from "@tanstack/react-query";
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

export function memberOverviewQueryOptions(api: ApiClient, wsId: string, userId: string) {
  return queryOptions({
    queryKey: workKeys.memberOverview(wsId, userId),
    queryFn: ({ signal }) => api.getMemberOverview(userId, { workspaceId: wsId, signal }),
    refetchInterval: 30_000,
    retry: false,
  });
}

export function membersQueryOptions(api: ApiClient, wsId: string, search = "", group?: "members" | "guests") {
  return queryOptions({
    queryKey: search || group ? [...workKeys.members(wsId), search, group ?? "all"] : workKeys.members(wsId),
    queryFn: ({ signal }) => {
      const scope = { workspaceId: wsId, signal };
      return search || group ? api.listMembers(scope, search, group) : api.listMembers(scope);
    },
  });
}

// Small directories already fit in the cache. Search on the server when its list limit was reached.
export function useMemberDirectory(api: ApiClient, wsId: string, search: string, group?: "members" | "guests") {
  const directory = useQuery(membersQueryOptions(api, wsId));
  const remote = directory.data?.truncated === true && Boolean(search || group);
  const filtered = useQuery({ ...membersQueryOptions(api, wsId, search.trim(), group), enabled: remote });
  return { directory, matching: remote ? filtered : directory };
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
