import { queryOptions, useQuery } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys } from "../workspace/work-keys";

export function encryptionStatusQueryOptions(api: ApiClient, wsId: string) {
  return queryOptions({
    queryKey: workKeys.securityEncryption(wsId),
    queryFn: ({ signal }) => api.getEncryptionStatus({ workspaceId: wsId, signal }),
  });
}

export function useEncryptionStatus(api: ApiClient, wsId: string, options?: { enabled?: boolean }) {
  return useQuery({
    ...encryptionStatusQueryOptions(api, wsId),
    ...(options?.enabled !== undefined ? { enabled: options.enabled } : {}),
  });
}
