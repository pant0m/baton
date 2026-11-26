import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";

export function projectsQueryOptions(api: ApiClient, wsId: string) {
  return queryOptions({ queryKey: workKeys.projects(wsId), queryFn: () => api.listProjects() });
}

export function projectQueryOptions(api: ApiClient, wsId: string, id: string) {
  return queryOptions({ queryKey: workKeys.project(wsId, id), queryFn: () => api.getProject(id) });
}

export function projectResourcesQueryOptions(api: ApiClient, wsId: string, projectId: string) {
  return queryOptions({ queryKey: workKeys.projectResources(wsId, projectId), queryFn: () => api.listProjectResources(projectId) });
}
