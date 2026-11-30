import { queryOptions } from "@tanstack/react-query";
import type { ApiClient, RequestScope } from "../api/client";
import { workKeys } from "../workspace/work-keys";

export function fetchAutopilots(client: ApiClient, scope?: RequestScope) {
  return client.listAutopilots(scope);
}

export function autopilotsQueryOptions(api: ApiClient, wsId: string) {
  return queryOptions({
    queryKey: workKeys.autopilots(wsId),
    queryFn: ({ signal }) => fetchAutopilots(api, { workspaceId: wsId, signal }),
  });
}

export function fetchAutopilotRuns(client: ApiClient, autopilotId: string, scope?: RequestScope) {
  return client.listAutopilotRuns(autopilotId, scope);
}

export function autopilotRunsQueryOptions(api: ApiClient, wsId: string, autopilotId: string) {
  return queryOptions({
    queryKey: workKeys.autopilotRuns(wsId, autopilotId),
    queryFn: ({ signal }) => fetchAutopilotRuns(api, autopilotId, { workspaceId: wsId, signal }),
  });
}

export function fetchCronPreview(api: ApiClient, expr: string, tz?: string, scope?: RequestScope) {
  return api.previewAutopilotCron(expr, tz, scope);
}
