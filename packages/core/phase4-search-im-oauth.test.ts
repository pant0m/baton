// @vitest-environment node
import { QueryClient } from "@tanstack/react-query";
import { expect, test, vi } from "vitest";
import {
  applyRealtimeEvents,
  AutopilotRunSchema,
  AutopilotSchema,
  chatSuggestionsQueryOptions,
  createApiClient,
  MessagingChannelSchema,
  workKeys,
  WorkspaceMCPServerSchema,
  workspaceSearchQueryOptions,
  type RealtimeEvent,
} from "./index";

const now = "2026-12-01T12:00:00Z";
const ws = "ws-phase4";

test("full-text search schema and workspaceSearchQueryOptions parse results and matchRanges", async () => {
  const calls: string[] = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (input) => {
    const url = String(input);
    calls.push(url);
    return Response.json({
      query: "oauth",
      results: [
        {
          kind: "doc",
          id: "doc-1",
          title: "OAuth Setup Guide",
          subtitle: "Security Docs",
          snippet: "Enable OAuth 2.0 PKCE flow",
          match_ranges: [[7, 12], [17, 21]],
          issue_identifier: null,
          doc_id: "doc-1",
          chat_id: null,
          project_id: "proj-1",
          updated_at: now,
        },
        {
          kind: "comment",
          id: "cmt-9",
          title: "BAT-12",
          subtitle: "Comment on BAT-12",
          snippet: "Tested oauth callback",
          match_ranges: [[7, 12]],
          issue_identifier: "BAT-12",
          doc_id: null,
          chat_id: null,
          project_id: null,
          updated_at: now,
        },
      ],
    });
  });

  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => ws });
  const client = new QueryClient();

  const allRes = await client.fetchQuery(workspaceSearchQueryOptions(api, ws, { q: "oauth", category: "all", limit: 24 }));
  expect(calls[0]).toBe("https://baton.test/api/search?q=oauth&limit=24");
  expect(allRes).toEqual({
    query: "oauth",
    results: [
      {
        kind: "doc",
        id: "doc-1",
        title: "OAuth Setup Guide",
        subtitle: "Security Docs",
        snippet: "Enable OAuth 2.0 PKCE flow",
        matchRanges: [[7, 12], [17, 21]],
        issueIdentifier: null,
        docId: "doc-1",
        chatId: null,
        projectId: "proj-1",
        updatedAt: now,
      },
      {
        kind: "comment",
        id: "cmt-9",
        title: "BAT-12",
        subtitle: "Comment on BAT-12",
        snippet: "Tested oauth callback",
        matchRanges: [[7, 12]],
        issueIdentifier: "BAT-12",
        docId: null,
        chatId: null,
        projectId: null,
        updatedAt: now,
      },
    ],
  });

  await client.fetchQuery(workspaceSearchQueryOptions(api, ws, { q: "oauth", category: "doc", limit: 10 }));
  expect(calls[1]).toBe("https://baton.test/api/search?q=oauth&category=doc&limit=10");
});

test("IM bot channels support all 6 providers and upsertAgentMessagingChannel PUT payload", async () => {
  for (const provider of ["weixin", "feishu", "wecom", "dingtalk", "telegram", "slack"] as const) {
    const parsed = MessagingChannelSchema.parse({
      id: `ch-${provider}`,
      workspace_id: ws,
      agent_id: "agent-1",
      owner_user_id: "user-1",
      provider,
      app_id: "cli_abc",
      base_url: "https://open.feishu.cn",
      webhook_url: `https://baton.test/api/webhooks/im/${provider}/tok_1`,
      has_bot_token: true,
      has_signing_secret: true,
      status: "connected",
      created_at: now,
      updated_at: now,
    });
    expect(parsed).toMatchObject({
      provider,
      appId: "cli_abc",
      baseUrl: "https://open.feishu.cn",
      webhookUrl: `https://baton.test/api/webhooks/im/${provider}/tok_1`,
      hasBotToken: true,
      hasSigningSecret: true,
    });
  }

  let captured: { url: string; method: string; body: unknown } | undefined;
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    captured = {
      url: String(input),
      method: init?.method ?? "GET",
      body: typeof init?.body === "string" ? JSON.parse(init.body) : undefined,
    };
    return Response.json({
      channel: {
        id: "ch-feishu",
        workspace_id: ws,
        agent_id: "agent/1",
        owner_user_id: "user-1",
        provider: "feishu",
        app_id: "cli_123",
        base_url: "https://open.larksuite.com",
        webhook_url: "https://baton.test/api/webhooks/im/feishu/tok_rot",
        has_bot_token: true,
        has_signing_secret: true,
        status: "connected",
        created_at: now,
        updated_at: now,
      },
    });
  });

  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => ws, getCsrfToken: () => "csrf" });
  const channel = await api.upsertAgentMessagingChannel("agent/1", "feishu", {
    app_id: "cli_123",
    bot_token: "sec_bot",
    signing_secret: "sec_sign",
    base_url: "https://open.larksuite.com",
    rotate_webhook_token: true,
  });

  expect(captured).toEqual({
    url: "https://baton.test/api/agents/agent%2F1/messaging-channels/feishu",
    method: "PUT",
    body: {
      app_id: "cli_123",
      bot_token: "sec_bot",
      signing_secret: "sec_sign",
      base_url: "https://open.larksuite.com",
      rotate_webhook_token: true,
    },
  });
  expect(channel.webhookUrl).toBe("https://baton.test/api/webhooks/im/feishu/tok_rot");
});

test("multi-condition autopilots and trigger source runs parse and serialize conditions", async () => {
  const wireMulti = {
    id: "ap-multi",
    workspace_id: ws,
    name: "Release Gate",
    description: "Run on review transition or /verify phrase",
    trigger_kind: "multi",
    enabled: true,
    conditions: {
      enable_schedule: true,
      enable_webhook: false,
      status_trigger: { enabled: true, from_status_key: "in_progress", to_status_key: "in_review" },
      comment_trigger: { enabled: true, phrase: "/verify" },
    },
    cron_expression: "0 9 * * 1-5",
    timezone: "UTC",
    issue_title_template: "Verify {{issue.identifier}}",
    created_at: now,
    updated_at: now,
  };

  const parsed = AutopilotSchema.parse(wireMulti);
  expect(parsed.triggerKind).toBe("multi");
  expect(parsed.conditions).toEqual({
    enableSchedule: true,
    enableWebhook: false,
    statusTrigger: { enabled: true, fromStatusKey: "in_progress", toStatusKey: "in_review" },
    commentTrigger: { enabled: true, phrase: "/verify" },
  });

  const run = AutopilotRunSchema.parse({
    id: "apr-status",
    workspace_id: ws,
    autopilot_id: "ap-multi",
    trigger_source: "comment_phrase",
    source_issue_id: "iss-1",
    source_comment_id: "cmt-2",
    status: "completed",
    issue_id: "iss-99",
    issue_identifier: "BAT-99",
    created_at: now,
  });
  expect(run).toMatchObject({
    triggerSource: "comment_phrase",
    sourceIssueId: "iss-1",
    sourceCommentId: "cmt-2",
  });

  let sentBody: unknown;
  const fetch = vi.fn<typeof globalThis.fetch>(async (_input, init) => {
    sentBody = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    return Response.json({ autopilot: wireMulti });
  });
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => ws, getCsrfToken: () => "csrf" });
  await api.createAutopilot({
    name: "Release Gate",
    triggerKind: "multi",
    conditions: {
      enableSchedule: true,
      enableWebhook: false,
      statusTrigger: { enabled: true, fromStatusKey: "in_progress", toStatusKey: "in_review" },
      commentTrigger: { enabled: true, phrase: "/verify" },
    },
    issueTitleTemplate: "Verify {{issue.identifier}}",
  });
  expect(sentBody).toEqual({
    name: "Release Gate",
    trigger_kind: "multi",
    conditions: {
      enable_schedule: true,
      enable_webhook: false,
      status_trigger: { enabled: true, from_status_key: "in_progress", to_status_key: "in_review" },
      comment_trigger: { enabled: true, phrase: "/verify" },
    },
    issue_title_template: "Verify {{issue.identifier}}",
  });
});

test("workspace MCP OAuth 2.0 schema, create/update payload, startMCPOAuth, disconnectMCPOAuth, and chat suggestions", async () => {
  const oauthServer = {
    id: "mcp-1",
    name: "remote-github",
    transport: "http",
    description: "Remote OAuth MCP",
    env_keys: [],
    header_keys: [],
    assigned_agent_count: 1,
    oauth_enabled: true,
    oauth_status: "connected",
    oauth_client_id: "cid_123",
    oauth_auth_url: "https://auth.example.com/authorize",
    oauth_token_url: "https://auth.example.com/token",
    oauth_scopes: "repo read:user",
    oauth_expires_at: now,
    oauth_last_error: "",
    created_at: now,
    updated_at: now,
  };

  expect(WorkspaceMCPServerSchema.parse(oauthServer)).toMatchObject({
    id: "mcp-1",
    oauthEnabled: true,
    oauthStatus: "connected",
    oauthClientId: "cid_123",
    oauthAuthUrl: "https://auth.example.com/authorize",
    oauthTokenUrl: "https://auth.example.com/token",
    oauthScopes: "repo read:user",
    oauthExpiresAt: now,
    oauthLastError: "",
  });

  const requests: Array<{ url: string; method: string; body: unknown }> = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    requests.push({ url, method, body });

    if (url.endsWith("/api/mcp-servers") && method === "POST") return Response.json(oauthServer);
    if (url.endsWith("/api/mcp-servers/mcp-1/oauth/start") && method === "POST") {
      return Response.json({ authorize_url: "https://auth.example.com/authorize?state=st_1", state: "st_1" });
    }
    if (url.endsWith("/api/mcp-servers/mcp-1/oauth/disconnect") && method === "POST") {
      return Response.json({ ...oauthServer, oauth_status: "none", oauth_expires_at: null });
    }
    if (url.endsWith("/api/chats/chat-1/suggestions") && method === "GET") {
      return Response.json({
        message_id: "msg-1",
        suggestions: [{ id: "sug-1", label: "Summarize", prompt: "Summarize the findings into an issue." }],
      });
    }
    return Response.json({}, { status: 404 });
  });

  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => ws, getCsrfToken: () => "csrf" });
  await api.createMCPServer({
    name: "remote-github",
    transport: "http",
    url: "https://mcp.example.com/http",
    oauth: {
      enabled: true,
      client_id: "cid_123",
      client_secret: "csec_456",
      auth_url: "https://auth.example.com/authorize",
      token_url: "https://auth.example.com/token",
      scopes: "repo read:user",
    },
  });
  expect(requests[0]).toEqual({
    url: "https://baton.test/api/mcp-servers",
    method: "POST",
    body: {
      name: "remote-github",
      transport: "http",
      url: "https://mcp.example.com/http",
      oauth: {
        enabled: true,
        client_id: "cid_123",
        client_secret: "csec_456",
        auth_url: "https://auth.example.com/authorize",
        token_url: "https://auth.example.com/token",
        scopes: "repo read:user",
      },
    },
  });

  const started = await api.startMCPOAuth("mcp-1");
  expect(started).toEqual({
    authorizeUrl: "https://auth.example.com/authorize?state=st_1",
    state: "st_1",
  });

  const disconnected = await api.disconnectMCPOAuth("mcp-1");
  expect(disconnected.oauthStatus).toBe("none");

  const client = new QueryClient();
  const suggestions = await client.fetchQuery(chatSuggestionsQueryOptions(api, ws, "chat-1"));
  expect(suggestions.suggestions).toEqual([
    { id: "sug-1", label: "Summarize", prompt: "Summarize the findings into an issue.", primary: false },
  ]);
});

test("applyRealtimeEvents invalidates messaging_channel:changed and autopilot:changed caches", () => {
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
  const wsChannels = workKeys.messagingChannels(ws);
  const agentChannels = workKeys.messagingChannels(ws, "agent-1");
  const otherWsChannels = workKeys.messagingChannels("ws-other", "agent-1");
  const autopilots = workKeys.autopilots(ws);
  const autopilotRuns = workKeys.autopilotRuns(ws, "ap-1");
  const otherWsAutopilots = workKeys.autopilots("ws-other");

  for (const key of [wsChannels, agentChannels, otherWsChannels, autopilots, autopilotRuns, otherWsAutopilots]) {
    client.setQueryData(key, "cached");
  }

  const events: RealtimeEvent[] = [
    { type: "messaging_channel:changed", workspace_id: ws, actor: null, payload: { agent_id: "agent-1" } },
    { type: "autopilot:changed", workspace_id: ws, actor: null, payload: { id: "ap-1" } },
  ];
  applyRealtimeEvents(client, ws, events);

  expect(client.getQueryState(wsChannels)?.isInvalidated).toBe(true);
  expect(client.getQueryState(agentChannels)?.isInvalidated).toBe(true);
  expect(client.getQueryState(otherWsChannels)?.isInvalidated).toBe(false);
  expect(client.getQueryState(autopilots)?.isInvalidated).toBe(true);
  expect(client.getQueryState(autopilotRuns)?.isInvalidated).toBe(true);
  expect(client.getQueryState(otherWsAutopilots)?.isInvalidated).toBe(false);
});
