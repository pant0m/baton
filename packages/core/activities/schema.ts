import { z } from "zod";
import { actorSchema, date, prioritySchema, timestamp, withUnknown } from "../api/work-fields";

const base = z.object({
  id: z.uuid(), issue_id: z.string(), actor: actorSchema, created_at: timestamp,
});
const difference = <T extends z.ZodType>(value: T) => z.object({ from: value, to: value });
const entry = <const Action extends string, Details extends z.ZodType>(action: Action, details: Details) =>
  z.object({ action: z.literal(action), details });

const known = z.discriminatedUnion("action", [
  entry("created", z.object({})),
  entry("status_changed", difference(z.string()).extend({
    handoff: z.object({ ...actorSchema.shape, from: actorSchema.nullable() }).optional(),
    reason: withUnknown(["workflow_switch", "workflow_step_removed", "project_move"]).optional(),
  })),
  entry("assignee_changed", difference(actorSchema.nullable())),
  entry("priority_changed", difference(prioritySchema)),
  entry("title_changed", difference(z.string())),
  entry("description_changed", z.object({})),
  entry("start_date_changed", difference(date)),
  entry("due_date_changed", difference(date)),
  entry("parent_changed", difference(z.string().nullable())),
  entry("project_changed", difference(z.string().nullable())),
]);

const activityFields = base.extend({ action: z.string() });
const knownActions = new Set<string>(known.options.map(option => option.shape.action.value));

export const ActivitySchema = z.record(z.string(), z.unknown()).transform((raw, ctx) => {
  const common = activityFields.safeParse(raw);
  if (!common.success) {
    ctx.addIssue({ code: "custom", message: "Invalid activity fields" });
    return z.NEVER;
  }
  const { id, issue_id, actor, created_at, action } = common.data;
  const activity = { id, issueId: issue_id, actor, createdAt: created_at };
  if (!knownActions.has(action)) {
    return { ...activity, action: "unknown" as const, raw };
  }

  const parsed = known.safeParse(raw);
  if (parsed.success) return { ...activity, ...parsed.data };
  ctx.addIssue({ code: "custom", path: ["details"], message: "Invalid activity details" });
  return z.NEVER;
});

export const ActivityListSchema = z.object({ activities: z.array(ActivitySchema) });
export type Activity = z.infer<typeof ActivitySchema>;
export type ActivityList = z.infer<typeof ActivityListSchema> & { truncated: boolean };
