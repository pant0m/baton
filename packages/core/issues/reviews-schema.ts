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
        submitted_by_id: z.string().optional(),
        submitted_by_type: z.string().optional(),
        file_count: z.number().int().optional(),
        additions: z.number().int().optional(),
        deletions: z.number().int().optional(),
        identifier: z.string(),
        title: z.string(),
      })
      .transform((r) => ({
        id: r.id,
        issueId: r.issue_id,
        round: r.round_no,
        ...(r.submitted_by_id && r.submitted_by_type ? {submittedBy:{id:r.submitted_by_id,type:r.submitted_by_type}} : {}),
        ...(r.file_count !== undefined ? {fileCount:r.file_count, additions:r.additions ?? 0, deletions:r.deletions ?? 0} : {}),
        identifier: r.identifier,
        title: r.title,
      })),
  ),
});

export type IssueReviews = z.infer<typeof ReviewListSchema>;
export type PendingReviews = z.infer<typeof PendingReviewsSchema>;
export type ReviewDecisionInput = {
  state: "approved" | "returned" | "cancelled";
  approveOnly?: boolean;
  reason?: string;
  backStatusKey?: string;
};
