import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";

export function workflowsQueryOptions(api: ApiClient, wsId: string) {
  return queryOptions({ queryKey: workKeys.workflows(wsId), queryFn: () => api.listWorkflows() });
}

export function workflowQueryOptions(api: ApiClient, wsId: string, id: string) {
  return queryOptions({ queryKey: workKeys.workflow(wsId, id), queryFn: () => api.getWorkflow(id) });
}
