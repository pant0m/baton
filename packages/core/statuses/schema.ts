import { z } from "zod";
import { withUnknown } from "../api/work-fields";

export const StatusSchema = z.object({
  key: z.string(),
  name: z.string(),
  category: withUnknown(["unstarted", "started", "done", "closed"]),
  color: z.string(),
  position: z.number().int(),
  is_builtin: z.boolean(),
}).transform(({ is_builtin, ...status }) => ({ ...status, isBuiltin: is_builtin }));

export const StatusListSchema = z.object({ statuses: z.array(StatusSchema) });

export type Status = z.infer<typeof StatusSchema>;
export type StatusCategory = Status["category"];
export type CreateStatusInput = { name: string; category: Exclude<StatusCategory, "unknown">; color?: string };
export type UpdateStatusInput = { name?: string; color?: string };
export type ReorderStatusesInput = { category: CreateStatusInput["category"]; keys: readonly string[] };
