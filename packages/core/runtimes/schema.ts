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

export const runtimeSharingModes = ["private", "members", "workspace"] as const;
export type RuntimeSharingMode = (typeof runtimeSharingModes)[number];
// Servers without runtime sharing let the whole workspace use every runtime.
const RuntimeSharingModeSchema = withUnknown(runtimeSharingModes).optional().transform(mode => mode ?? "workspace");

export const RuntimeSchema = z.object({
  id: z.string(),
  workspace_id: z.string(),
  owner_user_id: z.string(),
  machine_id: z.string(),
  machine_name: z.string(),
  reported_machine_name: z.string().optional(),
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
  sharing_mode: RuntimeSharingModeSchema,
  // Filled in only for members who manage the runtime.
  shared_user_ids: z.array(z.string()).optional().default([]),
}).transform((row) => ({
  id: row.id,
  workspaceId: row.workspace_id,
  ownerUserId: row.owner_user_id,
  machineId: row.machine_id,
  machineName: row.machine_name,
  reportedMachineName: row.reported_machine_name ?? row.machine_name,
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
  sharingMode: row.sharing_mode,
  sharedUserIds: row.shared_user_ids,
}));

export const RuntimeListSchema = z.object({ runtimes: z.array(RuntimeSchema) });

export interface UpdateRuntimeSharingInput {
  sharingMode: RuntimeSharingMode;
  sharedUserIds: readonly string[];
}

export function updateRuntimeSharingBody(input: UpdateRuntimeSharingInput) {
  return {
    sharing_mode: input.sharingMode,
    shared_user_ids: input.sharingMode === "members" ? [...input.sharedUserIds] : [],
  };
}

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
  // Empty when the runtime does not say which thinking levels the model accepts.
  thinking_levels: z.array(z.string()).nullish().transform(levels => levels ?? []).catch([]),
}).transform(({ model_id, thinking_levels, ...model }) => ({ ...model, modelId: model_id, thinkingLevels: thinking_levels }));

// A model the runtime's CLI names but cannot run on that machine, with the CLI's own reason.
export const RuntimeUnavailableModelSchema = z.object({
  id: z.string(),
  name: z.string().default(""),
  reason: z.string().default(""),
});

// An empty defaultModel means the runtime did not report which model it falls back to.
// Executors before unavailable models were reported omit the list.
export const RuntimeModelListSchema = z.object({
  default_model: z.string().default(""),
  models: z.array(RuntimeModelSchema).nullable().transform(models => models ?? []),
  unavailable: z.array(RuntimeUnavailableModelSchema).nullish().transform(models => models ?? []).catch([]),
}).transform(({ default_model, ...lists }) => ({ defaultModel: default_model, ...lists }));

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

export const RuntimeProfileSchema = z.object({
  id: z.string(),
  workspace_id: z.string(),
  created_by: z.string().nullish().transform(value => value ?? ""),
  machine_id: z.string().nullish().transform(value => value ?? ""),
  name: z.string(),
  slug: z.string(),
  runtime_key: z.string(),
  protocol_family: z.string(),
  command_path: z.string(),
  fixed_args: z.array(z.string()).nullish().transform(items => items ?? []),
  env_keys: z.array(z.string()).nullish().transform(items => items ?? []),
  description: z.string().nullish().transform(value => value ?? ""),
  enabled: z.boolean().optional().default(true),
  created_at: timestamp,
  updated_at: timestamp,
}).transform(row => ({
  id: row.id,
  workspaceId: row.workspace_id,
  createdBy: row.created_by,
  machineId: row.machine_id,
  name: row.name,
  slug: row.slug,
  runtimeKey: row.runtime_key,
  protocolFamily: row.protocol_family,
  commandPath: row.command_path,
  fixedArgs: row.fixed_args,
  envKeys: row.env_keys,
  description: row.description,
  enabled: row.enabled,
  createdAt: row.created_at,
  updatedAt: row.updated_at,
}));

export const RuntimeProfileListSchema = z.object({
  profiles: z.array(RuntimeProfileSchema).nullish().transform(items => items ?? []),
});

const RuntimeProfileEnvelopeSchema = z.object({
  profile: RuntimeProfileSchema,
}).transform(({ profile }) => profile);

export function parseRuntimeProfileResponse(data: unknown): RuntimeProfile {
  const envelope = RuntimeProfileEnvelopeSchema.safeParse(data);
  if (envelope.success) return envelope.data;
  return RuntimeProfileSchema.parse(data);
}

export const DeleteRuntimeProfileResultSchema = z.object({
  deleted: z.boolean().optional().default(true),
});

export interface CreateRuntimeProfileInput {
  name: string;
  slug: string;
  protocolFamily: string;
  commandPath: string;
  fixedArgs: string[];
  envOverrides: Record<string, string>;
  machineId: string;
  description?: string;
  enabled?: boolean;
}

export interface UpdateRuntimeProfileInput {
  name?: string;
  commandPath?: string;
  fixedArgs?: string[];
  envOverrides?: Record<string, string>;
  machineId?: string;
  description?: string;
  enabled?: boolean;
}

export function createRuntimeProfileBody(input: CreateRuntimeProfileInput) {
  return {
    name: input.name,
    slug: input.slug,
    protocol_family: input.protocolFamily,
    command_path: input.commandPath,
    fixed_args: [...input.fixedArgs],
    env_overrides: { ...input.envOverrides },
    machine_id: input.machineId,
    ...(input.description !== undefined ? { description: input.description } : {}),
    ...(input.enabled !== undefined ? { enabled: input.enabled } : {}),
  };
}

export function updateRuntimeProfileBody(input: UpdateRuntimeProfileInput) {
  return {
    ...(input.name !== undefined ? { name: input.name } : {}),
    ...(input.commandPath !== undefined ? { command_path: input.commandPath } : {}),
    ...(input.fixedArgs !== undefined ? { fixed_args: [...input.fixedArgs] } : {}),
    ...(input.envOverrides !== undefined ? { env_overrides: { ...input.envOverrides } } : {}),
    ...(input.machineId !== undefined ? { machine_id: input.machineId } : {}),
    ...(input.description !== undefined ? { description: input.description } : {}),
    ...(input.enabled !== undefined ? { enabled: input.enabled } : {}),
  };
}

export function deriveRuntimeProfileSlug(name: string): string {
  return name
    .toLowerCase()
    .replace(/[^a-z0-9]+/gu, "-")
    .replace(/^-+|-+$/gu, "")
    .slice(0, 25)
    .replace(/-+$/gu, "");
}

export function isValidRuntimeProfileSlug(slug: string): boolean {
  return /^[a-z0-9](?:[a-z0-9_-]{0,38}[a-z0-9])?$/u.test(slug);
}

export interface ListRuntimeModelsInput {
  /** Bypass the server's model cache and probe the runtime now. */
  refresh?: boolean;
}

export interface ListRuntimeProvidersInput {
  /** Bypass the server's cached readiness and probe the runtime now. */
  refresh?: boolean;
}

export const RuntimeMetricsScopeSchema = z.enum(["runtime", "machine"]);

export const RUNTIME_RATE_LIMIT_WINDOW_KINDS = ["5h", "7d", "daily", "requests"] as const;
export type RuntimeRateLimitWindowKind = (typeof RUNTIME_RATE_LIMIT_WINDOW_KINDS)[number];

const nonnegInt = z.number().int().nonnegative().nullish().transform(value => value ?? 0);
const nonnegNumber = z.number().nonnegative().nullish().transform(value => value ?? 0);
const listOf = <T extends z.ZodType>(item: T) => z.array(item).nullish().transform(items => items ?? []);

export const RuntimeDailyMetricSchema = z.object({
  date: z.string(),
  run_count: nonnegInt,
  completed_runs: nonnegInt,
  failed_runs: nonnegInt,
  total_tokens: nonnegInt,
  cost_usd: nonnegNumber,
}).transform(row => ({
  date: row.date,
  runCount: row.run_count,
  completedRuns: row.completed_runs,
  failedRuns: row.failed_runs,
  totalTokens: row.total_tokens,
  costUsd: row.cost_usd,
}));

export const RuntimeRateLimitSchema = z.object({
  id: z.string().nullish().transform(value => value ?? ""),
  runtime_id: z.string(),
  window_kind: z.string(),
  utilization_pct: nonnegNumber,
  resets_at: z.string().nullish().transform(value => value ?? null),
  detail: z.string().nullish().transform(value => value ?? ""),
  updated_at: z.string().nullish().transform(value => value ?? ""),
}).transform(row => ({
  id: row.id,
  runtimeId: row.runtime_id,
  windowKind: row.window_kind,
  utilizationPct: row.utilization_pct,
  resetsAt: row.resets_at,
  detail: row.detail,
  updatedAt: row.updated_at,
}));

export const RuntimeRateLimitListSchema = z.object({
  rate_limits: listOf(RuntimeRateLimitSchema),
}).transform(({ rate_limits }) => ({
  rateLimits: rate_limits,
}));

export const RuntimeMetricsSchema = z.object({
  runtime_id: z.string(),
  machine_id: z.string().nullish().transform(value => value ?? ""),
  days: z.number().int().positive().nullish().transform(value => value ?? 180),
  daily: listOf(RuntimeDailyMetricSchema),
  rate_limits: listOf(RuntimeRateLimitSchema),
}).transform(row => ({
  runtimeId: row.runtime_id,
  machineId: row.machine_id,
  days: row.days,
  daily: row.daily,
  rateLimits: row.rate_limits,
}));

export interface GetRuntimeMetricsInput {
  days?: number;
  scope?: RuntimeMetricsScope;
}

export interface RuntimeRateLimitWindowInput {
  windowKind: string;
  utilizationPct: number;
  resetsAt?: string | null;
  detail?: string;
}

export interface UpsertRuntimeRateLimitsInput {
  windows: readonly RuntimeRateLimitWindowInput[];
}

export function upsertRuntimeRateLimitsBody(input: UpsertRuntimeRateLimitsInput) {
  return {
    windows: input.windows.map(window => ({
      window_kind: window.windowKind,
      utilization_pct: window.utilizationPct,
      resets_at: window.resetsAt ?? null,
      detail: window.detail ?? "",
    })),
  };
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
export type RuntimeUnavailableModel = z.infer<typeof RuntimeUnavailableModelSchema>;
export type RuntimeProviderReadiness = z.infer<typeof RuntimeProviderReadinessSchema>;
export type RuntimeProviderAuthType = z.infer<typeof RuntimeProviderAuthTypeSchema>;
export type RuntimeProviderStatus = z.infer<typeof RuntimeProviderStatusSchema>;
export type RuntimeProviderList = z.infer<typeof RuntimeProviderListSchema>;
export type RuntimeProfile = z.infer<typeof RuntimeProfileSchema>;
export type RuntimeProfileList = z.infer<typeof RuntimeProfileListSchema>;
export type DeleteRuntimeProfileResult = z.infer<typeof DeleteRuntimeProfileResultSchema>;
export type RuntimeMetricsScope = z.infer<typeof RuntimeMetricsScopeSchema>;
export type RuntimeDailyMetric = z.infer<typeof RuntimeDailyMetricSchema>;
export type RuntimeRateLimit = z.infer<typeof RuntimeRateLimitSchema>;
export type RuntimeRateLimitList = z.infer<typeof RuntimeRateLimitListSchema>;
export type RuntimeMetrics = z.infer<typeof RuntimeMetricsSchema>;
