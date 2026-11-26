import { z } from "zod";

export function parseWithFallback<T>(
  schema: z.ZodType<T>,
  data: unknown,
  fallback: T,
  context: string,
): T {
  const result = schema.safeParse(data);
  if (result.success) {
    return result.data;
  }
  console.warn(`Unable to parse ${context}`, result.error);
  return fallback;
}

const nullableDateTime = z.iso.datetime({ offset: true }).nullable();

export const UserSchema = z.object({
  id: z.string(),
  email: z.string(),
  name: z.string(),
});

export const WorkspaceRoleSchema = z.string().transform((role) => role === "owner" || role === "admin" ? role : "member");

export const WorkspaceSchema = z.object({
  id: z.string(),
  name: z.string(),
  slug: z.string(),
  issue_prefix: z.string(),
  role: WorkspaceRoleSchema,
}).transform(({ issue_prefix, ...workspace }) => ({ ...workspace, issuePrefix: issue_prefix }));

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
export type Me = z.infer<typeof MeSchema>;
export type AccessToken = z.infer<typeof AccessTokenSchema>;
export type CreatedAccessToken = z.infer<typeof CreatedAccessTokenSchema>;
