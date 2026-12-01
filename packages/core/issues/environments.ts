import { queryOptions, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys, workPrefixes } from "../workspace/work-keys";
import { invalidateWithFreshRead } from "./cache";
import type { ControlIssueEnvironmentInput } from "./environments-schema";

export * from "./environments-schema";

export function issueEnvironmentsQueryOptions(api: ApiClient, wsId: string, issueId: string) {
  return queryOptions({
    queryKey: workKeys.issueEnvironments(wsId, issueId),
    queryFn: ({ signal }) => api.listIssueEnvironments(issueId, { workspaceId: wsId, signal }),
  });
}

export function useIssueEnvironments(
  api: ApiClient,
  wsId: string,
  issueId: string,
  options?: { enabled?: boolean },
) {
  return useQuery({
    ...issueEnvironmentsQueryOptions(api, wsId, issueId),
    ...(options?.enabled !== undefined ? { enabled: options.enabled } : {}),
  });
}

export function issueEnvironmentLogsQueryOptions(api: ApiClient, wsId: string, issueId: string, envId: string) {
  return queryOptions({
    queryKey: workKeys.issueEnvironmentLogs(wsId, issueId, envId),
    queryFn: ({ signal }) => api.getIssueEnvironmentLogs(issueId, envId, { workspaceId: wsId, signal }),
  });
}

export function useIssueEnvironmentLogs(
  api: ApiClient,
  wsId: string,
  issueId: string,
  envId: string,
  options?: { enabled?: boolean; refetchInterval?: number | false },
) {
  return useQuery({
    ...issueEnvironmentLogsQueryOptions(api, wsId, issueId, envId),
    ...(options?.enabled !== undefined ? { enabled: options.enabled } : {}),
    ...(options?.refetchInterval !== undefined ? { refetchInterval: options.refetchInterval } : {}),
  });
}

export function useControlIssueEnvironment(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workPrefixes.issueEnvironments(wsId), "control"],
    mutationFn: ({ issueId, input }: { issueId: string; input: ControlIssueEnvironmentInput }) =>
      api.controlIssueEnvironment(issueId, input, { workspaceId: wsId }),
    onSuccess: async (_, { issueId }) => {
      await invalidateWithFreshRead(client, {
        queryKey: workKeys.issueEnvironments(wsId, issueId),
        exact: false,
      });
    },
  });
}
