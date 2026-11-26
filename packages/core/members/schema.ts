import { z } from "zod";
import { WorkspaceRoleSchema } from "../api/schema";

export const MemberSchema = z.object({
  user_id: z.string(),
  name: z.string(),
  email: z.string(),
  role: WorkspaceRoleSchema,
}).transform(({ user_id, ...member }) => ({ ...member, userId: user_id }));

export const MemberListSchema = z.object({ members: z.array(MemberSchema) });
export type Member = z.infer<typeof MemberSchema>;
export type MemberList = z.infer<typeof MemberListSchema> & { truncated: boolean };
