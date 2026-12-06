// @vitest-environment node
import { QueryClient } from "@tanstack/react-query";
import { expect, test, vi } from "vitest";
import {
  ApiError, authProvidersQueryOptions, AuthProvidersSchema, AuthSessionSchema, createApiClient, CreatedWebhookSchema,
  WebhookSchema,
} from "../index";

const now = "2026-11-30T01:00:00Z";

const wireWebhook = {
  id: "wh-1",
  workspace_id: "ws-1",
  name: "Feishu Gate",
  kind: "feishu",
  target_url: "https://open.feishu.cn/open-apis/bot/v2/hook/abc",
  events: ["issue:review_requested", "run:failed"],
  enabled: true,
  inbound_token_prefix: "btn_wh_12",
  inbound_path: "/api/webhooks/inbound/btn_wh_123456",
  last_delivery_status: 200,
  last_delivery_error: "",
  last_triggered_at: now,
  created_at: now,
  updated_at: now,
};

test("webhook schemas map snake_case fields and preserve unknown kinds safely", () => {
  expect(WebhookSchema.parse(wireWebhook)).toEqual({
    id: "wh-1",
    workspaceId: "ws-1",
    name: "Feishu Gate",
    kind: "feishu",
    targetUrl: wireWebhook.target_url,
    events: ["issue:review_requested", "run:failed"],
    enabled: true,
    inboundTokenPrefix: "btn_wh_12",
    inboundPath: wireWebhook.inbound_path,
    lastDeliveryStatus: 200,
    lastDeliveryError: "",
    lastTriggeredAt: now,
    createdAt: now,
    updatedAt: now,
  });

  expect(WebhookSchema.parse({
    ...wireWebhook,
    kind: "future_im",
    events: null,
    last_delivery_status: null,
    last_triggered_at: null,
  })).toMatchObject({
    kind: "unknown",
    events: [],
    lastDeliveryStatus: null,
    lastTriggeredAt: null,
  });

  expect(CreatedWebhookSchema.parse({
    webhook: wireWebhook,
    secret: "whsec_secret",
    inbound_token: "in_tok",
    inbound_url: "https://baton.test/api/webhooks/inbound/in_tok",
  })).toMatchObject({
    secret: "whsec_secret",
    inboundToken: "in_tok",
    inboundUrl: "https://baton.test/api/webhooks/inbound/in_tok",
  });
});

test("webhook, auth providers, session, and run export API client endpoints send expected requests", async () => {
  const calls: Array<{ url: string; method: string; headers: Headers; body: unknown }> = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const headers = new Headers(init?.headers);
    const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    calls.push({ url, method, headers, body });

    if (url.endsWith("/api/webhooks") && method === "GET") {
      return Response.json({ webhooks: [wireWebhook] });
    }
    if (url.endsWith("/api/webhooks") && method === "POST") {
      return Response.json({
        webhook: wireWebhook,
        secret: "sec",
        inbound_token: "tok",
        inbound_url: "https://baton.test/in",
      }, { status: 201 });
    }
    if (url.endsWith("/api/webhooks/wh-1") && method === "PATCH") {
      return Response.json({ ...wireWebhook, enabled: false });
    }
    if (url.endsWith("/api/webhooks/wh-1/test") && method === "POST") {
      return Response.json(wireWebhook);
    }
    if (url.endsWith("/api/webhooks/wh-1") && method === "DELETE") {
      return new Response(null, { status: 204 });
    }
    if (url.endsWith("/api/auth/providers")) {
      return Response.json({ email_code: true, providers: [{ id: "github", name: "GitHub" }] });
    }
    if (url.endsWith("/api/sessions") && method === "GET") {
      return Response.json({
        sessions: [{
          id: "sess-1",
          auth_method: "github",
          user_agent: "Mozilla/5.0 (Macintosh)",
          ip_address: "127.0.0.1",
          created_at: now,
          last_seen_at: now,
          expires_at: now,
          current: true,
        }],
      });
    }
    if (url.endsWith("/api/sessions/sess-2") && method === "DELETE") {
      return new Response(null, { status: 204 });
    }
    if (url.endsWith("/api/sessions/revoke-others") && method === "POST") {
      return Response.json({ revoked: 3 });
    }
    if (url.includes("/api/runs/run-1/export?format=html")) {
      return new Response("<!DOCTYPE html><html></html>", {
        status: 200,
        headers: { "Content-Type": "text/html; charset=utf-8" },
      });
    }
    if (url.includes("/api/runs/run-1/export?format=mermaid")) {
      return new Response("sequenceDiagram\n  User->>Agent: Run", {
        status: 200,
        headers: { "Content-Type": "text/plain; charset=utf-8" },
      });
    }
    return Response.json({ error: { code: "not_found", message: "not found" } }, { status: 404 });
  });

  const api = createApiClient({
    baseUrl: "https://baton.test",
    fetch,
    getWorkspaceId: () => "ws-1",
    getCsrfToken: () => "csrf-1",
  });

  const list = await api.listWebhooks();
  expect(list.webhooks).toHaveLength(1);
  expect(calls.at(-1)?.headers.get("X-Workspace-ID")).toBe("ws-1");

  const created = await api.createWebhook({
    name: "Feishu Gate",
    kind: "feishu",
    targetUrl: wireWebhook.target_url,
    events: ["issue:review_requested"],
    enabled: true,
  });
  expect(created.secret).toBe("sec");
  expect(calls.at(-1)?.body).toEqual({
    name: "Feishu Gate",
    kind: "feishu",
    target_url: wireWebhook.target_url,
    events: ["issue:review_requested"],
    enabled: true,
  });

  const updated = await api.updateWebhook("wh-1", { enabled: false });
  expect(updated.enabled).toBe(false);
  expect(calls.at(-1)?.body).toEqual({ enabled: false });

  await api.testWebhook("wh-1");
  expect(calls.at(-1)?.url).toBe("https://baton.test/api/webhooks/wh-1/test");

  await api.deleteWebhook("wh-1");
  expect(calls.at(-1)?.method).toBe("DELETE");

  const providers = await api.getAuthProviders();
  expect(providers).toEqual({ emailCode: true, providers: [{ id: "github", name: "GitHub" }] });
  expect(calls.at(-1)?.headers.has("X-Workspace-ID")).toBe(false);

  const sessions = await api.listSessions();
  expect(sessions.sessions[0]).toMatchObject({ id: "sess-1", authMethod: "github", current: true });

  await api.revokeSession("sess-2");
  expect(calls.at(-1)?.url).toBe("https://baton.test/api/sessions/sess-2");

  const revoked = await api.revokeOtherSessions();
  expect(revoked).toEqual({ revoked: 3 });

  const html = await api.exportRun("run-1", "html", { workspaceId: "ws-explicit", language: "zh-CN" });
  expect(new URL(calls.at(-1)!.url).searchParams.get("language")).toBe("zh-CN");
  expect(html).toBe("<!DOCTYPE html><html></html>");
  expect(calls.at(-1)?.headers.get("X-Workspace-ID")).toBe("ws-explicit");

  const mermaid = await api.exportRun("run-1", "mermaid");
  expect(mermaid).toContain("sequenceDiagram");

  await expect(api.exportRun("missing", "html")).rejects.toBeInstanceOf(ApiError);
});

test("authProvidersQueryOptions falls back to email_code when unmocked or failing, and schemas handle defaults", async () => {
  expect(AuthProvidersSchema.parse({})).toEqual({ emailCode: true, providers: [] });
  expect(AuthSessionSchema.parse({
    id: "s1",
    auth_method: "unknown_sso",
    created_at: now,
    expires_at: now,
  })).toMatchObject({
    id: "s1",
    authMethod: "unknown",
    userAgent: "",
    ipAddress: "",
    lastSeenAt: now,
    current: false,
  });

  const failingApi = createApiClient({
    baseUrl: "https://baton.test",
    fetch: async () => Response.json({ error: { code: "not_found", message: "missing" } }, { status: 404 }),
  });
  const client = new QueryClient();
  await expect(client.fetchQuery(authProvidersQueryOptions(failingApi))).resolves.toEqual({
    emailCode: true,
    providers: [],
  });
});
