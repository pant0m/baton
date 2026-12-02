import { queryOptions, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys, workPrefixes } from "../workspace/work-keys";
import { invalidateWithFreshRead } from "./cache";

export * from "./peer-asks-schema";

export function issuePeerAsksQueryOptions(api: ApiClient, wsId: string, issueRef: string) {
  return queryOptions({
    queryKey: workKeys.issuePeerAsks(wsId, issueRef),
    queryFn: ({ signal }) => api.listIssuePeerAsks(issueRef, { workspaceId: wsId, signal }),
  });
}

export function useIssuePeerAsks(
  api: ApiClient,
  wsId: string,
  issueRef: string,
  options?: { enabled?: boolean },
) {
  const supported = typeof (api as Partial<ApiClient>).listIssuePeerAsks === "function";
  return useQuery({
    ...issuePeerAsksQueryOptions(api, wsId, issueRef),
    enabled: Boolean(issueRef) && supported && (options?.enabled ?? true),
  });
}

export function useReplyPeerAskMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workPrefixes.issuePeerAsks(wsId), "reply"],
    mutationFn: ({
      issueRef,
      askId,
      body,
    }: {
      issueRef: string;
      issueId?: string;
      askId: string;
      body: string;
    }) => api.replyIssuePeerAsk(issueRef, askId, { body }, { workspaceId: wsId }),
    onSuccess: async (peerAsk, { issueRef, issueId }) => {
      const resolvedIssueId = peerAsk.issueId || issueId || issueRef;
      await Promise.all([
        invalidateWithFreshRead(client, { queryKey: workKeys.issuePeerAsks(wsId, issueRef), exact: true }),
        resolvedIssueId !== issueRef
          ? invalidateWithFreshRead(client, { queryKey: workKeys.issuePeerAsks(wsId, resolvedIssueId), exact: true })
          : undefined,
        invalidateWithFreshRead(client, { queryKey: workKeys.comments(wsId, resolvedIssueId), exact: true }),
        invalidateWithFreshRead(client, { queryKey: workPrefixes.issueRuns(wsId) }),
      ]);
    },
  });
}

export function useCancelPeerAskMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: [...workPrefixes.issuePeerAsks(wsId), "cancel"],
    mutationFn: ({ issueRef, askId }: { issueRef: string; askId: string }) =>
      api.cancelIssuePeerAsk(issueRef, askId, { workspaceId: wsId }),
    onSuccess: async (peerAsk, { issueRef }) => {
      const resolvedIssueId = peerAsk.issueId || issueRef;
      await Promise.all([
        invalidateWithFreshRead(client, { queryKey: workKeys.issuePeerAsks(wsId, issueRef), exact: true }),
        resolvedIssueId !== issueRef
          ? invalidateWithFreshRead(client, { queryKey: workKeys.issuePeerAsks(wsId, resolvedIssueId), exact: true })
          : undefined,
        invalidateWithFreshRead(client, { queryKey: workPrefixes.issueRuns(wsId) }),
      ]);
    },
  });
}
