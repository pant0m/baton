import { z } from "zod";
import { WorkspaceRoleSchema, WorkspaceSchema, type WorkspaceRole } from "../api/schema";
import { timestamp, withUnknown } from "../api/work-fields";

export const MemberSchema = z.object({
  user_id: z.string(),
  name: z.string(),
  email: z.string(),
  avatar: z.string().nullish(),
  role: WorkspaceRoleSchema,
  created_at: timestamp.nullish(),
}).transform(({ user_id, avatar, created_at, ...member }) => ({
  ...member,
  userId: user_id,
  avatar: avatar ?? "",
  ...(created_at ? { createdAt: created_at } : {}),
}));

export const MemberEnvelopeSchema = z.object({
  member: MemberSchema,
}).transform(({ member }) => member);

export const MemberListSchema = z.object({ members: z.array(MemberSchema) });

export const WorkspaceInviteStatusSchema = withUnknown(["pending", "accepted", "revoked", "expired", "exhausted"]);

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
  created_at: timestamp,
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
  createdAt: row.created_at,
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

export const PublicInviteSchema = z.object({
  id: z.string(),
  workspace_id: z.string(),
  workspace_name: z.string(),
  workspace_slug: z.string(),
  email: z.string().nullish().transform(value => value ?? ""),
  role: WorkspaceRoleSchema,
  inviter_name: z.string().nullish().transform(value => value ?? ""),
  status: WorkspaceInviteStatusSchema,
  max_uses: z.number().int().positive().nullish().transform(value => value ?? null),
  use_count: z.number().int().nonnegative().nullish().transform(value => value ?? 0),
  expires_at: timestamp,
}).transform(row => ({
  id: row.id,
  workspaceId: row.workspace_id,
  workspaceName: row.workspace_name,
  workspaceSlug: row.workspace_slug,
  email: row.email,
  role: row.role,
  inviterName: row.inviter_name,
  status: row.status,
  maxUses: row.max_uses,
  useCount: row.use_count,
  expiresAt: row.expires_at,
}));

export const PublicWorkspaceInviteSchema = PublicInviteSchema;

export const PublicInviteEnvelopeSchema = z.object({
  invite: PublicInviteSchema,
}).transform(({ invite }) => invite);

export const AcceptInviteResponseSchema = z.object({
  workspace: WorkspaceSchema,
}).transform(({ workspace }) => workspace);

export interface CreateWorkspaceInviteInput {
  email?: string;
  role: Exclude<WorkspaceRole, "owner">;
  expiresInDays?: number;
  maxUses?: number | null;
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
export type PublicWorkspaceInvite = PublicInvite;
