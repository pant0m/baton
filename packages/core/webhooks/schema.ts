import { z } from "zod";
import { timestamp, withUnknown } from "../api/work-fields";

const nullableTimestamp = timestamp.nullable();

export const WebhookKindSchema = withUnknown(["generic", "slack", "feishu", "telegram"]);
export type WebhookKind = z.infer<typeof WebhookKindSchema>;
export type WritableWebhookKind = Exclude<WebhookKind, "unknown">;

export const knownWebhookEvents = [
  "issue:review_requested",
  "run:completed",
  "run:failed",
  "issue:created",
] as const;
export type KnownWebhookEvent = (typeof knownWebhookEvents)[number];

export const WebhookSchema = z.object({
  id: z.string(),
  workspace_id: z.string(),
  name: z.string(),
  kind: WebhookKindSchema,
  target_url: z.string(),
  events: z.array(z.string()).nullish().transform((events) => events ?? []),
  enabled: z.boolean().default(true),
  inbound_token_prefix: z.string().nullish().transform((value) => value ?? ""),
  inbound_path: z.string().nullish().transform((value) => value ?? ""),
  last_delivery_status: z.number().int().nullish().transform((value) => value ?? null),
  last_delivery_error: z.string().nullish().transform((value) => value ?? ""),
  last_triggered_at: nullableTimestamp.nullish().transform((value) => value ?? null),
  created_at: timestamp,
  updated_at: timestamp,
}).transform(({
  workspace_id, target_url, inbound_token_prefix, inbound_path,
  last_delivery_status, last_delivery_error, last_triggered_at, created_at, updated_at,
  ...webhook
}) => ({
  ...webhook,
  workspaceId: workspace_id,
  targetUrl: target_url,
  inboundTokenPrefix: inbound_token_prefix,
  inboundPath: inbound_path,
  lastDeliveryStatus: last_delivery_status,
  lastDeliveryError: last_delivery_error,
  lastTriggeredAt: last_triggered_at,
  createdAt: created_at,
  updatedAt: updated_at,
}));

export const WebhookListSchema = z.object({
  webhooks: z.array(WebhookSchema).nullish().transform((webhooks) => webhooks ?? []),
});

export const CreatedWebhookSchema = z.object({
  webhook: WebhookSchema,
  secret: z.string().default(""),
  inbound_token: z.string().default(""),
  inbound_url: z.string().default(""),
}).transform(({ inbound_token, inbound_url, ...created }) => ({
  ...created,
  inboundToken: inbound_token,
  inboundUrl: inbound_url,
}));

export type Webhook = z.infer<typeof WebhookSchema>;
export type WebhookList = z.infer<typeof WebhookListSchema>;
export type CreatedWebhook = z.infer<typeof CreatedWebhookSchema>;

export interface CreateWebhookInput {
  name: string;
  kind: WritableWebhookKind;
  targetUrl: string;
  events: string[];
  enabled: boolean;
}

export interface UpdateWebhookInput {
  name?: string;
  targetUrl?: string;
  events?: string[];
  enabled?: boolean;
}

export function createWebhookBody(input: CreateWebhookInput) {
  return {
    name: input.name,
    kind: input.kind,
    target_url: input.targetUrl,
    events: input.events,
    enabled: input.enabled,
  };
}

export function updateWebhookBody(input: UpdateWebhookInput) {
  return {
    ...(input.name !== undefined ? { name: input.name } : {}),
    ...(input.targetUrl !== undefined ? { target_url: input.targetUrl } : {}),
    ...(input.events !== undefined ? { events: input.events } : {}),
    ...(input.enabled !== undefined ? { enabled: input.enabled } : {}),
  };
}
