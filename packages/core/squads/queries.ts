import { queryOptions, useQuery } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";
import type { ListSquadsInput } from "./schema";

export function squadsQueryOptions(api: ApiClient, wsId: string, options: ListSquadsInput = {}) {
  return queryOptions({
    queryKey: workKeys.squads(wsId, options.includeArchived),
    queryFn: ({ signal }) => api.listSquads(options, { workspaceId: wsId, signal }),
  });
}

export function squadQueryOptions(api: ApiClient, wsId: string, id: string) {
  return queryOptions({
    queryKey: workKeys.squad(wsId, id),
    queryFn: ({ signal }) => api.getSquad(id, { workspaceId: wsId, signal }),
  });
}

export function squadBriefPreviewQueryOptions(api: ApiClient, wsId: string, squadId: string) {
  return queryOptions({
    queryKey: workKeys.squadBriefPreview(wsId, squadId),
    queryFn: ({ signal }) => api.getSquadBriefPreview(squadId, { workspaceId: wsId, signal }),
  });
}

export function squadActiveGraphQueryOptions(api: ApiClient, wsId: string, squadId: string) {
  return queryOptions({
    queryKey: workKeys.squadActiveGraph(wsId, squadId),
    queryFn: ({ signal }) => api.getSquadActiveGraph(squadId, { workspaceId: wsId, signal }),
  });
}

export function useSquads(api: ApiClient, wsId: string, options: ListSquadsInput & { enabled?: boolean } = {}) {
  const { enabled, ...input } = options;
  return useQuery({ ...squadsQueryOptions(api, wsId, input), enabled });
}

export function useSquad(api: ApiClient, wsId: string, id: string, options?: { enabled?: boolean }) {
  return useQuery({ ...squadQueryOptions(api, wsId, id), enabled: options?.enabled });
}

export function useSquadBriefPreview(api: ApiClient, wsId: string, squadId: string, options?: { enabled?: boolean }) {
  return useQuery({ ...squadBriefPreviewQueryOptions(api, wsId, squadId), enabled: options?.enabled });
}

export function useSquadActiveGraph(api: ApiClient, wsId: string, squadId: string, options?: { enabled?: boolean }) {
  return useQuery({ ...squadActiveGraphQueryOptions(api, wsId, squadId), enabled: options?.enabled });
}
