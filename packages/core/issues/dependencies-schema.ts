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

const dependencyEdgeSchema = z.object({
  issue_id: z.string(),
  blocker_id: z.string(),
  state: withUnknown(["waiting", "satisfied", "cancelled"]),
}).transform(({ issue_id, blocker_id, state }) => ({
  issueId: issue_id,
  blockerId: blocker_id,
  state,
}));

export const IssueDependencyEdgesSchema = z.object({
  edges: z.array(dependencyEdgeSchema).optional().default([]),
});

export type IssueDependencyEdges = z.infer<typeof IssueDependencyEdgesSchema>;
