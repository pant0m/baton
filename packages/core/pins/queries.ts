import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";

export function pinsQueryOptions(api: ApiClient, wsId: string) {
  return queryOptions({ queryKey: workKeys.pins(wsId), queryFn: ({ signal }) => api.listPins({ workspaceId: wsId, signal }) });
}
