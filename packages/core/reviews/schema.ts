import { z } from "zod";
import { timestamp, withUnknown } from "../api/work-fields";
import { DeliverableKindSchema } from "../issues/deliverables-schema";

export const FrozenDeliverableSnapshotSchema = z
  .object({
    deliverable_id: z.string().nullish(),
    id: z.string().nullish(),
    slot_key: z.string().nullish().transform((value) => value ?? ""),
    title: z.string().nullish().transform((value) => value ?? ""),
    kind: DeliverableKindSchema.nullish().transform((value) => value ?? "file"),
    version: z.number().int().positive().nullish(),
    accepted_version: z.number().int().positive().nullish(),
    current_version: z.number().int().positive().nullish(),
    attachment_id: z.string().nullish().transform((value) => value ?? null),
    doc_id: z.string().nullish().transform((value) => value ?? null),
    doc_revision: z.number().int().nullish().transform((value) => value ?? null),
    external_url: z.string().nullish(),
    url: z.string().nullish(),
    current_url: z.string().nullish(),
    filename: z.string().nullish(),
    current_filename: z.string().nullish(),
    content_type: z.string().nullish(),
    current_content_type: z.string().nullish(),
    size: z.number().int().nonnegative().nullish(),
    current_size: z.number().int().nonnegative().nullish(),
    change_note: z.string().nullish().transform((value) => value ?? ""),
  })
  .transform((raw) => ({
    deliverableId: raw.deliverable_id ?? raw.id ?? "",
    slotKey: raw.slot_key,
    title: raw.title,
    kind: raw.kind,
    version: raw.version ?? raw.accepted_version ?? raw.current_version ?? 1,
    attachmentId: raw.attachment_id,
    docId: raw.doc_id,
    docRevision: raw.doc_revision,
    externalUrl: raw.external_url ?? raw.url ?? raw.current_url ?? "",
    filename: raw.filename ?? raw.current_filename ?? "",
    contentType: raw.content_type ?? raw.current_content_type ?? "",
    size: raw.size ?? raw.current_size ?? 0,
    changeNote: raw.change_note,
  }));

export type FrozenDeliverableSnapshot = z.infer<typeof FrozenDeliverableSnapshotSchema>;

const frozenDeliverableSnapshotArray = z.preprocess((val) => {
  if (typeof val === "string") {
    if (!val.trim()) return [];
    try {
      return JSON.parse(val) as unknown;
    } catch {
      return [];
    }
  }
  return val;
}, z.array(FrozenDeliverableSnapshotSchema).nullish().transform((v) => v ?? []));

export const ReviewLineSideSchema = withUnknown(["new", "old"]);
export const ReviewLineCommentAuthorTypeSchema = withUnknown(["member", "agent", "squad"]);

export const ReviewLineCommentSchema = z.object({
  id: z.string(),
  workspace_id: z.string().optional(),
  issue_id: z.string(),
  review_id: z.string(),
  run_id: z.string().nullish().transform((value) => value ?? null),
  file_path: z.string(),
  line_side: ReviewLineSideSchema,
  line_number: z.number().int().positive(),
  end_line_number: z.number().int().positive().nullish().transform((value) => value ?? null),
  code_snippet: z.string().nullish().transform((value) => value ?? ""),
  body: z.string(),
  author_type: ReviewLineCommentAuthorTypeSchema,
  author_id: z.string(),
  author_name: z.string().nullish().transform((value) => value ?? ""),
  resolved_at: timestamp.nullish().transform((value) => value ?? null),
  created_at: timestamp,
}).transform(({
  workspace_id,
  issue_id,
  review_id,
  run_id,
  file_path,
  line_side,
  line_number,
  end_line_number,
  code_snippet,
  author_type,
  author_id,
  author_name,
  resolved_at,
  created_at,
  ...comment
}) => ({
  ...comment,
  ...(workspace_id === undefined ? {} : { workspaceId: workspace_id }),
  issueId: issue_id,
  reviewId: review_id,
  runId: run_id,
  filePath: file_path,
  lineSide: line_side,
  lineNumber: line_number,
  endLineNumber: end_line_number,
  codeSnippet: code_snippet,
  authorType: author_type,
  authorId: author_id,
  authorName: author_name,
  resolvedAt: resolved_at,
  createdAt: created_at,
}));

export const IssueReviewSchema = z
  .object({
    id: z.string(),
    issue_id: z.string(),
    automatic: z.boolean().optional(),
    waiting_for_merge: z.boolean().optional(),
    processing_until: timestamp.nullish(),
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
    pr_url: z.string().nullish(),
    next_status_key: z.string(),
    back_status_key: z.string().nullable(),
    decision_by: z.string().nullable(),
    decision_reason: z.string(),
    line_comments: z.array(ReviewLineCommentSchema).nullish().transform((items) => items ?? []),
    frozen_deliverables: frozenDeliverableSnapshotArray,
    submitted_at: timestamp,
    decided_at: timestamp.nullable(),
    invalidated_at: timestamp.nullable(),
  })
  .transform((r) => ({
    id: r.id,
    issueId: r.issue_id,
    ...(r.automatic ? { automatic: true } : {}),
    ...(r.waiting_for_merge ? { waitingForMerge: true } : {}),
    ...(r.processing_until ? { processingUntil: r.processing_until } : {}),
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
    ...(r.pr_url ? { prUrl: r.pr_url } : {}),
    nextStatusKey: r.next_status_key,
    backStatusKey: r.back_status_key,
    decidedBy: r.decision_by,
    reason: r.decision_reason,
    lineComments: r.line_comments,
    frozenDeliverables: r.frozen_deliverables,
    submittedAt: r.submitted_at,
    decidedAt: r.decided_at,
    invalidatedAt: r.invalidated_at,
  }));

export type IssueReview = z.infer<typeof IssueReviewSchema>;

export const RunDiffFileStatusSchema = withUnknown(["A", "M", "D", "R"]);

export const RunDiffFileSchema = z.object({
  path: z.string(),
  status: RunDiffFileStatusSchema.optional().default("M"),
  additions: z.number().int().nonnegative().optional().default(0),
  deletions: z.number().int().nonnegative().optional().default(0),
  binary: z.boolean().optional().default(false),
});

const diffFileList = z.union([
  z.array(RunDiffFileSchema),
  z.string().transform((raw): z.infer<typeof RunDiffFileSchema>[] => {
    if (!raw.trim()) return [];
    try {
      const parsed: unknown = JSON.parse(raw);
      const checked = z.array(RunDiffFileSchema).safeParse(parsed);
      return checked.success ? checked.data : [];
    } catch {
      return [];
    }
  }),
]).nullish();

export const RunDiffSchema = z.object({
  run_id: z.string(),
  workspace_id: z.string().optional(),
  issue_id: z.string().nullish().transform((value) => value ?? null),
  base_sha: z.string().nullish().transform((value) => value ?? ""),
  head_sha: z.string().nullish().transform((value) => value ?? ""),
  machine_id: z.string().optional(),
  directory: z.string().optional(),
  target_branch: z.string().optional(),
  cumulative: z.boolean().optional(),
  branch_name: z.string().nullish().transform((value) => value ?? ""),
  files: diffFileList,
  files_json: diffFileList,
  patch_text: z.string().nullish().transform((value) => value ?? ""),
  truncated: z.boolean().optional().default(false),
  secret_redacted: z.boolean().optional().default(false),
  total_additions: z.number().int().nonnegative().optional().default(0),
  total_deletions: z.number().int().nonnegative().optional().default(0),
  created_at: timestamp.nullish().transform((value) => value ?? null),
}).transform(({
  run_id,
  workspace_id,
  issue_id,
  base_sha,
  head_sha,
  branch_name, machine_id, directory, target_branch, cumulative,
  files,
  files_json,
  patch_text,
  truncated,
  secret_redacted,
  total_additions,
  total_deletions,
  created_at,
}) => ({
  runId: run_id,
  ...(workspace_id === undefined ? {} : { workspaceId: workspace_id }),
  issueId: issue_id,
  baseSha: base_sha,
  headSha: head_sha,
  ...(cumulative ? {cumulative, machineId: machine_id, directory, targetBranch: target_branch} : {}),
  branchName: branch_name,
  files: files ?? files_json ?? [],
  patchText: patch_text,
  truncated,
  secretRedacted: secret_redacted,
  totalAdditions: total_additions,
  totalDeletions: total_deletions,
  createdAt: created_at,
}));

export const ReviewDiffResponseSchema = z.object({
  review_id: z.string(),
  run_id: z.string().nullish().transform((value) => value ?? null),
  diff: RunDiffSchema.nullish().transform((value) => value ?? null),
  changed_files: z.array(z.string()).nullish().transform((items) => items ?? null),
  line_comments: z.array(ReviewLineCommentSchema).nullish().transform((items) => items ?? []),
}).transform(({ review_id, run_id, diff, changed_files, line_comments }) => ({
  reviewId: review_id,
  runId: run_id,
  diff,
  changedFiles: changed_files,
  lineComments: line_comments,
}));

const ReviewLineCommentEnvelopeSchema = z.union([
  z.object({ line_comment: ReviewLineCommentSchema }).transform(({ line_comment }) => line_comment),
  z.object({ comment: ReviewLineCommentSchema }).transform(({ comment }) => comment),
]);

export function parseReviewLineCommentResponse(data: unknown): ReviewLineComment {
  const envelope = ReviewLineCommentEnvelopeSchema.safeParse(data);
  if (envelope.success) return envelope.data;
  return ReviewLineCommentSchema.parse(data);
}

export type RunDiffFileStatus = z.infer<typeof RunDiffFileStatusSchema>;
export type RunDiffFile = z.infer<typeof RunDiffFileSchema>;
export type RunDiff = z.infer<typeof RunDiffSchema>;
export type ReviewLineSide = z.infer<typeof ReviewLineSideSchema>;
export type ReviewLineCommentAuthorType = z.infer<typeof ReviewLineCommentAuthorTypeSchema>;
export type ReviewLineComment = z.infer<typeof ReviewLineCommentSchema>;
export type ReviewDiffResponse = z.infer<typeof ReviewDiffResponseSchema>;

export interface CreateReviewLineCommentInput {
  filePath: string;
  lineSide: "new" | "old";
  lineNumber: number;
  endLineNumber?: number | null;
  codeSnippet?: string;
  body: string;
}

export function createReviewLineCommentBody(input: CreateReviewLineCommentInput) {
  return {
    file_path: input.filePath,
    line_side: input.lineSide,
    line_number: input.lineNumber,
    ...(input.endLineNumber !== undefined ? { end_line_number: input.endLineNumber } : {}),
    ...(input.codeSnippet !== undefined ? { code_snippet: input.codeSnippet } : {}),
    body: input.body,
  };
}
