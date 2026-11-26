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

export const WorkspaceSchema = z.object({
  id: z.string(),
  name: z.string(),
  slug: z.string(),
  issue_prefix: z.string(),
  role: z.string().transform((role) => role === "owner" || role === "member" ? role : "member"),
});

export const MeSchema = z.object({
  user: UserSchema,
  workspaces: z.array(WorkspaceSchema),
});

export const SendCodeSchema = z.object({
  sent: z.literal(true),
  expires_in: z.number(),
  dev_code: z.string().nullish().transform((value) => value ?? null),
});

export const VerifyCodeSchema = z.object({
  user: UserSchema,
  is_new: z.boolean(),
});

export const AccessTokenSchema = z.object({
  id: z.string(),
  name: z.string(),
  prefix: z.string(),
  expires_at: nullableDateTime,
  last_used_at: nullableDateTime,
  created_at: z.iso.datetime({ offset: true }),
});

export const CreatedAccessTokenSchema = AccessTokenSchema.omit({ last_used_at: true }).extend({
  token: z.string(),
});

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
export type Me = z.infer<typeof MeSchema>;
export type AccessToken = z.infer<typeof AccessTokenSchema>;
export type CreatedAccessToken = z.infer<typeof CreatedAccessTokenSchema>;
