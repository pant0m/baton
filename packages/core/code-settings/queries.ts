import { queryOptions } from "@tanstack/react-query";
import type { ApiClient, RequestScope } from "../api/client";
import { workKeys } from "../workspace/work-keys";

export function fetchWorkspaceCodeSettings(client: ApiClient, scope?: RequestScope) {
  return client.getWorkspaceCodeSettings(scope);
}

export function workspaceCodeSettingsQueryOptions(client: ApiClient, workspaceId: string) {
  return queryOptions({
    queryKey: workKeys.codeSettings(workspaceId),
    queryFn: ({ signal }) => fetchWorkspaceCodeSettings(client, { workspaceId, signal }),
  });
}

export function fetchWorkspaceRepositories(client: ApiClient, scope?: RequestScope) {
  return client.listWorkspaceRepositories(scope);
}

export function workspaceRepositoriesQueryOptions(client: ApiClient, workspaceId: string) {
  return queryOptions({
    queryKey: workKeys.workspaceRepositories(workspaceId),
    queryFn: ({ signal }) => fetchWorkspaceRepositories(client, { workspaceId, signal }),
  });
}
