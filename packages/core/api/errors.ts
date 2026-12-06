import { z } from "zod";
import { DocDetailSchema, type DocDetail } from "../docs/schema";
import { RunStatusSchema } from "../runs/schema";
import { statusUsageSchema } from "./work-fields";

const staleRevisionSchema = z.object({
  current: z.object({
    title: z.string(), description: z.string(), revision: z.number().int(),
    title_revision: z.number().int().optional(), description_revision: z.number().int().optional(),
  }),
});
const staleCommentRevisionSchema = z.object({
  current: z.object({ body: z.string(), revision: z.number().int() }),
});
const docRevisionConflictSchema = z
  .object({
    current_doc: DocDetailSchema.optional(),
    kind: z.literal("doc_merge_conflict").optional().catch(undefined),
  })
  .transform(({ current_doc, kind }) => ({ currentDoc: current_doc, kind }));
const projectContentsSchema = z.object({ tasks: z.number().int().nonnegative(), docs: z.number().int().nonnegative() });
export type ProjectContents = z.infer<typeof projectContentsSchema>;

const statusInUseSchema = z.object({
  issue_count: z.number().int().nonnegative(),
  workflows: z.array(z.object({ id: z.string(), name: z.string(), is_default: z.boolean().optional().default(false) })),
});

const stepsInUseSchema = z.object({ statuses: z.array(statusUsageSchema) });

const skillNameConflictSchema = z.object({
  existing_id: z.string(),
}).transform(({ existing_id }) => ({ existingId: existing_id }));

export const BusyRunConflictCodeSchema = z.enum([
  "busy_runs_require_action",
  "busy_run_state_changed",
  "run_not_steerable",
]);
export type BusyRunConflictCode = z.infer<typeof BusyRunConflictCodeSchema>;

export const BusyRecipientSchema = z.object({
  agent_id: z.string(),
  agent_name: z.string(),
  run_id: z.string(),
  status: RunStatusSchema,
  steerable: z.boolean(),
  // False only when the run's engine can never take input during a run.
  engine_steerable: z.boolean().optional().default(true),
});
export type BusyRecipient = z.infer<typeof BusyRecipientSchema>;

export const BusyRunConflictDetailsSchema = z.object({
  busy_recipients: z.array(BusyRecipientSchema),
});
export type BusyRunConflictDetails = z.infer<typeof BusyRunConflictDetailsSchema>;

export type BusyRunConflict = {
  code: BusyRunConflictCode;
  busy_recipients: BusyRecipient[];
};

const envelopeDetailsSchema = z.object({ details: z.unknown() });

// A validation error that names why the value is invalid; clients describe known reasons in the UI language.
const validationReasonSchema = z.object({
  details: z.object({ reason: z.string().min(1) }).catchall(z.unknown()),
}).transform(({ details: { reason, ...rest } }) => ({
  reason,
  params: Object.fromEntries(Object.entries(rest).filter((entry): entry is [string, number] => typeof entry[1] === "number")),
}));
export type ValidationReason = z.infer<typeof validationReasonSchema>;

export type DocRevisionConflictDetails = {
  currentDoc?: DocDetail;
  kind?: "doc_merge_conflict";
};

export type ApiErrorDetails =
  | z.infer<typeof staleRevisionSchema>
  | z.infer<typeof staleCommentRevisionSchema>
  | z.infer<typeof statusInUseSchema>
  | ProjectContents
  | DocRevisionConflictDetails
  | z.infer<typeof stepsInUseSchema>
  | z.infer<typeof skillNameConflictSchema>
  | BusyRunConflictDetails
  | ValidationReason;

export function parseErrorDetails(code: string, body: unknown): ApiErrorDetails | undefined {
  if (code === "stale_revision") return staleRevisionSchema.safeParse(body).data ?? staleCommentRevisionSchema.safeParse(body).data;
  if (code === "revision_conflict" || code === "doc_merge_conflict") return docRevisionConflictSchema.safeParse(body).data;
  if (code === "project_visibility_ack_required") return z.object({ details: projectContentsSchema }).safeParse(body).data?.details;
  if (code === "status_in_use") return z.object({ details: statusInUseSchema }).safeParse(body).data?.details;
  if (code === "steps_in_use") return stepsInUseSchema.safeParse(body).data;
  if (code === "skill_name_conflict") return skillNameConflictSchema.safeParse(body).data;
  if (code === "validation") return validationReasonSchema.safeParse(body).data;
  if (BusyRunConflictCodeSchema.safeParse(code).success) {
    const nested = envelopeDetailsSchema.safeParse(body);
    if (!nested.success) return undefined;
    return BusyRunConflictDetailsSchema.safeParse(nested.data.details).data;
  }
  return undefined;
}

export function parseDocRevisionConflict(err: unknown): { message: string; currentDoc: DocDetail | null; kind?: "doc_merge_conflict" } | null {
  if (!(err instanceof ApiError) || err.status !== 409) return null;
  if (err.code !== "revision_conflict" && err.code !== "doc_merge_conflict" && err.code !== "stale_revision") return null;
  const currentDoc =
    err.details && "currentDoc" in err.details && err.details.currentDoc ? err.details.currentDoc : null;
  const kind = err.details && "kind" in err.details ? err.details.kind : undefined;
  return { message: err.message, currentDoc, kind };
}

export function parseBusyRunConflict(err: unknown): BusyRunConflict | null {
  if (!(err instanceof ApiError) || err.status !== 409) return null;
  const code = BusyRunConflictCodeSchema.safeParse(err.code);
  if (!code.success) return null;
  const details = BusyRunConflictDetailsSchema.safeParse(err.details);
  if (!details.success) return null;
  return {
    code: code.data,
    busy_recipients: details.data.busy_recipients,
  };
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
