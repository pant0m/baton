import { z } from "zod";
import { timestamp, withUnknown } from "../api/work-fields";

export const WorkspaceCodeSettingsSchema = z.object({
  pr_sidebar_enabled: z.boolean(),
  auto_link_pr: z.boolean(),
  add_co_authored_by: z.boolean(),
  on_pr_merged_status_key: z.string(),
  github_oauth_configured: z.boolean().optional().default(false),
  vcs_webhook_secret_configured: z.boolean().optional().default(false),
}).transform(({
  pr_sidebar_enabled,
  auto_link_pr,
  add_co_authored_by,
  on_pr_merged_status_key,
  github_oauth_configured,
  vcs_webhook_secret_configured,
}) => ({
  prSidebarEnabled: pr_sidebar_enabled,
  autoLinkPr: auto_link_pr,
  addCoAuthoredBy: add_co_authored_by,
  onPrMergedStatusKey: on_pr_merged_status_key,
  githubOauthConfigured: github_oauth_configured,
  vcsWebhookSecretConfigured: vcs_webhook_secret_configured,
}));

export const WorkspaceCodeSettingsEnvelopeSchema = z.object({
  code_settings: WorkspaceCodeSettingsSchema,
}).transform(({ code_settings }) => code_settings);

export type WorkspaceCodeSettings = z.infer<typeof WorkspaceCodeSettingsSchema>;

export interface UpdateWorkspaceCodeSettingsInput {
  prSidebarEnabled?: boolean;
  autoLinkPr?: boolean;
  addCoAuthoredBy?: boolean;
  onPrMergedStatusKey?: string;
  vcsWebhookSecret?: string;
}

export function updateWorkspaceCodeSettingsBody(input: UpdateWorkspaceCodeSettingsInput) {
  return {
    ...(input.prSidebarEnabled !== undefined ? { pr_sidebar_enabled: input.prSidebarEnabled } : {}),
    ...(input.autoLinkPr !== undefined ? { auto_link_pr: input.autoLinkPr } : {}),
    ...(input.addCoAuthoredBy !== undefined ? { add_co_authored_by: input.addCoAuthoredBy } : {}),
    ...(input.onPrMergedStatusKey !== undefined ? { on_pr_merged_status_key: input.onPrMergedStatusKey } : {}),
    ...(input.vcsWebhookSecret !== undefined ? { vcs_webhook_secret: input.vcsWebhookSecret } : {}),
  };
}

export function parseWorkspaceCodeSettingsResponse(data: unknown): WorkspaceCodeSettings {
  const envelope = WorkspaceCodeSettingsEnvelopeSchema.safeParse(data);
  if (envelope.success) return envelope.data;
  return WorkspaceCodeSettingsSchema.parse(data);
}

export const WorkspaceRepositoryKindSchema = withUnknown(["repository", "local_directory"]);
export type WorkspaceRepositoryKind = z.infer<typeof WorkspaceRepositoryKindSchema>;

export const WorkspaceRepositorySchema = z.object({
  id: z.string(),
  project_id: z.string(),
  project_name: z.string(),
  project_icon: z.string().nullish().transform((value) => value ?? ""),
  kind: WorkspaceRepositoryKindSchema,
  label: z.string().nullish().transform((value) => value ?? ""),
  ref: z.record(z.string(), z.unknown()).nullish().transform((value) => value ?? {}),
  created_at: timestamp,
}).transform(({ project_id, project_name, project_icon, created_at, ...repository }) => ({
  ...repository,
  projectId: project_id,
  projectName: project_name,
  projectIcon: project_icon,
  createdAt: created_at,
}));

export const WorkspaceRepositoryListSchema = z.object({
  repositories: z.array(WorkspaceRepositorySchema).nullish().transform((repositories) => repositories ?? []),
});

export type WorkspaceRepository = z.infer<typeof WorkspaceRepositorySchema>;
export type WorkspaceRepositoryList = z.infer<typeof WorkspaceRepositoryListSchema>;
