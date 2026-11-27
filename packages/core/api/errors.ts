import { z } from "zod";
import { statusUsageSchema } from "./work-fields";

const staleRevisionSchema = z.object({
  current: z.object({ title: z.string(), description: z.string(), revision: z.number().int() }),
});
const staleCommentRevisionSchema = z.object({
  current: z.object({ body: z.string(), revision: z.number().int() }),
});
const stepsInUseSchema = z.object({ statuses: z.array(statusUsageSchema) });

const skillNameConflictSchema = z.object({
  existing_id: z.string(),
}).transform(({ existing_id }) => ({ existingId: existing_id }));

export type ApiErrorDetails = z.infer<typeof staleRevisionSchema> | z.infer<typeof staleCommentRevisionSchema> | z.infer<typeof stepsInUseSchema> | z.infer<typeof skillNameConflictSchema>;

export function parseErrorDetails(code: string, body: unknown): ApiErrorDetails | undefined {
  if (code === "stale_revision") return staleRevisionSchema.safeParse(body).data ?? staleCommentRevisionSchema.safeParse(body).data;
  if (code === "steps_in_use") return stepsInUseSchema.safeParse(body).data;
  if (code === "skill_name_conflict") return skillNameConflictSchema.safeParse(body).data;
  return undefined;
}

export class ApiError extends Error {
  readonly status: number;
  readonly code: string;
  readonly field?: string;
  readonly retryAfter?: number;
  readonly details?: ApiErrorDetails;

  constructor(
    message: string,
    options: { status: number; code: string; field?: string; retryAfter?: number; details?: ApiErrorDetails; cause?: unknown },
  ) {
    super(message, { cause: options.cause });
    this.name = "ApiError";
    this.status = options.status;
    this.code = options.code;
    this.field = options.field;
    this.retryAfter = options.retryAfter;
    this.details = options.details;
  }
}
