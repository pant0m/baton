import { queryOptions } from "@tanstack/react-query";
import type { ApiClient, RequestScope } from "../api/client";
import { workKeys } from "../workspace/work-keys";
import type { SearchCategory, SearchWorkspaceInput } from "./schema";

export function fetchWorkspaceSearch(client: ApiClient, input: SearchWorkspaceInput, scope?: RequestScope) {
  return client.searchWorkspace(input, scope);
}

export function workspaceSearchQueryOptions(api: ApiClient, wsId: string, input: SearchWorkspaceInput) {
  const category: SearchCategory = input.category && input.category !== "all" ? input.category : "all";
  const limit = input.limit ?? 24;
  return queryOptions({
    queryKey: workKeys.workspaceSearch(wsId, input.q, category, limit),
    queryFn: ({ signal }) => fetchWorkspaceSearch(api, { q: input.q, category, limit }, { workspaceId: wsId, signal }),
  });
}
