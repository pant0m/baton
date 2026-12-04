import { queryOptions, useQuery } from "@tanstack/react-query";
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

export function projectMembersQueryOptions(api: ApiClient, wsId: string, projectId: string) {
  return queryOptions({
    queryKey: workKeys.projectMembers(wsId, projectId),
    queryFn: ({ signal }) => api.listProjectMembers(projectId, { workspaceId: wsId, signal }),
  });
}

export function projectActivitiesQueryOptions(api: ApiClient, wsId: string, projectId: string) {
  return queryOptions({
    queryKey: workKeys.projectActivities(wsId, projectId),
    queryFn: ({ signal }) => api.listProjectActivities(projectId, { workspaceId: wsId, signal }),
  });
}

export function projectSubscriptionQueryOptions(api: ApiClient, wsId: string, projectId: string) {
  return queryOptions({
    queryKey: workKeys.projectSubscription(wsId, projectId),
    queryFn: ({ signal }) => api.getProjectSubscription(projectId, { workspaceId: wsId, signal }),
  });
}

export function useProjectMembers(api: ApiClient, wsId: string, projectId: string, options?: { enabled?: boolean }) {
  return useQuery({
    ...projectMembersQueryOptions(api, wsId, projectId),
    ...(options?.enabled !== undefined ? { enabled: options.enabled } : {}),
  });
}

export function useProjectSubscription(api: ApiClient, wsId: string, projectId: string, options?: { enabled?: boolean }) {
  return useQuery({
    ...projectSubscriptionQueryOptions(api, wsId, projectId),
    ...(options?.enabled !== undefined ? { enabled: options.enabled } : {}),
  });
}
