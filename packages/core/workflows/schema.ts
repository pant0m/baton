import { z } from "zod";
import { timestamp } from "../api/work-fields";

const knownHandlerType = z.enum(["none", "member", "agent", "squad"]);
const handlerSchema = z.object({ type: z.string(), id: z.string().nullable() }).transform(({ type, id }) => {
  const parsed = knownHandlerType.safeParse(type);
  return parsed.success ? { type: parsed.data, id } : { type: "unknown" as const, id, wireType: type };
});

export const WorkflowStepSchema = z.object({
  status_key: z.string(),
  requires_review: z.boolean().optional(),
  position: z.number().int(),
  handler: handlerSchema,
  instructions: z.string(),
  next_status_key: z.string().nullable(),
  back_status_key: z.string().nullable(),
  effective_next_status_key: z.string().nullable(),
}).transform(({ status_key, next_status_key, back_status_key, effective_next_status_key, requires_review, ...step }) => ({
  ...(requires_review ? { requiresReview: true } : {}),
  ...step, statusKey: status_key, nextStatusKey: next_status_key, backStatusKey: back_status_key,
  effectiveNextStatusKey: effective_next_status_key,
}));

export const WorkflowSchema = z.object({
  id: z.string(),
  name: z.string(),
  description: z.string(),
  is_default: z.boolean(),
  created_by: z.string().nullable(),
  created_at: timestamp,
  updated_at: timestamp,
  steps: z.array(WorkflowStepSchema),
}).transform(({ is_default, created_by, created_at, updated_at, ...workflow }) => ({
  ...workflow, isDefault: is_default, createdBy: created_by, createdAt: created_at, updatedAt: updated_at,
}));

export const WorkflowListSchema = z.object({ workflows: z.array(WorkflowSchema) });

const WorkflowEnvelopeSchema = z.object({ workflow: WorkflowSchema }).transform(({ workflow }) => workflow);

export function parseWorkflowResponse(data: unknown): Workflow {
  const envelope = WorkflowEnvelopeSchema.safeParse(data);
  if (envelope.success) return envelope.data;
  return WorkflowSchema.parse(data);
}

export type Workflow = z.infer<typeof WorkflowSchema>;
export type WorkflowStep = z.infer<typeof WorkflowStepSchema>;
export type WorkflowStepInput = {
  requiresReview?: boolean;
  statusKey: string;
  handler?: WorkflowStep["handler"];
  instructions?: string;
  nextStatusKey?: string | null;
  backStatusKey?: string | null;
};
export type StatusRemap = Readonly<Record<string, string>>;
export type CreateWorkflowInput = { name: string; description?: string; steps: readonly WorkflowStepInput[] };
export type UpdateWorkflowInput = CreateWorkflowInput & { description: string; remap?: StatusRemap };

export function workflowBody(input: CreateWorkflowInput) {
  return {
    name: input.name,
    description: input.description,
    steps: input.steps.map(({ statusKey, handler, instructions, nextStatusKey, backStatusKey, requiresReview }) => ({
      ...(requiresReview ? { requires_review:true } : {}),
      status_key: statusKey,
      handler: handler?.type === "unknown" ? { type: handler.wireType, id: handler.id } : handler,
      instructions, next_status_key: nextStatusKey, back_status_key: backStatusKey,
    })),
  };
}
