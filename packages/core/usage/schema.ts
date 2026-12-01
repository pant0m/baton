import { z } from "zod";

export const UsageRangeSchema = z.enum(["7d", "30d", "all"]);
export const UsageScopeSchema = z.enum(["issue", "my_chats"]);

const count = z.number().int().nonnegative();
// A null cost means no run in the bucket reported one; a number may still be partial when
// costReportedRows < costTotalRows.
const cost = z.number().nullable();
const list = <T extends z.ZodType>(item: T) => z.array(item).nullish().transform(items => items ?? []);

export const UsageTotalsSchema = z.object({
  run_count: count,
  completed_runs: count,
  failed_runs: count,
  cancelled_runs: count,
  input_tokens: count,
  output_tokens: count,
  cache_read_tokens: count,
  cache_write_tokens: count,
  total_tokens: count,
  duration_ms: count.optional().default(0),
  cost_usd: cost,
  cost_reported_rows: count,
  cost_total_rows: count,
}).transform(row => ({
  runCount: row.run_count,
  completedRuns: row.completed_runs,
  failedRuns: row.failed_runs,
  cancelledRuns: row.cancelled_runs,
  inputTokens: row.input_tokens,
  outputTokens: row.output_tokens,
  cacheReadTokens: row.cache_read_tokens,
  cacheWriteTokens: row.cache_write_tokens,
  totalTokens: row.total_tokens,
  durationMs: row.duration_ms,
  costUsd: row.cost_usd,
  costReportedRows: row.cost_reported_rows,
  costTotalRows: row.cost_total_rows,
}));

export const UsageDailySchema = z.object({
  date: z.iso.date(),
  run_count: count,
  total_tokens: count,
  input_tokens: count.optional().default(0),
  output_tokens: count.optional().default(0),
  cache_read_tokens: count.optional().default(0),
  cache_write_tokens: count.optional().default(0),
  duration_ms: count.optional().default(0),
  cost_usd: cost,
}).transform(row => ({
  date: row.date,
  runCount: row.run_count,
  totalTokens: row.total_tokens,
  inputTokens: row.input_tokens,
  outputTokens: row.output_tokens,
  cacheReadTokens: row.cache_read_tokens,
  cacheWriteTokens: row.cache_write_tokens,
  durationMs: row.duration_ms,
  costUsd: row.cost_usd,
}));

export const UsageByModelSchema = z.object({
  provider: z.string(),
  model: z.string(),
  run_count: count,
  input_tokens: count,
  output_tokens: count,
  cache_read_tokens: count,
  cache_write_tokens: count,
  total_tokens: count,
  duration_ms: count.optional().default(0),
  cost_usd: cost,
  cost_reported_rows: count,
  cost_total_rows: count,
}).transform(row => ({
  provider: row.provider,
  model: row.model,
  runCount: row.run_count,
  inputTokens: row.input_tokens,
  outputTokens: row.output_tokens,
  cacheReadTokens: row.cache_read_tokens,
  cacheWriteTokens: row.cache_write_tokens,
  totalTokens: row.total_tokens,
  durationMs: row.duration_ms,
  costUsd: row.cost_usd,
  costReportedRows: row.cost_reported_rows,
  costTotalRows: row.cost_total_rows,
}));

export const UsageByAgentSchema = z.object({
  agent_id: z.string(),
  run_count: count,
  completed_runs: count,
  failed_runs: count,
  total_tokens: count,
  duration_ms: count.optional().default(0),
  cost_usd: cost,
  cost_reported_rows: count,
  cost_total_rows: count,
  cost_missing_runs: count.optional().default(0),
}).transform(row => ({
  agentId: row.agent_id,
  runCount: row.run_count,
  completedRuns: row.completed_runs,
  failedRuns: row.failed_runs,
  totalTokens: row.total_tokens,
  durationMs: row.duration_ms,
  costUsd: row.cost_usd,
  costReportedRows: row.cost_reported_rows,
  costTotalRows: row.cost_total_rows,
  costMissingRuns: row.cost_missing_runs,
}));

export const UsageSummarySchema = z.object({
  range: UsageRangeSchema,
  scope: UsageScopeSchema,
  totals: UsageTotalsSchema,
  daily: list(UsageDailySchema),
  by_model: list(UsageByModelSchema),
  by_agent: list(UsageByAgentSchema),
}).transform(row => ({
  range: row.range,
  scope: row.scope,
  totals: row.totals,
  daily: row.daily,
  byModel: row.by_model,
  byAgent: row.by_agent,
}));

export const UsageBudgetPeriodSchema = z.enum(["7d", "30d"]);

// Consumption inside the budget period. A null cost means no counted run reported one.
export const UsageBudgetCurrentSchema = z.object({
  scope: UsageScopeSchema,
  total_tokens: count,
  cost_usd: cost,
  cost_reported_rows: count,
  cost_total_rows: count,
}).transform(row => ({
  scope: row.scope,
  totalTokens: row.total_tokens,
  costUsd: row.cost_usd,
  costReportedRows: row.cost_reported_rows,
  costTotalRows: row.cost_total_rows,
}));

// A null limit means that dimension is not capped; configured is false until an admin saves a budget.
export const UsageBudgetSchema = z.object({
  configured: z.boolean(),
  period: UsageBudgetPeriodSchema,
  token_limit: count.nullable(),
  cost_usd_limit: z.number().nonnegative().nullable(),
  updated_at: z.iso.datetime({ offset: true }).nullish().transform(value => value ?? null),
  current: UsageBudgetCurrentSchema,
}).transform(row => ({
  configured: row.configured,
  period: row.period,
  tokenLimit: row.token_limit,
  costUsdLimit: row.cost_usd_limit,
  updatedAt: row.updated_at,
  current: row.current,
}));

export interface UsageBudgetUpdateInput {
  period: UsageBudgetPeriod;
  /** Null removes the token cap. */
  tokenLimit: number | null;
  /** Null removes the cost cap. */
  costUsdLimit: number | null;
}

export interface UsageSummaryInput {
  range: UsageRange;
  scope: UsageScope;
}

export type UsageRange = z.infer<typeof UsageRangeSchema>;
export type UsageScope = z.infer<typeof UsageScopeSchema>;
export type UsageTotals = z.infer<typeof UsageTotalsSchema>;
export type UsageDaily = z.infer<typeof UsageDailySchema>;
export type UsageByModel = z.infer<typeof UsageByModelSchema>;
export type UsageByAgent = z.infer<typeof UsageByAgentSchema>;
export type UsageSummary = z.infer<typeof UsageSummarySchema>;
export type UsageBudgetPeriod = z.infer<typeof UsageBudgetPeriodSchema>;
export type UsageBudgetCurrent = z.infer<typeof UsageBudgetCurrentSchema>;
export type UsageBudget = z.infer<typeof UsageBudgetSchema>;

const issueUsageFields = z.object({
  run_count: count,
  retry_count: count,
  input_tokens: count,
  output_tokens: count,
  cache_read_tokens: count,
  cache_write_tokens: count,
  total_tokens: count,
  cost_usd: cost,
  cost_missing_runs: count,
});

function mapIssueUsage(row: z.infer<typeof issueUsageFields>) {
  return {
    runCount: row.run_count,
    retryCount: row.retry_count,
    inputTokens: row.input_tokens,
    outputTokens: row.output_tokens,
    cacheReadTokens: row.cache_read_tokens,
    cacheWriteTokens: row.cache_write_tokens,
    totalTokens: row.total_tokens,
    costUsd: row.cost_usd,
    costMissingRuns: row.cost_missing_runs,
  };
}

export const IssueUsageSchema = z.object({
  totals: issueUsageFields.transform(mapIssueUsage),
  by_agent: list(issueUsageFields.extend({ agent_id: z.string() })
    .transform(({ agent_id, ...row }) => ({ agentId: agent_id, ...mapIssueUsage(row) }))),
}).transform(({ totals, by_agent }) => ({ totals, byAgent: by_agent }));

export type IssueUsage = z.infer<typeof IssueUsageSchema>;

export const ModelPricingSchema = z.object({
  id: z.string(),
  workspace_id: z.string(),
  provider: z.string(),
  model: z.string(),
  input_per_1m: z.number().nonnegative(),
  output_per_1m: z.number().nonnegative(),
  cache_read_per_1m: z.number().nonnegative().nullish().transform(value => value ?? 0),
  cache_write_per_1m: z.number().nonnegative().nullish().transform(value => value ?? 0),
  updated_by: z.string().nullish().transform(value => value ?? null),
  created_at: z.string(),
  updated_at: z.string(),
}).transform(row => ({
  id: row.id,
  workspaceId: row.workspace_id,
  provider: row.provider,
  model: row.model,
  inputPer1m: row.input_per_1m,
  outputPer1m: row.output_per_1m,
  cacheReadPer1m: row.cache_read_per_1m,
  cacheWritePer1m: row.cache_write_per_1m,
  updatedBy: row.updated_by,
  createdAt: row.created_at,
  updatedAt: row.updated_at,
}));

export const ModelPricingListSchema = z.object({
  pricings: list(ModelPricingSchema),
});

const ModelPricingEnvelopeSchema = z.object({
  pricing: ModelPricingSchema,
}).transform(({ pricing }) => pricing);

export function parseModelPricingResponse(data: unknown): ModelPricing {
  const envelope = ModelPricingEnvelopeSchema.safeParse(data);
  if (envelope.success) return envelope.data;
  return ModelPricingSchema.parse(data);
}

export interface UpsertModelPricingInput {
  provider: string;
  model: string;
  inputPer1m: number;
  outputPer1m: number;
  cacheReadPer1m?: number;
  cacheWritePer1m?: number;
}

export function upsertModelPricingBody(input: UpsertModelPricingInput) {
  return {
    provider: input.provider,
    model: input.model,
    input_per_1m: input.inputPer1m,
    output_per_1m: input.outputPer1m,
    cache_read_per_1m: input.cacheReadPer1m ?? 0,
    cache_write_per_1m: input.cacheWritePer1m ?? 0,
  };
}

export type ModelPricing = z.infer<typeof ModelPricingSchema>;
export type ModelPricingList = z.infer<typeof ModelPricingListSchema>;
