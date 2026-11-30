import { z } from "zod";
import { timestamp, withUnknown } from "../api/work-fields";

export const PullRequestProviderSchema = withUnknown(["github", "gitlab", "gitea"]);
export const PullRequestStateSchema = withUnknown(["open", "draft", "merged", "closed"]);

export type PullRequestProvider = z.infer<typeof PullRequestProviderSchema>;
export type PullRequestState = z.infer<typeof PullRequestStateSchema>;

export const IssuePullRequestSchema = z.object({
  id: z.string(),
  workspace_id: z.string(),
  issue_id: z.string(),
  provider: PullRequestProviderSchema,
  repo_full_name: z.string().nullish().transform((value) => value ?? ""),
  number: z.number().int().nonnegative().optional().default(0),
  title: z.string().nullish().transform((value) => value ?? ""),
  url: z.string(),
  head_branch: z.string().nullish().transform((value) => value ?? ""),
  state: PullRequestStateSchema,
  ci_status: z.string().nullish().transform((value) => value ?? ""),
  additions: z.number().int().nonnegative().nullish().transform((value) => value ?? 0),
  deletions: z.number().int().nonnegative().nullish().transform((value) => value ?? 0),
  changed_files: z.number().int().nonnegative().nullish().transform((value) => value ?? 0),
  link_source: z.string().nullish().transform((value) => value ?? ""),
  merged_at: timestamp.nullish().transform((value) => value ?? null),
  created_at: timestamp,
  updated_at: timestamp,
}).transform(({
  workspace_id,
  issue_id,
  repo_full_name,
  head_branch,
  ci_status,
  changed_files,
  link_source,
  merged_at,
  created_at,
  updated_at,
  ...pr
}) => ({
  ...pr,
  workspaceId: workspace_id,
  issueId: issue_id,
  repoFullName: repo_full_name,
  headBranch: head_branch,
  ciStatus: ci_status,
  changedFiles: changed_files,
  linkSource: link_source,
  mergedAt: merged_at,
  createdAt: created_at,
  updatedAt: updated_at,
}));

export const IssuePullRequestListSchema = z.object({
  pull_requests: z.array(IssuePullRequestSchema).nullish().transform((items) => items ?? []),
}).transform(({ pull_requests }) => ({
  pullRequests: pull_requests,
}));

const IssuePullRequestEnvelopeSchema = z.object({
  pull_request: IssuePullRequestSchema,
}).transform(({ pull_request }) => pull_request);

export function parseIssuePullRequestResponse(data: unknown): IssuePullRequest {
  const envelope = IssuePullRequestEnvelopeSchema.safeParse(data);
  if (envelope.success) return envelope.data;
  return IssuePullRequestSchema.parse(data);
}

export type IssuePullRequest = z.infer<typeof IssuePullRequestSchema>;
export type IssuePullRequestList = z.infer<typeof IssuePullRequestListSchema>;

export interface LinkIssuePullRequestInput {
  url: string;
  title?: string;
  provider?: Exclude<PullRequestProvider, "unknown">;
  repoFullName?: string;
  number?: number;
  headBranch?: string;
  state?: Exclude<PullRequestState, "unknown">;
}

export function linkIssuePullRequestBody(input: LinkIssuePullRequestInput) {
  return {
    url: input.url,
    ...(input.title !== undefined ? { title: input.title } : {}),
    ...(input.provider !== undefined ? { provider: input.provider } : {}),
    ...(input.repoFullName !== undefined ? { repo_full_name: input.repoFullName } : {}),
    ...(input.number !== undefined ? { number: input.number } : {}),
    ...(input.headBranch !== undefined ? { head_branch: input.headBranch } : {}),
    ...(input.state !== undefined ? { state: input.state } : {}),
  };
}
