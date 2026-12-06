import { z } from "zod";
import { MCPServerSchema } from "./schema";

const agent = z.object({
  id: z.string(), name: z.string(), account_scope: z.enum(["team", "personal", "unknown"]).catch("unknown"),
}).transform(row => ({ id: row.id, name: row.name, accountScope: row.account_scope }));

const app = MCPServerSchema.and(z.object({
  catalog_id: z.string().nullish(),
  personal_connected: z.boolean().nullish(),
  personal_needs_reconnect: z.boolean().nullish(),
  allow_shared_machines: z.boolean().nullish(),
  agents: z.array(agent).nullish(),
}).transform(row => ({
  catalogId: row.catalog_id ?? "", personalConnected: row.personal_connected ?? false,
  personalNeedsReconnect: row.personal_needs_reconnect ?? false,
  allowSharedMachines: row.allow_shared_machines ?? false, agents: row.agents ?? [],
})));

const catalog = z.object({
  id: z.string(), name: z.string(), description: z.string(), icon: z.string(), url: z.url(),
  key_header: z.string().nullish(),
  auth: z.enum(["oauth", "none", "key", "unknown"]).catch("unknown"),
});
export const AppsSchema = z.object({ apps: z.array(app), catalog: z.array(catalog).default([]) });
export type Apps = z.output<typeof AppsSchema>;
export type WorkspaceApp = Apps["apps"][number];
export type AppRegistration = { client_id?: string; client_secret?: string; auth_url?: string; token_url?: string; header_value?: string };
