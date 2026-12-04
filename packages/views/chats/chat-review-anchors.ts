import { myReviewsQuery, type ChatMessage, type PendingReviews } from "@baton/core";
import { useQuery } from "@tanstack/react-query";
import { useMemo } from "react";
import { useApi } from "../platform/api-context";
import { issueMentionIds } from "../shared/mention-text";

export function useChatReviewAnchors(
  workspaceId: string, viewerId: string, chiefId: string | undefined, messages: readonly ChatMessage[],
) {
  const api = useApi();
  const latestByIssue = useMemo(() => {
    const anchors = new Map<string, string>();
    if (!chiefId) return anchors;
    for (const message of messages) {
      if (message.role !== "assistant" || message.status !== "committed" || message.authorId !== chiefId) continue;
      for (const issueId of issueMentionIds(message.body)) anchors.set(issueId, message.id);
    }
    return anchors;
  }, [chiefId, messages]);
  const queue = useQuery({
    ...myReviewsQuery(api, workspaceId, viewerId),
    enabled: latestByIssue.size > 0,
  });
  const reviewsByMessage = new Map<string, PendingReviews["reviews"]>();
  if (!queue.isSuccess) return reviewsByMessage;
  for (const review of queue.data.reviews) {
    const messageId = latestByIssue.get(review.issueId);
    if (messageId === undefined) continue;
    const reviews = reviewsByMessage.get(messageId) ?? [];
    reviews.push(review);
    reviewsByMessage.set(messageId, reviews);
  }
  return reviewsByMessage;
}
