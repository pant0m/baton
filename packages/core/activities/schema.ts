import { z } from "zod";
import { actorSchema, date, prioritySchema, timestamp, withUnknown } from "../api/work-fields";
import { WakeupConditionSchema } from "../issues/wakeups-schema";
import { SquadHandoffOutcomeSchema } from "../squads/schema";

const base = z.object({
  id: z.uuid(), issue_id: z.string(), actor: actorSchema, created_at: timestamp,
});
const difference = <T extends z.ZodType>(value: T) => z.object({ from: value, to: value });
const assigneeName = z.string().optional().catch(undefined);
const entry = <const Action extends string, Details extends z.ZodType>(action: Action, details: Details) =>
  z.object({ action: z.literal(action), details });

const reviewDetails = z.object({ ready_prs:z.array(z.number().int()).optional(), merged_prs:z.boolean().optional(), review_id:z.string(), round_no:z.number().int(), reviewer_id:z.string(), reason:z.string() });
const wakeupDetails = z.object({
  kind: withUnknown(["time", "condition"]),
  condition: WakeupConditionSchema.nullable().default(null),
  agent_id: z.string(),
});
const known = z.discriminatedUnion("action", [
  entry("sources_pending", z.object({ run_id: z.uuid(), identifiers: z.array(z.string()), undetermined: z.array(z.string()).nullish() })),
  entry("created", z.object({})),
  entry("dependency_added", z.object({ blocker_id: z.string() })),
  entry("dependency_removed", z.object({ blocker_id: z.string() })),
  entry("dependency_released", z.object({})),
  entry("wakeup_added", wakeupDetails),
  entry("wakeup_removed", wakeupDetails),
  entry("labels_added", z.object({ ids: z.array(z.string()) })),
  entry("review_submitted", reviewDetails),
  entry("review_approved", reviewDetails),
  entry("review_returned", reviewDetails),
  entry("review_cancelled", reviewDetails),
  entry("review_reassigned", reviewDetails),
  entry("status_changed", difference(z.string()).extend({
    handoff: z.object({ ...actorSchema.shape, from: actorSchema.nullable() }).optional(),
    run_id: z.uuid().optional(),
    reason: withUnknown(["workflow_switch", "workflow_step_removed", "project_move", "run_failed", "run_started"]).optional(),
  })),
  entry("assignee_changed", difference(actorSchema.nullable()).extend({
    from_name: assigneeName,
    to_name: assigneeName,
    reason: withUnknown(["squad_archived"]).optional(),
  })),
  entry("squad_handoff", z.object({
    squad_id: z.string().optional(),
    from_agent_id: z.string().optional(),
    to_type: withUnknown(["agent", "member"]).optional(),
    to_id: z.string().optional(),
    outcome: SquadHandoffOutcomeSchema,
  })),
  entry("priority_changed", difference(prioritySchema)),
  entry("title_changed", difference(z.string())),
  entry("description_changed", z.object({})),
  entry("start_date_changed", difference(date)),
  entry("due_date_changed", difference(date)),
  entry("parent_changed", difference(z.string().nullable())),
  entry("project_changed", difference(z.string().nullable())),
  entry("issue_summoned", z.object({
    summon_id: z.string(),
    chat_id: z.string().nullish(),
    run_id: z.string().nullish(),
    target_type: withUnknown(["agent", "squad"]),
    target_id: z.string(),
  })),
]);

const activityFields = base.extend({ action: z.string() });

export const ActivitySchema = z.record(z.string(), z.unknown()).transform((raw, ctx) => {
  const common = activityFields.safeParse(raw);
  if (!common.success) {
    ctx.addIssue({ code: "custom", message: "Invalid activity fields" });
    return z.NEVER;
  }
  const { id, issue_id, actor, created_at } = common.data;
  const activity = { id, issueId: issue_id, actor, createdAt: created_at };
  const parsed = known.safeParse(raw);
  if (parsed.success) return { ...activity, ...parsed.data };
  return { ...activity, action: "unknown" as const, raw };
});

export const ActivityListSchema = z.object({ activities: z.array(ActivitySchema) });
export type Activity = z.infer<typeof ActivitySchema>;
export type ActivityList = z.infer<typeof ActivityListSchema> & { truncated: boolean };

const projectActivityBase = z.object({
  id: z.uuid(),
  issue_id: z.string().nullish().transform(value => value ?? null),
  actor: actorSchema,
  created_at: timestamp,
  action: z.string(),
});

const projectLevelKnown = z.discriminatedUnion("action", [
  entry("project_archived", z.object({
    paused_autopilot_ids: z.array(z.string()).nullish().transform(ids => ids ?? []),
  })),
  entry("project_restored", z.object({})),
]);

export const ProjectActivitySchema = z.record(z.string(), z.unknown()).transform((raw, ctx) => {
  const common = projectActivityBase.safeParse(raw);
  if (!common.success) {
    ctx.addIssue({ code: "custom", message: "Invalid project activity fields" });
    return z.NEVER;
  }
  const extra = z.object({
    issue_identifier: z.string().nullish().transform(value => value ?? ""),
    issue_title: z.string().nullish().transform(value => value ?? ""),
  }).safeParse(raw);
  const { id, issue_id, actor, created_at } = common.data;
  const activity = {
    id,
    issueId: issue_id,
    actor,
    createdAt: created_at,
    issueIdentifier: extra.success ? extra.data.issue_identifier : "",
    issueTitle: extra.success ? extra.data.issue_title : "",
  };
  const projectParsed = projectLevelKnown.safeParse(raw);
  if (projectParsed.success) return { ...activity, ...projectParsed.data };
  const issueParsed = known.safeParse(raw);
  if (issueParsed.success) return { ...activity, ...issueParsed.data };
  return { ...activity, action: "unknown" as const, raw };
});

export const ProjectActivityListSchema = z.object({ activities: z.array(ProjectActivitySchema) });
export type ProjectActivity = z.infer<typeof ProjectActivitySchema>;
export type ProjectActivityList = z.infer<typeof ProjectActivityListSchema> & { truncated: boolean };
