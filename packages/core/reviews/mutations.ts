import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ApiClient, WriteScope } from "../api/client";
import { refreshReviewDiff } from "../workspace/invalidation";
import type { CreateReviewLineCommentInput } from "./schema";

export function createReviewLineComment(
  client: ApiClient,
  issueId: string,
  reviewId: string,
  input: CreateReviewLineCommentInput,
  scope?: WriteScope,
) {
  return client.createReviewLineComment(issueId, reviewId, input, scope);
}

export function deleteReviewLineComment(
  client: ApiClient,
  issueId: string,
  reviewId: string,
  commentId: string,
  scope?: WriteScope,
) {
  return client.deleteReviewLineComment(issueId, reviewId, commentId, scope);
}

export interface CreateReviewLineCommentVariables {
  issueId: string;
  reviewId: string;
  input: CreateReviewLineCommentInput;
}

export interface DeleteReviewLineCommentVariables {
  issueId: string;
  reviewId: string;
  commentId: string;
}

export function useCreateReviewLineCommentMutation(api: ApiClient, wsId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ issueId, reviewId, input }: CreateReviewLineCommentVariables) =>
      createReviewLineComment(api, issueId, reviewId, input, { workspaceId: wsId }),
    onSuccess: (_, { issueId, reviewId }) => refreshReviewDiff(queryClient, wsId, issueId, reviewId),
  });
}

export function useDeleteReviewLineCommentMutation(api: ApiClient, wsId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ issueId, reviewId, commentId }: DeleteReviewLineCommentVariables) =>
      deleteReviewLineComment(api, issueId, reviewId, commentId, { workspaceId: wsId }),
    onSuccess: (_, { issueId, reviewId }) => refreshReviewDiff(queryClient, wsId, issueId, reviewId),
  });
}
