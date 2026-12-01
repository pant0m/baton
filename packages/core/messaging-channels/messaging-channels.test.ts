// @vitest-environment node
import { QueryClient } from "@tanstack/react-query";
import { expect, test, vi } from "vitest";
import {
  createApiClient,
  deleteMessagingChannel,
  fetchMessagingChannels,
  MessagingChannelListSchema,
  MessagingChannelSchema,
  messagingChannelsQueryOptions,
  pollWeixinQR,
  startWeixinQR,
  WeixinQRPollSchema,
  WeixinQRSessionSchema,
} from "../index";

const now = "2026-11-30T11:00:00Z";

const wireChannel = {
  id: "ch-1",
  workspace_id: "ws-1",
  agent_id: "agent-1",
  owner_user_id: "user-1",
  provider: "weixin",
  external_bot_id: "bot-xyz",
  external_user_id: "wx-user-1",
  status: "connected",
  last_message_at: now,
  last_error: "",
  created_at: now,
  updated_at: now,
};

const wireSession = {
  session_id: "sess/1",
  qrcode_content: "https://weixin.qq.com/qr/abc",
  qr_svg: "<svg></svg>",
  status: "wait",
  expires_in_seconds: 180,
};

test("messaging channel and Weixin QR schemas parse valid payloads and nullable fields", () => {
  expect(MessagingChannelSchema.parse(wireChannel)).toEqual({
    id: "ch-1",
    workspaceId: "ws-1",
    agentId: "agent-1",
    ownerUserId: "user-1",
    provider: "weixin",
    appId: "",
    baseUrl: "",
    webhookUrl: "",
    hasBotToken: false,
    hasSigningSecret: false,
    externalBotId: "bot-xyz",
    externalUserId: "wx-user-1",
    activeChatId: null,
    status: "connected",
    lastMessageAt: now,
    lastError: "",
    createdAt: now,
    updatedAt: now,
  });

  expect(MessagingChannelSchema.parse({
    ...wireChannel,
    active_chat_id: "chat-9",
    status: "error",
    external_bot_id: null,
    external_user_id: null,
    last_message_at: null,
    last_error: "session expired",
  })).toMatchObject({
    activeChatId: "chat-9",
    status: "error",
    externalBotId: "",
    externalUserId: "",
    lastMessageAt: null,
    lastError: "session expired",
  });

  expect(MessagingChannelListSchema.parse({ channels: null })).toEqual({ channels: [] });

  expect(WeixinQRSessionSchema.parse(wireSession)).toEqual({
    sessionId: "sess/1",
    qrcodeContent: wireSession.qrcode_content,
    qrSvg: "<svg></svg>",
    status: "wait",
    expiresInSeconds: 180,
  });

  expect(WeixinQRPollSchema.parse({ status: "scanned" })).toEqual({
    status: "scanned",
    channel: null,
  });

  expect(WeixinQRPollSchema.parse({ status: "confirmed", channel: wireChannel })).toMatchObject({
    status: "confirmed",
    channel: { id: "ch-1", provider: "weixin" },
  });

  expect(() => WeixinQRPollSchema.parse({ status: "invalid" })).toThrow();
  expect(() => MessagingChannelSchema.parse({ ...wireChannel, status: "bogus" })).toThrow();
});

test("messaging channel API helpers send expected URLs, encodings, and methods", async () => {
  const calls: Array<{ url: string; method: string; headers: Headers }> = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const headers = new Headers(init?.headers);
    calls.push({ url, method, headers });

    if (url.endsWith("/api/messaging-channels") && method === "GET") {
      return Response.json({ channels: [wireChannel] });
    }
    if (url.endsWith("/api/messaging-channels?agent_id=agent%2F1") && method === "GET") {
      return Response.json({ channels: [wireChannel] });
    }
    if (url.endsWith("/api/agents/agent%2F1/weixin/qr") && method === "POST") {
      return Response.json(wireSession, { status: 201 });
    }
    if (url.endsWith("/api/agents/agent%2F1/weixin/qr/sess%2F1") && method === "GET") {
      return Response.json({ status: "confirmed", channel: wireChannel });
    }
    if (url.endsWith("/api/messaging-channels/ch%2F1") && method === "DELETE") {
      return new Response(null, { status: 204 });
    }
    return Response.json({ error: { code: "not_found", message: "not found" } }, { status: 404 });
  });

  const api = createApiClient({
    baseUrl: "https://baton.test",
    fetch,
    getWorkspaceId: () => "ws-1",
    getCsrfToken: () => "csrf-1",
  });

  const all = await fetchMessagingChannels(api);
  expect(all.channels).toHaveLength(1);
  expect(calls.at(-1)?.url).toBe("https://baton.test/api/messaging-channels");

  const filtered = await fetchMessagingChannels(api, "agent/1");
  expect(filtered.channels).toHaveLength(1);
  expect(calls.at(-1)?.url).toBe("https://baton.test/api/messaging-channels?agent_id=agent%2F1");

  const queryClient = new QueryClient();
  await expect(queryClient.fetchQuery(messagingChannelsQueryOptions(api, "ws-2", "agent/1"))).resolves.toMatchObject({
    channels: [{ id: "ch-1" }],
  });
  expect(calls.at(-1)?.headers.get("X-Workspace-ID")).toBe("ws-2");

  const session = await startWeixinQR(api, "agent/1");
  expect(session.sessionId).toBe("sess/1");
  expect(calls.at(-1)?.method).toBe("POST");
  expect(calls.at(-1)?.headers.get("X-CSRF-Token")).toBe("csrf-1");

  const poll = await pollWeixinQR(api, "agent/1", "sess/1");
  expect(poll.status).toBe("confirmed");
  expect(poll.channel?.id).toBe("ch-1");
  expect(calls.at(-1)?.method).toBe("GET");

  await deleteMessagingChannel(api, "ch/1");
  expect(calls.at(-1)?.method).toBe("DELETE");
  expect(calls.at(-1)?.url).toBe("https://baton.test/api/messaging-channels/ch%2F1");
});
