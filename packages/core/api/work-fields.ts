import { z } from "zod";

export function withUnknown<const T extends string>(values: readonly T[]) {
  const known = z.enum(values);
  return z.string().transform((value): T | "unknown" => {
    const parsed = known.safeParse(value);
    return parsed.success ? parsed.data : "unknown";
  });
}

export type ActorInput = { type: "member" | "agent" | "squad"; id: string };
export const actorSchema = z.object({ type: withUnknown(["member", "agent", "squad"]), id: z.string() });
export type Actor = z.infer<typeof actorSchema>;

export const prioritySchema = withUnknown(["urgent", "high", "medium", "low", "none"]);
export type Priority = z.infer<typeof prioritySchema>;
export const timestamp = z.iso.datetime({ offset: true });
export const date = z.iso.date().nullable();

export const statusUsageSchema = z.object({ status_key: z.string(), issue_count: z.number().int() })
  .transform(({ status_key, issue_count }) => ({ statusKey: status_key, issueCount: issue_count }));
export type StatusUsage = z.infer<typeof statusUsageSchema>;

export const WorkloadIssueSchema = z.object({
  id: z.string(),
  identifier: z.string(),
  title: z.string(),
});
