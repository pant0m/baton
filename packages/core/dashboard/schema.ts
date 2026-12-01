import { z } from "zod";

export const DashboardRangeSchema = z.enum(["7d", "30d", "90d"]);

export const DASHBOARD_ERROR_CATEGORIES = [
  "quota_exceeded",
  "auth_failed",
  "verification_failed",
  "budget_exceeded",
  "doom_loop",
  "runtime_offline",
  "timeout",
  "worktree_error",
  "other",
] as const;

export type DashboardErrorCategory = (typeof DASHBOARD_ERROR_CATEGORIES)[number];

const nonnegInt = z.number().int().nonnegative().nullish().transform(value => value ?? 0);
const nonnegNumber = z.number().nonnegative().nullish().transform(value => value ?? 0);
const list = <T extends z.ZodType>(item: T) => z.array(item).nullish().transform(items => items ?? []);

export const DashboardTotalsSchema = z.object({
  run_count: nonnegInt,
  completed_runs: nonnegInt,
  failed_runs: nonnegInt,
  cancelled_runs: nonnegInt,
  success_rate_pct: nonnegNumber,
  duration_ms: nonnegNumber,
  total_tokens: nonnegInt,
  cost_usd: nonnegNumber,
}).transform(row => ({
  runCount: row.run_count,
  completedRuns: row.completed_runs,
  failedRuns: row.failed_runs,
  cancelledRuns: row.cancelled_runs,
  successRatePct: row.success_rate_pct,
  durationMs: row.duration_ms,
  totalTokens: row.total_tokens,
  costUsd: row.cost_usd,
}));

export const DashboardDailySchema = z.object({
  date: z.string(),
  run_count: nonnegInt,
  completed_runs: nonnegInt,
  failed_runs: nonnegInt,
  duration_ms: nonnegNumber,
  input_tokens: nonnegInt,
  output_tokens: nonnegInt,
  total_tokens: nonnegInt,
  cost_usd: nonnegNumber,
}).transform(row => ({
  date: row.date,
  runCount: row.run_count,
  completedRuns: row.completed_runs,
  failedRuns: row.failed_runs,
  durationMs: row.duration_ms,
  inputTokens: row.input_tokens,
  outputTokens: row.output_tokens,
  totalTokens: row.total_tokens,
  costUsd: row.cost_usd,
}));

export const DashboardLeaderboardEntrySchema = z.object({
  agent_id: z.string(),
  agent_name: z.string().nullish().transform(value => value ?? ""),
  agent_avatar: z.string().nullish().transform(value => value ?? ""),
  run_count: nonnegInt,
  completed_runs: nonnegInt,
  failed_runs: nonnegInt,
  success_rate_pct: nonnegNumber,
  avg_duration_ms: nonnegNumber,
  total_tokens: nonnegInt,
  cost_usd: nonnegNumber,
}).transform(row => ({
  agentId: row.agent_id,
  agentName: row.agent_name,
  agentAvatar: row.agent_avatar,
  runCount: row.run_count,
  completedRuns: row.completed_runs,
  failedRuns: row.failed_runs,
  successRatePct: row.success_rate_pct,
  avgDurationMs: row.avg_duration_ms,
  totalTokens: row.total_tokens,
  costUsd: row.cost_usd,
}));

export const DashboardErrorByCategorySchema = z.object({
  category: z.string(),
  count: nonnegInt,
  share_pct: nonnegNumber,
  latest_at: z.string().nullish().transform(value => value ?? null),
}).transform(row => ({
  category: row.category,
  count: row.count,
  sharePct: row.share_pct,
  latestAt: row.latest_at,
}));

export const DashboardErrorByAgentSchema = z.object({
  agent_id: z.string(),
  agent_name: z.string().nullish().transform(value => value ?? ""),
  failed_runs: nonnegInt,
  top_category: z.string().nullish().transform(value => value ?? ""),
}).transform(row => ({
  agentId: row.agent_id,
  agentName: row.agent_name,
  failedRuns: row.failed_runs,
  topCategory: row.top_category,
}));

export const DashboardSummarySchema = z.object({
  range: DashboardRangeSchema,
  totals: DashboardTotalsSchema,
  daily: list(DashboardDailySchema),
  leaderboard: list(DashboardLeaderboardEntrySchema),
  errors_by_category: list(DashboardErrorByCategorySchema),
  errors_by_agent: list(DashboardErrorByAgentSchema),
}).transform(row => ({
  range: row.range,
  totals: row.totals,
  daily: row.daily,
  leaderboard: row.leaderboard,
  errorsByCategory: row.errors_by_category,
  errorsByAgent: row.errors_by_agent,
}));

export interface DashboardSummaryInput {
  range?: DashboardRange;
  projectId?: string | null;
}

export type DashboardRange = z.infer<typeof DashboardRangeSchema>;
export type DashboardTotals = z.infer<typeof DashboardTotalsSchema>;
export type DashboardDaily = z.infer<typeof DashboardDailySchema>;
export type DashboardLeaderboardEntry = z.infer<typeof DashboardLeaderboardEntrySchema>;
export type DashboardErrorByCategory = z.infer<typeof DashboardErrorByCategorySchema>;
export type DashboardErrorByAgent = z.infer<typeof DashboardErrorByAgentSchema>;
export type DashboardSummary = z.infer<typeof DashboardSummarySchema>;
