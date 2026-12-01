import { z } from "zod";
import { actorSchema, timestamp, type ActorInput } from "../api/work-fields";

export const IssueTypeFieldKindSchema = z.enum(["text", "textarea", "select"]).catch("text");

export const IssueTypeFieldSchema = z.object({
  key: z.string(),
  name: z.string(),
  kind: IssueTypeFieldKindSchema,
  required: z.boolean().default(false),
  placeholder: z.string().default(""),
  options: z.array(z.string()).nullish().transform((items) => items ?? []),
});

export const IssueTypeSchema = z.object({
  id: z.string(),
  key: z.string(),
  name: z.string(),
  color: z.string().default(""),
  icon: z.string().default(""),
  description: z.string().default(""),
  default_assignee: actorSchema.nullish().transform((value) => value ?? null),
  workflow_id: z.string().nullish().transform((value) => value ?? null),
  acceptance_template: z.string().nullish().transform((value) => value ?? ""),
  fields: z.array(IssueTypeFieldSchema).nullish().transform((items) => items ?? []),
  is_builtin: z.boolean().default(false),
  position: z.number().int().default(0),
  created_at: timestamp,
  updated_at: timestamp,
}).transform(({
  default_assignee,
  workflow_id,
  acceptance_template,
  is_builtin,
  created_at,
  updated_at,
  ...issueType
}) => ({
  ...issueType,
  defaultAssignee: default_assignee,
  workflowId: workflow_id,
  acceptanceTemplate: acceptance_template,
  isBuiltin: is_builtin,
  createdAt: created_at,
  updatedAt: updated_at,
}));

export const IssueTypeListSchema = z.object({
  issue_types: z.array(IssueTypeSchema).nullable().transform((items) => items ?? []),
}).transform(({ issue_types }) => ({
  issueTypes: issue_types,
}));

const IssueTypeEnvelopeSchema = z.object({
  issue_type: IssueTypeSchema,
}).transform(({ issue_type }) => issue_type);

export function parseIssueTypeResponse(data: unknown): IssueType {
  const envelope = IssueTypeEnvelopeSchema.safeParse(data);
  if (envelope.success) return envelope.data;
  return IssueTypeSchema.parse(data);
}

export type IssueTypeFieldKind = z.infer<typeof IssueTypeFieldKindSchema>;
export type IssueTypeField = z.infer<typeof IssueTypeFieldSchema>;
export type IssueType = z.infer<typeof IssueTypeSchema>;
export type IssueTypeList = z.infer<typeof IssueTypeListSchema>;

export type IssueTypeFieldInput = {
  key: string;
  name: string;
  kind: IssueTypeFieldKind;
  required?: boolean;
  placeholder?: string;
  options?: readonly string[];
};

export type CreateIssueTypeInput = {
  key?: string;
  name: string;
  color?: string;
  icon?: string;
  description?: string;
  defaultAssignee?: ActorInput | null;
  workflowId?: string | null;
  acceptanceTemplate?: string;
  fields?: readonly IssueTypeFieldInput[];
  position?: number;
};

export type UpdateIssueTypeInput = {
  key?: string;
  name?: string;
  color?: string;
  icon?: string;
  description?: string;
  defaultAssignee?: ActorInput | null;
  workflowId?: string | null;
  acceptanceTemplate?: string;
  fields?: readonly IssueTypeFieldInput[];
  position?: number;
};

export function issueTypeBody(input: CreateIssueTypeInput | UpdateIssueTypeInput) {
  return {
    ...(input.key !== undefined ? { key: input.key } : {}),
    ...(input.name !== undefined ? { name: input.name } : {}),
    ...(input.color !== undefined ? { color: input.color } : {}),
    ...(input.icon !== undefined ? { icon: input.icon } : {}),
    ...(input.description !== undefined ? { description: input.description } : {}),
    ...(input.defaultAssignee !== undefined ? { default_assignee: input.defaultAssignee } : {}),
    ...(input.workflowId !== undefined ? { workflow_id: input.workflowId } : {}),
    ...(input.acceptanceTemplate !== undefined ? { acceptance_template: input.acceptanceTemplate } : {}),
    ...(input.fields !== undefined
      ? {
          fields: input.fields.map((field) => ({
            key: field.key,
            name: field.name,
            kind: field.kind,
            required: field.required ?? false,
            placeholder: field.placeholder ?? "",
            options: field.options ? [...field.options] : [],
          })),
        }
      : {}),
    ...(input.position !== undefined ? { position: input.position } : {}),
  };
}
