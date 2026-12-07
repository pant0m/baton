import { z } from "zod";
import { timestamp } from "../api/work-fields";
import { RunInputSchema, RunSummarySchema } from "../runs/schema";

export const QuickActionVisibilitySchema = z.enum(["workspace", "private"]);

export const QuickActionSchema = z.object({
  id: z.string(),
  workspace_id: z.string(),
  name: z.string(),
  description: z.string().nullish().transform((value) => value ?? ""),
  prompt: z.string(),
  target_agent_id: z.string().nullish().transform((value) => value ?? null),
  target_squad_id: z.string().nullish().transform((value) => value ?? null),
  target_status_key: z.string().nullish().transform((value) => value ?? ""),
  visibility: z.string().nullish().transform((value): QuickActionVisibility => (value === "private" ? "private" : "workspace")),
  use_count: z.number().int().nonnegative().optional().default(0),
  created_by: z.string().nullish().transform((value) => value ?? ""),
  created_at: timestamp,
  updated_at: timestamp,
}).transform(({
  workspace_id,
  target_agent_id,
  target_squad_id,
  target_status_key,
  use_count,
  created_by,
  created_at,
  updated_at,
  ...action
}) => ({
  ...action,
  workspaceId: workspace_id,
  targetAgentId: target_agent_id,
  targetSquadId: target_squad_id,
  targetStatusKey: target_status_key,
  useCount: use_count,
  createdBy: created_by,
  createdAt: created_at,
  updatedAt: updated_at,
}));

export const QuickActionListSchema = z.object({
  quick_actions: z.array(QuickActionSchema).nullish().transform((items) => items ?? []),
}).transform(({ quick_actions }) => ({
  quickActions: quick_actions,
}));

export const RunQuickActionResultSchema = z.object({
  comment_id: z.string().nullish().transform((value) => value ?? ""),
  moved_status_key: z.string().nullish().transform((value) => value ?? ""),
  run_queued: z.boolean().nullish(),
  triggered_runs: z.array(RunSummarySchema).nullish().transform((items) => items ?? []),
  run_inputs: z.array(RunInputSchema).nullish().transform((items) => items ?? []),
}).transform(({ comment_id, moved_status_key, run_queued, triggered_runs, run_inputs }) => ({
  commentId: comment_id,
  movedStatusKey: moved_status_key,
  runQueued: run_queued ?? triggered_runs.length > 0,
  triggeredRuns: triggered_runs,
  runInputs: run_inputs,
}));

const QuickActionEnvelopeSchema = z.object({
  quick_action: QuickActionSchema,
}).transform(({ quick_action }) => quick_action);

export function parseQuickActionResponse(data: unknown): QuickAction {
  const envelope = QuickActionEnvelopeSchema.safeParse(data);
  if (envelope.success) return envelope.data;
  return QuickActionSchema.parse(data);
}

export type QuickActionVisibility = z.infer<typeof QuickActionVisibilitySchema>;
export type QuickAction = z.infer<typeof QuickActionSchema>;
export type QuickActionList = z.infer<typeof QuickActionListSchema>;
export type RunQuickActionResult = z.infer<typeof RunQuickActionResultSchema>;

export interface CreateQuickActionInput {
  name: string;
  description?: string;
  prompt: string;
  targetAgentId?: string | null;
  targetSquadId?: string | null;
  targetStatusKey?: string;
  visibility?: QuickActionVisibility;
}

export interface UpdateQuickActionInput {
  name?: string;
  description?: string;
  prompt?: string;
  targetAgentId?: string | null;
  targetSquadId?: string | null;
  targetStatusKey?: string;
  visibility?: QuickActionVisibility;
}

export interface RunQuickActionInput {
  id: string;
  issueId: string;
}

export function createQuickActionBody(input: CreateQuickActionInput) {
  return {
    name: input.name,
    ...(input.description !== undefined ? { description: input.description } : {}),
    prompt: input.prompt,
    ...(input.targetAgentId !== undefined ? { target_agent_id: input.targetAgentId } : {}),
    ...(input.targetSquadId !== undefined ? { target_squad_id: input.targetSquadId } : {}),
    ...(input.targetStatusKey !== undefined ? { target_status_key: input.targetStatusKey } : {}),
    ...(input.visibility !== undefined ? { visibility: input.visibility } : {}),
  };
}

export function updateQuickActionBody(input: UpdateQuickActionInput) {
  return {
    ...(input.name !== undefined ? { name: input.name } : {}),
    ...(input.description !== undefined ? { description: input.description } : {}),
    ...(input.prompt !== undefined ? { prompt: input.prompt } : {}),
    ...(input.targetAgentId !== undefined ? { target_agent_id: input.targetAgentId } : {}),
    ...(input.targetSquadId !== undefined ? { target_squad_id: input.targetSquadId } : {}),
    ...(input.targetStatusKey !== undefined ? { target_status_key: input.targetStatusKey } : {}),
    ...(input.visibility !== undefined ? { visibility: input.visibility } : {}),
  };
}
