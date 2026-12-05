import { z } from "zod";
import { timestamp, withUnknown, WorkloadIssueSchema } from "../api/work-fields";

export const squadModes = ["leader_dispatch", "direct_handoff", "parallel_review", "maker_checker"] as const;
const squadMemberTypes = ["agent", "member"] as const;
export const squadHandoffOutcomes = [
  "direct",
  "escalated_pair_limit",
  "escalated_window_limit",
  "escalated_no_next",
  "escalated_failure",
  "leader_return",
  "leader_intervention",
  "parallel_fanout",
  "parallel_synthesis",
  "maker_checker_review",
  "maker_checker_return",
  "maker_checker_pass",
] as const;

export const SquadModeSchema = withUnknown(squadModes);
export const SquadMemberTypeSchema = withUnknown(squadMemberTypes);
export const SquadHandoffOutcomeSchema = withUnknown(squadHandoffOutcomes);

export const SquadMemberSchema = z.object({
  workload: z.object({
    online: z.boolean(),
    active_run_count: z.number().int().nonnegative(),
    issue_count: z.number().int().nonnegative(),
    issues: z.array(WorkloadIssueSchema).nullish().transform(items => items ?? []),
  }).transform(({ online, active_run_count, issue_count, issues }) =>
    ({ online, activeRunCount: active_run_count, issueCount: issue_count, issues })).nullish(),
  member_type: SquadMemberTypeSchema,
  member_id: z.string(),
  role: z.string().default(""),
  position: z.number().int().default(0),
  is_leader: z.boolean().default(false),
  created_at: timestamp.nullish(),
}).transform(row => ({
  ...(row.workload && { workload: row.workload }),
  memberType: row.member_type,
  memberId: row.member_id,
  role: row.role,
  position: row.position,
  isLeader: row.is_leader,
  createdAt: row.created_at ?? null,
}));

export const SquadSchema = z.object({
  id: z.string(),
  workspace_id: z.string(),
  name: z.string(),
  description: z.string().default(""),
  instructions: z.string().default(""),
  mode: SquadModeSchema,
  leader_agent_id: z.string(),
  members: z.array(SquadMemberSchema).nullish().transform(items => items ?? []),
  created_by: z.string(),
  archived_at: timestamp.nullish(),
  created_at: timestamp,
  updated_at: timestamp,
}).transform(row => ({
  id: row.id,
  workspaceId: row.workspace_id,
  name: row.name,
  description: row.description,
  instructions: row.instructions,
  mode: row.mode,
  leaderAgentId: row.leader_agent_id,
  members: row.members,
  createdBy: row.created_by,
  archivedAt: row.archived_at ?? null,
  createdAt: row.created_at,
  updatedAt: row.updated_at,
}));

export const SquadEnvelopeSchema = z.object({
  squad: SquadSchema,
}).transform(({ squad }) => squad);

export const SquadListSchema = z.object({
  squads: z.array(SquadSchema),
});

export const SquadArchiveResultSchema = z.object({
  squad: SquadSchema,
  transferred_issues: z.number().int().nonnegative().default(0),
  transferred_workflow_steps: z.number().int().nonnegative().default(0),
}).transform(({ squad, transferred_issues, transferred_workflow_steps }) => ({
  squad,
  transferredIssues: transferred_issues,
  transferredWorkflowSteps: transferred_workflow_steps,
}));

export const SquadHandoffSchema = z.object({
  id: z.string(),
  workspace_id: z.string().optional(),
  issue_id: z.string(),
  squad_id: z.string(),
  from_agent_id: z.string(),
  to_type: SquadMemberTypeSchema,
  to_id: z.string(),
  comment_id: z.string().nullish(),
  run_id: z.string().nullish(),
  outcome: SquadHandoffOutcomeSchema,
  created_at: timestamp,
}).transform(row => ({
  id: row.id,
  ...(row.workspace_id === undefined ? {} : { workspaceId: row.workspace_id }),
  issueId: row.issue_id,
  squadId: row.squad_id,
  fromAgentId: row.from_agent_id,
  toType: row.to_type,
  toId: row.to_id,
  commentId: row.comment_id ?? null,
  runId: row.run_id ?? null,
  outcome: row.outcome,
  createdAt: row.created_at,
}));

export const SquadHandoffListSchema = z.object({
  handoffs: z.array(SquadHandoffSchema).nullish().transform(items => items ?? []),
});

export const SquadMemberBriefPreviewSchema = z.object({
  member_type: SquadMemberTypeSchema,
  member_id: z.string(),
  name: z.string().default(""),
  role: z.string().default(""),
  is_leader: z.boolean().default(false),
  brief_markdown: z.string().default(""),
}).transform(row => ({
  memberType: row.member_type,
  memberId: row.member_id,
  name: row.name,
  role: row.role,
  isLeader: row.is_leader,
  briefMarkdown: row.brief_markdown,
}));

export const SquadBriefPreviewListSchema = z.object({
  members: z.array(SquadMemberBriefPreviewSchema).nullish(),
  previews: z.array(SquadMemberBriefPreviewSchema).nullish(),
  briefs: z.array(SquadMemberBriefPreviewSchema).nullish(),
}).transform(row => ({
  members: row.members ?? row.previews ?? row.briefs ?? [],
}));

export type SquadMode = (typeof squadModes)[number];
export type SquadMemberType = (typeof squadMemberTypes)[number];
export type SquadHandoffOutcome = (typeof squadHandoffOutcomes)[number];
export type SquadHandoff = z.infer<typeof SquadHandoffSchema>;
export type SquadHandoffList = z.infer<typeof SquadHandoffListSchema>;
export type SquadMemberBriefPreview = z.infer<typeof SquadMemberBriefPreviewSchema>;
export type SquadBriefPreviewList = z.infer<typeof SquadBriefPreviewListSchema>;
export type SquadMember = z.infer<typeof SquadMemberSchema>;
export type Squad = z.infer<typeof SquadSchema>;
export type SquadList = z.infer<typeof SquadListSchema>;
export type SquadArchiveResult = z.infer<typeof SquadArchiveResultSchema>;

export interface ListSquadsInput {
  includeArchived?: boolean;
}

export interface SquadMemberInput {
  memberType: SquadMemberType;
  memberId: string;
  role?: string;
}

export interface UpdateSquadInput {
  name?: string;
  description?: string;
  instructions?: string;
  mode?: SquadMode;
  leaderAgentId?: string;
  members?: readonly SquadMemberInput[];
}

export interface CreateSquadInput extends UpdateSquadInput {
  name: string;
  mode: SquadMode;
  leaderAgentId: string;
  members: readonly SquadMemberInput[];
}

export function squadBody(input: UpdateSquadInput) {
  return {
    name: input.name,
    description: input.description,
    instructions: input.instructions,
    mode: input.mode,
    leader_agent_id: input.leaderAgentId,
    members: input.members?.map(({ memberType, memberId, role }) => ({
      member_type: memberType,
      member_id: memberId,
      role: role ?? "",
    })),
  };
}
