import { z } from "zod";
import { timestamp } from "../api/work-fields";

const jsonObjectOrEmpty = z.union([
  z.record(z.string(), z.unknown()),
  z.string().transform((raw): Record<string, unknown> => {
    if (!raw.trim()) return {};
    try {
      const parsed: unknown = JSON.parse(raw);
      return typeof parsed === "object" && parsed !== null && !Array.isArray(parsed)
        ? (parsed as Record<string, unknown>)
        : {};
    } catch {
      return {};
    }
  }),
]).nullish().transform((value) => value ?? {});

export const PluginFileSchema = z.object({
  rel_path: z.string(),
  content: z.string(),
  size_bytes: z.number().int().nonnegative().optional().default(0),
}).transform(({ rel_path, content, size_bytes }) => ({
  relPath: rel_path,
  content,
  sizeBytes: size_bytes,
}));

export const PluginSchema = z.object({
  id: z.string(),
  workspace_id: z.string(),
  name: z.string(),
  version: z.string().nullish().transform((value) => value ?? ""),
  description: z.string().nullish().transform((value) => value ?? ""),
  source_kind: z.string().nullish().transform((value) => value ?? "manual"),
  template_key: z.string().nullish().transform((value) => value ?? ""),
  enabled: z.boolean().optional().default(true),
  auto_bind: z.boolean().optional().default(false),
  manifest_json: jsonObjectOrEmpty,
  hooks_json: jsonObjectOrEmpty,
  mcp_json: jsonObjectOrEmpty,
  file_count: z.number().int().nonnegative().optional().default(0),
  files: z.array(PluginFileSchema).optional(),
  created_by: z.string().nullish().transform((value) => value ?? ""),
  created_at: timestamp,
  updated_at: timestamp,
}).transform(({
  workspace_id,
  source_kind,
  template_key,
  auto_bind,
  manifest_json,
  hooks_json,
  mcp_json,
  file_count,
  files,
  created_by,
  created_at,
  updated_at,
  ...plugin
}) => ({
  ...plugin,
  workspaceId: workspace_id,
  sourceKind: source_kind,
  templateKey: template_key,
  autoBind: auto_bind,
  manifestJson: manifest_json,
  hooksJson: hooks_json,
  mcpJson: mcp_json,
  fileCount: file_count,
  ...(files === undefined ? {} : { files }),
  createdBy: created_by,
  createdAt: created_at,
  updatedAt: updated_at,
}));

export const PluginListSchema = z.object({
  plugins: z.array(PluginSchema).nullish().transform((plugins) => plugins ?? []),
});

export const PluginTemplateSchema = z.object({
  key: z.string().optional(),
  template_key: z.string().optional(),
  name: z.string(),
  version: z.string().nullish().transform((value) => value ?? ""),
  description: z.string().nullish().transform((value) => value ?? ""),
  category: z.string().nullish().transform((value) => value ?? ""),
  skill_count: z.number().int().nonnegative().optional(),
  hook_count: z.number().int().nonnegative().optional(),
  mcp_count: z.number().int().nonnegative().optional(),
  files: z.array(PluginFileSchema).nullish(),
  hooks_json: jsonObjectOrEmpty.optional(),
  mcp_json: jsonObjectOrEmpty.optional(),
}).transform(({ key, template_key, skill_count, hook_count, mcp_count, files, hooks_json, mcp_json, ...template }) => {
  const derivedSkills = files ? files.filter((f) => f.relPath.endsWith("SKILL.md")).length : 0;
  const derivedHooks = hooks_json ? Object.keys(hooks_json).length : 0;
  const mcpServers = mcp_json && typeof mcp_json.mcpServers === "object" && mcp_json.mcpServers !== null
    ? Object.keys(mcp_json.mcpServers as Record<string, unknown>).length
    : (mcp_json ? Object.keys(mcp_json).length : 0);
  return {
    ...template,
    key: key ?? template_key ?? template.name,
    skillCount: skill_count ?? derivedSkills,
    hookCount: hook_count ?? derivedHooks,
    mcpCount: mcp_count ?? mcpServers,
  };
});

export const PluginCatalogSchema = z.object({
  templates: z.array(PluginTemplateSchema).nullish().transform((templates) => templates ?? []),
});

export const AgentPluginSchema = z.object({
  plugin_id: z.string(),
  name: z.string().nullish().transform((value) => value ?? ""),
  version: z.string().nullish().transform((value) => value ?? ""),
  description: z.string().nullish().transform((value) => value ?? ""),
  enabled: z.boolean(),
  template_key: z.string().nullish().transform((value) => value ?? ""),
}).transform(({ plugin_id, template_key, ...binding }) => ({
  ...binding,
  pluginId: plugin_id,
  templateKey: template_key,
}));

export const AgentPluginListSchema = z.object({
  plugins: z.array(AgentPluginSchema).nullish().transform((plugins) => plugins ?? []),
});

const PluginEnvelopeSchema = z.object({ plugin: PluginSchema }).transform(({ plugin }) => plugin);
const AgentPluginEnvelopeSchema = z.object({ plugin: AgentPluginSchema }).transform(({ plugin }) => plugin);

export function parsePluginResponse(data: unknown): Plugin {
  const envelope = PluginEnvelopeSchema.safeParse(data);
  if (envelope.success) return envelope.data;
  return PluginSchema.parse(data);
}

export function parseAgentPluginResponse(data: unknown): AgentPlugin {
  const envelope = AgentPluginEnvelopeSchema.safeParse(data);
  if (envelope.success) return envelope.data;
  return AgentPluginSchema.parse(data);
}

export type PluginFile = z.infer<typeof PluginFileSchema>;
export type Plugin = z.infer<typeof PluginSchema>;
export type PluginList = z.infer<typeof PluginListSchema>;
export type PluginTemplate = z.infer<typeof PluginTemplateSchema>;
export type PluginCatalog = z.infer<typeof PluginCatalogSchema>;
export type AgentPlugin = z.infer<typeof AgentPluginSchema>;
export type AgentPluginList = z.infer<typeof AgentPluginListSchema>;

export interface PluginFileInput {
  relPath: string;
  content: string;
}

export interface InstallPluginTemplateInput {
  templateKey: string;
  autoBind?: boolean;
  enabled?: boolean;
}

export interface CreatePluginInput {
  name: string;
  version?: string;
  description?: string;
  enabled?: boolean;
  autoBind?: boolean;
  manifestJson?: Record<string, unknown>;
  hooksJson?: Record<string, unknown>;
  mcpJson?: Record<string, unknown>;
  files?: readonly PluginFileInput[];
}

export interface UpdatePluginInput {
  name?: string;
  version?: string;
  description?: string;
  enabled?: boolean;
  autoBind?: boolean;
  manifestJson?: Record<string, unknown>;
  hooksJson?: Record<string, unknown>;
  mcpJson?: Record<string, unknown>;
  files?: readonly PluginFileInput[];
}

export interface SetAgentPluginInput {
  agentId: string;
  pluginId: string;
  enabled: boolean;
}

export interface RemoveAgentPluginInput {
  agentId: string;
  pluginId: string;
}

export function installPluginTemplateBody(input: InstallPluginTemplateInput) {
  return {
    template_key: input.templateKey,
    ...(input.autoBind !== undefined ? { auto_bind: input.autoBind } : {}),
    ...(input.enabled !== undefined ? { enabled: input.enabled } : {}),
  };
}

export function createPluginBody(input: CreatePluginInput) {
  return {
    name: input.name,
    ...(input.version !== undefined ? { version: input.version } : {}),
    ...(input.description !== undefined ? { description: input.description } : {}),
    ...(input.enabled !== undefined ? { enabled: input.enabled } : {}),
    ...(input.autoBind !== undefined ? { auto_bind: input.autoBind } : {}),
    ...(input.manifestJson !== undefined ? { manifest_json: input.manifestJson } : {}),
    ...(input.hooksJson !== undefined ? { hooks_json: input.hooksJson } : {}),
    ...(input.mcpJson !== undefined ? { mcp_json: input.mcpJson } : {}),
    ...(input.files !== undefined
      ? { files: input.files.map(({ relPath, content }) => ({ rel_path: relPath, content })) }
      : {}),
  };
}

export function updatePluginBody(input: UpdatePluginInput) {
  return {
    ...(input.name !== undefined ? { name: input.name } : {}),
    ...(input.version !== undefined ? { version: input.version } : {}),
    ...(input.description !== undefined ? { description: input.description } : {}),
    ...(input.enabled !== undefined ? { enabled: input.enabled } : {}),
    ...(input.autoBind !== undefined ? { auto_bind: input.autoBind } : {}),
    ...(input.manifestJson !== undefined ? { manifest_json: input.manifestJson } : {}),
    ...(input.hooksJson !== undefined ? { hooks_json: input.hooksJson } : {}),
    ...(input.mcpJson !== undefined ? { mcp_json: input.mcpJson } : {}),
    ...(input.files !== undefined
      ? { files: input.files.map(({ relPath, content }) => ({ rel_path: relPath, content })) }
      : {}),
  };
}
