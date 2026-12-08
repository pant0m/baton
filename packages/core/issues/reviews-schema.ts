import { z } from "zod";
import { actorSchema, timestamp } from "../api/work-fields";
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
        status_key: z.string().optional(),
        delivery: z.string().optional(),
        submitted_at: timestamp.nullish(),
        issue_updated_at: timestamp.nullish(),
        assignee: actorSchema.nullish(),
      })
      .transform((r) => ({
        id: r.id,
        issueId: r.issue_id,
        round: r.round_no,
        ...(r.submitted_by_id && r.submitted_by_type ? {submittedBy:{id:r.submitted_by_id,type:r.submitted_by_type}} : {}),
        ...(r.file_count !== undefined ? {fileCount:r.file_count, additions:r.additions ?? 0, deletions:r.deletions ?? 0} : {}),
        identifier: r.identifier,
        title: r.title,
        ...(r.status_key !== undefined ? { statusKey: r.status_key } : {}),
        ...(r.delivery !== undefined ? { delivery: r.delivery } : {}),
        ...(r.submitted_at ? { submittedAt: r.submitted_at } : {}),
        ...(r.issue_updated_at ? { issueUpdatedAt: r.issue_updated_at } : {}),
        ...(r.assignee !== undefined ? { assignee: r.assignee } : {}),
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
