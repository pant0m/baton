import { z } from "zod";

const timestamp = z.iso.datetime({ offset: true });

export const RuntimeSchema = z.object({
  id: z.string(),
  workspace_id: z.string(),
  owner_user_id: z.string(),
  machine_id: z.string(),
  machine_name: z.string(),
  cli_kind: z.string(),
  cli_version: z.string(),
  max_concurrency: z.number().int(),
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
}).transform((row) => ({
  currentPath: row.current_path,
  parentPath: row.parent_path,
  homePath: row.home_path,
  entries: row.entries ?? [],
  truncated: row.truncated,
}));

export const LocalSkillCandidateSchema = z.object({
  candidate_id: z.string(),
  name: z.string(),
  description: z.string(),
  file_count: z.number().int().nonnegative(),
  total_bytes: z.number().int().nonnegative(),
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
  reasoning: z.boolean().default(false),
  context_window: z.number().int().nonnegative().optional(),
  max_tokens: z.number().int().nonnegative().optional(),
}).transform(({ model_id, context_window, max_tokens, ...model }) => ({
  ...model,
  modelId: model_id,
  ...(context_window !== undefined && { contextWindow: context_window }),
  ...(max_tokens !== undefined && { maxTokens: max_tokens }),
}));

export const RuntimeModelListSchema = z.object({
  default_model: z.string().optional(),
  models: z.array(RuntimeModelSchema).nullable().transform(models => models ?? []),
}).transform(({ default_model, models }) => ({
  ...(default_model ? { defaultModel: default_model } : {}),
  models,
}));

export type Runtime = z.infer<typeof RuntimeSchema>;
export type RuntimeList = z.infer<typeof RuntimeListSchema>;
export type BrowseDirsResponse = z.infer<typeof BrowseDirsResponseSchema>;
export type LocalSkillCandidate = z.infer<typeof LocalSkillCandidateSchema>;
export type LocalSkillScan = z.infer<typeof LocalSkillScanSchema>;
export type RuntimeModel = z.infer<typeof RuntimeModelSchema>;
export type RuntimeModelList = z.infer<typeof RuntimeModelListSchema>;
