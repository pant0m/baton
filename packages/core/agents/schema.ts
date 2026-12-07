import { z } from "zod";
import { withUnknown } from "../api/work-fields";
import { RunStatusSchema } from "../runs/schema";

const timestamp = z.iso.datetime({ offset: true });
const thinkingLevels = z.enum(["", "off", "minimal", "low", "medium", "high", "xhigh", "max"]);
const stringList = z.array(z.string()).nullish().transform(items => items ?? []);
const agentVisibility = ["workspace", "members", "private"] as const;
export type AgentVisibility = (typeof agentVisibility)[number];
/** Who may read the inputs and outputs of the agent's tool calls in run logs. */
export const agentToolDetailsVisibilities = ["everyone", "restricted"] as const;
export type AgentToolDetailsVisibility = (typeof agentToolDetailsVisibilities)[number];

export const fallbackRouteErrors = [
  "quota_exceeded",
  "auth_failed",
  "transient",
  "runtime_offline",
  "heartbeat_expired",
  "model_unavailable",
  "thinking_level_unsupported",
] as const;

export const FallbackRouteErrorSchema = withUnknown(fallbackRouteErrors);

export const AgentConversationStarterSchema = z.object({
  label: z.string(),
  prompt: z.string(),
});

export const AgentFallbackRouteSchema = z.object({
  runtime_id: z.string(),
  model: z.string().nullish().transform(value => value ?? ""),
  thinking_level: z.string().nullish().transform(level => thinkingLevels.safeParse(level ?? "").data ?? "unknown"),
  on_errors: z.array(FallbackRouteErrorSchema).nullish().transform(items => items ?? []),
}).transform(({ runtime_id, thinking_level, on_errors, ...route }) => ({
  ...route,
  runtimeId: runtime_id,
  thinkingLevel: thinking_level,
  onErrors: on_errors,
}));

export const AgentSchema = z.object({
  id: z.string(),
  workspace_id: z.string(),
  runtime_id: z.string().nullish(),
  runtime_status: withUnknown(["online", "offline", "unbound"]).nullish(),
  name: z.string(),
  avatar: z.string().nullish(),
  description: z.string(),
  instructions: z.string(),
  builtin_instructions: z.string().optional(),
  model: z.string(),
  thinking_level: z.string().transform(level => thinkingLevels.safeParse(level).data ?? "unknown"),
  env_var_keys: stringList,
  custom_args: stringList,
  fallback_routes: z.array(AgentFallbackRouteSchema).nullish().transform(routes => routes ?? []),
  conversation_starters: z.array(AgentConversationStarterSchema).nullish().transform(items => items ?? []),
  max_concurrency: z.number().int(),
  max_run_tokens: z.number().int().nonnegative().nullish(),
  max_run_cost_usd: z.number().nonnegative().nullish(),
  doom_loop_protection: z.boolean().nullish(),
  is_chief_of_staff: z.boolean().nullish(),
  visibility: withUnknown(agentVisibility).default("workspace"),
  shared_user_ids: z.array(z.uuid()).nullish(),
  // Servers before tool call privacy show every reader the details.
  tool_details_visibility: withUnknown(agentToolDetailsVisibilities).default("everyone"),
  archived_at: timestamp.nullish(),
  created_by: z.string(),
  created_at: timestamp,
  updated_at: timestamp,
}).transform((row) => ({
  id: row.id,
  workspaceId: row.workspace_id,
  runtimeId: row.runtime_id ?? null,
  ...(row.runtime_status && { runtimeStatus: row.runtime_status }),
  name: row.name,
  avatar: row.avatar ?? "",
  description: row.description,
  instructions: row.instructions,
  ...(row.builtin_instructions !== undefined && { builtinInstructions: row.builtin_instructions }),
  model: row.model,
  thinkingLevel: row.thinking_level,
  envVarKeys: row.env_var_keys,
  customArgs: row.custom_args,
  fallbackRoutes: row.fallback_routes,
  conversationStarters: row.conversation_starters,
  maxConcurrency: row.max_concurrency,
  maxRunTokens: row.max_run_tokens ?? null,
  maxRunCostUsd: row.max_run_cost_usd ?? null,
  doomLoopProtection: row.doom_loop_protection ?? true,
  isChiefOfStaff: row.is_chief_of_staff ?? false,
  visibility: row.visibility,
  ...(row.shared_user_ids && { sharedUserIds: row.shared_user_ids }),
  toolDetailsVisibility: row.tool_details_visibility,
  archivedAt: row.archived_at ?? null,
  createdBy: row.created_by,
  createdAt: row.created_at,
  updatedAt: row.updated_at,
}));

export const AgentListSchema = z.object({ agents: z.array(AgentSchema) });

export const agentPromptRevisionSources = ["baseline", "create", "update", "rollback"] as const;

const agentPromptRevisionSummary = z.object({
  id: z.string(),
  revision: z.number().int().positive(),
  source_kind: withUnknown(agentPromptRevisionSources),
  description: z.string().default(""),
  conversation_starter_count: z.number().int().nonnegative().default(0),
  content_sha256: z.string(),
  created_by_type: withUnknown(["member", "agent"]),
  created_by_id: z.string(),
  created_at: timestamp,
});

function agentPromptRevisionSummaryFields(row: z.infer<typeof agentPromptRevisionSummary>) {
  return {
    id: row.id,
    revision: row.revision,
    sourceKind: row.source_kind,
    description: row.description,
    conversationStarterCount: row.conversation_starter_count,
    contentSha256: row.content_sha256,
    createdByType: row.created_by_type,
    createdById: row.created_by_id,
    createdAt: row.created_at,
  };
}

export const AgentPromptRevisionSummarySchema = agentPromptRevisionSummary.transform(agentPromptRevisionSummaryFields);

export const AgentPromptRevisionListSchema = z.object({
  current_sha256: z.string().default(""),
  revisions: z.array(AgentPromptRevisionSummarySchema).nullish().transform(items => items ?? []),
}).transform(({ current_sha256, revisions }) => ({ currentSha256: current_sha256, revisions }));

export const AgentPromptRevisionSchema = agentPromptRevisionSummary.extend({
  instructions: z.string().default(""),
  conversation_starters: z.array(AgentConversationStarterSchema).nullish().transform(items => items ?? []),
}).transform(row => ({
  ...agentPromptRevisionSummaryFields(row),
  instructions: row.instructions,
  conversationStarters: row.conversation_starters,
}));

// Servers and daemons that predate the conversational builder send only the first four fields.
export const GenerateAgentDraftSchema = z.object({
  name: z.string(),
  description: z.string(),
  instructions: z.string(),
  suggested_skill_ids: z.array(z.string()).nullable().transform(ids => ids ?? []),
  model: z.string().default(""),
  visibility: withUnknown(agentVisibility).default("workspace"),
  conversation_starters: z.array(AgentConversationStarterSchema).nullish().transform(items => items ?? []),
  reply: z.string().default(""),
}).transform(({ suggested_skill_ids, conversation_starters, ...draft }) => ({
  ...draft,
  suggestedSkillIds: suggested_skill_ids,
  conversationStarters: conversation_starters,
}));

export type FallbackRouteError = z.infer<typeof FallbackRouteErrorSchema>;
export type KnownFallbackRouteError = (typeof fallbackRouteErrors)[number];
export type AgentFallbackRoute = z.infer<typeof AgentFallbackRouteSchema>;
export type AgentConversationStarter = z.infer<typeof AgentConversationStarterSchema>;
export type Agent = z.infer<typeof AgentSchema>;
export type AgentList = z.infer<typeof AgentListSchema>;
export type AgentPromptRevisionSource = AgentPromptRevisionSummary["sourceKind"];
export type AgentPromptRevisionSummary = z.infer<typeof AgentPromptRevisionSummarySchema>;
export type AgentPromptRevisionList = z.infer<typeof AgentPromptRevisionListSchema>;
export type AgentPromptRevision = z.infer<typeof AgentPromptRevisionSchema>;
export type GenerateAgentDraft = z.infer<typeof GenerateAgentDraftSchema>;
export type ThinkingLevel = z.infer<typeof thinkingLevels>;

export interface AgentFallbackRouteInput {
  runtimeId: string;
  model?: string;
  thinkingLevel?: ThinkingLevel;
  onErrors?: readonly KnownFallbackRouteError[];
}

export interface ListAgentsInput {
  includeArchived?: boolean;
}

export interface UpdateAgentInput {
  name?: string;
  avatar?: string;
  runtimeId?: string | null;
  description?: string;
  instructions?: string;
  model?: string;
  thinkingLevel?: ThinkingLevel;
  envVars?: Record<string, string | null>;
  customArgs?: readonly string[];
  fallbackRoutes?: readonly AgentFallbackRouteInput[];
  conversationStarters?: readonly AgentConversationStarter[];
  maxConcurrency?: number;
  maxRunTokens?: number | null;
  maxRunCostUsd?: number | null;
  doomLoopProtection?: boolean;
  visibility?: AgentVisibility;
  sharedUserIds?: readonly string[];
  toolDetailsVisibility?: AgentToolDetailsVisibility;
}

export interface CreateAgentInput extends UpdateAgentInput {
  name: string;
  autoBindDefaults?: boolean;
}

export type AgentBuilderRole = "user" | "assistant";

export interface AgentBuilderTurn {
  role: AgentBuilderRole;
  text: string;
}

/** A draft as the builder edits it. `suggestedSkillIds` holds the skills chosen for binding. */
export interface AgentDraftInput {
  name: string;
  description: string;
  instructions: string;
  suggestedSkillIds: readonly string[];
  model?: string;
  visibility?: AgentVisibility | "unknown";
  conversationStarters?: readonly AgentConversationStarter[];
}

export interface GenerateAgentDraftInput {
  runtimeId: string;
  prompt: string;
  /** The draft to revise, including manual edits; omitted for the first generation. */
  currentDraft?: AgentDraftInput;
  /** Earlier messages of the conversation, oldest first. */
  history?: readonly AgentBuilderTurn[];
}

export function generateAgentDraftBody({ runtimeId, prompt, currentDraft, history }: GenerateAgentDraftInput) {
  return {
    runtime_id: runtimeId,
    prompt,
    current_draft: currentDraft && {
      name: currentDraft.name,
      description: currentDraft.description,
      instructions: currentDraft.instructions,
      suggested_skill_ids: currentDraft.suggestedSkillIds,
      model: currentDraft.model,
      visibility: currentDraft.visibility === "unknown" ? undefined : currentDraft.visibility,
      conversation_starters: currentDraft.conversationStarters?.map(({ label, prompt }) => ({ label, prompt })),
    },
    history: history?.length ? history.map(({ role, text }) => ({ role, text })) : undefined,
  };
}

export function agentBody(input: UpdateAgentInput & { autoBindDefaults?: boolean }) {
  return {
    name: input.name,
    avatar: input.avatar,
    runtime_id: input.runtimeId,
    description: input.description,
    instructions: input.instructions,
    model: input.model,
    thinking_level: input.thinkingLevel,
    env_vars: input.envVars,
    custom_args: input.customArgs,
    fallback_routes: input.fallbackRoutes?.map(({ runtimeId, model, thinkingLevel, onErrors }) => ({
      runtime_id: runtimeId,
      model: model ?? "",
      thinking_level: thinkingLevel ?? "",
      on_errors: onErrors ? [...onErrors] : [],
    })),
    conversation_starters: input.conversationStarters?.map(({ label, prompt }) => ({ label, prompt })),
    max_concurrency: input.maxConcurrency,
    max_run_tokens: input.maxRunTokens,
    max_run_cost_usd: input.maxRunCostUsd,
    doom_loop_protection: input.doomLoopProtection,
    visibility: input.visibility,
    shared_user_ids: input.sharedUserIds,
    tool_details_visibility: input.toolDetailsVisibility,
    auto_bind_defaults: input.autoBindDefaults,
  };
}

export const AgentWorkloadSchema = z.object({
  agent_id: z.string(),
  online: z.boolean(),
  queued: z.int().nonnegative(),
  running: z.int().nonnegative(),
  run_count: z.number().int().nonnegative().nullish().transform(value => value ?? 0),
  last_active_at: timestamp.nullish().transform(value => value ?? null),
  machine_name: z.string().nullish(),
  cli_kind: z.string().nullish(),
  configured_model: z.string().nullish(),
  last_run_id: z.string().nullish(),
  last_run_chat_id: z.string().nullish().transform(value => value ?? null),
  last_run_status: z.string().nullish().transform(status => status ? RunStatusSchema.parse(status) : undefined),
  last_run_failure_kind: z.string().nullish(),
  last_run_failure_message: z.string().nullish(),
  last_run_finished_at: z.string().nullish(),
}).transform(({
  agent_id,
  run_count,
  last_active_at,
  machine_name,
  cli_kind,
  configured_model,
  last_run_id,
  last_run_chat_id,
  last_run_status,
  last_run_failure_kind,
  last_run_failure_message,
  last_run_finished_at,
  ...workload
}) => ({
  agentId: agent_id,
  ...workload,
  runCount: run_count,
  lastActiveAt: last_active_at,
  lastRunChatId: last_run_chat_id,
  ...(machine_name ? { machineName: machine_name } : {}),
  ...(cli_kind ? { cliKind: cli_kind } : {}),
  ...(configured_model ? { configuredModel: configured_model } : {}),
  ...(last_run_id ? { lastRunId: last_run_id } : {}),
  ...(last_run_status ? { lastRunStatus: last_run_status } : {}),
  ...(last_run_failure_kind ? { lastRunFailureKind: last_run_failure_kind } : {}),
  ...(last_run_failure_message ? { lastRunFailureMessage: last_run_failure_message } : {}),
  ...(last_run_finished_at ? { lastRunFinishedAt: last_run_finished_at } : {}),
}));

export const AgentWorkloadListSchema = z.object({ agents: z.array(AgentWorkloadSchema) });
export type AgentWorkload = z.infer<typeof AgentWorkloadSchema>;
export type AgentWorkloadList = z.infer<typeof AgentWorkloadListSchema>;

export const AgentSmokeTestResultSchema = z.object({
  chat_id: z.string(),
  run_id: z.string(),
}).transform((r) => ({
  chatId: r.chat_id,
  runId: r.run_id,
}));
export type AgentSmokeTestResult = z.infer<typeof AgentSmokeTestResultSchema>;
