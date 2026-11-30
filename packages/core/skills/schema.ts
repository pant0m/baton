import { z } from "zod";

const timestamp = z.iso.datetime({ offset: true });
const sourceKinds = z.enum(["manual", "upload", "github", "runtime"]);
const sourceKind = z.string().transform(kind => sourceKinds.safeParse(kind).data ?? "unknown");
const importActions = z.enum(["created", "renamed", "overwritten", "skipped"]);

const skillSummary = z.object({
  id: z.string(),
  workspace_id: z.string(),
  name: z.string(),
  description: z.string(),
  source_kind: sourceKind,
  source_url: z.string(),
  source_ref: z.string(),
  auto_bind: z.boolean().optional().default(false),
  created_by: z.string(),
  created_at: timestamp,
  updated_at: timestamp,
});

function skillSummaryFields(row: z.infer<typeof skillSummary>) {
  return {
    id: row.id,
    workspaceId: row.workspace_id,
    name: row.name,
    description: row.description,
    sourceKind: row.source_kind,
    sourceUrl: row.source_url,
    sourceRef: row.source_ref,
    autoBind: row.auto_bind,
    createdBy: row.created_by,
    createdAt: row.created_at,
    updatedAt: row.updated_at,
  };
}

export const SkillSummarySchema = skillSummary.transform(skillSummaryFields);

export const SkillFileSchema = z.object({
  id: z.string(),
  rel_path: z.string(),
  content: z.string(),
  size_bytes: z.number().int().nonnegative(),
  created_at: timestamp,
  updated_at: timestamp,
}).transform(({ rel_path, size_bytes, created_at, updated_at, ...file }) => ({
  ...file, relPath: rel_path, sizeBytes: size_bytes, createdAt: created_at, updatedAt: updated_at,
}));

export const SkillDetailSchema = skillSummary.extend({
  content: z.string(),
  files: z.array(SkillFileSchema),
}).transform(row => ({ ...skillSummaryFields(row), content: row.content, files: row.files }));

export const SkillListSchema = z.object({ skills: z.array(SkillSummarySchema) });

export const SkillImportResultSchema = z.object({
  action: z.string().transform(action => importActions.safeParse(action).data ?? "unknown"),
  skill: SkillDetailSchema.optional(),
  existing_id: z.string().optional(),
}).refine(({ action, existing_id }) => action !== "skipped" || existing_id !== undefined, {
  path: ["existing_id"], message: "A skipped import must identify the existing skill",
}).refine(({ action, skill }) => action === "skipped" || skill !== undefined, {
  path: ["skill"], message: "A successful import must include the skill",
}).transform(({ existing_id, ...result }) => ({
  ...result, ...(existing_id === undefined ? {} : { existingId: existing_id }),
}));

const agentSkillBinding = z.object({
  workspace_id: z.string(),
  agent_id: z.string(),
  skill_id: z.string(),
  enabled: z.boolean(),
  created_at: timestamp,
  updated_at: timestamp,
});

function agentSkillBindingFields(row: z.infer<typeof agentSkillBinding>) {
  return {
    workspaceId: row.workspace_id,
    agentId: row.agent_id,
    skillId: row.skill_id,
    enabled: row.enabled,
    createdAt: row.created_at,
    updatedAt: row.updated_at,
  };
}

export const AgentSkillBindingSchema = agentSkillBinding.transform(agentSkillBindingFields);

export const AgentSkillSchema = agentSkillBinding.extend({
  name: z.string(),
  description: z.string(),
  source_kind: sourceKind,
  auto_bind: z.boolean().optional().default(false),
}).transform(row => ({
  ...agentSkillBindingFields(row), name: row.name, description: row.description, sourceKind: row.source_kind, autoBind: row.auto_bind,
}));

export const AgentSkillListSchema = z.object({ skills: z.array(AgentSkillSchema) });

export type SkillSummary = z.infer<typeof SkillSummarySchema>;
export type SkillFile = z.infer<typeof SkillFileSchema>;
export type SkillDetail = z.infer<typeof SkillDetailSchema>;
export type SkillList = z.infer<typeof SkillListSchema>;
export type SkillImportResult = z.infer<typeof SkillImportResultSchema>;
export type AgentSkillBinding = z.infer<typeof AgentSkillBindingSchema>;
export type AgentSkill = z.infer<typeof AgentSkillSchema>;
export type AgentSkillList = z.infer<typeof AgentSkillListSchema>;

export interface UpdateSkillInput {
  name?: string;
  description?: string;
  content?: string;
  autoBind?: boolean;
}

export interface SkillFileInput {
  relPath: string;
  content: string;
}

export interface UpsertSkillFileInput extends SkillFileInput {
  createOnly?: boolean;
}

export const CreateSkillFieldsSchema = z.object({
  name: z.string().refine(value => value.trim().length > 0),
  description: z.string().refine(value => value.trim().length > 0),
  content: z.string(),
});

export type CreateSkillInput = z.infer<typeof CreateSkillFieldsSchema> & {
  autoBind?: boolean;
  files?: readonly SkillFileInput[];
};

export type SkillConflictPolicy = "abort" | "overwrite" | "rename" | "skip";

export interface ImportSkillGitHubInput {
  url: string;
  onConflict?: SkillConflictPolicy;
}

export interface ImportSkillRuntimeInput {
  runtimeId: string;
  candidateId: string;
  onConflict?: SkillConflictPolicy;
}

export type ImportSkillUploadInput = {
  name?: string;
  description?: string;
  onConflict?: SkillConflictPolicy;
} & (
  | { archive: Blob; files?: never }
  | { archive?: never; files: readonly { file: Blob; relPath: string }[] }
);

export function skillFileBody({ relPath, content }: SkillFileInput) {
  return { rel_path: relPath, content };
}

export function skillUploadBody(input: ImportSkillUploadInput) {
  const body = new FormData();
  if (input.archive !== undefined) {
    body.append("archive", input.archive);
  } else {
    for (const { file, relPath } of input.files) {
      body.append("files", file);
      body.append("paths", relPath);
    }
  }
  if (input.name !== undefined) body.append("name", input.name);
  if (input.description !== undefined) body.append("description", input.description);
  if (input.onConflict !== undefined) body.append("on_conflict", input.onConflict);
  return body;
}
