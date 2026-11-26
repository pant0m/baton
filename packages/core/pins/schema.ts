import { z } from "zod";
import { timestamp, withUnknown } from "../api/work-fields";

export const PinSchema = z.object({
  id: z.string(),
  item_type: withUnknown(["issue", "project"]),
  item_id: z.string(),
  title: z.string(),
  identifier: z.string().nullable(),
  icon: z.string().nullable(),
  position: z.number().int(),
  created_at: timestamp,
}).transform(({ item_type, item_id, created_at, ...pin }) => ({
  ...pin, itemType: item_type, itemId: item_id, createdAt: created_at,
}));

export const PinListSchema = z.object({
  pins: z.array(PinSchema).transform(pins => pins.sort((a, b) => a.position - b.position)),
});

export type Pin = z.infer<typeof PinSchema>;
export type PinList = z.infer<typeof PinListSchema>;
export type PinItemType = Exclude<Pin["itemType"], "unknown">;
export type CreatePinInput = { itemType: PinItemType; itemId: string };
