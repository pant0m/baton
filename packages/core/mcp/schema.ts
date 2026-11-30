import { z } from "zod";

const timestamp = z.iso.datetime({ offset: true });
const transports = z.enum(["stdio", "http", "sse"]);
const keys = z.array(z.string()).nullish().transform(items => items ?? []);

const mcpMetadata = z.object({
  name: z.string(),
  transport: z.string().transform(transport => transports.safeParse(transport).data ?? "unknown"),
  description: z.string(),
  env_keys: keys,
  header_keys: keys,
});

function metadataFields(row: z.infer<typeof mcpMetadata>) {
  return {
    name: row.name, transport: row.transport, description: row.description,
    envKeys: row.env_keys, headerKeys: row.header_keys,
  };
}

export const MCPServerSchema = mcpMetadata.extend({
  id: z.string(),
  assigned_agent_count: z.number().int().nonnegative(),
  created_at: timestamp,
  updated_at: timestamp,
}).transform(row => ({
  ...metadataFields(row), id: row.id, assignedAgentCount: row.assigned_agent_count,
  createdAt: row.created_at, updatedAt: row.updated_at,
}));

export const MCPServerListSchema = z.object({
  mcp_servers: z.array(MCPServerSchema),
}).transform(({ mcp_servers }) => ({ mcpServers: mcp_servers }));

export const AgentMCPBindingSchema = mcpMetadata.extend({
  mcp_server_id: z.string(),
  enabled: z.boolean(),
  updated_at: timestamp,
}).transform(row => ({
  ...metadataFields(row), mcpServerId: row.mcp_server_id, enabled: row.enabled, updatedAt: row.updated_at,
}));

export const AgentMCPListSchema = z.object({
  mcp_servers: z.array(AgentMCPBindingSchema),
}).transform(({ mcp_servers }) => ({ mcpServers: mcp_servers }));

export const AgentPrivateMCPServerSchema = mcpMetadata.extend({
  id: z.string(),
  agent_id: z.string(),
  enabled: z.boolean(),
  created_at: timestamp,
  updated_at: timestamp,
}).transform(row => ({
  ...metadataFields(row), id: row.id, agentId: row.agent_id, enabled: row.enabled,
  createdAt: row.created_at, updatedAt: row.updated_at,
}));

export const AgentPrivateMCPListSchema = z.object({
  private_mcp_servers: z.array(AgentPrivateMCPServerSchema),
}).transform(({ private_mcp_servers }) => ({ privateMCPServers: private_mcp_servers }));

export type MCPServer = z.infer<typeof MCPServerSchema>;
export type MCPServerList = z.infer<typeof MCPServerListSchema>;
export type AgentMCPBinding = z.infer<typeof AgentMCPBindingSchema>;
export type AgentMCPList = z.infer<typeof AgentMCPListSchema>;
export type AgentPrivateMCPServer = z.infer<typeof AgentPrivateMCPServerSchema>;
export type AgentPrivateMCPList = z.infer<typeof AgentPrivateMCPListSchema>;
export type MCPTransport = z.infer<typeof transports>;

export interface UpdateMCPServerInput {
  name?: string;
  transport?: MCPTransport;
  description?: string;
  command?: string;
  args?: readonly string[];
  env?: Record<string, string | null>;
  cwd?: string;
  url?: string;
  headers?: Record<string, string | null>;
}

const createFields = {
  name: z.string(),
  description: z.string().optional(),
};

const nonBlank = z.string().refine(value => value.trim().length > 0);
const configPatch = z.record(z.string(), z.string().nullable());

export const CreateMCPServerSchema = z.discriminatedUnion("transport", [
  z.object({
    ...createFields,
    transport: z.literal("stdio"),
    command: nonBlank,
    args: z.array(z.string()).readonly().optional(),
    env: configPatch.optional(),
    cwd: z.string().optional(),
    url: z.never().optional(),
    headers: z.never().optional(),
  }),
  z.object({
    ...createFields,
    transport: z.literal("http"),
    url: nonBlank,
    headers: configPatch.optional(),
    command: z.never().optional(),
    args: z.never().optional(),
    env: z.never().optional(),
    cwd: z.never().optional(),
  }),
  z.object({
    ...createFields,
    transport: z.literal("sse"),
    url: nonBlank,
    headers: configPatch.optional(),
    command: z.never().optional(),
    args: z.never().optional(),
    env: z.never().optional(),
    cwd: z.never().optional(),
  }),
]);

export type CreateMCPServerInput = z.output<typeof CreateMCPServerSchema>;
export type CreateAgentPrivateMCPInput = CreateMCPServerInput & { enabled?: boolean };
export type CreateAgentPrivateMCPServerInput = CreateAgentPrivateMCPInput;

export interface UpdateAgentPrivateMCPInput extends UpdateMCPServerInput {
  enabled?: boolean;
}

export function mcpBody(input: UpdateMCPServerInput) {
  return {
    name: input.name, transport: input.transport, description: input.description,
    command: input.command, args: input.args, env: input.env, cwd: input.cwd,
    url: input.url, headers: input.headers,
  };
}
