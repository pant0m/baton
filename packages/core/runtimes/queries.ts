import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";

export function runtimesQueryOptions(api: ApiClient, wsId: string) {
  return queryOptions({ queryKey: workKeys.runtimes(wsId), queryFn: () => api.listRuntimes() });
}

export function localSkillsQueryOptions(api: ApiClient, wsId: string, runtimeId: string) {
  return queryOptions({ queryKey: workKeys.localSkills(wsId, runtimeId), queryFn: () => api.listRuntimeLocalSkills(runtimeId) });
}

export function runtimeModelsQueryOptions(api: ApiClient, wsId: string, runtimeId: string) {
  return queryOptions({ queryKey: workKeys.runtimeModels(wsId, runtimeId), queryFn: () => api.listRuntimeModels(runtimeId) });
}
