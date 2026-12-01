import { z } from "zod";
import { timestamp, withUnknown } from "../api/work-fields";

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
  branch_name,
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
  branchName: branch_name,
  files: files ?? files_json ?? [],
  patchText: patch_text,
  truncated,
  secretRedacted: secret_redacted,
  totalAdditions: total_additions,
  totalDeletions: total_deletions,
  createdAt: created_at,
}));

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

export const ReviewDiffResponseSchema = z.object({
  review_id: z.string(),
  run_id: z.string().nullish().transform((value) => value ?? null),
  diff: RunDiffSchema.nullish().transform((value) => value ?? null),
  line_comments: z.array(ReviewLineCommentSchema).nullish().transform((items) => items ?? []),
}).transform(({ review_id, run_id, diff, line_comments }) => ({
  reviewId: review_id,
  runId: run_id,
  diff,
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
