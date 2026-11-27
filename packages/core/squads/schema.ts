import { z } from "zod";
import { timestamp, withUnknown } from "../api/work-fields";

const squadModes = ["leader_dispatch", "direct_handoff"] as const;
const squadMemberTypes = ["agent", "member"] as const;

export const SquadModeSchema = withUnknown(squadModes);
export const SquadMemberTypeSchema = withUnknown(squadMemberTypes);

export const SquadMemberSchema = z.object({
  member_type: SquadMemberTypeSchema,
  member_id: z.string(),
  role: z.string().default(""),
  position: z.number().int().default(0),
  is_leader: z.boolean().default(false),
  created_at: timestamp.nullish(),
}).transform(row => ({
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

export type SquadMode = (typeof squadModes)[number];
export type SquadMemberType = (typeof squadMemberTypes)[number];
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
