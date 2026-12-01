import { z } from "zod";
import { actorSchema, timestamp, withUnknown } from "../api/work-fields";
import { RunStatusSchema } from "../runs/schema";

const statusCategorySchema = withUnknown(["unstarted", "started", "done", "closed"]);
const dependencyStateSchema = withUnknown(["waiting", "satisfied", "cancelled"]);
const squadModeSchema = withUnknown(["leader_dispatch", "direct_handoff", "parallel_review", "maker_checker"]);

export const SubtaskGraphParentSchema = z.object({
  id: z.string(),
  identifier: z.string().optional().default(""),
  title: z.string(),
  status_key: z.string().optional().default(""),
  assignee: actorSchema.nullish().transform((value) => value ?? null),
}).transform(({ status_key, ...parent }) => ({
  ...parent,
  statusKey: status_key,
}));

export const SubtaskGraphSquadSchema = z.object({
  id: z.string(),
  name: z.string(),
  mode: squadModeSchema,
});

export const SubtaskGraphRunSchema = z.object({
  id: z.string(),
  status: RunStatusSchema,
  agent_id: z.string(),
  runtime_id: z.string().nullish().transform((value) => value ?? null),
  route_index: z.number().int().nonnegative().nullish().transform((value) => value ?? 0),
  effective_model: z.string().nullish().transform((value) => value ?? ""),
  started_at: timestamp.nullish().transform((value) => value ?? null),
  finished_at: timestamp.nullish().transform((value) => value ?? null),
  verification_passed: z.number().int().nonnegative().optional().default(0),
  verification_total: z.number().int().nonnegative().optional().default(0),
  diff_additions: z.number().int().nonnegative().optional().default(0),
  diff_deletions: z.number().int().nonnegative().optional().default(0),
  diff_files: z.number().int().nonnegative().optional().default(0),
}).transform((row) => ({
  id: row.id,
  status: row.status,
  agentId: row.agent_id,
  runtimeId: row.runtime_id,
  routeIndex: row.route_index,
  effectiveModel: row.effective_model,
  startedAt: row.started_at,
  finishedAt: row.finished_at,
  verificationPassed: row.verification_passed,
  verificationTotal: row.verification_total,
  diffAdditions: row.diff_additions,
  diffDeletions: row.diff_deletions,
  diffFiles: row.diff_files,
}));

export const SubtaskGraphNodeSchema = z.object({
  id: z.string(),
  identifier: z.string().optional().default(""),
  title: z.string(),
  status_key: z.string().optional().default(""),
  status_category: statusCategorySchema.optional().default("unknown"),
  assignee: actorSchema.nullish().transform((value) => value ?? null),
  dependency_start_held: z.boolean().optional().default(false),
  latest_run: SubtaskGraphRunSchema.nullish().transform((value) => value ?? null),
}).transform((row) => ({
  id: row.id,
  identifier: row.identifier,
  title: row.title,
  statusKey: row.status_key,
  statusCategory: row.status_category,
  assignee: row.assignee,
  dependencyStartHeld: row.dependency_start_held,
  latestRun: row.latest_run,
}));

export const SubtaskGraphEdgeSchema = z.object({
  from_id: z.string(),
  to_id: z.string(),
  state: dependencyStateSchema.optional().default("waiting"),
}).transform(({ from_id, to_id, state }) => ({
  fromId: from_id,
  toId: to_id,
  state,
}));

export const SubtaskGraphSchema = z.object({
  parent: SubtaskGraphParentSchema,
  squad: SubtaskGraphSquadSchema.nullish().transform((value) => value ?? null),
  nodes: z.array(SubtaskGraphNodeSchema).nullish().transform((items) => items ?? []),
  edges: z.array(SubtaskGraphEdgeSchema).nullish().transform((items) => items ?? []),
});

export const SquadActiveGraphSchema = z.object({
  squad: SubtaskGraphSquadSchema,
  graphs: z.array(SubtaskGraphSchema).nullish().transform((items) => items ?? []),
});

export const DagNodeRunSchema = SubtaskGraphRunSchema;
export const DagNodeSchema = SubtaskGraphNodeSchema;
export const DagEdgeSchema = SubtaskGraphEdgeSchema;

export type SubtaskGraphParent = z.infer<typeof SubtaskGraphParentSchema>;
export type SubtaskGraphSquad = z.infer<typeof SubtaskGraphSquadSchema>;
export type SubtaskGraphRun = z.infer<typeof SubtaskGraphRunSchema>;
export type SubtaskGraphNode = z.infer<typeof SubtaskGraphNodeSchema>;
export type SubtaskGraphEdge = z.infer<typeof SubtaskGraphEdgeSchema>;
export type SubtaskGraph = z.infer<typeof SubtaskGraphSchema>;
export type SquadActiveGraph = z.infer<typeof SquadActiveGraphSchema>;
export type DagNodeRun = SubtaskGraphRun;
export type DagNode = SubtaskGraphNode;
export type DagEdge = SubtaskGraphEdge;
