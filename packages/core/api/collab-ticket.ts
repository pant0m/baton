import { z } from "zod";

/** A grant to join the live session of a doc body or an issue description. */
export const CollabTicketSchema = z.discriminatedUnion("enabled", [
  z.object({ enabled: z.literal(false) }),
  z.object({ enabled: z.literal(true), ticket: z.string().min(1), epoch: z.uuid(), expires_at: z.number().int() }),
]);
export type CollabTicket = z.infer<typeof CollabTicketSchema>;
