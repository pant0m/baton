import { z } from "zod";
import { withUnknown } from "../api/work-fields";

const dependencyItemSchema = z.object({
  id: z.string(),
  identifier: z.string(),
  title: z.string(),
  status_key: z.string(),
  state: withUnknown(["waiting", "satisfied", "cancelled"]),
}).transform(({ status_key, ...row }) => ({ ...row, statusKey: status_key }));

export const IssueDependenciesSchema = z.object({
  waiting_on: z.array(dependencyItemSchema),
  blocking: z.array(dependencyItemSchema),
  start_held: z.boolean().optional().default(false),
}).transform(({ waiting_on, blocking, start_held }) => ({ waitingOn: waiting_on, blocking, startHeld: start_held }));

export type IssueDependencies = z.infer<typeof IssueDependenciesSchema>;
