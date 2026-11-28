import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";

export function workflowsQueryOptions(api: ApiClient, wsId: string) {
  return queryOptions({ queryKey: workKeys.workflows(wsId), queryFn: ({ signal }) => api.listWorkflows({ workspaceId: wsId, signal }) });
}

export function workflowQueryOptions(api: ApiClient, wsId: string, id: string) {
  return queryOptions({ queryKey: workKeys.workflow(wsId, id), queryFn: ({ signal }) => api.getWorkflow(id, { workspaceId: wsId, signal }) });
}
