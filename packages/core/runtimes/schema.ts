import { z } from "zod";
import { withUnknown } from "../api/work-fields";

const timestamp = z.iso.datetime({ offset: true });

export const RuntimeCapabilitiesSchema = z.object({
  local_worktree: z.boolean().optional().default(false),
  docker_sandbox: z.boolean().optional().default(false),
}).transform(row => ({
  localWorktree: row.local_worktree,
  dockerSandbox: row.docker_sandbox,
}));

export const RuntimeSchema = z.object({
  id: z.string(),
  workspace_id: z.string(),
  owner_user_id: z.string(),
  machine_id: z.string(),
  machine_name: z.string(),
  cli_kind: z.string(),
  cli_version: z.string(),
  max_concurrency: z.number().int(),
  capabilities: RuntimeCapabilitiesSchema.optional().default({ localWorktree: false, dockerSandbox: false }),
  boot_id: z.string(),
  generation: z.number().int(),
  last_heartbeat_at: timestamp,
  created_at: timestamp,
  updated_at: timestamp,
  online: z.boolean(),
}).transform((row) => ({
  id: row.id,
  workspaceId: row.workspace_id,
  ownerUserId: row.owner_user_id,
  machineId: row.machine_id,
  machineName: row.machine_name,
  cliKind: row.cli_kind,
  cliVersion: row.cli_version,
  maxConcurrency: row.max_concurrency,
  capabilities: row.capabilities,
  bootId: row.boot_id,
  generation: row.generation,
  lastHeartbeatAt: row.last_heartbeat_at,
  createdAt: row.created_at,
  updatedAt: row.updated_at,
  online: row.online,
}));

export const RuntimeListSchema = z.object({ runtimes: z.array(RuntimeSchema) });

export const BrowseDirsResponseSchema = z.object({
  current_path: z.string(),
  parent_path: z.string(),
  home_path: z.string(),
  entries: z.array(z.object({ name: z.string(), path: z.string() })).nullable(),
  truncated: z.boolean(),
  is_git_repo: z.boolean().optional().default(false),
}).transform((row) => ({
  currentPath: row.current_path,
  parentPath: row.parent_path,
  homePath: row.home_path,
  entries: row.entries ?? [],
  truncated: row.truncated,
  isGitRepo: row.is_git_repo,
}));

export const LocalSkillCandidateSchema = z.object({
  candidate_id: z.string(),
  name: z.string(),
  description: z.string(),
  file_count: z.number().int().nonnegative(),
  total_bytes: z.number().int().nonnegative(),
  source: z.string().optional().default(""),
}).transform(({ candidate_id, file_count, total_bytes, ...skill }) => ({
  ...skill, candidateId: candidate_id, fileCount: file_count, totalBytes: total_bytes,
}));

export const LocalSkillScanSchema = z.object({
  skills: z.array(LocalSkillCandidateSchema).nullable().transform(skills => skills ?? []),
});

export const RuntimeModelSchema = z.object({
  id: z.string(),
  provider: z.string().default(""),
  model_id: z.string().default(""),
  name: z.string().default(""),
}).transform(({ model_id, ...model }) => ({ ...model, modelId: model_id }));

// An empty defaultModel means the runtime did not report which model it falls back to.
export const RuntimeModelListSchema = z.object({
  default_model: z.string().default(""),
  models: z.array(RuntimeModelSchema).nullable().transform(models => models ?? []),
}).transform(({ default_model, models }) => ({ defaultModel: default_model, models }));

export const RuntimeProviderReadinessSchema = withUnknown(["ready", "not_ready", "invalid"]);
export const RuntimeProviderAuthTypeSchema = withUnknown(["oauth", "api_key", "env"]);

// Readiness only: the runtime checks that credentials are present and valid, it never reports remaining quota.
export const RuntimeProviderStatusSchema = z.object({
  provider: z.string(),
  status: RuntimeProviderReadinessSchema,
  auth_type: z.string().nullish().transform(value => value ? RuntimeProviderAuthTypeSchema.parse(value) : null),
  reason: z.string().nullish().transform(value => value ?? ""),
  expires_at: timestamp.nullish().transform(value => value ?? null),
  model_count: z.number().int().nonnegative().nullish().transform(value => value ?? 0),
}).transform(row => ({
  provider: row.provider,
  status: row.status,
  authType: row.auth_type,
  reason: row.reason,
  expiresAt: row.expires_at,
  modelCount: row.model_count,
}));

// checkedAt is when the runtime last probed; an empty defaultModel means it did not report one.
export const RuntimeProviderListSchema = z.object({
  checked_at: timestamp.nullish().transform(value => value ?? null),
  default_model: z.string().nullish().transform(value => value ?? ""),
  providers: z.array(RuntimeProviderStatusSchema).nullish().transform(providers => providers ?? []),
}).transform(row => ({ checkedAt: row.checked_at, defaultModel: row.default_model, providers: row.providers }));

export const DeleteRuntimeResultSchema = z.object({
  deleted_runtime_id: z.string(),
  unbound_agent_ids: z.array(z.string()).nullish().transform(ids => ids ?? []),
}).transform(row => ({ deletedRuntimeId: row.deleted_runtime_id, unboundAgentIds: row.unbound_agent_ids }));

export const DaemonSetupTokenResponseSchema = z.object({
  id: z.string(),
  token: z.string(),
  token_prefix: z.string(),
  expires_at: timestamp,
  context_url: z.string().nullish().transform(value => value ?? ""),
  install_script_url: z.string().nullish().transform(value => value ?? ""),
  prompt: z.string(),
}).transform(row => ({
  id: row.id,
  token: row.token,
  tokenPrefix: row.token_prefix,
  expiresAt: row.expires_at,
  contextUrl: row.context_url,
  installScriptUrl: row.install_script_url,
  prompt: row.prompt,
}));

export interface ListRuntimeModelsInput {
  /** Bypass the server's model cache and probe the runtime now. */
  refresh?: boolean;
}

export interface ListRuntimeProvidersInput {
  /** Bypass the server's cached readiness and probe the runtime now. */
  refresh?: boolean;
}

export type Runtime = z.infer<typeof RuntimeSchema>;
export type RuntimeList = z.infer<typeof RuntimeListSchema>;
export type BrowseDirsResponse = z.infer<typeof BrowseDirsResponseSchema>;
export type LocalSkillCandidate = z.infer<typeof LocalSkillCandidateSchema>;
export type LocalSkillScan = z.infer<typeof LocalSkillScanSchema>;
export type RuntimeModel = z.infer<typeof RuntimeModelSchema>;
export type DeleteRuntimeResult = z.infer<typeof DeleteRuntimeResultSchema>;
export type DaemonSetupTokenResponse = z.infer<typeof DaemonSetupTokenResponseSchema>;
export type RuntimeModelList = z.infer<typeof RuntimeModelListSchema>;
export type RuntimeProviderReadiness = z.infer<typeof RuntimeProviderReadinessSchema>;
export type RuntimeProviderAuthType = z.infer<typeof RuntimeProviderAuthTypeSchema>;
export type RuntimeProviderStatus = z.infer<typeof RuntimeProviderStatusSchema>;
export type RuntimeProviderList = z.infer<typeof RuntimeProviderListSchema>;
