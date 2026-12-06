import { z } from "zod";
import { WorkspaceRoleSchema, WorkspaceSchema, type WorkspaceRole } from "../api/schema";
import { timestamp, withUnknown, WorkloadIssueSchema } from "../api/work-fields";

export const MemberSchema = z.object({
  user_id: z.string(),
  name: z.string(),
  email: z.string(),
  avatar: z.string().nullish(),
  role: WorkspaceRoleSchema,
  created_at: timestamp.nullish(),
  project_count: z.number().int().nonnegative().nullish().catch(null),
}).transform(({ user_id, avatar, created_at, project_count, ...member }) => ({
  ...member,
  userId: user_id,
  avatar: avatar ?? "",
  ...(created_at ? { createdAt: created_at } : {}),
  ...(project_count != null ? { projectCount: project_count } : {}),
}));

export const MemberEnvelopeSchema = z.object({
  member: MemberSchema,
}).transform(({ member }) => member);

const impactCount = z.number().int().nonnegative();

export const DepartureImpactSchema = z.object({
  autopilots: impactCount,
  workflows: impactCount,
  pending_reviews: impactCount,
  squads: impactCount,
  private_agents: impactCount,
  runtimes: impactCount,
  workspace_agents: impactCount,
  cancelled_runs: impactCount.default(0),
  private_views: impactCount.default(0),
  shared_views: impactCount.default(0),
  private_quick_actions: impactCount.default(0),
  app_connections: impactCount.default(0),
}).transform(({ pending_reviews, private_agents, workspace_agents, cancelled_runs, private_views, shared_views, private_quick_actions, app_connections, ...counts }) => ({
  ...counts, pendingReviews: pending_reviews, privateAgents: private_agents, workspaceAgents: workspace_agents,
  cancelledRuns: cancelled_runs, privateViews: private_views, sharedViews: shared_views, privateQuickActions: private_quick_actions,
  appConnections: app_connections,
}));
export type DepartureImpact = z.infer<typeof DepartureImpactSchema>;

export const MemberOverviewSchema = z.object({
  member: MemberSchema,
  issues: z.array(WorkloadIssueSchema).nullish().transform(items => items ?? []),
  agents: z.array(z.object({
    id: z.string(),
    name: z.string(),
    avatar: z.string().nullish().transform(value => value ?? ""),
    online: z.boolean(),
    active_run_count: z.number().int().nonnegative(),
  }).transform(({ active_run_count, ...agent }) => ({ ...agent, activeRunCount: active_run_count })))
    .nullish().transform(items => items ?? []),
});
export type MemberOverview = z.infer<typeof MemberOverviewSchema>;

export const MemberListSchema = z.object({ members: z.array(MemberSchema) });

export const WorkspaceInviteStatusSchema = withUnknown(["pending", "accepted", "revoked", "declined", "expired", "exhausted"]);

export const WorkspaceInviteSchema = z.object({
  id: z.string(),
  workspace_id: z.string(),
  email: z.string().nullish().transform(value => value ?? ""),
  role: WorkspaceRoleSchema,
  token_prefix: z.string().nullish().transform(value => value ?? ""),
  invited_by: z.string(),
  inviter_name: z.string().nullish().transform(value => value ?? ""),
  max_uses: z.number().int().positive().nullish().transform(value => value ?? null),
  use_count: z.number().int().nonnegative().nullish().transform(value => value ?? 0),
  expires_at: timestamp,
  accepted_by: z.string().nullish(),
  accepted_at: timestamp.nullish(),
  revoked_at: timestamp.nullish(),
  declined_at: timestamp.nullish(),
  created_at: timestamp,
  project_ids: z.array(z.string()).nullish().catch(null),
}).transform(row => ({
  id: row.id,
  workspaceId: row.workspace_id,
  email: row.email,
  role: row.role,
  tokenPrefix: row.token_prefix,
  invitedBy: row.invited_by,
  inviterName: row.inviter_name,
  maxUses: row.max_uses,
  useCount: row.use_count,
  expiresAt: row.expires_at,
  acceptedBy: row.accepted_by ?? null,
  acceptedAt: row.accepted_at ?? null,
  revokedAt: row.revoked_at ?? null,
  declinedAt: row.declined_at ?? null,
  createdAt: row.created_at,
  projectIds: row.project_ids ?? [],
}));

export const WorkspaceInviteListSchema = z.object({
  invites: z.array(WorkspaceInviteSchema).nullish().transform(items => items ?? []),
});

export const CreateWorkspaceInviteResponseSchema = z.object({
  invite: WorkspaceInviteSchema,
  invite_url: z.string(),
  email_sent: z.boolean().optional().default(false),
}).transform(row => ({
  invite: row.invite,
  inviteUrl: row.invite_url,
  emailSent: row.email_sent,
}));

const inviteDetails = z.object({
  id: z.string(),
  workspace_id: z.string(),
  workspace_name: z.string(),
  workspace_slug: z.string(),
  email: z.string().nullish().transform(value => value ?? ""),
  role: WorkspaceRoleSchema,
  inviter_name: z.string().nullish().transform(value => value ?? ""),
  expires_at: timestamp,
});

function inviteSummary(row: z.output<typeof inviteDetails>) {
  return {
    id: row.id, workspaceId: row.workspace_id, workspaceName: row.workspace_name, workspaceSlug: row.workspace_slug,
    email: row.email, role: row.role, inviterName: row.inviter_name, expiresAt: row.expires_at,
  };
}

export const PersonalInviteListSchema = z.object({
  invites: z.array(inviteDetails.extend({
    email: z.string().min(1),
    project_count: z.number().int().nonnegative().nullish().catch(null),
    created_at: timestamp,
  }).transform(row => ({ ...inviteSummary(row), projectCount: row.project_count ?? 0, createdAt: row.created_at }))),
}).transform(({ invites }) => invites);

export type PersonalInvite = z.output<typeof PersonalInviteListSchema>[number];

export const PublicInviteSchema = inviteDetails.extend({
  status: WorkspaceInviteStatusSchema,
  max_uses: z.number().int().positive().nullish().transform(value => value ?? null),
  use_count: z.number().int().nonnegative().nullish().transform(value => value ?? 0),
}).transform(row => ({
  ...inviteSummary(row),
  status: row.status,
  maxUses: row.max_uses,
  useCount: row.use_count,
}));

export const PublicWorkspaceInviteSchema = PublicInviteSchema;

export const PublicInviteEnvelopeSchema = z.object({
  invite: PublicInviteSchema,
}).transform(({ invite }) => invite);

export const AcceptInviteResponseSchema = z.object({
  workspace: WorkspaceSchema,
}).transform(({ workspace }) => workspace);

export const GuestProjectsSchema = z.object({
  project_ids: z.array(z.string()).nullish(),
}).transform(({ project_ids }) => ({ projectIds: project_ids ?? [] }));

export interface CreateWorkspaceInviteInput {
  email?: string;
  role: Exclude<WorkspaceRole, "owner">;
  expiresInDays?: number;
  maxUses?: number | null;
  /** The projects a guest invite opens; other roles send none. */
  projectIds?: readonly string[];
}

export interface SetGuestProjectsInput {
  userId: string;
  projectIds: readonly string[];
}

export interface UpdateMemberRoleInput {
  userId: string;
  role: WorkspaceRole;
}

export type Member = z.infer<typeof MemberSchema>;
export type MemberList = z.infer<typeof MemberListSchema> & { truncated: boolean };
export type WorkspaceInviteStatus = z.infer<typeof WorkspaceInviteStatusSchema>;
export type WorkspaceInvite = z.infer<typeof WorkspaceInviteSchema>;
export type WorkspaceInviteList = z.infer<typeof WorkspaceInviteListSchema> & { truncated: boolean };
export type CreateWorkspaceInviteResponse = z.infer<typeof CreateWorkspaceInviteResponseSchema>;
export type PublicInvite = z.infer<typeof PublicInviteSchema>;
export type GuestProjects = z.infer<typeof GuestProjectsSchema>;
export type PublicWorkspaceInvite = PublicInvite;
