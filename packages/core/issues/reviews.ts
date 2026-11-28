import { queryOptions } from "@tanstack/react-query";
import { z } from "zod";
import type { ApiClient } from "../api/client";
import { timestamp } from "../api/work-fields";

export const ReviewListSchema = z.object({
  reviews: z.array(
    z
      .object({
        id: z.string(),
        issue_id: z.string(),
        workflow_id: z.string(),
        round_no: z.number().int(),
        status_key: z.string(),
        state: z.enum(["pending", "approved", "returned", "cancelled", "unknown"]).catch("unknown"),
        reviewer_id: z.string(),
        submitted_by_type: z.string(),
        submitted_by_id: z.string(),
        return_to_type: z.string(),
        return_to_id: z.string(),
        step_criteria: z.string(),
        issue_criteria: z.string(),
        delivery: z.string(),
        source_comment_id: z.string().nullable(),
        comment_revision: z.number().int().nullable(),
        source_run_id: z.string().nullable(),
        next_status_key: z.string(),
        back_status_key: z.string().nullable(),
        decision_by: z.string().nullable(),
        decision_reason: z.string(),
        submitted_at: timestamp,
        decided_at: timestamp.nullable(),
        invalidated_at: timestamp.nullable(),
      })
      .transform((r) => ({
        id: r.id,
        issueId: r.issue_id,
        workflowId: r.workflow_id,
        round: r.round_no,
        statusKey: r.status_key,
        state: r.state,
        reviewerId: r.reviewer_id,
        submittedBy: { type: r.submitted_by_type, id: r.submitted_by_id },
        squadId: r.return_to_type === "squad" ? r.return_to_id : null,
        stepCriteria: r.step_criteria,
        issueCriteria: r.issue_criteria,
        delivery: r.delivery,
        commentId: r.source_comment_id,
        commentRevision: r.comment_revision,
        runId: r.source_run_id,
        nextStatusKey: r.next_status_key,
        backStatusKey: r.back_status_key,
        decidedBy: r.decision_by,
        reason: r.decision_reason,
        submittedAt: r.submitted_at,
        decidedAt: r.decided_at,
        invalidatedAt: r.invalidated_at,
      })),
  ),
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
export const reviewKeys = {
  all: (ws: string) => ["ws", ws, "issue-reviews"] as const,
  issue: (ws: string, id: string) => ["ws", ws, "issue-reviews", "issue", id] as const,
  mine: (ws: string, user: string) => ["ws", ws, "issue-reviews", "mine", user] as const,
};
export const issueReviewsQuery = (api: ApiClient, ws: string, id: string) =>
  queryOptions({
    queryKey: reviewKeys.issue(ws, id),
    queryFn: () => api.listIssueReviews(id),
  });
export const myReviewsQuery = (api: ApiClient, ws: string, user: string) =>
  queryOptions({
    queryKey: reviewKeys.mine(ws, user),
    queryFn: () => api.listMyReviews(),
  });
