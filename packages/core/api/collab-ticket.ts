import { z } from "zod";

export const CollabTicketScopeSchema = z
  .object({
    visibility: z.enum(["workspace", "private"]).catch("workspace"),
    owner_user_id: z.string().optional(),
    project_id: z.string().optional(),
  })
  .catch({ visibility: "workspace" });

/** A grant to join the live session of a doc body or an issue description. */
export const CollabTicketSchema = z.discriminatedUnion("enabled", [
  z.object({ enabled: z.literal(false) }),
  z.object({
    enabled: z.literal(true),
    ticket: z.string().min(1),
    epoch: z.uuid(),
    expires_at: z.number().int(),
    scope: CollabTicketScopeSchema.optional(),
  }),
]);
export type CollabTicketScope = z.infer<typeof CollabTicketScopeSchema>;
export type CollabTicket = z.infer<typeof CollabTicketSchema>;
