import { useMutation, useQueryClient, type QueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../api/client";
import { workKeys, workPrefixes } from "../workspace/work-keys";
import type { CommentList, CreateCommentInput, UpdateCommentInput } from "./schema";

async function refreshThread(client: QueryClient, wsId: string, issueId: string, attachmentsChanged: boolean) {
  await Promise.all([
    client.invalidateQueries({ queryKey: workKeys.comments(wsId, issueId), exact: true }),
    attachmentsChanged && client.invalidateQueries({ queryKey: workKeys.issueAttachments(wsId, issueId), exact: true }),
  ]);
}

export function useCreateCommentMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ issueId, input }: { issueId: string; input: CreateCommentInput }) => api.createComment(issueId, input),
    onSuccess: async ({ comment, triggeredRuns, runInputs }) => {
      const invalidations: Promise<unknown>[] = [
        refreshThread(client, wsId, comment.issueId, comment.attachments.length > 0),
      ];
      if (triggeredRuns.length > 0 || runInputs.length > 0) {
        invalidations.push(
          client.invalidateQueries({ queryKey: workPrefixes.issueRuns(wsId) }),
          client.invalidateQueries({ queryKey: workPrefixes.runs(wsId) }),
        );
        const runIds = new Set([
          ...triggeredRuns.map(run => run.id),
          ...runInputs.map(input => input.runId),
        ]);
        for (const runId of runIds) {
          invalidations.push(client.invalidateQueries({ queryKey: workKeys.runInputs(wsId, runId), exact: true }));
        }
      }
      await Promise.all(invalidations);
    },
  });
}

export function useUpdateCommentMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ id, input }: { id: string; input: UpdateCommentInput }) => api.updateComment(id, input),
    onSuccess: comment => refreshThread(client, wsId, comment.issueId, false),
  });
}

export function useDeleteCommentMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ id }: { issueId: string; id: string }) => api.deleteComment(id),
    onMutate: ({ issueId, id }) =>
      client.getQueryData<CommentList>(workKeys.comments(wsId, issueId))?.comments.find(comment => comment.id === id),
    onSuccess: (_, { issueId }, before) => refreshThread(client, wsId, issueId, before?.attachments.length !== 0),
  });
}

export function useResolveCommentMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ issueId, commentId, resolved }: { issueId: string; commentId: string; resolved: boolean }) =>
      api.resolveComment(issueId, commentId, resolved, { workspaceId: wsId }),
    onSuccess: async (updated, { issueId }) => {
      const key = workKeys.comments(wsId, issueId);
      client.setQueryData<CommentList>(key, current => current ? {
        ...current,
        comments: current.comments.map(item => item.id === updated.id ? updated : item),
      } : current);
      await refreshThread(client, wsId, updated.issueId || issueId, false);
    },
  });
}

export function useToggleCommentReactionMutation(api: ApiClient, wsId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ issueId, commentId, emoji }: { issueId: string; commentId: string; emoji: string }) =>
      api.toggleCommentReaction(issueId, commentId, emoji, { workspaceId: wsId }),
    onSuccess: async ({ reactions }, { issueId, commentId }) => {
      const key = workKeys.comments(wsId, issueId);
      client.setQueryData<CommentList>(key, current => current ? {
        ...current,
        comments: current.comments.map(item => item.id === commentId ? { ...item, reactions } : item),
      } : current);
      await refreshThread(client, wsId, issueId, false);
    },
  });
}
