import { z } from "zod";
import { prioritySchema, withUnknown } from "../api/work-fields";

const statuses = z.enum(["queued", "claimed", "running", "completed", "failed", "cancelled"]);
const timestamp = z.iso.datetime({ offset: true });
const sequence = z.int().nonnegative();

export const RunStatusSchema = z.string().transform((status): z.infer<typeof statuses> | "unknown" =>
  statuses.safeParse(status).data ?? "unknown");

export const RunScopeSchema = withUnknown(["issue", "chat"]);
export const RunModeSchema = withUnknown(["json", "rpc"]);

export const RunContextWorkspaceStrategySchema = withUnknown(["scratch", "repo_worktree", "local_in_place", "local_worktree", "docker_worktree", "chat"]);
export const RunContextResourceKindSchema = withUnknown(["repository", "local_directory"]);
export const RunContextResourceModeSchema = withUnknown(["worktree", "in_place", "docker_worktree"]);
export const RunContextSquadModeSchema = withUnknown(["leader_dispatch", "direct_handoff", "parallel_review", "maker_checker"]);
export const RunContextSquadRoleSchema = withUnknown(["leader", "member"]);
export const RunContextMCPScopeSchema = withUnknown(["workspace", "agent_private"]);
export const RunContextMCPTransportSchema = withUnknown(["stdio", "http", "sse"]);

export const knownRunTriggerKinds = [
  "assign",
  "dependency",
  "workflow",
  "mention",
  "reply",
  "squad_dispatch",
  "squad_handoff",
  "squad_escalation",
  "squad_parallel",
  "squad_synthesis",
  "squad_review",
  "ci_fix",
  "chat",
  "retry",
  "failover",
  "restart",
  "followup",
  "children_completed",
  "wakeup",
  "peer_ask",
  "peer_reply",
  "checkpoint_continue",
  "autopilot",
] as const;
export type KnownRunTriggerKind = (typeof knownRunTriggerKinds)[number];
export type RunTriggerKind = KnownRunTriggerKind | (string & {});
export const RunTriggerKindSchema = z.string().transform((kind): RunTriggerKind => kind);

const keyList = z.array(z.string()).nullish().transform(keys => keys ?? []);
const count = z.int().nonnegative().default(0);

export const RunContextExecutionSchema = z.object({
  run_mode: RunModeSchema.optional(),
  model: z.string().default(""),
  thinking_level: z.string().default(""),
  has_instructions: z.boolean().default(false),
  session_requested: z.boolean().default(false),
  custom_args_count: count,
  env_var_keys: keyList,
}).transform(row => ({
  runMode: row.run_mode ?? "json",
  model: row.model,
  thinkingLevel: row.thinking_level,
  hasInstructions: row.has_instructions,
  sessionRequested: row.session_requested,
  customArgsCount: row.custom_args_count,
  envVarKeys: row.env_var_keys,
}));

export const RunContextIssueSchema = z.object({
  identifier: z.string(),
  title: z.string(),
  status_key: z.string(),
  priority: prioritySchema,
}).transform(row => ({
  identifier: row.identifier, title: row.title, statusKey: row.status_key, priority: row.priority,
}));

export const RunContextResourceSchema = z.object({
  id: z.string(),
  kind: RunContextResourceKindSchema,
  label: z.string().default(""),
  mode: z.string().nullish().transform(mode => mode ? RunContextResourceModeSchema.parse(mode) : null),
}).transform(row => ({ id: row.id, kind: row.kind, label: row.label, mode: row.mode }));

export const RunContextProjectSchema = z.object({
  id: z.string(),
  name: z.string(),
  resources: z.array(RunContextResourceSchema).nullish().transform(items => items ?? []),
});

export const RunContextWorkflowStepSchema = z.object({
  status_key: z.string(),
  has_instructions: z.boolean().default(false),
  next_status_key: z.string().default(""),
  back_status_key: z.string().default(""),
}).transform(row => ({
  statusKey: row.status_key,
  hasInstructions: row.has_instructions,
  nextStatusKey: row.next_status_key,
  backStatusKey: row.back_status_key,
}));

export const RunContextSquadSchema = z.object({
  id: z.string(),
  name: z.string(),
  mode: RunContextSquadModeSchema,
  role: RunContextSquadRoleSchema,
  is_guest: z.boolean().default(false),
  has_instructions: z.boolean().default(false),
  member_count: count,
}).transform(row => ({
  id: row.id,
  name: row.name,
  mode: row.mode,
  role: row.role,
  isGuest: row.is_guest,
  hasInstructions: row.has_instructions,
  memberCount: row.member_count,
}));

export const RunContextSkillSchema = z.object({
  id: z.string(),
  name: z.string(),
  file_count: count,
}).transform(row => ({ id: row.id, name: row.name, fileCount: row.file_count }));

export const RunContextMCPServerSchema = z.object({
  name: z.string(),
  scope: RunContextMCPScopeSchema,
  transport: RunContextMCPTransportSchema,
  env_keys: keyList,
  header_keys: keyList,
}).transform(row => ({
  name: row.name, scope: row.scope, transport: row.transport, envKeys: row.env_keys, headerKeys: row.header_keys,
}));

export const RunContextDaemonAckSchema = z.object({
  received_at: timestamp,
  workspace_strategy: RunContextWorkspaceStrategySchema,
  worktree_branch: z.string().default(""),
  staged_skill_count: count,
  session_resumed: z.boolean().default(false),
}).transform(row => ({
  receivedAt: row.received_at,
  workspaceStrategy: row.workspace_strategy,
  worktreeBranch: row.worktree_branch,
  stagedSkillCount: row.staged_skill_count,
  sessionResumed: row.session_resumed,
}));

export const VerificationCheckResultSchema = z.object({
  name: z.string(),
  passed: z.boolean(),
  exit_code: z.number().int().nullish().transform(value => value ?? 0),
  duration_ms: z.number().int().nonnegative().nullish().transform(value => value ?? 0),
  attempt: z.number().int().nonnegative().nullish().transform(value => value ?? 1),
  output_snippet: z.string().nullish().transform(value => value ?? ""),
  source: z.string().nullish(),
  baseline: z.boolean().nullish(),
  passed_at_baseline: z.boolean().nullish(),
}).transform(row => ({
  name: row.name,
  passed: row.passed,
  exitCode: row.exit_code,
  durationMs: row.duration_ms,
  attempt: row.attempt,
  outputSnippet: row.output_snippet,
  /** The check is one of the issue's done checks rather than a project or plugin check. */
  fromIssue: row.source === "issue",
  /** The check ran before the agent started. */
  baseline: row.source === "issue" && row.baseline === true,
  /** The issue's done check already passed before the work started, on this run or an earlier one. */
  passedAtBaseline: row.source === "issue" && row.passed_at_baseline === true,
}));

const verificationResultsField = z.union([
  z.array(VerificationCheckResultSchema),
  z.object({ results: z.array(VerificationCheckResultSchema).nullish() }).transform(value => value.results ?? []),
  z.object({ checks: z.array(VerificationCheckResultSchema).nullish() }).transform(value => value.checks ?? []),
]).nullish();

export const PreviousRunFailureSchema = z.object({
  run_id: z.string().default(""),
  repeated: z.boolean().nullish().transform(value => value === true),
  checks: z.array(VerificationCheckResultSchema).nullish().transform(value => value ?? []),
  changed_files: z.array(z.string()).nullish().transform(value => value ?? []),
}).transform(row => ({
  runId: row.run_id,
  repeated: row.repeated,
  checks: row.checks,
  changedFiles: row.changed_files,
}));
export type PreviousRunFailure = z.infer<typeof PreviousRunFailureSchema>;

export const RunContextReceiptSchema = z.object({
  recorded_at: timestamp,
  execution: RunContextExecutionSchema,
  issue: RunContextIssueSchema.nullish(),
  project: RunContextProjectSchema.nullish(),
  workflow_step: RunContextWorkflowStepSchema.nullish(),
  squad: RunContextSquadSchema.nullish(),
  skills: z.array(RunContextSkillSchema).nullish(),
  mcp_servers: z.array(RunContextMCPServerSchema).nullish(),
  bundled_inputs_count: count,
  inputs_truncated: z.boolean().default(false),
  daemon_ack: RunContextDaemonAckSchema.nullish(),
  previous_failure: PreviousRunFailureSchema.nullish(),
  verification_results: verificationResultsField,
  verification: verificationResultsField,
}).transform(row => ({
  recordedAt: row.recorded_at,
  execution: row.execution,
  issue: row.issue ?? null,
  project: row.project ?? null,
  workflowStep: row.workflow_step ?? null,
  squad: row.squad ?? null,
  skills: row.skills ?? [],
  mcpServers: row.mcp_servers ?? [],
  bundledInputsCount: row.bundled_inputs_count,
  inputsTruncated: row.inputs_truncated,
  daemonAck: row.daemon_ack ?? null,
  previousFailure: row.previous_failure ?? null,
  verificationResults: row.verification_results ?? row.verification ?? [],
}));

export const RunWaitReasonSchema = withUnknown([
  "runtime_offline", "agent_at_capacity", "runtime_at_capacity", "working_directory", "prerequisites",
]);
export type RunWaitReason = z.infer<typeof RunWaitReasonSchema>;

const runWaitFields = {
  wait_reason: RunWaitReasonSchema.nullish(),
  wait_issue_identifier: z.string().nullish(),
};

function mapRunWait(row: { wait_reason?: RunWaitReason | null; wait_issue_identifier?: string | null }) {
  return {
    ...(row.wait_reason ? { waitReason: row.wait_reason } : {}),
    ...(row.wait_issue_identifier ? { waitIssueIdentifier: row.wait_issue_identifier } : {}),
  };
}

export const runEvidenceLevels = ["checked", "self_reported", "no_change", "check_failed"] as const;
export type RunEvidenceLevel = typeof runEvidenceLevels[number];
export type RunEvidence = { level: RunEvidenceLevel; checks: number };

// An unknown level from a newer server is shown as the weakest evidence.
const runEvidenceFields = {
  evidence: z.string().nullish(),
  evidence_checks: z.number().int().nonnegative().nullish(),
};

function mapRunEvidence(row: { evidence?: string | null; evidence_checks?: number | null }): RunEvidence | null {
  if (!row.evidence) return null;
  const level = (runEvidenceLevels as readonly string[]).includes(row.evidence) ? row.evidence as RunEvidenceLevel : "self_reported";
  return { level, checks: level === "checked" ? row.evidence_checks ?? 0 : 0 };
}

export const RunSchema = z.object({
  ...runWaitFields,
  ...runEvidenceFields,
  id: z.string(),
  workspace_id: z.string(),
  scope: RunScopeSchema.optional(),
  issue_id: z.string().nullish(),
  chat_id: z.string().nullish(),
  squad_id: z.string().nullish(),
  agent_id: z.string(),
  runtime_id: z.string().nullable(),
  trigger_kind: RunTriggerKindSchema,
  triggered_by_type: z.string(),
  triggered_by_id: z.string(),
  status: RunStatusSchema,
  attempt: z.int().positive(),
  retry_of_run_id: z.string().nullable(),
  route_index: z.number().int().nonnegative().nullish().transform(value => value ?? 0),
  routed_from_run_id: z.string().nullish().transform(value => value ?? null),
  route_reason: z.string().nullish().transform(value => value ?? ""),
  effective_model: z.string().nullish().transform(value => value ?? ""),
  failure_kind: z.string(),
  failure_message: z.string(),
  branch_name: z.string().optional().default(""),
  leftover_ref: z.string().optional().default(""),
  pr_url: z.string().nullish().transform(value => value ?? ""),
  steerable: z.boolean().default(false),
  run_mode: RunModeSchema.optional(),
  session_id: z.string().optional(),
  context_receipt: RunContextReceiptSchema.nullish(),
  verification_results: verificationResultsField,
  verification: verificationResultsField,
  claimed_at: timestamp.nullable(),
  started_at: timestamp.nullable(),
  finished_at: timestamp.nullable(),
  first_delivery_at: timestamp.nullish(),
  delivery_tracking_enabled: z.boolean().optional(),
  trigger_comment_id: z.string().nullish(),
  trigger_comment_excerpt: z.string().nullish(),
  cost_usd: z.number().nullish(),
  total_tokens: z.number().int().nonnegative().nullish(),
  issue_identifier: z.string().nullish(),
  issue_title: z.string().nullish(),
  transcript_purged_at: timestamp.nullish(),
  transcript_purged_by: z.string().nullish(),
  last_heartbeat_at: timestamp.nullable(),
  created_at: timestamp,
  updated_at: timestamp,
}).transform(row => ({
  ...mapRunWait(row),
  id: row.id,
  workspaceId: row.workspace_id,
  scope: row.scope ?? (row.chat_id ? "chat" : "issue"),
  issueId: row.issue_id ?? null,
  chatId: row.chat_id ?? null,
  squadId: row.squad_id ?? null,
  agentId: row.agent_id,
  runtimeId: row.runtime_id,
  triggerKind: row.trigger_kind,
  triggeredBy: { type: row.triggered_by_type, id: row.triggered_by_id },
  status: row.status,
  attempt: row.attempt,
  retryOfRunId: row.retry_of_run_id,
  routeIndex: row.route_index,
  routedFromRunId: row.routed_from_run_id,
  routeReason: row.route_reason,
  effectiveModel: row.effective_model,
  failureKind: row.failure_kind,
  failureMessage: row.failure_message,
  branchName: row.branch_name,
  leftoverRef: row.leftover_ref,
  prUrl: row.pr_url,
  steerable: row.steerable,
  runMode: row.run_mode ?? "json",
  ...(row.session_id === undefined ? {} : { sessionId: row.session_id }),
  contextReceipt: row.context_receipt ?? null,
  verificationResults: row.verification_results ?? row.verification ?? row.context_receipt?.verificationResults ?? [],
  claimedAt: row.claimed_at,
  startedAt: row.started_at,
  finishedAt: row.finished_at,
  ...(row.first_delivery_at !== undefined ? { firstDeliveryAt: row.first_delivery_at } : {}),
  ...(row.delivery_tracking_enabled !== undefined ? { deliveryTrackingEnabled: row.delivery_tracking_enabled } : {}),
  ...(row.trigger_comment_id ? { triggerCommentId: row.trigger_comment_id, triggerCommentExcerpt: row.trigger_comment_excerpt ?? "" } : {}),
  ...(row.cost_usd != null ? { costUsd: row.cost_usd } : {}),
  ...(row.total_tokens != null ? { totalTokens: row.total_tokens } : {}),
  ...(row.issue_identifier ? { issueIdentifier: row.issue_identifier } : {}),
  ...(row.issue_title ? { issueTitle: row.issue_title } : {}),
  transcriptPurgedAt: row.transcript_purged_at ?? null,
  transcriptPurgedBy: row.transcript_purged_by ?? null,
  evidence: mapRunEvidence(row),
  lastHeartbeatAt: row.last_heartbeat_at,
  createdAt: row.created_at,
  updatedAt: row.updated_at,
}));

export const RunSummarySchema = z.object({
  ...runWaitFields,
  id: z.string(),
  workspace_id: z.string().optional(),
  scope: RunScopeSchema.optional(),
  issue_id: z.string().nullish(),
  chat_id: z.string().nullish(),
  squad_id: z.string().nullish(),
  agent_id: z.string(),
  runtime_id: z.string().nullish(),
  trigger_kind: z.string().default(""),
  status: RunStatusSchema,
  attempt: z.int().positive().default(1),
  steerable: z.boolean().default(false),
  run_mode: RunModeSchema.optional(),
  created_at: timestamp.optional(),
  updated_at: timestamp.optional(),
}).transform(row => ({
  ...mapRunWait(row),
  id: row.id,
  ...(row.workspace_id === undefined ? {} : { workspaceId: row.workspace_id }),
  scope: row.scope ?? (row.chat_id ? "chat" : "issue"),
  issueId: row.issue_id ?? null,
  chatId: row.chat_id ?? null,
  squadId: row.squad_id ?? null,
  agentId: row.agent_id,
  runtimeId: row.runtime_id ?? null,
  triggerKind: row.trigger_kind,
  status: row.status,
  attempt: row.attempt,
  steerable: row.steerable,
  runMode: row.run_mode ?? "json",
  ...(row.created_at === undefined ? {} : { createdAt: row.created_at }),
  ...(row.updated_at === undefined ? {} : { updatedAt: row.updated_at }),
}));

export const RunInputKindSchema = withUnknown([
  "initial_comment",
  "coalesced_comment",
  "followup_comment",
  "restart_comment",
  "steer_comment",
  "steer_chat",
  "peer_ask",
  "peer_reply",
]);

export const RunInputStatusSchema = withUnknown([
  "pending",
  "delivered",
  "failed",
  "uncertain",
  "fallback_queued",
  "superseded",
]);

export const RunInputSchema = z.object({
  id: z.string(),
  workspace_id: z.string().optional(),
  run_id: z.string(),
  kind: RunInputKindSchema,
  source_comment_id: z.string().nullish(),
  source_chat_message_id: z.string().nullish(),
  author_type: withUnknown(["member", "agent", "squad"]),
  author_id: z.string(),
  body: z.string(),
  status: RunInputStatusSchema,
  failure_reason: z.string().default(""),
  fallback_run_id: z.string().nullish(),
  delivered_at: timestamp.nullish(),
  created_at: timestamp,
  updated_at: timestamp.optional(),
}).transform(row => ({
  id: row.id,
  ...(row.workspace_id === undefined ? {} : { workspaceId: row.workspace_id }),
  runId: row.run_id,
  kind: row.kind,
  sourceCommentId: row.source_comment_id ?? null,
  sourceChatMessageId: row.source_chat_message_id ?? null,
  authorType: row.author_type,
  authorId: row.author_id,
  body: row.body,
  status: row.status,
  failureReason: row.failure_reason,
  fallbackRunId: row.fallback_run_id ?? null,
  deliveredAt: row.delivered_at ?? null,
  createdAt: row.created_at,
  ...(row.updated_at === undefined ? {} : { updatedAt: row.updated_at }),
}));

export const RunInputListSchema = z.object({
  inputs: z.array(RunInputSchema),
});

export const FallbackRunInputResultSchema = z.object({
  input: RunInputSchema,
  run: RunSummarySchema,
});

export const RunListSchema = z.object({
  runs: z.array(RunSchema),
  next_cursor: z.string().nullable(),
}).transform(({ runs, next_cursor }) => ({
  runs, ...(next_cursor === null ? {} : { nextCursor: next_cursor }),
}));

export const RunEventSchema = z.object({
  id: z.string().optional(),
  run_id: z.string().optional(),
  seq: z.int().positive(),
  kind: z.string(),
  payload: z.json(),
  created_at: timestamp,
}).transform(({ run_id, created_at, ...row }) => ({
  ...row, ...(run_id === undefined ? {} : { runId: run_id }), createdAt: created_at,
}));

export const RunEventPageSchema = z.object({
  events: z.array(RunEventSchema),
  has_more: z.boolean(),
  next_after_seq: sequence,
}).transform(({ events, has_more, next_after_seq }) => ({
  events, hasMore: has_more, nextAfterSeq: next_after_seq,
}));

export const RunTranscriptPurgeSchema = z.object({
  transcript_purged_at: timestamp,
  transcript_purged_by: z.string(),
  events_deleted: z.int().nonnegative(),
}).transform(row => ({
  transcriptPurgedAt: row.transcript_purged_at,
  transcriptPurgedBy: row.transcript_purged_by,
  eventsDeleted: row.events_deleted,
}));

export const RunUsageEntrySchema = z.object({
  provider: z.string(),
  model: z.string(),
  input_tokens: z.int().nonnegative(),
  output_tokens: z.int().nonnegative(),
  cache_read_tokens: z.int().nonnegative(),
  cache_write_tokens: z.int().nonnegative(),
  total_tokens: z.int().nonnegative(),
  cost_usd: z.number().nonnegative().nullable(),
  observation_seq: sequence,
  updated_at: timestamp.optional(),
}).transform(row => ({
  provider: row.provider,
  model: row.model,
  inputTokens: row.input_tokens,
  outputTokens: row.output_tokens,
  cacheReadTokens: row.cache_read_tokens,
  cacheWriteTokens: row.cache_write_tokens,
  totalTokens: row.total_tokens,
  costUsd: row.cost_usd,
  observationSeq: row.observation_seq,
  ...(row.updated_at === undefined ? {} : { updatedAt: row.updated_at }),
}));

export const RunUsageListSchema = z.object({ usage: z.array(RunUsageEntrySchema) });

export const RunCompareToolDiffOpSchema = withUnknown(["same", "added", "removed"]);

export const RunCompareSideSchema = z.object({
  ...runEvidenceFields,
  run_id: z.string(),
  status: RunStatusSchema,
  agent_id: z.string(),
  runtime_id: z.string().nullish().transform(value => value ?? null),
  cli_kind: z.string().nullish().transform(value => value ?? ""),
  model: z.string().nullish().transform(value => value ?? ""),
  route_index: z.number().int().nonnegative().nullish().transform(value => value ?? 0),
  route_reason: z.string().nullish().transform(value => value ?? ""),
  routed_from_run_id: z.string().nullish().transform(value => value ?? null),
  duration_ms: z.number().int().nonnegative().optional().default(0),
  total_tokens: z.number().int().nonnegative().optional().default(0),
  cost_usd: z.number().nonnegative().nullish().transform(value => value ?? null),
  tool_call_count: z.number().int().nonnegative().optional().default(0),
  error_count: z.number().int().nonnegative().optional().default(0),
  verification_passed: z.number().int().nonnegative().optional().default(0),
  verification_total: z.number().int().nonnegative().optional().default(0),
  diff_additions: z.number().int().nonnegative().optional().default(0),
  diff_deletions: z.number().int().nonnegative().optional().default(0),
  diff_files: z.number().int().nonnegative().optional().default(0),
  final_text: z.string().nullish().transform(value => value ?? ""),
  tool_sequence: z.array(z.string()).nullish().transform(items => items ?? []),
  tool_sequence_truncated: z.boolean().optional().default(false),
}).transform(row => ({
  runId: row.run_id,
  status: row.status,
  agentId: row.agent_id,
  runtimeId: row.runtime_id,
  cliKind: row.cli_kind,
  model: row.model,
  routeIndex: row.route_index,
  routeReason: row.route_reason,
  routedFromRunId: row.routed_from_run_id,
  durationMs: row.duration_ms,
  totalTokens: row.total_tokens,
  costUsd: row.cost_usd,
  toolCallCount: row.tool_call_count,
  errorCount: row.error_count,
  verificationPassed: row.verification_passed,
  verificationTotal: row.verification_total,
  diffAdditions: row.diff_additions,
  diffDeletions: row.diff_deletions,
  diffFiles: row.diff_files,
  finalText: row.final_text,
  toolSequence: row.tool_sequence,
  toolSequenceTruncated: row.tool_sequence_truncated,
  evidence: mapRunEvidence(row),
}));

export const RunCompareDeltasSchema = z.object({
  duration_ms: z.number().int().optional().default(0),
  total_tokens: z.number().int().optional().default(0),
  cost_usd: z.number().nullish().transform(value => value ?? null),
  tool_call_count: z.number().int().optional().default(0),
}).transform(row => ({
  durationMs: row.duration_ms,
  totalTokens: row.total_tokens,
  costUsd: row.cost_usd,
  toolCallCount: row.tool_call_count,
}));

export const RunCompareToolDiffItemSchema = z.object({
  op: RunCompareToolDiffOpSchema,
  tool: z.string(),
});

export const RunCompareSchema = z.object({
  left: RunCompareSideSchema,
  right: RunCompareSideSchema,
  deltas: RunCompareDeltasSchema,
  tool_diff: z.array(RunCompareToolDiffItemSchema).nullish().transform(items => items ?? []),
}).transform(({ left, right, deltas, tool_diff }) => ({
  left,
  right,
  deltas,
  toolDiff: tool_diff,
}));

export type RunStatus = z.infer<typeof RunStatusSchema>;
export type RunScope = z.infer<typeof RunScopeSchema>;
export type RunMode = z.infer<typeof RunModeSchema>;
export type Run = z.infer<typeof RunSchema>;
export type RunContextWorkspaceStrategy = z.infer<typeof RunContextWorkspaceStrategySchema>;
export type RunContextResourceKind = z.infer<typeof RunContextResourceKindSchema>;
export type RunContextResourceMode = z.infer<typeof RunContextResourceModeSchema>;
export type RunContextSquadMode = z.infer<typeof RunContextSquadModeSchema>;
export type RunContextSquadRole = z.infer<typeof RunContextSquadRoleSchema>;
export type RunContextMCPScope = z.infer<typeof RunContextMCPScopeSchema>;
export type RunContextMCPTransport = z.infer<typeof RunContextMCPTransportSchema>;
export type RunContextExecution = z.infer<typeof RunContextExecutionSchema>;
export type RunContextIssue = z.infer<typeof RunContextIssueSchema>;
export type RunContextResource = z.infer<typeof RunContextResourceSchema>;
export type RunContextProject = z.infer<typeof RunContextProjectSchema>;
export type RunContextWorkflowStep = z.infer<typeof RunContextWorkflowStepSchema>;
export type RunContextSquad = z.infer<typeof RunContextSquadSchema>;
export type RunContextSkill = z.infer<typeof RunContextSkillSchema>;
export type RunContextMCPServer = z.infer<typeof RunContextMCPServerSchema>;
export type RunContextDaemonAck = z.infer<typeof RunContextDaemonAckSchema>;
export type VerificationCheckResult = z.infer<typeof VerificationCheckResultSchema>;
export type RunContextReceipt = z.infer<typeof RunContextReceiptSchema>;
export type RunSummary = z.infer<typeof RunSummarySchema>;
export type RunInputKind = z.infer<typeof RunInputKindSchema>;
export type RunInputStatus = z.infer<typeof RunInputStatusSchema>;
export type RunInput = z.infer<typeof RunInputSchema>;
export type RunInputList = z.infer<typeof RunInputListSchema>;
export type FallbackRunInputResult = z.infer<typeof FallbackRunInputResultSchema>;
export type RunList = z.infer<typeof RunListSchema>;
export type RunEvent = z.infer<typeof RunEventSchema>;
export type RunEventPage = z.infer<typeof RunEventPageSchema>;
export type RunTranscriptPurge = z.infer<typeof RunTranscriptPurgeSchema>;
export type RunUsageEntry = z.infer<typeof RunUsageEntrySchema>;
export type RunUsageList = z.infer<typeof RunUsageListSchema>;
export type RunCompareToolDiffOp = z.infer<typeof RunCompareToolDiffOpSchema>;
export type RunCompareSide = z.infer<typeof RunCompareSideSchema>;
export type RunCompareDeltas = z.infer<typeof RunCompareDeltasSchema>;
export type RunCompareToolDiffItem = z.infer<typeof RunCompareToolDiffItemSchema>;
export type RunCompare = z.infer<typeof RunCompareSchema>;

export type IssueRunListFilters = Omit<RunListFilters, "issueId"> & {
  includeDescendants?: boolean;
};

export interface RunListFilters {
  issueId?: string;
  agentId?: string;
  status?: z.infer<typeof statuses>;
  cursor?: string;
  limit?: number;
}

export interface ListRunEventsInput {
  afterSeq?: number;
  limit?: number;
}
