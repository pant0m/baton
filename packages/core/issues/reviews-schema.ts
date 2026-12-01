import { z } from "zod";
import {
  FrozenDeliverableSnapshotSchema,
  IssueReviewSchema,
  type FrozenDeliverableSnapshot,
  type IssueReview,
} from "../reviews/schema";

export {
  FrozenDeliverableSnapshotSchema,
  IssueReviewSchema,
  type FrozenDeliverableSnapshot,
  type IssueReview,
};

export const ReviewListSchema = z.object({
  reviews: z.array(IssueReviewSchema),
});

export const PendingReviewsSchema = z.object({
  reviews: z.array(
    z
      .object({
        id: z.string(),
        issue_id: z.string(),
        round_no: z.number().int(),
        identifier: z.string(),
        title: z.string(),
      })
      .transform((r) => ({
        id: r.id,
        issueId: r.issue_id,
        round: r.round_no,
        identifier: r.identifier,
        title: r.title,
      })),
  ),
});

export type IssueReviews = z.infer<typeof ReviewListSchema>;
export type PendingReviews = z.infer<typeof PendingReviewsSchema>;
export type ReviewDecisionInput = {
  state: "approved" | "returned" | "cancelled";
  reason?: string;
  backStatusKey?: string;
};
