import { queryOptions, useQuery } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";
import type { GetRuntimeMetricsInput, RuntimeMetricsScope } from "./schema";

export function runtimesQueryOptions(api: ApiClient, wsId: string) {
  return queryOptions({ queryKey: workKeys.runtimes(wsId), queryFn: ({ signal }) => api.listRuntimes({ workspaceId: wsId, signal }) });
}

export function runtimeProfilesQueryOptions(api: ApiClient, wsId: string) {
  return queryOptions({
    queryKey: workKeys.runtimeProfiles(wsId),
    queryFn: ({ signal }) => api.listRuntimeProfiles({ workspaceId: wsId, signal }),
  });
}

export function useRuntimeProfiles(api: ApiClient, wsId: string, options?: { enabled?: boolean }) {
  return useQuery({
    ...runtimeProfilesQueryOptions(api, wsId),
    ...(options?.enabled !== undefined ? { enabled: options.enabled } : {}),
  });
}

export function localSkillsQueryOptions(api: ApiClient, wsId: string, runtimeId: string) {
  return queryOptions({ queryKey: workKeys.localSkills(wsId, runtimeId), queryFn: ({ signal }) => api.listRuntimeLocalSkills(runtimeId, { workspaceId: wsId, signal }) });
}

// Listing models may probe the runtime's CLI, so every consumer shares one policy: reuse a result for a minute
// and never retry automatically (a 502/504 retry would run the slow probe again). The abort signal is left
// unused on purpose: switching runtime or closing the form lets an in-flight probe finish and land in the cache.
export function runtimeModelsQueryOptions(api: ApiClient, wsId: string, runtimeId: string) {
  return queryOptions({
    queryKey: workKeys.runtimeModels(wsId, runtimeId),
    queryFn: () => api.listRuntimeModels(runtimeId, {}, { workspaceId: wsId }),
    staleTime: 60_000,
    retry: false,
  });
}

// Provider readiness runs the same CLI probe as the model list, so it shares that policy.
export function runtimeProvidersQueryOptions(api: ApiClient, wsId: string, runtimeId: string) {
  return queryOptions({
    queryKey: workKeys.runtimeProviders(wsId, runtimeId),
    queryFn: () => api.listRuntimeProviders(runtimeId, {}, { workspaceId: wsId }),
    staleTime: 60_000,
    retry: false,
  });
}

export function runtimeMetricsQueryOptions(
  api: ApiClient,
  wsId: string,
  runtimeId: string,
  input: GetRuntimeMetricsInput = {},
) {
  const days = input.days ?? 180;
  const scope: RuntimeMetricsScope = input.scope ?? "runtime";
  return queryOptions({
    queryKey: workKeys.runtimeMetrics(wsId, runtimeId, days, scope),
    queryFn: ({ signal }) => api.getRuntimeMetrics(runtimeId, { days, scope }, { workspaceId: wsId, signal }),
  });
}

export function useRuntimeMetrics(
  api: ApiClient,
  wsId: string,
  runtimeId: string,
  input: GetRuntimeMetricsInput = {},
  options?: { enabled?: boolean },
) {
  return useQuery({
    ...runtimeMetricsQueryOptions(api, wsId, runtimeId, input),
    ...(options?.enabled !== undefined ? { enabled: options.enabled } : {}),
  });
}
