import { z } from "zod";
import { timestamp } from "../api/work-fields";

export const LabelSummarySchema = z.object({
  id: z.string(),
  name: z.string(),
  color: z.string(),
});

export const LabelSchema = LabelSummarySchema.extend({
  description: z.string().default(""),
  created_at: timestamp,
  updated_at: timestamp,
}).transform(({ created_at, updated_at, ...label }) => ({ ...label, createdAt: created_at, updatedAt: updated_at }));

export const LabelListSchema = z.object({ labels: z.array(LabelSchema) });

export type LabelSummary = z.infer<typeof LabelSummarySchema>;
export type Label = z.infer<typeof LabelSchema>;
export type LabelList = z.infer<typeof LabelListSchema>;
export type CreateLabelInput = { name: string; color: string; description?: string };
export type UpdateLabelInput = { name?: string; color?: string; description?: string };

export function labelBody(input: CreateLabelInput | UpdateLabelInput) {
  return { name: input.name, color: input.color, description: input.description };
}
