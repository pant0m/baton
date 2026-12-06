import { z } from "zod";
import { timestamp } from "../api/work-fields";

export const MessagingChannelProviderSchema = z.enum([
  "weixin",
  "feishu",
  "wecom",
  "dingtalk",
  "telegram",
  "slack",
]);
export type MessagingChannelProvider = z.infer<typeof MessagingChannelProviderSchema>;

export const MessagingChannelStatusSchema = z.enum(["connected", "disconnected", "error"]);
export type MessagingChannelStatus = z.infer<typeof MessagingChannelStatusSchema>;

export const MessagingChannelSchema = z.object({
  id: z.string(),
  workspace_id: z.string(),
  agent_id: z.string(),
  owner_user_id: z.string(),
  provider: MessagingChannelProviderSchema,
  app_id: z.string().nullish().transform((value) => value ?? ""),
  base_url: z.string().nullish().transform((value) => value ?? ""),
  webhook_url: z.string().nullish().transform((value) => value ?? ""),
  has_bot_token: z.boolean().nullish().transform((value) => value ?? false),
  has_signing_secret: z.boolean().nullish().transform((value) => value ?? false),
  external_bot_id: z.string().nullish().transform((value) => value ?? ""),
  external_user_id: z.string().nullish().transform((value) => value ?? ""),
  active_chat_id: z.string().nullish().transform((value) => value ?? null),
  status: MessagingChannelStatusSchema,
  last_message_at: timestamp.nullish().transform((value) => value ?? null),
  last_error: z.string().nullish().transform((value) => value ?? ""),
  created_at: timestamp,
  updated_at: timestamp,
}).transform(({
  workspace_id,
  agent_id,
  owner_user_id,
  app_id,
  base_url,
  webhook_url,
  has_bot_token,
  has_signing_secret,
  external_bot_id,
  external_user_id,
  active_chat_id,
  last_message_at,
  last_error,
  created_at,
  updated_at,
  ...channel
}) => ({
  ...channel,
  workspaceId: workspace_id,
  agentId: agent_id,
  ownerUserId: owner_user_id,
  appId: app_id,
  baseUrl: base_url,
  webhookUrl: webhook_url,
  hasBotToken: has_bot_token,
  hasSigningSecret: has_signing_secret,
  externalBotId: external_bot_id,
  externalUserId: external_user_id,
  activeChatId: active_chat_id,
  lastMessageAt: last_message_at,
  lastError: last_error,
  createdAt: created_at,
  updatedAt: updated_at,
}));

const MessagingChannelEnvelopeSchema = z.object({
  channel: MessagingChannelSchema,
}).transform(({ channel }) => channel);

export function parseMessagingChannelResponse(data: unknown): MessagingChannel {
  const envelope = MessagingChannelEnvelopeSchema.safeParse(data);
  if (envelope.success) return envelope.data;
  return MessagingChannelSchema.parse(data);
}

export const MessagingChannelListSchema = z.object({
  channels: z.array(MessagingChannelSchema).nullish().transform((channels) => channels ?? []),
});

export const WeixinQRSessionSchema = z.object({
  session_id: z.string(),
  qrcode_content: z.string(),
  qr_svg: z.string().nullish().transform((value) => value ?? ""),
  status: z.string().optional().default("wait"),
  expires_in_seconds: z.number().int().nonnegative(),
}).transform(({
  session_id,
  qrcode_content,
  qr_svg,
  expires_in_seconds,
  ...session
}) => ({
  ...session,
  sessionId: session_id,
  qrcodeContent: qrcode_content,
  qrSvg: qr_svg,
  expiresInSeconds: expires_in_seconds,
}));

const WeixinQRSessionEnvelopeSchema = z.object({
  session: WeixinQRSessionSchema,
}).transform(({ session }) => session);

export function parseWeixinQRSessionResponse(data: unknown): WeixinQRSession {
  const envelope = WeixinQRSessionEnvelopeSchema.safeParse(data);
  if (envelope.success) return envelope.data;
  return WeixinQRSessionSchema.parse(data);
}

export const WeixinQRPollStatusSchema = z.enum(["wait", "scanned", "confirmed", "expired"]);
export type WeixinQRPollStatus = z.infer<typeof WeixinQRPollStatusSchema>;

export const WeixinQRPollSchema = z.object({
  status: WeixinQRPollStatusSchema,
  channel: MessagingChannelSchema.nullish().transform((value) => value ?? null),
});

export interface UpsertMessagingChannelInput {
  externalBotId?: string;
  app_id?: string;
  appId?: string;
  bot_token?: string;
  botToken?: string;
  signing_secret?: string;
  signingSecret?: string;
  base_url?: string;
  baseUrl?: string;
  rotate_webhook_token?: boolean;
  rotateWebhookToken?: boolean;
}

export function upsertMessagingChannelBody(input: UpsertMessagingChannelInput) {
  const appId = input.app_id ?? input.appId;
  const botToken = input.bot_token ?? input.botToken;
  const signingSecret = input.signing_secret ?? input.signingSecret;
  const baseUrl = input.base_url ?? input.baseUrl;
  const rotateWebhookToken = input.rotate_webhook_token ?? input.rotateWebhookToken;
  return {
    ...(input.externalBotId !== undefined ? { external_bot_id: input.externalBotId } : {}),
    ...(appId !== undefined ? { app_id: appId } : {}),
    ...(botToken !== undefined ? { bot_token: botToken } : {}),
    ...(signingSecret !== undefined ? { signing_secret: signingSecret } : {}),
    ...(baseUrl !== undefined ? { base_url: baseUrl } : {}),
    ...(rotateWebhookToken !== undefined ? { rotate_webhook_token: rotateWebhookToken } : {}),
  };
}

export type MessagingChannel = z.infer<typeof MessagingChannelSchema>;
export type MessagingChannelList = z.infer<typeof MessagingChannelListSchema>;
export type WeixinQRSession = z.infer<typeof WeixinQRSessionSchema>;
export type WeixinQRPoll = z.infer<typeof WeixinQRPollSchema>;
