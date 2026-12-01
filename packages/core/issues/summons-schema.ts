import { z } from "zod";
import { actorSchema, timestamp } from "../api/work-fields";

export const IssueSummonSchema = z.object({
  id: z.string(),
  issue_id: z.string(),
  chat_id: z.string(),
  chat_title: z.string().default(""),
  target: actorSchema,
  summoned_by: z.string(),
  prompt_preview: z.string().nullish().transform((value) => value ?? ""),
  initial_run_id: z.string().nullish().transform((value) => value ?? null),
  latest_run_id: z.string().nullish().transform((value) => value ?? null),
  latest_run_status: z.string().nullish().transform((value) => value ?? ""),
  created_at: timestamp,
}).transform(({
  issue_id,
  chat_id,
  chat_title,
  summoned_by,
  prompt_preview,
  initial_run_id,
  latest_run_id,
  latest_run_status,
  created_at,
  ...summon
}) => ({
  ...summon,
  issueId: issue_id,
  chatId: chat_id,
  chatTitle: chat_title,
  summonedBy: summoned_by,
  promptPreview: prompt_preview,
  initialRunId: initial_run_id,
  latestRunId: latest_run_id,
  latestRunStatus: latest_run_status,
  createdAt: created_at,
}));

export const IssueSummonListSchema = z.object({
  summons: z.array(IssueSummonSchema).nullable().transform((items) => items ?? []),
});

const IssueSummonEnvelopeSchema = z.object({
  summon: IssueSummonSchema,
}).transform(({ summon }) => summon);

export function parseIssueSummonResponse(data: unknown): IssueSummon {
  const envelope = IssueSummonEnvelopeSchema.safeParse(data);
  if (envelope.success) return envelope.data;
  return IssueSummonSchema.parse(data);
}

export type IssueSummon = z.infer<typeof IssueSummonSchema>;
export type IssueSummonList = z.infer<typeof IssueSummonListSchema>;

export type CreateIssueSummonInput = {
  target: { type: "agent" | "squad"; id: string };
  prompt: string;
};

export function issueSummonBody(input: CreateIssueSummonInput) {
  return {
    target: { type: input.target.type, id: input.target.id },
    prompt: input.prompt,
  };
}
