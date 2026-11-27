import { queryOptions, useQuery } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys, workPrefixes } from "../workspace/work-keys";
import type { ListSquadsInput } from "./schema";

export const squadKeys = {
  all: (wsId: string) => workPrefixes.squads(wsId),
  list: (wsId: string, includeArchived = false) => workKeys.squads(wsId, includeArchived),
  detailPrefix: (wsId: string) => workPrefixes.squad(wsId),
  detail: (wsId: string, id: string) => workKeys.squad(wsId, id),
} as const;

export function squadsQueryOptions(api: ApiClient, wsId: string, options: ListSquadsInput = {}) {
  return queryOptions({
    queryKey: squadKeys.list(wsId, options.includeArchived),
    queryFn: () => api.listSquads(options),
  });
}

export function squadQueryOptions(api: ApiClient, wsId: string, id: string) {
  return queryOptions({
    queryKey: squadKeys.detail(wsId, id),
    queryFn: () => api.getSquad(id),
  });
}

export function useSquads(api: ApiClient, wsId: string, options: ListSquadsInput & { enabled?: boolean } = {}) {
  const { enabled, ...input } = options;
  return useQuery({ ...squadsQueryOptions(api, wsId, input), enabled });
}

export function useSquad(api: ApiClient, wsId: string, id: string, options?: { enabled?: boolean }) {
  return useQuery({ ...squadQueryOptions(api, wsId, id), enabled: options?.enabled });
}
