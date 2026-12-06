import { z } from "zod";

const timestamp = z.iso.datetime({ offset: true });
const transports = z.enum(["stdio", "http", "sse"]);
const keys = z.array(z.string()).nullish().transform(items => items ?? []);

export const MCPOAuthStatusSchema = z.enum(["none", "pending", "connected", "expired", "error"]);
export type MCPOAuthStatus = z.infer<typeof MCPOAuthStatusSchema>;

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

export const AccountScopeSchema = z.enum(["team","personal"]);
export type AccountScope = z.infer<typeof AccountScopeSchema>;
const accountPolicy = z.enum(["team","personal","both","unknown"]).catch("unknown");

export const MCPServerSchema = mcpMetadata.extend({
  id: z.string(),
  allowed_accounts: accountPolicy.nullish().transform(value => value ?? "team"),
  assigned_agent_count: z.number().int().nonnegative(),
  oauth_enabled: z.boolean().nullish().transform(value => value ?? false),
  oauth_status: MCPOAuthStatusSchema.catch("none").nullish().transform(value => value ?? "none"),
  oauth_client_id: z.string().nullish().transform(value => value ?? ""),
  oauth_auth_url: z.string().nullish().transform(value => value ?? ""),
  oauth_token_url: z.string().nullish().transform(value => value ?? ""),
  oauth_scopes: z.string().nullish().transform(value => value ?? ""),
  oauth_expires_at: timestamp.nullish().transform(value => value ?? null),
  oauth_last_error: z.string().nullish().transform(value => value ?? ""),
  created_at: timestamp,
  updated_at: timestamp,
}).transform(row => ({
  ...metadataFields(row),
  id: row.id,
  assignedAgentCount: row.assigned_agent_count, allowedAccounts: row.allowed_accounts,
  oauthEnabled: row.oauth_enabled,
  oauthStatus: row.oauth_status,
  oauthClientId: row.oauth_client_id,
  oauthAuthUrl: row.oauth_auth_url,
  oauthTokenUrl: row.oauth_token_url,
  oauthScopes: row.oauth_scopes,
  oauthExpiresAt: row.oauth_expires_at,
  oauthLastError: row.oauth_last_error,
  createdAt: row.created_at,
  updatedAt: row.updated_at,
}));

export const WorkspaceMCPServerSchema = MCPServerSchema;

const MCPServerEnvelopeSchema = z.union([
  z.object({ mcp_server: MCPServerSchema }).transform(({ mcp_server }) => mcp_server),
  z.object({ server: MCPServerSchema }).transform(({ server }) => server),
]);

export function parseMCPServerResponse(data: unknown): MCPServer {
  const envelope = MCPServerEnvelopeSchema.safeParse(data);
  if (envelope.success) return envelope.data;
  return MCPServerSchema.parse(data);
}

export const MCPOAuthStartResponseSchema = z.object({
  authorize_url: z.string(),
  state: z.string(),
}).transform(({ authorize_url, state }) => ({
  authorizeUrl: authorize_url,
  state,
}));

export const MCPServerListSchema = z.object({
  mcp_servers: z.array(MCPServerSchema),
}).transform(({ mcp_servers }) => ({ mcpServers: mcp_servers }));

export const AgentMCPBindingSchema = mcpMetadata.extend({
  mcp_server_id: z.string(), account_scope: z.enum(["team","personal","unknown"]).catch("unknown").nullish(),
  enabled: z.boolean(),
  updated_at: timestamp,
}).transform(row => ({
  ...metadataFields(row), mcpServerId: row.mcp_server_id, accountScope: row.account_scope ?? "team", enabled: row.enabled, updatedAt: row.updated_at,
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
export type WorkspaceMCPServer = MCPServer;
export type MCPOAuthStartResponse = z.infer<typeof MCPOAuthStartResponseSchema>;
export type MCPServerList = z.infer<typeof MCPServerListSchema>;
export type AgentMCPBinding = z.infer<typeof AgentMCPBindingSchema>;
export type AgentMCPList = z.infer<typeof AgentMCPListSchema>;
export type AgentPrivateMCPServer = z.infer<typeof AgentPrivateMCPServerSchema>;
export type AgentPrivateMCPList = z.infer<typeof AgentPrivateMCPListSchema>;
export type MCPTransport = z.infer<typeof transports>;

export interface MCPOAuthConfigInput {
  enabled: boolean;
  client_id?: string;
  clientId?: string;
  client_secret?: string;
  clientSecret?: string;
  auth_url?: string;
  authUrl?: string;
  token_url?: string;
  tokenUrl?: string;
  scopes?: string;
}

export const MCPOAuthConfigInputSchema = z.object({
  enabled: z.boolean(),
  client_id: z.string().optional(),
  clientId: z.string().optional(),
  client_secret: z.string().optional(),
  clientSecret: z.string().optional(),
  auth_url: z.string().optional(),
  authUrl: z.string().optional(),
  token_url: z.string().optional(),
  tokenUrl: z.string().optional(),
  scopes: z.string().optional(),
});

export interface UpdateMCPServerInput {
  allowedAccounts?: AccountScope | "both";
  name?: string;
  transport?: MCPTransport;
  description?: string;
  command?: string;
  args?: readonly string[];
  env?: Record<string, string | null>;
  cwd?: string;
  url?: string;
  headers?: Record<string, string | null>;
  oauth?: MCPOAuthConfigInput;
}

const createFields = {
  allowedAccounts: z.enum(["team", "personal", "both"]).optional(),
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
    oauth: z.never().optional(),
  }),
  z.object({
    ...createFields,
    transport: z.literal("http"),
    url: nonBlank,
    headers: configPatch.optional(),
    oauth: MCPOAuthConfigInputSchema.optional(),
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
    oauth: MCPOAuthConfigInputSchema.optional(),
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

export function mcpOAuthBody(oauth: MCPOAuthConfigInput | undefined) {
  if (!oauth) return undefined;
  const clientSecret = oauth.client_secret ?? oauth.clientSecret;
  return {
    enabled: oauth.enabled,
    client_id: oauth.client_id ?? oauth.clientId ?? "",
    ...(clientSecret !== undefined && clientSecret !== "" ? { client_secret: clientSecret } : {}),
    auth_url: oauth.auth_url ?? oauth.authUrl ?? "",
    token_url: oauth.token_url ?? oauth.tokenUrl ?? "",
    ...(oauth.scopes !== undefined ? { scopes: oauth.scopes } : {}),
  };
}

export function mcpBody(input: UpdateMCPServerInput) {
  return {
    name: input.name, transport: input.transport, description: input.description, allowed_accounts: input.allowedAccounts,
    command: input.command, args: input.args, env: input.env, cwd: input.cwd,
    url: input.url, headers: input.headers, oauth: mcpOAuthBody(input.oauth),
  };
}
