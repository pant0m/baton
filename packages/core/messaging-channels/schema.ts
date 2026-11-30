import { z } from "zod";
import { timestamp } from "../api/work-fields";

export const MessagingChannelStatusSchema = z.enum(["connected", "disconnected", "error"]);
export type MessagingChannelStatus = z.infer<typeof MessagingChannelStatusSchema>;

export const MessagingChannelSchema = z.object({
  id: z.string(),
  workspace_id: z.string(),
  agent_id: z.string(),
  owner_user_id: z.string(),
  provider: z.string(),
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
  externalBotId: external_bot_id,
  externalUserId: external_user_id,
  activeChatId: active_chat_id,
  lastMessageAt: last_message_at,
  lastError: last_error,
  createdAt: created_at,
  updatedAt: updated_at,
}));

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

export type MessagingChannel = z.infer<typeof MessagingChannelSchema>;
export type MessagingChannelList = z.infer<typeof MessagingChannelListSchema>;
export type WeixinQRSession = z.infer<typeof WeixinQRSessionSchema>;
export type WeixinQRPoll = z.infer<typeof WeixinQRPollSchema>;
