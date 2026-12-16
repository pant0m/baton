import { z } from "zod";
import { withUnknown } from "./work-fields";

const nullableDateTime = z.iso.datetime({ offset: true }).nullable();

export type InterfaceLanguage = "zh-CN" | "en";

export const UserSchema = z.object({
  id: z.string(),
  email: z.string(),
  name: z.string(),
  about_me: z.string().nullish(),
  avatar: z.string().nullish(),
  interface_language: z.string().nullish().transform((value): InterfaceLanguage | null =>
    value === "en" || value === "zh-CN" ? value : null),
  timezone: z.unknown().optional().transform((value): string | null => {
    if (typeof value !== "string") return null;
    const trimmed = value.trim();
    return trimmed ? trimmed : null;
  }),
}).transform(({ about_me, avatar, interface_language, timezone, ...user }) => ({
  ...user,
  aboutMe: about_me ?? "",
  avatar: avatar ?? "",
  interfaceLanguage: interface_language,
  timezone,
}));

export const WorkspaceRoleSchema = z.string().transform(
  (role): "owner" | "admin" | "member" | "guest" =>
    role === "owner" || role === "admin" || role === "guest" ? role : "member",
);

export const AGENT_ISSUE_COMPLETION_LEVELS = ["allowed", "checked", "reviewed"] as const;
export type AgentIssueCompletion = typeof AGENT_ISSUE_COMPLETION_LEVELS[number];

export const AgentIssueCompletionSchema = z.unknown().optional().transform(
  (value): AgentIssueCompletion =>
    value === "checked" || value === "reviewed" ? value : "allowed",
);

export const WorkspaceSchema = z.object({
  id: z.string(),
  name: z.string(),
  slug: z.string(),
  issue_prefix: z.string(),
  role: WorkspaceRoleSchema,
  agent_issue_completion: AgentIssueCompletionSchema,
}).transform(({ issue_prefix, agent_issue_completion, ...workspace }) => ({
  ...workspace,
  issuePrefix: issue_prefix,
  agentIssueCompletion: agent_issue_completion,
}));

export const MeSchema = z.object({
  user: UserSchema,
  workspaces: z.array(WorkspaceSchema),
});

export const SendCodeSchema = z.object({
  sent: z.literal(true),
  expires_in: z.number(),
  dev_code: z.string().nullish(),
}).transform(({ dev_code, expires_in }) => ({ devCode: dev_code ?? null, expiresIn: expires_in }));

export const VerifyCodeSchema = z.object({
  user: UserSchema,
  is_new: z.boolean(),
}).transform(({ user, is_new }) => ({ user, isNew: is_new }));

/** A 204 has no body; end_session_url asks the browser to sign out of the identity provider too. */
export const LogoutSchema = z.object({
  end_session_url: z.string().optional().catch(undefined),
}).optional().transform((data) => ({ endSessionUrl: data?.end_session_url ?? null }));

const tokenFields = z.object({
  id: z.string(),
  name: z.string(),
  prefix: z.string(),
  expires_at: nullableDateTime,
  created_at: z.iso.datetime({ offset: true }),
});

export const AccessTokenSchema = tokenFields.extend({
  last_used_at: nullableDateTime,
}).transform(({ expires_at, created_at, last_used_at, ...token }) => ({
  ...token, expiresAt: expires_at, lastUsedAt: last_used_at, createdAt: created_at,
}));

export const CreatedAccessTokenSchema = tokenFields.extend({
  token: z.string(),
}).transform(({ expires_at, created_at, ...token }) => ({
  ...token, expiresAt: expires_at, createdAt: created_at,
}));

export const AccessTokenListSchema = z.object({
  tokens: z.array(AccessTokenSchema),
});

export const AuthProviderSchema = z.object({
  id: z.string(),
  name: z.string(),
});

export const AuthProvidersSchema = z.object({
  email_code: z.boolean().optional().default(true),
  providers: z.array(AuthProviderSchema).nullish().transform((providers) => providers ?? []),
}).transform(({ email_code, providers }) => ({
  emailCode: email_code,
  providers,
}));

export const SessionAuthMethodSchema = withUnknown(["email", "github", "oidc"]);

export const AuthSessionSchema = z.object({
  id: z.string(),
  auth_method: z.string().optional().default("email").transform((method) => SessionAuthMethodSchema.parse(method)),
  user_agent: z.string().nullish().transform((value) => value ?? ""),
  ip_address: z.string().nullish().transform((value) => value ?? ""),
  created_at: z.iso.datetime({ offset: true }),
  last_seen_at: nullableDateTime.optional(),
  expires_at: z.iso.datetime({ offset: true }),
  current: z.boolean().optional().default(false),
}).transform(({ auth_method, user_agent, ip_address, created_at, last_seen_at, expires_at, ...session }) => ({
  ...session,
  authMethod: auth_method,
  userAgent: user_agent,
  ipAddress: ip_address,
  createdAt: created_at,
  lastSeenAt: last_seen_at ?? created_at,
  expiresAt: expires_at,
}));

export const AuthSessionListSchema = z.object({
  sessions: z.array(AuthSessionSchema).nullish().transform((sessions) => sessions ?? []),
});

export const RevokeOtherSessionsSchema = z.object({
  revoked: z.number().int().nonnegative().optional().default(0),
});

export const AccountDeletionWorkspaceSchema = z.object({
  id: z.string(),
  name: z.string(),
  slug: z.string(),
  role: WorkspaceRoleSchema,
  member_count: z.number().int().nonnegative().optional().default(0),
}).transform(({ member_count, ...workspace }) => ({ ...workspace, memberCount: member_count }));

export const AccountDeletionBlockerSchema = z.object({
  kind: withUnknown(["sole_owner"]),
  workspace: AccountDeletionWorkspaceSchema,
});

const accountDeletionWorkspaces = z.array(AccountDeletionWorkspaceSchema).nullish().transform((list) => list ?? []);

export const AccountDeletionPreflightSchema = z.object({
  email: z.string(),
  can_delete: z.boolean().optional(),
  blockers: z.array(AccountDeletionBlockerSchema).nullish().transform((list) => list ?? []),
  workspaces_to_delete: accountDeletionWorkspaces,
  workspaces_to_leave: accountDeletionWorkspaces,
}).transform(({ email, can_delete, blockers, workspaces_to_delete, workspaces_to_leave }) => ({
  email,
  // Any blocker, including a kind this client does not know, keeps the deletion refused.
  canDelete: can_delete !== false && blockers.length === 0,
  blockers,
  workspacesToDelete: workspaces_to_delete,
  workspacesToLeave: workspaces_to_leave,
}));

export const DeleteAccountResponseSchema = z.object({ deleted: z.literal(true) });

export const CliRemoteLoginStatusSchema = withUnknown(["pending", "approved", "consumed", "cancelled", "expired"]);

export const CliRemoteLoginSchema = z.object({
  device_name: z.string().nullish().transform((value) => (value && value.trim() ? value.trim() : "CLI")),
  status: CliRemoteLoginStatusSchema,
  expires_at: z.iso.datetime({ offset: true }),
}).transform(({ device_name, expires_at, ...rest }) => ({
  ...rest,
  deviceName: device_name,
  expiresAt: expires_at,
}));

export const ErrorResponseSchema = z.object({
  error: z.object({
    code: z.string(),
    message: z.string(),
    field: z.string().optional(),
  }),
});

export type User = z.infer<typeof UserSchema>;
export type Workspace = z.infer<typeof WorkspaceSchema>;
export type WorkspaceRole = Workspace["role"];
export type SendCodeResult = z.infer<typeof SendCodeSchema>;
export type VerifyCodeResult = z.infer<typeof VerifyCodeSchema>;
export type LogoutResult = z.infer<typeof LogoutSchema>;
export type Me = z.infer<typeof MeSchema>;
export type AccessToken = z.infer<typeof AccessTokenSchema>;
export type CreatedAccessToken = z.infer<typeof CreatedAccessTokenSchema>;
export type AuthProvider = z.infer<typeof AuthProviderSchema>;
export type AuthProviders = z.infer<typeof AuthProvidersSchema>;
export type SessionAuthMethod = z.infer<typeof SessionAuthMethodSchema>;
export type AuthSession = z.infer<typeof AuthSessionSchema>;
export type RevokeOtherSessionsResult = z.infer<typeof RevokeOtherSessionsSchema>;
export type AccountDeletionWorkspace = z.infer<typeof AccountDeletionWorkspaceSchema>;
export type AccountDeletionBlocker = z.infer<typeof AccountDeletionBlockerSchema>;
export type AccountDeletionPreflight = z.infer<typeof AccountDeletionPreflightSchema>;
export type CliRemoteLoginStatus = z.infer<typeof CliRemoteLoginStatusSchema>;
export type CliRemoteLogin = z.infer<typeof CliRemoteLoginSchema>;
