import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient, WriteScope } from "../api/client";
import { workKeys, workPrefixes } from "../workspace/work-keys";
import type { LinkIssuePullRequestInput } from "./schema";

export function linkIssuePullRequest(
  client: ApiClient,
  issueId: string,
  input: LinkIssuePullRequestInput,
  scope?: WriteScope,
) {
  return client.linkIssuePullRequest(issueId, input, scope);
}

export function unlinkIssuePullRequest(
  client: ApiClient,
  issueId: string,
  prId: string,
  scope?: WriteScope,
) {
  return client.unlinkIssuePullRequest(issueId, prId, scope);
}

export function useLinkIssuePullRequestMutation(api: ApiClient, wsId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ issueId, input }: { issueId: string; input: LinkIssuePullRequestInput }) =>
      linkIssuePullRequest(api, issueId, input, { workspaceId: wsId }),
    onSuccess: async (_, { issueId }) => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: workKeys.issuePullRequests(wsId, issueId), exact: true }),
        queryClient.invalidateQueries({ queryKey: workPrefixes.issue(wsId) }),
      ]);
    },
  });
}

export function useUnlinkIssuePullRequestMutation(api: ApiClient, wsId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ issueId, prId }: { issueId: string; prId: string }) =>
      unlinkIssuePullRequest(api, issueId, prId, { workspaceId: wsId }),
    onSuccess: async (_, { issueId }) => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: workKeys.issuePullRequests(wsId, issueId), exact: true }),
        queryClient.invalidateQueries({ queryKey: workPrefixes.issue(wsId) }),
      ]);
    },
  });
}
