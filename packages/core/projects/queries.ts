import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";

export function projectsQueryOptions(api: ApiClient, wsId: string) {
  return queryOptions({ queryKey: workKeys.projects(wsId), queryFn: ({ signal }) => api.listProjects({ workspaceId: wsId, signal }) });
}

export function projectQueryOptions(api: ApiClient, wsId: string, id: string) {
  return queryOptions({ queryKey: workKeys.project(wsId, id), queryFn: ({ signal }) => api.getProject(id, { workspaceId: wsId, signal }) });
}

export function projectResourcesQueryOptions(api: ApiClient, wsId: string, projectId: string) {
  return queryOptions({ queryKey: workKeys.projectResources(wsId, projectId), queryFn: ({ signal }) => api.listProjectResources(projectId, { workspaceId: wsId, signal }) });
}
